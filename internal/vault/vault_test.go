package vault

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLegacyVaultList(t *testing.T) {
	dir := t.TempDir()
	const legacy = "---\nurl: https://test.example/legacy\ntitle: Guide: an unquoted title\ntags: [reference]\n---\nBlurb.\n<!-- /llm-managed -->\nPrivate note.\n"
	for name, body := range map[string]string{
		"AGENTS.md":               testMarker + "\n",
		"guides/nested/README.md": "# Guides\n",
		"guides/nested/legacy.md": legacy,
		"guides/nested/bad.md":    "---\nurl: [missing\n---\n",
		"guides/nested/open.md":   "---\nurl: https://test.example/unterminated\n",
		"guides/nested/plain.md":  "# Notes without frontmatter\n",
		"_inbox/capture.md":       "---\nurl: https://test.example/inbox\nimported_tags: [imported, '']\n---\n",
		"_unsorted/sample.md":     "---\nurl: https://test.example/unsorted\ntags:\n  - omitted-block-tag\n---\n",
		"_broken/sample.md":       "---\nurl: https://test.example/broken\nstatus: broken\ntags: [reference, cli]\n---\n",
		"_trash/sample.md":        "---\nurl: https://test.example/trash\n---\n",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	data, err := vault.List()
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]int{"bookmarks": 4, "filed": 3, "inbox": 1, "trashed": 1, "collections": 1, "skipped": 2} {
		if got := data.Totals[k]; got != want {
			t.Fatalf("%s: got %d, want %d", k, got, want)
		}
	}
	byPath := map[string]Bookmark{}
	for _, item := range data.Bookmarks {
		byPath[item.Path] = item
	}
	if b := byPath["guides/nested/legacy.md"]; b.Title != "Guide: an unquoted title" || b.Blurb != "Blurb." || b.Revision != "" {
		t.Fatalf("unexpected recovered bookmark: %+v", b)
	}
	for _, name := range []string{"bad.md", "open.md", "plain.md"} {
		if _, ok := byPath["guides/nested/"+name]; ok {
			t.Errorf("snapshot included %s", name)
		}
	}
	if byPath["_broken/sample.md"].Status != "broken" || byPath["_broken/sample.md"].Revision != "" || byPath["_unsorted/sample.md"].Kind != "filed" || byPath["_unsorted/sample.md"].Revision != "" {
		t.Fatalf("unexpected special collection records: %+v", byPath)
	}
	if !slices.Equal(byPath["_inbox/capture.md"].Tags, []string{"imported"}) || len(byPath["_unsorted/sample.md"].Tags) != 0 {
		t.Fatalf("unexpected inline or block tags: %+v", byPath)
	}
	if !slices.Equal(data.Tags, []tagCount{{"reference", 2}, {"cli", 1}}) {
		t.Fatalf("unexpected tag counts: %+v", data.Tags)
	}
	if raw, err := fs.ReadFile(vault.FS(), "guides/nested/legacy.md"); err != nil || string(raw) != legacy {
		t.Fatalf("legacy record changed: %v", err)
	}
}

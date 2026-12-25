package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConfiguredVault(t *testing.T) {
	fixture := func(marker string, inbox bool) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(marker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if inbox {
			if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	test, live := fixture(testMarker, true), fixture(liveMarker, true)
	for _, tc := range []struct {
		name, test, live string
		ok               bool
	}{
		{"test", test, "", true},
		{"live", "", live, true},
		{"live via test", live, "", false},
		{"test via live", "", test, false},
		{"both", test, live, false},
		{"neither", "", "", false},
		{"relative", "", "relative", false},
		{"wrong marker", "", fixture("# Other Vault", true), false},
		{"missing inbox", "", fixture(liveMarker, false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, err := openConfiguredVault(tc.test, tc.live)
			if err == nil {
				defer vault.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("openConfiguredVault: got %v, expected success: %t", err, tc.ok)
			}
		})
	}
}

func TestLegacyVaultList(t *testing.T) {
	dir := t.TempDir()
	const legacy = "---\nurl: https://test.example/legacy\ntitle: Guide: an unquoted title\ntags: [reference]\n---\nBlurb.\n<!-- /llm-managed -->\nPrivate note.\n"
	for name, body := range map[string]string{
		"AGENTS.md":               testMarker + "\n",
		"guides/nested/README.md": "# Guides\n",
		"guides/nested/legacy.md": legacy,
		"guides/nested/bad.md":    "---\nurl: [missing\n---\n",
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
	vault, err := openTestVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	data, err := vault.list()
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]int{"bookmarks": 4, "filed": 3, "inbox": 1, "trashed": 1, "collections": 1, "skipped": 1} {
		if got := data.Totals[k]; got != want {
			t.Fatalf("%s: got %d, want %d", k, got, want)
		}
	}
	byPath := map[string]bookmark{}
	for _, item := range data.Bookmarks {
		byPath[item.Path] = item
	}
	if b := byPath["guides/nested/legacy.md"]; b.Title != "Guide: an unquoted title" || b.Blurb != "Blurb." || b.Revision != "" {
		t.Fatalf("unexpected recovered bookmark: %+v", b)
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

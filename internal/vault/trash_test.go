package vault

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
)

func TestMoveRollsBackAnEditAfterListing(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"_inbox", "_trash"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(testMarker+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	const source = "_inbox/example.md"
	const destination = "_trash/example.md"
	const original = "---\nurl: https://docs.example/edit\n---\n"
	const edited = original + "<!-- /llm-managed -->\nExternal edit."
	if err := v.WriteFile(source, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := v.List()
	if err != nil || len(data.Bookmarks) != 1 {
		t.Fatalf("expected one bookmark: %+v (%v)", data.Bookmarks, err)
	}
	if err := v.WriteFile(source, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if err := v.moveFile(data.Bookmarks[0], destination, func(raw []byte) ([]byte, error) {
		return updateTrashFields(raw, "_inbox", false)
	}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("expected a move conflict, got %v", err)
	}
	if got, err := v.ReadFile(source); err != nil || string(got) != edited {
		t.Fatalf("rollback did not keep the external edit: %v", err)
	}
	file, err := v.OpenFile(source, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	b := data.Bookmarks[0]
	b.Revision = Revision([]byte(edited))
	const lateEdit = "\nExternal edit during staging."
	if err := v.moveFile(b, source, func(raw []byte) ([]byte, error) {
		if _, err := file.WriteString(lateEdit); err != nil {
			return nil, err
		}
		return updateTrashFields(raw, "_inbox", false)
	}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("expected staged edit conflict, got %v", err)
	}
	if got, err := v.ReadFile(source); err != nil || string(got) != edited+lateEdit {
		t.Fatalf("in-place rollback did not keep the staged edit: %v", err)
	}
	if _, err := v.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rejected move published a destination: %v", err)
	}
	if files, err := fs.ReadDir(v.FS(), "_inbox"); err != nil || len(files) != 1 {
		t.Fatalf("rollback left staging files in the inbox: %v (%v)", files, err)
	}
}

func TestTrashKeepsBookmarksWithTheSameFileName(t *testing.T) {
	record := func(text string) string { return "---\nurl: https://example.test/" + text + "\n---\n" + text + "\n" }
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "tags.yaml": "tags: []\n",
		"a/README.md": "# A\nA.\n", "b/README.md": "# B\nB.\n", "a/page.md": record("one"), "b/page.md": record("two"),
	})
	before := snapshotVaultFiles(t, v)
	for _, name := range []string{"a/page.md", "b/page.md"} {
		if err := v.Trash(name, Revision([]byte(before[name]))); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for trashed, original := range map[string]string{"_trash/page.md": "a/page.md", "_trash/page-2.md": "b/page.md"} {
		raw, err := v.ReadFile(trashed)
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Restore(trashed, Revision(raw)); err != nil {
			t.Fatalf("restore %s: %v", trashed, err)
		}
		restored, err := v.ReadFile(path.Join(path.Dir(original), path.Base(trashed)))
		if err != nil || string(restored) != before[original] {
			t.Fatalf("%s came back as %q (%v)", original, restored, err)
		}
	}
	// Restore never replaces a bookmark that took the old name.
	if err := v.Trash("a/page.md", Revision([]byte(before["a/page.md"]))); err != nil {
		t.Fatal(err)
	}
	if err := v.WriteFile("a/page.md", []byte(record("new")), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := v.ReadFile("_trash/page.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Restore("_trash/page.md", Revision(raw)); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("restore over a new bookmark: %v", err)
	}
}

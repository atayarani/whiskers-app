package vault

import (
	"errors"
	"io/fs"
	"os"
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

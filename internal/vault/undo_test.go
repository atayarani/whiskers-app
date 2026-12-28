package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func undoFixture(t *testing.T) (*Vault, func(string, string), func(string) string) {
	t.Helper()
	v, root := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "tags.yaml": "tags: []\n",
		"guides/README.md": "# Guides\nGuides.\n",
		"guides/one.md":    "---\nurl: https://example.test/one\ntitle: One\n---\n",
		"guides/two.md":    "---\nurl: https://example.test/two\ntitle: Two\n---\n",
	})
	put := func(name, text string) {
		t.Helper()
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			return "<absent>"
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	return v, put, read
}

func retitle(t *testing.T, v *Vault, name, from, to string) {
	t.Helper()
	raw, err := v.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.moveFile(Bookmark{Path: name, Revision: Revision(raw)}, name, func(current []byte) ([]byte, error) {
		return []byte(strings.Replace(string(current), "title: "+from, "title: "+to, 1)), nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUndoIgnoresOtherProgramsWrites(t *testing.T) {
	v, put, read := undoFixture(t)
	v.Record()
	retitle(t, v, "guides/one.md", "One", "Changed")
	// Another program writes while the request runs.
	put("guides/new.md", "added elsewhere")
	put("guides/two.md", "edited elsewhere")
	change := v.Recorded()
	if err := v.Undo(&change); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read("guides/one.md"), "title: One") || read("guides/new.md") != "added elsewhere" || read("guides/two.md") != "edited elsewhere" {
		t.Fatalf("one=%q new=%q two=%q", read("guides/one.md"), read("guides/new.md"), read("guides/two.md"))
	}
}

func TestUndoRenameMovesTheWholeFolder(t *testing.T) {
	v, put, read := undoFixture(t)
	put("guides/scan.pdf", "attachment")
	preview, err := v.PreviewCollection("guides")
	if err != nil {
		t.Fatal(err)
	}
	v.Record()
	if _, err := v.RenameCollection("guides", preview.Revision, "manuals"); err != nil {
		t.Fatal(err)
	}
	change := v.Recorded()
	if err := v.Undo(&change); err != nil {
		t.Fatal(err)
	}
	if read("guides/scan.pdf") != "attachment" || read("guides/one.md") == "<absent>" {
		t.Fatal("the folder did not come back whole")
	}
	if _, err := v.Lstat("manuals"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the new folder stayed: %v", err)
	}
	// A second run of the same undo finds everything restored.
	if err := v.Undo(&change); err != nil {
		t.Fatalf("repeat: %v", err)
	}
}

func TestUndoFinishesAfterAPartialRun(t *testing.T) {
	v, put, read := undoFixture(t)
	original := read("guides/one.md")
	v.Record()
	retitle(t, v, "guides/one.md", "One", "A")
	retitle(t, v, "guides/two.md", "Two", "B")
	change := v.Recorded()
	put("guides/one.md", original) // as if the first run stopped after this file
	change.partial = true
	if err := v.Undo(&change); err != nil {
		t.Fatal(err)
	}
	if read("guides/one.md") != original || !strings.Contains(read("guides/two.md"), "title: Two") {
		t.Fatalf("not finished: %q", read("guides/two.md"))
	}
}

func TestUndoKeepsARecordAddedToANewFolder(t *testing.T) {
	v, put, read := undoFixture(t)
	v.Record()
	if _, err := v.CreateCollection(".", "places", "Places."); err != nil {
		t.Fatal(err)
	}
	change := v.Recorded()
	put("places/added.md", "added elsewhere")
	if err := v.Undo(&change); !errors.Is(err, ErrUndoStale) {
		t.Fatalf("got %v", err)
	}
	if read("places/README.md") == "<absent>" {
		t.Fatal("removed the README of a folder that has a new record")
	}
}

func TestBatchStopsAtAnOutsideEdit(t *testing.T) {
	v, put, _ := undoFixture(t)
	v.Record()
	retitle(t, v, "guides/one.md", "One", "A")
	first := v.Recorded()
	put("guides/one.md", "---\nurl: https://example.test/one\ntitle: Outside\n---\n")
	v.Record()
	retitle(t, v, "guides/one.md", "Outside", "B")
	if _, ok := first.Then(v.Recorded()); ok {
		t.Fatal("joined two steps across an outside edit")
	}
}

func TestUndoOfNestedNewFolders(t *testing.T) {
	v, _, _ := undoFixture(t)
	v.Record()
	if _, err := v.CreateCollection(".", "places", "Places."); err != nil {
		t.Fatal(err)
	}
	if _, err := v.CreateCollection("places", "cafes", "Cafes."); err != nil {
		t.Fatal(err)
	}
	change := v.Recorded()
	if err := v.Undo(&change); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Lstat("places"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folders stayed: %v", err)
	}
}

// A file that another program moved must not count as already undone.
func TestUndoRefusesAfterAnOutsideMove(t *testing.T) {
	v, _, read := undoFixture(t)
	v.Record()
	result, err := v.Capture(CaptureInput{URL: "https://example.test/new", Title: "New"}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.ReadFile("guides/one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.moveFile(Bookmark{Path: "guides/one.md", Revision: Revision(raw)}, "guides/filed.md", func(b []byte) ([]byte, error) { return b, nil }); err != nil {
		t.Fatal(err)
	}
	change := v.Recorded()
	if err := v.Rename("guides/filed.md", "guides/elsewhere.md"); err != nil {
		t.Fatal(err)
	}
	if err := v.Undo(&change); !errors.Is(err, ErrUndoStale) {
		t.Fatalf("got %v", err)
	}
	if read(result.Path) == "<absent>" || read("guides/one.md") != "<absent>" {
		t.Fatal("a refused undo changed files")
	}
}

func TestUndoThatChangedNothingStaysStrict(t *testing.T) {
	v, put, read := undoFixture(t)
	v.Record()
	raw, err := v.ReadFile("guides/one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.moveFile(Bookmark{Path: "guides/one.md", Revision: Revision(raw)}, "guides/filed.md", func(b []byte) ([]byte, error) { return b, nil }); err != nil {
		t.Fatal(err)
	}
	change := v.Recorded()
	// The first step fails: a directory holds the path that undo would create.
	put("guides/one.md/keep", "x")
	if err := v.Undo(&change); err == nil || change.partial {
		t.Fatalf("err=%v partial=%v", err, change.partial)
	}
	if read("guides/filed.md") == "<absent>" {
		t.Fatal("a failed undo removed the record")
	}
}

func TestPartlyUndoneStepTakesNoMoreWrites(t *testing.T) {
	v, _, _ := undoFixture(t)
	v.Record()
	retitle(t, v, "guides/one.md", "One", "A")
	first := v.Recorded()
	first.partial = true
	v.Record()
	retitle(t, v, "guides/two.md", "Two", "B")
	if _, ok := first.Then(v.Recorded()); ok {
		t.Fatal("joined a partly undone step")
	}
}

package vault

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const recoverRecord = "---\nurl: https://example.test/one\ntags: [old]\n---\nText"

func recoverFixture(t *testing.T) (*Vault, string) {
	t.Helper()
	return setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "tags.yaml": "tags: [{name: old}]\n",
		"a/README.md": "# A\n", "b/README.md": "# B\n", "a/one.md": recoverRecord,
	})
}

func TestRecoverMoves(t *testing.T) {
	const updated = "---\nurl: https://example.test/one\ntags: [new]\n---\nText"
	for _, tc := range []struct {
		name string
		// setup receives the vault directory after the original moved to a/.whiskers-move-X/one.md.
		setup    func(dir, stage string) error
		restored []string
		want     map[string]string
		fails    bool
	}{
		{"before the output", func(string, string) error { return nil }, []string{"a/one.md"}, map[string]string{"a/one.md": recoverRecord}, false},
		{"before publication", func(_, stage string) error {
			return os.WriteFile(filepath.Join(stage, stageOutput), []byte(updated), 0600)
		}, []string{"a/one.md"}, map[string]string{"a/one.md": recoverRecord}, false},
		{"after an update", func(dir, stage string) error {
			output := filepath.Join(stage, stageOutput)
			return errors.Join(os.WriteFile(output, []byte(updated), 0600), os.Link(output, filepath.Join(dir, "a/one.md")))
		}, nil, map[string]string{"a/one.md": updated}, false},
		{"after a plain move", func(dir, stage string) error {
			return os.Link(filepath.Join(stage, "one.md"), filepath.Join(dir, "b/one.md"))
		}, nil, map[string]string{"b/one.md": recoverRecord}, false},
		{"a link outside the vault", func(dir, stage string) error {
			return os.Link(filepath.Join(stage, "one.md"), filepath.Join(filepath.Dir(dir), "backup.md"))
		}, []string{"a/one.md"}, map[string]string{"a/one.md": recoverRecord}, false},
		{"a Finder file", func(dir, stage string) error {
			return errors.Join(os.WriteFile(filepath.Join(stage, ".DS_Store"), nil, 0600), os.WriteFile(filepath.Join(dir, "a/.DS_Store"), []byte("x"), 0600))
		}, []string{"a/one.md"}, map[string]string{"a/one.md": recoverRecord, "a/.DS_Store": "x"}, false},
		{"an occupied path", func(dir, _ string) error {
			return os.WriteFile(filepath.Join(dir, "a/one.md"), []byte("Newer"), 0600)
		}, nil, map[string]string{"a/one.md": "Newer", "a/.whiskers-move-X/one.md": recoverRecord}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, dir := recoverFixture(t)
			stage := filepath.Join(dir, "a", stagePrefix+"X")
			if err := errors.Join(os.Mkdir(stage, 0700), os.Rename(filepath.Join(dir, "a/one.md"), filepath.Join(stage, "one.md")), tc.setup(dir, stage)); err != nil {
				t.Fatal(err)
			}
			if _, err := v.PreviewTag("remove", "old", ""); !errors.Is(err, ErrInterruptedMove) {
				t.Fatalf("tag preview ignored the hidden record: %v", err)
			}
			if _, err := v.PreviewCollectionMerge("a", "b"); !errors.Is(err, ErrInterruptedMove) {
				t.Fatalf("merge preview ignored the hidden record: %v", err)
			}
			restored, err := v.RecoverMoves()
			if (err != nil) != tc.fails || !slices.Equal(restored, tc.restored) {
				t.Fatalf("restored %v (%v)", restored, err)
			}
			got := snapshotVaultFiles(t, v)
			for _, name := range []string{"AGENTS.md", "_inbox/CONTEXT.md", "tags.yaml", "a/README.md", "b/README.md"} {
				delete(got, name)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if _, err := os.Stat(stage); (err == nil) != tc.fails {
				t.Fatalf("staging directory: %v", err)
			}
		})
	}
}

func TestMergeRestoresReadmeWhenSourceStays(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("directory permissions do not stop root")
	}
	v, dir := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n",
		"p/src/README.md": "# Source\nBoundary.\n", "p/src/one.md": recoverRecord, "b/README.md": "# B\n",
	})
	merge := func() CollectionMergeResult {
		t.Helper()
		preview, err := v.PreviewCollectionMerge("p/src", "b")
		if err != nil || !preview.RemovesSource {
			t.Fatalf("preview: %+v (%v)", preview, err)
		}
		result, err := v.ApplyCollectionMerge("p/src", "b", preview)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	parent := filepath.Join(dir, "p")
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0700) })
	if got := merge(); got.SourceRemoved || len(got.Moved) != 1 || len(got.Failures) != 1 {
		t.Fatalf("hidden removal failure: %+v", got)
	}
	if got, err := v.ReadFile("p/src/README.md"); err != nil || string(got) != "# Source\nBoundary.\n" {
		t.Fatalf("README was not restored: %q (%v)", got, err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if got := merge(); !got.SourceRemoved || len(got.Failures) != 0 {
		t.Fatalf("retry did not finish: %+v", got)
	}
	if _, err := v.Lstat("p/src"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source remains: %v", err)
	}
}

func TestMergeBlocksUnsafeRewrites(t *testing.T) {
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "a/README.md": "# A\n", "a/one.md": recoverRecord, "b/README.md": "# B\n",
		"_inbox/hint.md": "---\nurl: https://example.test/hint\ntitle: Legacy: title\nimported_collection: a\n---\n",
	}
	v, _ := setupEnrichFixture(t, files)
	preview, err := v.PreviewCollectionMerge("a", "b")
	if err != nil || len(preview.Blocked) != 1 || preview.Blocked[0].Path != "_inbox/hint.md" {
		t.Fatalf("preview: %+v (%v)", preview, err)
	}
	if _, err := v.ApplyCollectionMerge("a", "b", preview); !errors.Is(err, ErrBulkBlocked) {
		t.Fatalf("applied a blocked merge: %v", err)
	}
	if !reflect.DeepEqual(snapshotVaultFiles(t, v), files) {
		t.Fatal("a blocked merge wrote files")
	}
}

func TestTagRewriteEdgeCases(t *testing.T) {
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "a/README.md": "# A\n",
		"tags.yaml":   "tags:\n  - name: 2024\n  - name: plain\n",
		"a/note.md":   "---\nurl: https://example.test/note\nproposed_tags:\n  - plain # reason\n---\n",
		"a/no-url.md": "---\ntags: [plain]\n---\n", "a/prose.md": "Not a record.\n",
	})
	preview, err := v.PreviewTag("remove", "plain", "")
	if err != nil || len(preview.Blocked) != 1 {
		t.Fatalf("a comment would be lost: %+v (%v)", preview, err)
	}
	if !slices.Equal(preview.SkippedPaths, []string{"a/no-url.md"}) {
		t.Fatalf("a record without a URL was not reported: %v", preview.SkippedPaths)
	}
	for _, step := range [][2]string{{"2024", "year-2024"}, {"year-2024", "2025"}} {
		preview, err = v.PreviewTag("rename", step[0], step[1])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := v.ApplyTag("rename", step[0], step[1], preview); err != nil {
			t.Fatal(err)
		}
		if _, _, _, tags, err := v.readTagRegistry(); err != nil || tags[0].Name != step[1] {
			raw, _ := v.ReadFile(registryPath)
			t.Fatalf("unreadable registry after %v: %v\n%s", step, err, strings.TrimSpace(string(raw)))
		}
	}
}

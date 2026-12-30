package vault

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestApplyCollectionMergeReportsRemainingSteps(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("folder permissions do not stop root")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"AGENTS.md":     testMarker + "\n",
		"a/README.md":   "# A\nFirst.\n",
		"a/one.md":      "---\nurl: https://one.example/\n---\n",
		"b/README.md":   "# B\nSecond.\n",
		"_inbox/two.md": "---\nurl: https://two.example/\nimported_collection: a\n---\n",
	} {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	preview, err := v.PreviewCollectionMerge("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	// The bookmark can move, but the inbox record cannot be rewritten.
	inbox := filepath.Join(dir, "_inbox")
	if err := os.Chmod(inbox, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(inbox, 0700) })
	result, err := v.ApplyCollectionMerge("a", "b", preview)
	want := []string{"update the inbox hint in _inbox/two.md", "remove the source collection a"}
	if err != nil || len(result.Moved) != 1 || len(result.Failures) != 1 || !slices.Equal(result.Remaining, want) {
		t.Fatalf("partial merge: %+v %v", result, err)
	}
}

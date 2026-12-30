package vault

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A write failure must leave the old tag registered so the same change can be retried.
func TestApplyTagRetriesAfterWriteFailure(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("directory permissions do not stop root")
	}
	record := func(slug string) string {
		return "---\nurl: https://example.test/" + slug + "\ntags: [old, keep]\n---\n<!-- /llm-managed -->\nPrivate " + slug
	}
	for _, tc := range []struct{ action, target, want string }{
		{"rename", "new", "tags: [new, keep]"},
		{"merge", "keep", "tags: [keep]"},
		{"remove", "", "tags: [keep]"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			v, dir := setupEnrichFixture(t, map[string]string{
				"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n",
				"tags.yaml":   "tags: [{name: old, description: Old}, {name: keep, description: Keep}]\n",
				"a/README.md": "# A\n", "a/one.md": record("one"),
				"b/README.md": "# B\n", "b/two.md": record("two"),
			})
			registry, err := v.ReadFile(registryPath)
			if err != nil {
				t.Fatal(err)
			}
			apply := func() TagApplyResult {
				t.Helper()
				preview, err := v.PreviewTag(tc.action, "old", tc.target)
				if err != nil {
					t.Fatalf("preview: %v", err)
				}
				result, err := v.ApplyTag(tc.action, "old", tc.target, preview)
				if err != nil {
					t.Fatalf("apply: %v", err)
				}
				return result
			}
			locked := filepath.Join(dir, "b")
			if err := os.Chmod(locked, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(locked, 0700) })
			first := apply()
			if first.RegistryUpdated || len(first.UpdatedFiles) != 1 || len(first.Failures) != 1 || first.Failures[0].Path != "b/two.md" ||
				!slices.Equal(first.Remaining, []string{registryPath}) {
				t.Fatalf("unexpected partial result: %+v", first)
			}
			if got, err := v.ReadFile(registryPath); err != nil || string(got) != string(registry) {
				t.Fatalf("partial failure changed the registry: %s (%v)", got, err)
			}
			if err := os.Chmod(locked, 0700); err != nil {
				t.Fatal(err)
			}
			second := apply()
			if !second.RegistryUpdated || len(second.UpdatedFiles) != 1 || len(second.Failures) != 0 {
				t.Fatalf("retry did not finish: %+v", second)
			}
			for name, slug := range map[string]string{"a/one.md": "one", "b/two.md": "two"} {
				got, err := v.ReadFile(name)
				if err != nil || !strings.Contains(string(got), tc.want+"\n") || !strings.HasSuffix(string(got), "Private "+slug) {
					t.Fatalf("bad %s: %s (%v)", name, got, err)
				}
			}
			if got, _ := v.ReadFile(registryPath); strings.Contains(string(got), "name: old") {
				t.Fatalf("old tag still registered: %s", got)
			}
		})
	}
}

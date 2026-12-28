package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewActions(t *testing.T) {
	dir := t.TempDir()
	const body = "\nBlurb.\n<!-- /llm-managed -->\nPrivate notes  \n"
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/.keep": "", "a/README.md": "# A\n", "b/README.md": "# B\n",
		"tags.yaml": "tags:\n  - name: cli\n    aliases: [command-line]\n",
		"a/one.md":  "---\nurl: https://example.com/one\ntitle: One\ntags: [old]\nenriched: 2024-01-01T00:00:00Z\nneeds_review: true\nconfidence: 0.2\nproposed_tags: [command-line, unknown]\ncustom: keep\n---\n" + body,
		"a/two.md":  "---\nurl: https://example.com/two\nenriched: 2025-01-01T00:00:00Z\nneeds_review: true\nproposed_collection:\n  name: b\n  description: Other\n---\n" + body,
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	q, err := v.ReviewQueue("a", 0)
	if err != nil || len(q.Items) != 2 || q.Items[0].Bookmark.Path != "a/two.md" || q.Items[1].ProposedTags[0] != "command-line" {
		t.Fatalf("queue: %+v %v", q, err)
	}
	one, two := q.Items[1].Bookmark, q.Items[0].Bookmark
	limited, err := v.ReviewQueue("a", 1)
	if err != nil || len(limited.Items) != 1 || limited.Items[0].Bookmark.Path != "a/two.md" {
		t.Fatalf("limited queue: %+v %v", limited, err)
	}
	if _, err := v.Review(two.Path, two.Revision, ReviewDecision{Action: "confirm-placement"}); !errors.Is(err, ErrReviewDecision) {
		t.Fatalf("pending proposal: %v", err)
	}
	if _, err := v.Review(one.Path, one.Revision, ReviewDecision{Action: "skip"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.ReadFile(one.Path); string(got) != files[one.Path] {
		t.Fatal("skip changed file")
	}
	if _, err := v.Review(one.Path, one.Revision, ReviewDecision{Action: "accept-tags", Tags: []string{"unknown"}, RegistryRevision: q.RegistryRevision}); !errors.Is(err, ErrReviewDecision) {
		t.Fatalf("unregistered: %v", err)
	}
	if _, err := v.Review(one.Path, one.Revision, ReviewDecision{Action: "accept-tags", Tags: []string{"command-line"}, RegistryRevision: q.RegistryRevision}); err != nil {
		t.Fatal(err)
	}
	raw, _ := v.ReadFile(one.Path)
	text := string(raw)
	for _, want := range []string{"cli", "old", "custom: keep", "needs_review: true", body} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if strings.Contains(text, "proposed_tags:") {
		t.Fatal(text)
	}
	if _, err := v.Review(one.Path, one.Revision, ReviewDecision{Action: "confirm-placement"}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("stale: %v", err)
	}
	rev := Revision(raw)
	dest, err := v.Review(one.Path, rev, ReviewDecision{Action: "place-collection", Collection: "b"})
	if err != nil || dest != "b/one.md" {
		t.Fatalf("move: %s %v", dest, err)
	}
	moved, _ := v.ReadFile(dest)
	if !strings.Contains(string(moved), body) {
		t.Fatal("notes changed")
	}
	if _, err := v.Review(dest, Revision(moved), ReviewDecision{Action: "confirm-placement"}); err != nil {
		t.Fatal(err)
	}
	// Existing destination never gets overwritten.
	if err := os.WriteFile(filepath.Join(dir, "b/two.md"), []byte("collision"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Review(two.Path, two.Revision, ReviewDecision{Action: "place-collection", Collection: "b"}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("collision: %v", err)
	}
	if _, err := v.Review(two.Path, two.Revision, ReviewDecision{Action: "reject-proposals"}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewKeepsPendingTagsAfterPlacement(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/.keep": "", "a/README.md": "# A\n", "b/README.md": "# B\n", "tags.yaml": "tags:\n  - name: cli\n    aliases: []\n",
		"a/item.md": "---\nurl: https://example.com/item\nneeds_review: true\nproposed_tags: [cli]\nproposed_collection:\n  name: b\n---\nNotes\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	q, err := v.ReviewQueue("", 0)
	if err != nil || len(q.Items) != 1 {
		t.Fatalf("queue: %v %v", q, err)
	}
	b := q.Items[0].Bookmark
	if _, err := v.Review(b.Path, b.Revision, ReviewDecision{Action: "accept-tags", Tags: []string{"cli"}, RegistryRevision: q.RegistryRevision}); !errors.Is(err, ErrReviewDecision) {
		t.Fatalf("pending collection: %v", err)
	}
	dest, err := v.Review(b.Path, b.Revision, ReviewDecision{Action: "place-collection", Collection: "b"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "proposed_tags:") || !strings.Contains(string(raw), "needs_review: true") || strings.Contains(string(raw), "proposed_collection:") {
		t.Fatalf("pending tags lost: %s", raw)
	}
	if _, err := v.Review(dest, Revision(raw), ReviewDecision{Action: "accept-tags", Tags: []string{"cli"}, RegistryRevision: q.RegistryRevision}); err != nil {
		t.Fatal(err)
	}
	raw, err = v.ReadFile(dest)
	if err != nil || strings.Contains(string(raw), "needs_review:") {
		t.Fatalf("not resolved: %s %v", raw, err)
	}
}

func TestReviewQueueSkipsIncompatibleRecords(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/.keep": "", "a/README.md": "# A\n", "b/README.md": "# B\n",
		"tags.yaml":   "tags:\n  - name: cli\n    aliases: [command-line, shared]\n  - name: terminal\n    aliases: [shared, cli]\n",
		"a/good.md":   "---\nurl: https://example.com/good\nneeds_review: true\nproposed_tags: [command-line, shared]\n---\n",
		"a/bad.md":    "---\nurl: https://example.com/bad\nneeds_review: true\nproposed_tags: {bad: value}\n---\n",
		"a/legacy.md": "---\nurl: https://example.com/legacy\ntitle: Legacy: unquoted\nneeds_review: true\n---\n",
		"b/bad.md":    "---\nurl: https://example.com/other\nneeds_review: true\nconfidence: invalid\n---\n",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	q, err := v.ReviewQueue("a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Items) != 1 || q.Items[0].Bookmark.Path != "a/good.md" {
		t.Fatalf("items: %+v", q.Items)
	}
	if len(q.SkippedPaths) != 2 || q.SkippedPaths[0] != "a/bad.md" || q.SkippedPaths[1] != "a/legacy.md" {
		t.Fatalf("skipped: %v", q.SkippedPaths)
	}
	if q.RegisteredTags["command-line"] != "cli" || q.RegisteredTags["terminal"] != "terminal" {
		t.Fatalf("registered: %v", q.RegisteredTags)
	}
	if _, ok := q.RegisteredTags["shared"]; ok {
		t.Fatalf("ambiguous alias exposed: %v", q.RegisteredTags)
	}
	if _, ok := q.RegisteredTags["cli"]; ok {
		t.Fatalf("ambiguous canonical exposed: %v", q.RegisteredTags)
	}
	b := q.Items[0].Bookmark
	if _, err := v.Review(b.Path, b.Revision, ReviewDecision{Action: "accept-tags", Tags: []string{"shared"}, RegistryRevision: q.RegistryRevision}); !errors.Is(err, ErrReviewDecision) {
		t.Fatalf("ambiguous alias accepted: %v", err)
	}
	if _, err := v.Review(b.Path, b.Revision, ReviewDecision{Action: "accept-tags", Tags: []string{"command-line"}, RegistryRevision: q.RegistryRevision}); err != nil {
		t.Fatalf("unambiguous alias rejected: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tags.yaml"), []byte("tags: invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.ReviewQueue("", 0); !errors.Is(err, ErrTagRegistry) {
		t.Fatalf("registry error suppressed: %v", err)
	}
}

func TestReviewRegistryRevisionAndUnsupportedYAML(t *testing.T) {
	dir := t.TempDir()
	const registry = "tags:\n  - name: cli\n    aliases: [command-line]\n  - name: shell\n    aliases: []\n"
	const changedRegistry = "tags:\n  - name: cli\n    aliases: []\n  - name: shell\n    aliases: [command-line]\n"
	const bookmark = "---\nurl: https://example.com/good\nneeds_review: true\nproposed_tags: [command-line]\n---\n\n<!-- /llm-managed -->\nprivate\n"
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/.keep": "", "a/README.md": "# A\n", "tags.yaml": registry,
		"a/good.md":   bookmark,
		"a/anchor.md": "---\nurl: https://example.com/anchor\nneeds_review: true\ncustom: &ref value\n---\n",
		"a/nested.md": "---\nurl: https://example.com/nested\nneeds_review: true\ncustom: {nested: &ref value}\n---\n",
		"a/merge.md":  "---\nurl: https://example.com/merge\nneeds_review: true\n<<: {custom: value}\n---\n",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	q, err := v.ReviewQueue("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Items) != 1 || q.Items[0].Bookmark.Path != "a/good.md" {
		t.Fatalf("queue: %+v", q.Items)
	}
	if got := strings.Join(q.SkippedPaths, ","); got != "a/anchor.md,a/merge.md,a/nested.md" {
		t.Fatalf("skipped: %s", got)
	}
	if q.RegistryRevision != Revision([]byte(registry)) {
		t.Fatalf("revision: %q", q.RegistryRevision)
	}
	b := q.Items[0].Bookmark
	decision := ReviewDecision{Action: "accept-tags", Tags: []string{"command-line"}}
	if _, err := v.Review(b.Path, b.Revision, decision); !errors.Is(err, ErrTagStale) {
		t.Fatalf("missing revision: %v", err)
	}
	decision.RegistryRevision = q.RegistryRevision
	if err := os.WriteFile(filepath.Join(dir, "tags.yaml"), []byte(changedRegistry), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Review(b.Path, b.Revision, decision); !errors.Is(err, ErrTagStale) {
		t.Fatalf("changed registry: %v", err)
	}
	raw, err := v.ReadFile(b.Path)
	if err != nil || string(raw) != bookmark {
		t.Fatalf("bookmark changed: %q %v", raw, err)
	}
	fresh, err := v.ReviewQueue("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.RegisteredTags["command-line"] != "shell" || fresh.RegistryRevision == q.RegistryRevision {
		t.Fatalf("updated registry: %+v", fresh)
	}
	decision.RegistryRevision = fresh.RegistryRevision
	if _, err := v.Review(b.Path, b.Revision, decision); err != nil {
		t.Fatal(err)
	}
	raw, err = v.ReadFile(b.Path)
	if err != nil || !strings.Contains(string(raw), "tags: [shell]") {
		t.Fatalf("updated tag: %s %v", raw, err)
	}
}

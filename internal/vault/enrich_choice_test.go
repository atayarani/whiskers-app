package vault

import (
	"errors"
	"strings"
	"testing"
)

func TestEnrichAppliesUserChoices(t *testing.T) {
	const post = "---\nurl: https://www.instagram.com/p/abc/\ntitle: Instagram\nmine: kept\n---\n\n<!-- /llm-managed -->\nPRIVATE\n"
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n",
		"tags.yaml":      "tags: []\n",
		"guides/sam.md":  "---\nurl: https://www.instagram.com/sam/\ntitle: Sam\n---\n",
		"_inbox/post.md": post,
	})
	queue, err := v.EnrichQueue(false)
	if err != nil {
		t.Fatal(err)
	}
	item := queue.Items[0]
	before := snapshotVaultFiles(t, v)
	apply := EnrichApply{
		Path: item.Path, Revision: item.Revision, RegistryRevision: queue.RegistryRevision, Action: "file",
		Collection: "guides", Title: "Alex", Description: "Chosen text.",
	}
	for name, tc := range map[string]struct {
		change func(*EnrichApply)
		want   error
	}{
		"an already filed address":    {func(a *EnrichApply) { a.URL = "https://www.instagram.com/sam/" }, ErrDuplicateURL},
		"an address with a password":  {func(a *EnrichApply) { a.URL = "https://u:p@example.test/" }, ErrInvalidCaptureURL},
		"a capture that has changed":  {func(a *EnrichApply) { a.Revision = strings.Repeat("0", 64) }, ErrMoveConflict},
		"a deferred draft, no folder": {func(a *EnrichApply) { a.Collection = "" }, ErrFilingOptions},
	} {
		bad := apply
		tc.change(&bad)
		if _, err := v.ApplyEnrichment(bad); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
	for path, content := range snapshotVaultFiles(t, v) {
		if before[path] != content {
			t.Fatalf("a refused apply changed %s", path)
		}
	}

	apply.URL = "https://www.instagram.com/alex/"
	result, err := v.ApplyEnrichment(apply)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"url: https://www.instagram.com/alex/\n", "captured_url: https://www.instagram.com/p/abc/\n", "mine: kept\n", "Chosen text.", "<!-- /llm-managed -->\nPRIVATE\n"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %q in:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "needs_review") {
		t.Fatalf("a confirmed choice still needs review:\n%s", raw)
	}
}

func TestPlanDraft(t *testing.T) {
	plan := EnrichPlanItem{Item: EnrichQueueItem{Path: "_inbox/a.md", Revision: "r"}, Meta: PageMetadata{Title: "T"}, Action: "defer"}
	draft, ok := PlanDraft(plan, "reg")
	if !ok || draft.Action != "file" || draft.Collection != "" || draft.Title != "T" || draft.RegistryRevision != "reg" {
		t.Fatalf("got %+v %v", draft, ok)
	}
	plan.Meta.Outcome = "duplicate"
	if _, ok := PlanDraft(plan, "reg"); ok {
		t.Fatal("a second capture of a queued URL got a draft")
	}
}

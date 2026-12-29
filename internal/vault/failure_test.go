package vault

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestFailureKind(t *testing.T) {
	for reason, want := range map[string]string{
		"HTTP 404": FailureGone, "HTTP 410": FailureGone, "HTTP 451": FailureGone,
		"HTTP 401 (access restricted)": FailureSignIn, "HTTP 403 (access restricted)": FailureBlocked, "HTTP 405": FailureBlocked,
		"HTTP 429 (access restricted)": FailureTemporary, "HTTP 503": FailureTemporary, "HTTP 530": FailureTemporary, "HTTP 400": FailureOther,
		"connection timed out": FailureTemporary, "could not connect": FailureTemporary, "host name not found": FailureDomain,
		"destination blocked by network safety policy": FailurePrivate, filteredHostText: FailureFiltered,
		"TLS certificate not trusted": FailureOther, "": FailureOther,
		// Messages from the earlier Python tools.
		"extract.py: HTTP 403 for https://example.test/404":                                                                       FailureBlocked,
		"extract.py: fetch failed for https://example.test: ConnectError: [Errno 8] nodename nor servname provided, or not known": FailureDomain,
		"extract.py: fetch failed for https://example.test: ConnectError: [Errno 51] Network is unreachable":                      FailureTemporary,
		"httpx.RemoteProtocolError: Server disconnected without sending a response.":                                              FailureTemporary,
	} {
		if got := FailureKind(reason); got != want {
			t.Errorf("%q: got %s, want %s", reason, got, want)
		}
	}
}

const pythonTrace = "Traceback (most recent call last):\n  File \"/x/default.py\", line 101, in map\n    yield\n           ^^^^^\nhttpcore.RemoteProtocolError: Server disconnected.\n" +
	"\nThe above exception was the direct cause of the following exception:\n\n" +
	"Traceback (most recent call last):\n  File \"/x/extract.py\", line 305, in <module>\n    raise SystemExit(main())\nhttpx.RemoteProtocolError: Server disconnected.\n"

func TestToolTextIsNotAPrivateNote(t *testing.T) {
	body := "\n## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + pythonTrace + "\n\n## Enricher response missing (2026-05-18T23:39:49-07:00)\n\nNo response file written.\n" +
		"\n## Fetch failed (2026-05-19T11:57:43.439249-07:00)\n\nextract.py: HTTP 403 for https://example.test/\n"
	if rest := strings.TrimSpace(stripFailureStamps(body)); rest != "" {
		t.Fatalf("tool text was kept: %q", rest)
	}
	if got := lastFailure(body); FailureKind(got) != FailureBlocked {
		t.Fatalf("last failure %q", got)
	}
	if got := lastFailure("\n## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + pythonTrace); got != "httpx.RemoteProtocolError: Server disconnected." {
		t.Fatalf("traceback reason %q", got)
	}
	dns := "\n## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + strings.Replace(pythonTrace, "httpcore.RemoteProtocolError: Server disconnected.", "socket.gaierror: [Errno 8] nodename nor servname provided, or not known", 1)
	if rest := strings.TrimSpace(stripFailureStamps(dns)); rest != "" {
		t.Fatalf("a DNS traceback was kept: %q", rest)
	}
	for _, note := range []string{
		"MY NOTE\n",
		"## Fetch failed (yesterday)\n\nMY NOTE\n",
		"## Enricher response missing (2026-05-18T23:39:49-07:00)\n\nNo response file written.\n\nMY NOTE\n",
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + pythonTrace + "MY NOTE\n",
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + pythonTrace + "\n  MY NOTE\n",
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\nTraceback (most recent call last):\nMY NOTE\n",
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\nTraceback (most recent call last):\n  File \"/x\", line 1\nTODO: MY NOTE\n",
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\nTraceback (most recent call last):\n  File \"/x\", line 1\nexample.com: MY NOTE\n",
	} {
		if !strings.Contains(stripFailureStamps(body+"\n"+note), "MY NOTE") {
			t.Errorf("a note was treated as tool text: %q", note)
		}
	}
}

func TestDNSFilterIsStillRefused(t *testing.T) {
	if !errors.Is(errFilteredLink, errNonPublicLink) || publicLinkIP(netip.MustParseAddr("0.0.0.0")) || publicLinkIP(netip.MustParseAddr("::")) {
		t.Fatal("a filtered host must stay refused")
	}
	for err, want := range map[error]string{errFilteredLink: FailureFiltered, errNonPublicLink: FailurePrivate} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, err })}
		meta, fetchErr := fetchPageMetadata(context.Background(), client, "https://example.test/", "")
		if fetchErr != nil || FailureKind(meta.Error) != want {
			t.Errorf("got %q (%v), want kind %s", meta.Error, fetchErr, want)
		}
	}
}

// A backlog record: an import folder that is a collection's display name, a tag of another site, and
// a page that cannot be read.
func TestFailedCaptureCanBeFiledByHand(t *testing.T) {
	const record = "---\nurl: https://blog.example.test/@sam/keep-a-garden-journal-0123456789ab\nsource: import\nimported_tags: [garden, imdb]\nimported_collection: \"🌱 Garden & Plants\"\nmine: kept\n---\n\n" +
		"## Fetch failed (2026-05-19T01:43:25-07:00)\n\n" + pythonTrace
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n",
		"home/garden-plants/README.md": "# 🌱 Garden & Plants\n\nPlants and gardens.\n", "media/film/README.md": "# Film\n\nFilms.\n",
		"tags.yaml":          "tags:\n  - name: garden\n    description: garden\n  - name: imdb\n    description: imdb\n",
		"media/film/a.md":    "---\nurl: https://www.imdb.com/title/tt1/\ntitle: A\ntags: [imdb]\n---\n",
		"media/film/b.md":    "---\nurl: https://www.imdb.com/title/tt2/\ntitle: B\ntags: [imdb]\n---\n",
		"_failed/fetch/1.md": record, "_failed/fetch/2.md": strings.Replace(record, "journal", "diary", 1),
	}
	v, _ := setupEnrichFixture(t, files)
	queue, err := v.EnrichQueue(true)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotVaultFiles(t, v)
	plans, err := PlanFailed(queue)
	if err != nil || len(plans) != 2 {
		t.Fatalf("got %d plans (%v)", len(plans), err)
	}
	plan := plans[0]
	if plan.Action != "fail" || plan.Item.HasPrivateNotes || plan.Item.FailureKind != FailureTemporary || plan.Meta.Error == "" {
		t.Fatalf("unexpected plan %+v", plan)
	}
	draft := ManualDraft(plan, queue.RegistryRevision)
	if draft.Action != "file" || draft.Collection != "home/garden-plants" || draft.Title != "Keep a garden journal (blog.example.test)" || !draft.NeedsReview || len(draft.Tags) != 1 || draft.Tags[0] != "garden" {
		t.Fatalf("unexpected draft %+v", draft)
	}

	// Without a confirmation, an unused hint is still an open question.
	flagged, err := v.ApplyEnrichment(ManualDraft(plans[1], queue.RegistryRevision))
	if err != nil || !flagged.NeedsReview {
		t.Fatalf("got %+v (%v)", flagged, err)
	}
	if raw, _ := v.ReadFile(flagged.Path); !strings.Contains(string(raw), "proposed_tags: [imdb]") {
		t.Fatalf("the unused hint was lost:\n%s", raw)
	}

	// With one, the bookmark leaves no review behind and keeps the import history.
	draft.Collection, draft.Confirmed = "media/film", true
	result, err := v.ApplyEnrichment(draft)
	if err != nil || result.NeedsReview {
		t.Fatalf("got %+v (%v)", result, err)
	}
	raw, err := v.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"imported_tags: [garden, imdb]", `imported_collection: "🌱 Garden & Plants"`, "mine: kept", "url: https://blog.example.test/@sam/keep-a-garden-journal-0123456789ab"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, bad := range []string{"needs_review", "confidence", "proposed_tags", "Traceback"} {
		if strings.Contains(text, bad) {
			t.Errorf("unexpected %q in:\n%s", bad, text)
		}
	}
	for name, content := range snapshotVaultFiles(t, v) {
		if old, ok := before[name]; ok && old != content {
			t.Errorf("another file changed: %s", name)
		}
	}
	if review, err := v.ReviewQueue("", 0); err != nil || len(review.Items) != 1 {
		t.Fatalf("review queue %+v (%v)", review.Items, err)
	}
}

func TestCaptureCanMoveToTrashAndBack(t *testing.T) {
	record := "---\nurl: https://example.test/gone\n---\n\n## Fetch failed (2026-05-19T01:43:25-07:00)\n\nHTTP 404\n"
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n", "tags.yaml": "tags: []\n",
		"_failed/fetch/a.md": record, "_inbox/a.md": record,
	})
	seen := map[string]bool{}
	for _, name := range []string{"_failed/fetch/a.md", "_inbox/a.md"} {
		if _, err := v.ApplyEnrichment(EnrichApply{Path: name, Revision: strings.Repeat("0", 64), Action: "trash"}); !errors.Is(err, ErrMoveConflict) {
			t.Fatalf("a changed capture was moved: %v", err)
		}
		result, err := v.ApplyEnrichment(EnrichApply{Path: name, Revision: Revision([]byte(record)), Action: "trash"})
		if err != nil || result.Status != "trashed" || seen[result.Path] {
			t.Fatalf("got %+v (%v)", result, err)
		}
		seen[result.Path] = true
	}
	data, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range data.Bookmarks {
		if b.Kind == "trash" && b.TrashedFrom != "_inbox" {
			t.Fatalf("cannot restore %+v", b)
		}
	}
	if _, err := v.ApplyEnrichment(EnrichApply{Path: "guides/README.md", Revision: strings.Repeat("0", 64), Action: "trash"}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("a file outside the queues was accepted: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCaptureKeepsEmojiReadable(t *testing.T) {
	v, _ := setupEnrichFixture(t, map[string]string{"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "tags.yaml": "tags: []\n"})
	result, err := v.Capture(CaptureInput{URL: "https://example.test/", Title: "🌱 Plants: all"}, "bookmarklet")
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := v.ReadFile(result.Path); err != nil || !strings.Contains(string(raw), "🌱 Plants: all") {
		t.Fatalf("got %s (%v)", raw, err)
	}
}

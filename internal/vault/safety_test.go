package vault

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestSplitEditRecordNeedsOpeningDelimiter(t *testing.T) {
	for _, raw := range []string{"\n---\nurl: x\n---\n", "x\n---\n", "\r\n---\r\n", "", "---"} {
		if _, _, _, _, _, ok := splitEditRecord([]byte(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestMoveFileKeepsOriginalAfterPanic(t *testing.T) {
	const record = "---\nurl: https://example.test/one\n---\nText"
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "a/README.md": "# A\n", "a/one.md": record,
	})
	func() {
		defer func() { recover() }()
		_ = v.moveFile(Bookmark{Path: "a/one.md", Revision: Revision([]byte(record))}, "a/one.md", func([]byte) ([]byte, error) { panic("fixture") })
	}()
	if got, err := v.ReadFile("a/one.md"); err != nil || string(got) != record {
		t.Fatalf("a panic lost the record: %q (%v)", got, err)
	}
}

func TestClassifyNeedsRealEvidence(t *testing.T) {
	vocab := ClassificationVocab{
		Tags: []TagEntry{{Name: "search"}, {Name: "security"}, {Name: "reading", Aliases: []string{"articles"}}},
		Collections: []CollectionBoundary{
			{Name: "knowledge/search-queries", Boundary: "Saved search queries and search operators."},
			{Name: "life/work", Boundary: "Work, careers, and office life."},
			{Name: "media/audio-tools", Boundary: "Audio editors and schedule helpers."},
		},
	}
	for _, tc := range []struct{ name, title, description, body string }{
		{"navigation text", "Sourdough starter schedule", "Feeding times for a rye starter.", "Search Articles Security Privacy"},
		{"common word in body", "Tidal clock", "A clock that shows the tide.", "How does it work? Work with us."},
		{"one common title word", "Does fasting work", "A summary of diet studies.", ""},
	} {
		page := "<title>" + tc.title + "</title><meta name=description content='" + tc.description + "'><body><nav>" + tc.body + "</nav>"
		meta := ParsePageMetadata("https://example.test/page", "", "text/html", "", []byte(page), false)
		if meta.Outcome != "complete" {
			t.Fatalf("%s: %+v", tc.name, meta)
		}
		got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab)
		if got.Action == "file" && !got.NeedsReview {
			t.Errorf("%s: filed without review: %+v", tc.name, got)
		}
		if len(got.Tags) != 0 {
			t.Errorf("%s: applied tags %v", tc.name, got.Tags)
		}
	}
}

func TestMarkerCannotBeRebuilt(t *testing.T) {
	for _, value := range []string{
		"a <!--  /llm-managed --> b", "a <!-- /llm-<!-- /llm-managed -->managed --> b", "a <!--\n/llm-managed\t--> b",
	} {
		if got := cleanSingleLine(value, 300); strings.Contains(got, notesMarker) {
			t.Errorf("%q kept the marker: %q", value, got)
		}
	}
}

func TestFetchErrorsHideURLs(t *testing.T) {
	client := linkClient()
	client.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("dial tcp: lookup sso.example on 192.168.1.1:53")
	}
	got, err := fetchPageMetadata(t.Context(), client, "http://example.test/?token=secret", "Title")
	if err != nil || got.Outcome != "failed" || got.Error == "" || strings.Contains(got.Error, "secret") || strings.Contains(got.Error, "192.168") {
		t.Fatalf("unsafe failure text: %q (%v)", got.Error, err)
	}
}

func TestLoginAndBrandPagesKeepCaptureTitle(t *testing.T) {
	const saved = "angela • Instagram photos"
	for _, title := range []string{"Login • Instagram", "Instagram", "Log in to Instagram"} {
		body := "<title>" + title + "</title><meta name=description content='Share photos with friends and family around the world.'>"
		got := ParsePageMetadata("https://www.instagram.com/angela/", "", "text/html", saved, []byte(body), false)
		if got.Title != saved || got.Outcome == "complete" {
			t.Errorf("%q replaced the capture title: %q %s", title, got.Title, got.Outcome)
		}
	}
	body := "<title>Welcome back</title><meta name=description content='Share photos with friends and family.'>"
	got := ParsePageMetadata("https://www.instagram.com/angela/", "https://www.instagram.com/accounts/login/?next=x", "text/html", saved, []byte(body), false)
	if got.Title != saved || got.Outcome != "blocked" || got.Description != "" {
		t.Errorf("used a login redirect: %+v", got)
	}
}

func TestEnrichKeepsUserData(t *testing.T) {
	const failed = "---\nurl: https://example.test/failed\n---\n\n## Fetch failed (2026-01-01T00:00:00Z)\n\nHTTP 503\n\nAsk Sam for the new link\n"
	const hinted = "---\nurl: https://example.test/hinted\nimported_tags:\n  - maps\n  - genealogy\nimported_collection: \"🍎 macOS Tools\"\ntags: [mine]\n---\n"
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n",
		"tags.yaml":     "tags: [{name: atlas, aliases: [maps]}]\n",
		"_inbox/one.md": hinted, "_failed/fetch/two.md": failed,
	})
	queue, err := v.EnrichQueue(true)
	if err != nil || len(queue.Items) != 2 || !slices.Equal(queue.Items[0].ImportedTags, []string{"maps", "genealogy"}) {
		t.Fatalf("queue: %+v (%v)", queue.Items, err)
	}
	file := func(name, raw string, tags ...string) (EnrichApplyResult, string) {
		t.Helper()
		result, err := v.ApplyEnrichment(EnrichApply{Path: name, Revision: Revision([]byte(raw)), RegistryRevision: queue.RegistryRevision,
			Action: "file", Collection: "guides", Title: name, Description: "Summary.", Tags: tags})
		if err != nil {
			t.Fatal(err)
		}
		got, err := v.ReadFile(result.Path)
		if err != nil {
			t.Fatal(err)
		}
		return result, string(got)
	}
	if _, got := file("_failed/fetch/two.md", failed); !strings.Contains(got, "Ask Sam for the new link") {
		t.Errorf("lost the user's text:\n%s", got)
	}
	result, got := file("_inbox/one.md", hinted, "atlas")
	for _, want := range []string{"genealogy", "macOS Tools", "mine", "atlas", "needs_review: true"} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %q:\n%s", want, got)
		}
	}
	if !result.NeedsReview {
		t.Error("unmapped hints were not sent to review")
	}
}

func TestFailedRecordsDrain(t *testing.T) {
	const legacy = "---\nurl: https://example.test/legacy\n---\n## Enricher response missing (2026-01-01)\n\nOlder note\n"
	const duplicate = "---\nurl: https://example.test/filed\n---\n\n## Fetch failed (2026-01-01T00:00:00Z)\n\nHTTP 503\n"
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n",
		"guides/filed.md":         "---\nurl: https://example.test/filed\n---\n",
		"_failed/fetch/legacy.md": legacy,
		"_failed/fetch/dup.md":    duplicate,
	})
	for range 2 {
		raw, err := v.ReadFile("_failed/fetch/legacy.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := v.ApplyEnrichment(EnrichApply{Path: "_failed/fetch/legacy.md", Revision: Revision(raw), Action: "fail", FailureReason: "connection timed out"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := v.ReadFile("_failed/fetch/legacy.md")
	if err != nil || strings.Contains(string(got), notesMarker) || strings.Count(string(got), "## Fetch failed (") != 2 || !strings.HasPrefix(string(got), strings.TrimSpace(legacy)) {
		t.Fatalf("retry changed the earlier history:\n%s (%v)", got, err)
	}
	result, err := v.ApplyEnrichment(EnrichApply{Path: "_failed/fetch/dup.md", Revision: Revision([]byte(duplicate)), Action: "duplicate"})
	if err != nil || result.Path != "_trash/dup.md" {
		t.Fatalf("failed duplicate did not drain: %+v (%v)", result, err)
	}
	trashed, err := v.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Restore(result.Path, Revision(trashed)); err != nil {
		t.Fatalf("cannot restore the failed duplicate: %v", err)
	}
	if restored, err := v.ReadFile("_inbox/dup.md"); err != nil || string(restored) != duplicate {
		t.Fatalf("restore changed the record: %s (%v)", restored, err)
	}
}

func TestPageTextIsInert(t *testing.T) {
	for in, want := range map[string]string{
		"# A ![x](https://tracker.test/p.png) and <img src=y>": "A ! [x](https://tracker.test/p.png) and ‹img src=y>",
		"!![x](https://tracker.test/p.png)":                    "!! [x](https://tracker.test/p.png)",
		"Prices < 5 euros":                                     "Prices < 5 euros",
	} {
		if got := inertMarkdown(in); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	long := "https://example.test/" + strings.Repeat("a", maxURLBytes) + ".png"
	got := ParsePageMetadata("https://example.test/a", "", "text/html", "", []byte("<title>A page</title><meta property=og:image content='"+long+"'>"), false)
	if got.OG.Image != "" {
		t.Errorf("kept a cut image URL of %d bytes", len(got.OG.Image))
	}
}

func TestUnsortedIsNotAFilingHint(t *testing.T) {
	got := ClassifyCapture(ClassifyInput{
		Meta:               PageMetadata{URL: "https://example.test/a", Outcome: "complete", Title: "Plain", Description: "Nothing."},
		ImportedCollection: "Unsorted",
	}, ClassificationVocab{Collections: []CollectionBoundary{{Name: "unsorted", Boundary: "Do not file here."}}})
	if got.Action != "defer" {
		t.Fatalf("filed by the Unsorted hint: %+v", got)
	}
}

func TestRetryKeepsTextAboveTheMarker(t *testing.T) {
	const record = "---\nurl: https://example.test/a\n---\n\n## Fetch failed (2026-05-19T11:58:35.803495-07:00)\n\nHTTP 503\n\nAsk Sam for the new link\n\n<!-- /llm-managed -->\nPrivate"
	got, err := buildEnrichedRecord([]byte(record), enrichedFields{title: "A", desc: "New summary.", enrichedAt: "now"})
	want := "\n\nNew summary.\n\nAsk Sam for the new link\n\n<!-- /llm-managed -->\nPrivate"
	if err != nil || !strings.HasSuffix(string(got), want[1:]) || strings.Contains(string(got), "Fetch failed") {
		t.Fatalf("got:\n%s\n(%v)", got, err)
	}
}

func TestOrdinaryPagesAreNotBlocked(t *testing.T) {
	for _, tc := range []struct{ url, final, title string }{
		{"https://en.wikipedia.org/wiki/Cloudflare", "", "Cloudflare - Wikipedia"},
		{"https://example.test/post", "", "Login to MySQL from PHP"},
		{"https://example.test/docs", "", "Error - Rust documentation"},
		{"https://example.test/docs/authentication", "https://example.test/docs/sso/", "Single sign-on"},
	} {
		page := "<title>" + tc.title + "</title><meta name=description content='A useful page.'>"
		if got := ParsePageMetadata(tc.url, tc.final, "text/html", "", []byte(page), false); got.Outcome != "complete" || got.Title != tc.title {
			t.Errorf("%q: %s %q", tc.title, got.Outcome, got.Title)
		}
	}
	for _, title := range []string{"Log in to Example", "Sign in to your account", "Cloudflare", "Login - Example", "Access denied | Example"} {
		if got := ParsePageMetadata("https://www.example.test/a", "", "text/html", "Saved", []byte("<title>"+title+"</title>"), false); got.Outcome != "blocked" {
			t.Errorf("%q was not blocked: %s", title, got.Outcome)
		}
	}
}

func TestDamagedTextIsNotSaved(t *testing.T) {
	page := []byte("<title>It\x92s here</title><meta name=author content='Jos\x92'>")
	got := ParsePageMetadata("https://example.test/a", "", "text/html; charset=iso-8859-1", "It's here", page, false)
	if got.Title != "It's here" || got.TitleSource != "capture" || got.Author != "" {
		t.Errorf("latin-1: %q (%s), author %q", got.Title, got.TitleSource, got.Author)
	}
	if got := ParsePageMetadata("https://example.test/a", "", "text/html", "", []byte("<title>A</title><meta name=author content='Jos\xe9'>"), false); got.Author != "" {
		t.Errorf("saved a damaged author: %q", got.Author)
	}
}

func TestSuggestionsSkipUnsortedAndFlagUnusedHints(t *testing.T) {
	vocab := ClassificationVocab{
		Collections: []CollectionBoundary{{Name: "unsorted", Boundary: "Raindrop leftovers and oddities."}, {Name: "guides", Boundary: "Guides."}},
		DomainRules: []DomainRule{{Domain: "rule.test", Collection: "guides"}},
	}
	got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://example.test/a", Outcome: "complete", Title: "Raindrop oddities", Description: "Leftovers."}}, vocab)
	if got.Collection == "unsorted" {
		t.Errorf("suggested unsorted: %+v", got)
	}
	got = ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://rule.test/a", Outcome: "complete", Title: "A", Description: "B."}, ImportedCollection: "🍎 macOS Tools"}, vocab)
	if got.Collection != "guides" || !got.NeedsReview || got.UnmappedCol == "" {
		t.Errorf("the preview hides an unused hint: %+v", got)
	}
}

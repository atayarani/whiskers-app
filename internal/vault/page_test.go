package vault

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestPageKey(t *testing.T) {
	const page = "https://example.test/a"
	for address, same := range map[string]bool{
		page + "/": true, "https://EXAMPLE.test/a": true, page + "//": false, page + "/b": false, "https://example.test/A": false,
		page + "?x=1": false, page + "#part": false, "http://example.test/a": false, "https://www.example.test/a": false, page + "%2F": false,
	} {
		if got := pageKey(address) == pageKey(page); got != same {
			t.Errorf("%s: same page is %v, want %v", address, got, same)
		}
	}
	for address, want := range map[string][]string{
		"https://Example.test":     {"https://example.test", "https://example.test/"},
		page + "/?x=1#y":           {page + "?x=1#y", page + "/?x=1#y"},
		"https://example.test#/r":  {"https://example.test#/r", "https://example.test/#/r"},
		page + "//":                {page + "//"},
		"https://Ann@example.test": {"https://Ann@example.test", "https://Ann@example.test/"},
	} {
		got := PageAddresses(address)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v", address, got)
		}
		for _, other := range got {
			if pageKey(other) != pageKey(address) {
				t.Errorf("%s and %s have different keys", address, other)
			}
		}
	}
	// A slash in the query or fragment belongs to it.
	if pageKey(page+"?next=/") == pageKey(page+"?next=") || pageKey(page+"#/") == pageKey(page+"#") {
		t.Error("a slash outside the path was ignored")
	}
}

func TestSamePageWithAFinalSlash(t *testing.T) {
	record := func(address string) string { return "---\nurl: " + address + "\ntitle: T\n---\n" }
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n", "tags.yaml": "tags: []\n",
		"guides/a.md": record("https://example.test/a"), "guides/b.md": record("https://example.test/b"), "_trash/a.md": record("https://example.test/a/"),
		"_trash/gone.md": record("https://example.test/gone"), "_inbox/a.md": record("https://example.test/a/"),
		"_inbox/c1.md": record("https://example.test/c"), "_inbox/c2.md": record("https://example.test/c/"),
	})
	before := snapshotVaultFiles(t, v)
	for address, want := range map[string]string{
		"https://example.test/b/": "guides/b.md", "https://example.test/gone/": "_trash/gone.md",
	} {
		if result, err := v.Capture(CaptureInput{URL: address}, "cli"); err != nil || result.Status != "duplicate" || result.Path != want {
			t.Errorf("capture %s: %+v (%v)", address, result, err)
		}
		if exists, err := v.CaptureExists(address); err != nil || !exists {
			t.Errorf("check %s: %v (%v)", address, exists, err)
		}
	}
	// A record in Trash must not hide the bookmark that is still filed.
	data, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	if got := captureMatch(data, "https://example.test/b/"); got != "guides/b.md" {
		t.Errorf("match %s", got)
	}
	if got := captureMatch(Snapshot{Bookmarks: []Bookmark{{URL: "https://example.test/a/", Kind: "trash", Path: "t"}, {URL: "https://example.test/a", Kind: "filed", Path: "f"}}}, "https://example.test/a/"); got != "f" {
		t.Errorf("Trash won: %s", got)
	}

	if _, err := v.FileCapture("_inbox/a.md", Revision([]byte(before["_inbox/a.md"])), "guides", nil); !errors.Is(err, ErrDuplicateURL) {
		t.Errorf("filing a second copy: %v", err)
	}
	address := "https://example.test/a/"
	if err := v.Edit("guides/b.md", Revision([]byte(before["guides/b.md"])), BookmarkChanges{URL: &address}); !errors.Is(err, ErrDuplicateURL) {
		t.Errorf("editing to a saved page: %v", err)
	}
	queue, err := v.EnrichQueue(false)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := planCaptures(queue, func(targets []ExtractTarget, _ []int) ([]PageMetadata, error) {
		return make([]PageMetadata, len(targets)), context.Cause(t.Context())
	})
	if err != nil || len(plans) != 3 || plans[0].Action != "duplicate" || plans[0].Item.ExistingFiledPath != "guides/a.md" || plans[2].Meta.Outcome != "duplicate" {
		t.Fatalf("plans %+v (%v)", plans, err)
	}
	for name, content := range snapshotVaultFiles(t, v) {
		if before[name] != content {
			t.Errorf("a refused change wrote %s", name)
		}
	}
	draft, _ := PlanToApply(plans[0], queue.RegistryRevision)
	if result, err := v.ApplyEnrichment(draft); err != nil || result.Status != "duplicate" || result.ExistingPath != "guides/a.md" || result.Path != "_trash/a-2.md" {
		t.Fatalf("got %+v (%v)", result, err)
	}

	// A bookmark can gain or lose its own slash, also when Trash has a copy of the page.
	address = "https://example.test/a/"
	if err := v.Edit("guides/a.md", Revision([]byte(before["guides/a.md"])), BookmarkChanges{URL: &address}); err != nil {
		t.Fatal(err)
	}
	rows, err := PreviewRaindrop(`<!DOCTYPE NETSCAPE-Bookmark-file-1><DL><p><DT><A HREF="https://example.test/b">B</A><DT><A HREF="https://example.test/n">N</A><DT><A HREF="https://example.test/n/">N</A></DL>`,
		[]Bookmark{{URL: "https://EXAMPLE.test/b/"}})
	if err != nil || len(rows) != 3 || rows[0].Status != "duplicate" || rows[1].Status != "new" || rows[2].Status != "duplicate" {
		t.Fatalf("import %+v (%v)", rows, err)
	}
	results, err := v.QueueRaindropBatch(t.Context(), RaindropPlan{Rows: []RaindropRow{{URL: "https://example.test/n", Status: "new"}, {URL: "https://example.test/n/", Status: "new"}}})
	if err != nil || len(results) != 2 || results[0].Status != "saved" || results[1].Status != "duplicate" {
		t.Fatalf("queue %+v (%v)", results, err)
	}
}

func TestQueuedCapturesOfOnePage(t *testing.T) {
	const page, slash = "https://example.test/c", "https://example.test/c/"
	for name, tc := range map[string]struct{ queued, read []string }{
		"inbox":               {[]string{"_inbox " + page, "_inbox " + slash, "_inbox " + page}, []string{page}},
		"failed":              {[]string{"_failed " + page, "_failed " + slash, "_failed " + page}, []string{page, slash}},
		"inbox, then failed":  {[]string{"_inbox " + slash, "_failed " + slash, "_failed " + page}, []string{slash, page}},
		"inbox without slash": {[]string{"_inbox " + page, "_failed " + page, "_failed " + slash}, []string{page, slash}},
	} {
		var queue EnrichQueue
		for i, entry := range tc.queued {
			source, address, _ := strings.Cut(entry, " ")
			queue.Items = append(queue.Items, EnrichQueueItem{Path: fmt.Sprintf("%s/%d.md", source, i), SourceQueue: strings.TrimPrefix(source, "_"), URL: address})
		}
		var read []string
		plans, err := planCaptures(queue, func(targets []ExtractTarget, _ []int) ([]PageMetadata, error) {
			for _, target := range targets {
				read = append(read, target.URL)
			}
			return make([]PageMetadata, len(targets)), nil
		})
		if err != nil || !slices.Equal(read, tc.read) {
			t.Errorf("%s: read %v (%v), want %v", name, read, err, tc.read)
		}
		later := 0
		for _, plan := range plans {
			if plan.Meta.Outcome == "duplicate" {
				later++
			}
		}
		if later != len(tc.queued)-len(tc.read) {
			t.Errorf("%s: %d marked as a second capture", name, later)
		}
	}
}

func TestEditNeverMakesTwoIdenticalAddresses(t *testing.T) {
	record := func(address string) string { return "---\nurl: " + address + "\n---\n" }
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n", "tags.yaml": "tags: []\n",
		"guides/a.md": record("https://example.test/a"), "guides/b.md": record("https://example.test/a/"),
	}
	v, _ := setupEnrichFixture(t, files)
	same, host := "https://example.test/a/", "https://EXAMPLE.test/a"
	if err := v.Edit("guides/a.md", Revision([]byte(files["guides/a.md"])), BookmarkChanges{URL: &same}); !errors.Is(err, ErrDuplicateURL) {
		t.Fatalf("an identical address was accepted: %v", err)
	}
	if err := v.Edit("guides/a.md", Revision([]byte(files["guides/a.md"])), BookmarkChanges{URL: &host}); err != nil {
		t.Fatalf("a new spelling of its own address was refused: %v", err)
	}
}

func TestHealthComparesEncodedAddresses(t *testing.T) {
	report := summarizeHealth(Snapshot{Collections: []Collection{{Name: "a", Kind: "user"}}, Bookmarks: []Bookmark{
		{URL: "https://example.test/café", Kind: "filed", Collection: "a", Path: "a/1.md"}, {URL: "https://example.test/caf%C3%A9/#x", Kind: "filed", Collection: "a", Path: "a/2.md"},
		{URL: "https://ann@EXAMPLE.test/a", Kind: "filed", Collection: "a", Path: "a/3.md"}, {URL: "https://ann@example.test/a", Kind: "filed", Collection: "a", Path: "a/4.md"},
	}}, nil)
	if len(report.Duplicates) != 2 {
		t.Fatalf("got %v", report.Duplicates)
	}
}

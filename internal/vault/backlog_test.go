package vault

import (
	"slices"
	"strings"
	"testing"
)

// Synthetic records that reproduce problems from the first large backlog of failed captures.
func TestTitlesFromSitesAndAddresses(t *testing.T) {
	for _, tc := range []struct{ url, title, site, desc, wantTitle, wantDesc string }{
		{"https://www.gardenly.test/", "Gardenly - Your All-in-One Plant Workspace", "", "Plan beds in one place. Try free today.", "Gardenly", "Plan beds in one place."},
		{"https://plantpal.ai/#/", "PlantPal AI | No Limits", "", "Download plant photos in PNG format.", "PlantPal AI", "Download plant photos in PNG format."},
		{"https://seeds.test/", "Find Cheap Seeds, Including Rare Ones", "Seeds", "Order by phone.", "Seeds", "Order by phone."},
		{"https://seeds.test/", "Buy Seeds", "", "", "Buy Seeds", ""},
		{"https://seeds.test/", "Home", "", "", "seeds", ""},
		{"https://seeds.test/pricing/", "Pricing", "", "", "seeds – Pricing", ""},
		{"https://seeds.test/guide", "Seeds - How to Sow", "Seeds", "", "Seeds - How to Sow", ""},
	} {
		meta := PageMetadata{URL: tc.url, Title: tc.title, PageTitle: tc.title, TitleSource: "page", Outcome: "complete", Description: tc.desc}
		meta.OG.SiteName = tc.site
		cleanMetadata(&meta)
		if meta.Title != tc.wantTitle || meta.Description != tc.wantDesc || meta.PageTitle != tc.title {
			t.Errorf("%s %q: got %q, %q", tc.url, tc.title, meta.Title, meta.Description)
		}
	}
	for url, want := range map[string]string{
		"https://blog.test/@sam/how-to-sow-seeds-0123456789ab":         "How to sow seeds (blog.test)",
		"https://wiki.test/wiki/Garden_Tools#Spade":                    "Garden Tools (wiki.test)",
		"https://www.registry.test/package/seed-tool":                  "seed-tool (registry.test)",
		"https://blog.test/posts/01234567-89ab-4cde-8f01-23456789abcd": "blog.test/posts/01234567-89ab-4cde-8f01-23456789abcd",
		"https://seeds.test/pricing":                                   "seeds.test/pricing",
		"https://seeds.test/":                                          "seeds.test",
	} {
		if got := fallbackTitleFromURL(url); got != want {
			t.Errorf("%s: got %q, want %q", url, got, want)
		}
	}
}

func TestImportHints(t *testing.T) {
	vocab := ClassificationVocab{
		Tags: []TagEntry{{Name: "creators"}, {Name: "creator-platform"}, {Name: "imdb"}, {Name: "docker"}},
		Collections: []CollectionBoundary{
			{Name: "adult/shows", Heading: "🎬 Shows & Films", Boundary: "Shows."},
			{Name: "dev/tools", Heading: "Dev Tools", Boundary: "Tools."}, {Name: "old/tools", Heading: "🧰 Dev Tools", Boundary: "Old tools."},
			{Name: "unsorted", Heading: "Unsorted", Boundary: "Leftovers."},
		},
		SiteTags: map[string]string{"imdb": "imdb"},
	}
	classify := func(url, folder string, tags ...string) Classification {
		return ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: url, Outcome: "complete", Title: "Plain page"}, ImportedCollection: folder, ImportedTags: tags}, vocab)
	}

	got := classify("https://a.test/x", "shows & films", "docker")
	if got.Action != "file" || got.Collection != "adult/shows" || !got.NeedsReview || got.Confidence >= 0.4 || got.UnmappedCol != "" || !slices.Equal(got.Tags, []string{"docker"}) {
		t.Errorf("display name: %+v", got)
	}
	if got := classify("https://a.test/x", "adult/shows"); got.NeedsReview || got.Collection != "adult/shows" {
		t.Errorf("an exact path must still file alone: %+v", got)
	}
	for _, folder := range []string{"Dev Tools", "Unsorted", "🎬"} { // shared by two folders, not a place, no words
		if got := classify("https://a.test/x", folder); got.Collection != "" {
			t.Errorf("%s matched %s", folder, got.Collection)
		}
	}

	if got := classify("https://a.test/x", "", "imdb"); slices.Contains(got.Tags, "imdb") || !strings.Contains(strings.Join(got.Reasons, "; "), "names another site") {
		t.Errorf("a tag of another site stayed: %+v", got)
	}
	for _, url := range []string{"https://m.imdb.com/x", "https://a.test/imdb-export"} {
		if got := classify(url, "", "imdb"); !slices.Contains(got.Tags, "imdb") {
			t.Errorf("%s lost its tag: %+v", url, got)
		}
	}

	if got := classify("https://a.test/", "", "creators"); !slices.Equal(got.Tags, []string{"creator-platform"}) || !got.NeedsReview {
		t.Errorf("home page of a platform: %+v", got)
	}
	if got := classify("https://a.test/sam", "", "creators"); !slices.Equal(got.Tags, []string{"creators"}) {
		t.Errorf("one creator: %+v", got)
	}
}

func TestSiteTagsNeedMostBookmarksOnTheSite(t *testing.T) {
	data := Snapshot{Collections: []Collection{{Name: "a", Kind: "user"}}}
	add := func(host string, tags ...string) {
		data.Bookmarks = append(data.Bookmarks, Bookmark{Kind: "filed", Collection: "a", Host: host, Tags: tags})
	}
	for range 4 {
		add("m.imdb.com", "imdb")
		add("example.test", "docker")
	}
	add("example.test", "imdb")
	add("hub.docker.com", "docker")
	add("www.neovim.io", "neovim")
	if got := siteTags(data); len(got) != 1 || got["imdb"] != "imdb" {
		t.Fatalf("got %v", got)
	}
}

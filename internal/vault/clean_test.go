package vault

import "testing"

// Synthetic records that reproduce problems P1-P5 from the first real enrichment run.
func TestCleanMetadata(t *testing.T) {
	const stats = "12K Followers, 3 Following, 4 Posts - "
	profile := "Sam Example (@sam.example) • Instagram photos and videos"
	for _, tc := range []struct {
		name, url, title, metaDesc, ogDesc         string
		wantTitle, wantDesc, outcome, kind, handle string
	}{
		{name: "profile bio", url: "https://www.instagram.com/sam.example/?hl=en", title: profile,
			metaDesc: stats + `Sam Example (@sam.example) on Instagram: "City life"`, ogDesc: stats + "See Instagram photos and videos from Sam Example (@sam.example)",
			wantTitle: "Sam Example (@sam.example)", wantDesc: "City life", outcome: "complete", kind: "profile"},
		{name: "bio with email and label", url: "https://www.instagram.com/sam.example/", title: profile,
			metaDesc:  stats + `Sam Example (@sam.example) on Instagram: "link in bio • PR: sam@example.co.uk"`,
			wantTitle: "Sam Example (@sam.example)", wantDesc: "link in bio", outcome: "complete", kind: "profile"},
		{name: "email between marker and mention", url: "https://www.instagram.com/sam.example/", title: profile,
			metaDesc:  stats + `Sam Example (@sam.example) on Instagram: "dubai sam@example.com 💌 | @friend"`,
			wantTitle: "Sam Example (@sam.example)", wantDesc: "dubai | @friend", outcome: "complete", kind: "profile"},
		{name: "no bio", url: "https://www.instagram.com/sam.example/", title: profile,
			metaDesc:  stats + "See Instagram photos and videos from Sam Example (@sam.example)",
			wantTitle: "Sam Example (@sam.example)", wantDesc: "Instagram profile of Sam Example (@sam.example).", outcome: "sparse", kind: "profile"},
		{name: "post", url: "https://www.instagram.com/p/abc123/?img_index=2", title: `Sam Example on Instagram: "Sun day 🌴"`,
			metaDesc:  `6,073 likes, 77 comments - sam.example on April 16, 2026: "Sun day 🌴".`,
			wantTitle: "Post by Sam Example: Sun day 🌴", wantDesc: "Sun day 🌴", outcome: "complete", kind: "post", handle: "sam.example"},
		{name: "reel", url: "https://www.instagram.com/reel/abc123/", title: `Sam on Instagram: "Try this."`,
			metaDesc:  `12 likes, 1 comment - sam.example on May 1, 2025: "Try this.".`,
			wantTitle: "Reel by Sam: Try this.", wantDesc: "Try this.", outcome: "complete", kind: "reel", handle: "sam.example"},
		{name: "post behind a wall", url: "https://www.instagram.com/p/abc123/", title: "Instagram",
			wantTitle: "Instagram post", wantDesc: "Instagram post.", outcome: "sparse", kind: "post"},
		{name: "github", url: "https://github.com/sam/tool", title: "GitHub - sam/tool: Does a thing · GitHub",
			metaDesc: "Does a thing - sam/tool", wantTitle: "sam/tool: Does a thing", wantDesc: "Does a thing", outcome: "complete"},
		{name: "github boilerplate only", url: "https://github.com/sam/tool", title: "sam/tool",
			metaDesc: "Contribute to sam/tool development by creating an account on GitHub.", wantTitle: "sam/tool", wantDesc: "", outcome: "sparse"},
		{name: "versions and ssh addresses stay", url: "https://example.com/x", title: "Install",
			metaDesc: "Run npm i tool@1.2.3 or git@example.com:sam/tool today", wantTitle: "Install",
			wantDesc: "Run npm i tool@1.2.3 or git@example.com:sam/tool today", outcome: "complete"},
		{name: "other site keeps its title", url: "https://example.com/x", title: "500 ways - IMDb",
			metaDesc: "A long enough description of the page.", wantTitle: "500 ways - IMDb", wantDesc: "A long enough description of the page.", outcome: "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := PageMetadata{URL: tc.url, Title: tc.title, TitleSource: "og", Outcome: "complete", Description: tc.metaDesc, MetaDesc: tc.metaDesc}
			meta.OG.Description = tc.ogDesc
			cleanMetadata(&meta)
			handle := ""
			if tc.handle != "" {
				handle = "https://www.instagram.com/" + tc.handle + "/"
			}
			if meta.Title != tc.wantTitle || meta.Description != tc.wantDesc || meta.Outcome != tc.outcome || meta.Kind != tc.kind || meta.ProfileURL != handle || meta.URL != tc.url {
				t.Fatalf("got title %q\ndesc %q\noutcome %s kind %s profile %s", meta.Title, meta.Description, meta.Outcome, meta.Kind, meta.ProfileURL)
			}
		})
	}
}

func TestCleanCaptureTitleFallback(t *testing.T) {
	for url, titles := range map[string][2]string{
		"https://www.imdb.com/name/nm0000001":     {"Sam Example - IMDb", "Sam Example"},
		"https://www.printables.com/model/1-part": {"Part by Sam | Download free STL model | Printables.com", "Part by Sam"},
		"https://makerworld.com/en/models/1-part": {"Part by Sam - MakerWorld: Download Free 3D Models", "Part by Sam"},
		"https://m.youtube.com/watch?v=abc":       {"(3) A talk - YouTube", "A talk"},
		"https://www.youtube.com/watch?v=film":    {"(500) Days of Summer - YouTube", "(500) Days of Summer"},
	} {
		meta := ParsePageMetadata(url, "", "text/html", titles[0], nil, false)
		if meta.Title != titles[1] {
			t.Errorf("%s: got %q, want %q", url, meta.Title, titles[1])
		}
	}
}

package vault

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A synthetic library: most profiles sit in a general folder, and a few in themed ones.
func exampleVocab() ClassificationVocab {
	vocab := ClassificationVocab{
		Tags: []TagEntry{{Name: "instagram"}, {Name: "fashion"}, {Name: "travel"}},
		Collections: []CollectionBoundary{
			{Name: "social/profiles", Boundary: "The general profile bucket. **Not:** themed folders, and actor accounts (`people/screen`)."},
			{Name: "people/screen", Boundary: "Actors from film and series."},
			{Name: "home/repairs", Boundary: "Home maintenance and repairs."},
			{Name: "making/prints", Boundary: "Printable models."},
		},
	}
	add := func(collection, host, title, description string, n int) {
		for i := range n {
			vocab.Examples = append(vocab.Examples, FiledExample{
				Title: fmt.Sprintf("%s %d", title, i), Description: description, Host: host, Collection: collection,
			})
		}
	}
	add("social/profiles", "instagram.com", "Person", "Profile of a person in some city", 40)
	add("people/screen", "instagram.com", "Performer", "Films and series", 4)
	add("home/repairs", "example.com", "Drywall guide", "Patching drywall and plaster", 5)
	add("making/prints", "printables.com", "Gridfinity bin", "Modular storage bin for gridfinity", 6)
	return vocab
}

func classifyProfile(t *testing.T, bio string) Classification {
	t.Helper()
	meta := ParsePageMetadata("https://www.instagram.com/sam/", "", "text/html", "", []byte(
		`<title>Sam (@sam) • Instagram photos and videos</title><meta name=description content='1K Followers, 2 Following, 3 Posts - Sam (@sam) on Instagram: "`+bio+`"'>`), false)
	return ClassifyCapture(ClassifyInput{Meta: meta}, exampleVocab())
}

func TestSuggestionsFromFiledBookmarks(t *testing.T) {
	t.Run("bio interests add no tags and pick no folder", func(t *testing.T) {
		got := classifyProfile(t, "i like fashion, travel and home maintenance")
		if got.Collection != "" || len(got.Tags) != 0 || len(got.TagSuggestions) != 0 {
			t.Fatalf("got %s %v %v", got.Collection, got.Tags, got.Reasons)
		}
	})
	t.Run("a boundary that excludes a role wins over the site habit", func(t *testing.T) {
		got := classifyProfile(t, "Actor and director")
		if got.Collection != "" || !slices.Contains(got.Candidates, "people/screen") || !got.NeedsReview {
			t.Fatalf("got %s %v", got.Collection, got.Candidates)
		}
		// Without that exclusion the role is only listed.
		vocab := exampleVocab()
		vocab.Collections[0].Boundary = "The general profile bucket."
		vocab.Collections[2].Boundary = "Home maintenance. **Not:** actors (`people/screen`)."
		meta := PageMetadata{URL: "https://www.instagram.com/sam/", Title: "Sam (@sam)", Kind: "profile", Description: "Actor and director", Outcome: "complete"}
		if got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab); got.Collection != "" || !slices.Contains(got.Candidates, "people/screen") {
			t.Fatalf("got %s %v", got.Collection, got.Candidates)
		}
		if late := classifyProfile(t, "I spend my weekends watching any actor"); len(late.Candidates) != 0 {
			t.Fatalf("a late role word counted: %v", late.Candidates)
		}
	})
	t.Run("similar bookmarks beat the site habit and explain themselves", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{
			URL: "https://example.org/x", Title: "Gridfinity bin with lid", Description: "Modular storage", Outcome: "complete",
		}}, exampleVocab())
		if got.Collection != "making/prints" || got.Strength != "strong" || !strings.Contains(strings.Join(got.Reasons, " "), "most similar bookmarks") {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("an inferred placement always needs review and stays under 0.4", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://unknown.test/x", Title: "Gridfinity bin", Outcome: "complete"}}, exampleVocab())
		if !got.NeedsReview || got.Confidence <= 0 || got.Confidence >= 0.4 {
			t.Fatalf("got review=%v confidence=%v", got.NeedsReview, got.Confidence)
		}
	})
	t.Run("shared words alone only list a candidate in a large library", func(t *testing.T) {
		meta := PageMetadata{URL: "https://unknown.test/x", Title: "Repairs", Outcome: "complete"}
		got := ClassifyCapture(ClassifyInput{Meta: meta}, exampleVocab())
		if got.Action != "defer" || !slices.Contains(got.Candidates, "home/repairs") {
			t.Fatalf("large library: %+v", got)
		}
		small := exampleVocab()
		small.Examples = nil
		if got := ClassifyCapture(ClassifyInput{Meta: meta}, small); got.Action != "file" || got.Strength != "weak" || !got.NeedsReview {
			t.Fatalf("new library: %+v", got)
		}
	})
}

func TestFiledExamplesSkipUnreviewedAndPrivateNotes(t *testing.T) {
	v, _ := setupEnrichFixture(t, map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n",
		"tags.yaml":         "tags: []\n",
		"guides/kept.md":    "---\nurl: https://example.test/kept\ntitle: Kept\n---\n\nShown.\n\n<!-- /llm-managed -->\nSECRET\n",
		"guides/pending.md": "---\nurl: https://example.test/pending\ntitle: Pending\nneeds_review: true\n---\n",
		"_inbox/waiting.md": "---\nurl: https://example.test/waiting\ntitle: Waiting\n---\n",
	})
	queue, err := v.EnrichQueue(false)
	if err != nil {
		t.Fatal(err)
	}
	want := FiledExample{Title: "Kept", Description: "Shown.", Host: "example.test", Collection: "guides"}
	if len(queue.Vocab.Examples) != 1 || !slices.EqualFunc(queue.Vocab.Examples, []FiledExample{want}, func(a, b FiledExample) bool {
		return a.Title == b.Title && a.Description == b.Description && a.Host == b.Host && a.Collection == b.Collection && slices.Equal(a.Tags, b.Tags)
	}) {
		t.Fatalf("got %+v", queue.Vocab.Examples)
	}
}

// TestSuggestionReplay uses only synthetic records and withholds duplicates from each query.
func TestSuggestionReplay(t *testing.T) {
	type record struct{ title, description, host, collection, tag string }
	records := []record{
		{"Ceramic glazing basics", "Pottery glaze techniques", "craft.test", "craft/pottery", "pottery"},
		{"Ceramic glazing colors", "Pottery glaze colors", "art.test", "craft/pottery", "pottery"},
		{"Ceramic glazing guide", "Pottery glaze guide", "craft.test", "craft/pottery", "pottery"},
		{"Sourdough baking basics", "Bread fermentation techniques", "food.test", "food/bread", "bread"},
		{"Sourdough baking guide", "Bread fermentation guide", "art.test", "food/bread", "bread"},
		{"Sourdough baking recipes", "Bread fermentation recipes", "food.test", "food/bread", "bread"},
	}
	for _, enriched := range []bool{false, true} {
		var correct, covered, tags, tagSuggestions, tagHits int
		for _, query := range records {
			vocab := ClassificationVocab{Tags: []TagEntry{{Name: "pottery"}, {Name: "bread"}}, Collections: []CollectionBoundary{{Name: "craft/pottery"}, {Name: "food/bread"}}}
			for _, example := range records {
				if example.title == query.title {
					continue
				}
				vocab.Examples = append(vocab.Examples, FiledExample{Title: example.title, Description: example.description, Host: example.host, Collection: example.collection, Tags: []string{example.tag}})
			}
			meta := PageMetadata{URL: "https://" + query.host + "/article", Title: query.title, Outcome: "complete"}
			if enriched {
				meta.Description = query.description
			}
			got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab)
			if got.Collection != "" {
				covered++
			}
			if got.Collection == query.collection {
				correct++
			}
			if slices.Contains(got.Tags, query.tag) {
				tags++
			}
			tagSuggestions += len(got.TagSuggestions)
			if slices.ContainsFunc(got.TagSuggestions, func(s RankedSuggestion) bool { return s.Name == query.tag }) {
				tagHits++
			}
		}
		workflow := "manual"
		if enriched {
			workflow = "enrichment"
		}
		t.Logf("%s: observations=%d collection_correct=%d collection_covered=%d tag_default_correct=%d tag_suggestion_correct=%d tag_suggestions=%d", workflow, len(records), correct, covered, tags, tagHits, tagSuggestions)
	}
}

func TestTagSuggestionsAreIndependentAndNotDefaults(t *testing.T) {
	vocab := ClassificationVocab{
		Tags:        []TagEntry{{Name: "pottery", Aliases: []string{"ceramics"}}, {Name: "generic"}},
		Collections: []CollectionBoundary{{Name: "one"}, {Name: "two"}},
		Examples: []FiledExample{
			{Title: "ceramic glaze guide", Collection: "one", Tags: []string{"pottery", "generic"}},
			{Title: "ceramic glaze colors", Collection: "two", Tags: []string{"pottery", "generic"}},
			{Title: "unrelated", Collection: "one", Tags: []string{"generic"}},
		},
	}
	got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://example.test/a", Title: "ceramic glaze", Outcome: "complete"}}, vocab)
	if got.Collection != "" || len(got.Tags) != 0 || len(got.TagSuggestions) < 1 || got.TagSuggestions[0].Name != "pottery" || got.TagSuggestions[0].Reason == "" {
		t.Fatalf("unexpected suggestions: %+v", got)
	}
	plan := EnrichPlanItem{Action: "file", Meta: PageMetadata{Title: "ceramic glaze"}, Classification: got}
	apply, ok := PlanToApply(plan, "revision")
	if !ok || len(apply.Tags) != 0 {
		t.Fatalf("inferred tags reached apply: %+v", apply)
	}
	vocab.Examples = vocab.Examples[:1]
	got = ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://example.test/a", Title: "ceramic glaze", Outcome: "complete"}}, vocab)
	if len(got.TagSuggestions) != 0 {
		t.Fatalf("one example suggested tags: %+v", got.TagSuggestions)
	}
}

func TestSiteHabitDoesNotSuggestPlacement(t *testing.T) {
	vocab := exampleVocab()
	got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://instagram.com/sam", Title: "Sam", Kind: "profile", Outcome: "complete"}}, vocab)
	if got.Collection != "" || len(got.Candidates) != 0 || len(got.TagSuggestions) != 0 {
		t.Fatalf("site-only evidence: %+v", got)
	}
}

func TestSuggestionsRespectKindAndFallback(t *testing.T) {
	vocab := ClassificationVocab{
		Tags:        []TagEntry{{Name: "film", Description: "analog camera work"}, {Name: "cooking"}},
		Collections: []CollectionBoundary{{Name: "photography"}},
		Examples: []FiledExample{
			{Title: "portrait photographer", Description: "photographer", Collection: "photography", Kind: "post", Tags: []string{"film"}},
			{Title: "portrait photographer", Description: "photographer", Collection: "photography", Kind: "reel", Tags: []string{"film"}},
		},
	}
	got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://instagram.com/person", Title: "portrait photographer", Kind: "profile", Description: "Actor who loves cooking", Outcome: "complete"}}, vocab)
	if got.Collection != "" || len(got.TagSuggestions) != 0 {
		t.Fatalf("post or hobby evidence reached profile: %+v", got)
	}
	got = ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://example.test/page", Title: "Guide", Description: "analog camera work", Outcome: "complete"}}, vocab)
	if len(got.TagSuggestions) != 1 || got.TagSuggestions[0].Name != "film" {
		t.Fatalf("tag description not matched: %+v", got)
	}
	got = ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://example.test/page", Title: "Guide", Description: "analog camera work", DescSource: "fallback", Outcome: "complete"}}, vocab)
	if len(got.TagSuggestions) != 0 {
		t.Fatalf("fallback description matched: %+v", got)
	}
}

// Most bios do not state a known role, but they still show which filed profiles are similar.
func TestBioFindsSimilarProfilesWithoutItsInterests(t *testing.T) {
	vocab := ClassificationVocab{
		Tags:        []TagEntry{{Name: "ceramics"}, {Name: "recipes"}},
		Collections: []CollectionBoundary{{Name: "craft/studios"}, {Name: "food/cooks"}, {Name: "social/profiles"}},
	}
	add := func(collection, bio, tag string, n int) {
		for i := range n {
			vocab.Examples = append(vocab.Examples, FiledExample{
				Title: fmt.Sprintf("Account %s %d", collection, i), Description: bio, Host: "instagram.com", Collection: collection, Kind: "profile", Tags: []string{tag},
			})
		}
	}
	add("craft/studios", "Stoneware studio and kiln workshops", "ceramics", 3)
	add("food/cooks", "Cooking and baking every day", "recipes", 3)
	add("social/profiles", "Updates from town", "", 20)
	classify := func(bio string) Classification {
		return ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://www.instagram.com/sam/", Title: "Sam", Kind: "profile", Description: bio, Outcome: "complete"}}, vocab)
	}
	got := classify("Stoneware from a small kiln. Loves cooking, baking")
	if got.Collection != "craft/studios" || !got.NeedsReview || slices.Contains(got.Candidates, "food/cooks") {
		t.Errorf("the bio did not find similar profiles: %+v", got)
	}
	for _, bio := range []string{"Loves cooking and baking", "Hello · I enjoy travel, cooking, baking", "Fan of cooking"} {
		if got := classify(bio); got.Collection != "" || len(got.Candidates) != 0 || len(got.TagSuggestions) != 0 {
			t.Errorf("%q: a hobby alone made a suggestion: %+v", bio, got)
		}
	}
}

func TestTagOfTheSiteIsOfferedButNotSelected(t *testing.T) {
	vocab := ClassificationVocab{
		Tags:        []TagEntry{{Name: "instagram"}, {Name: "imdb"}},
		Collections: []CollectionBoundary{{Name: "social/profiles"}},
		SiteTags:    map[string]string{"instagram": "instagram", "imdb": "imdb"},
	}
	add := func(host string, n int, tags ...string) {
		for i := range n {
			vocab.Examples = append(vocab.Examples, FiledExample{Title: fmt.Sprintf("%s %d", host, i), Host: host, Collection: "social/profiles", Tags: tags})
		}
	}
	add("instagram.com", 4, "instagram")
	add("instagram.com", 1)
	add("imdb.com", 2, "imdb")
	add("imdb.com", 5)
	classify := func(url string, imported ...string) Classification {
		return ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: url, Title: "Sam", Outcome: "complete"}, ImportedTags: imported}, vocab)
	}
	got := classify("https://www.instagram.com/sam/")
	if len(got.Tags) != 0 || len(got.TagSuggestions) != 1 || got.TagSuggestions[0].Name != "instagram" || !strings.Contains(got.TagSuggestions[0].Reason, "4 of your 5") {
		t.Errorf("the site tag must be offered with its evidence, and not selected: %+v", got)
	}
	if got.Collection != "" || len(got.Candidates) != 0 {
		t.Errorf("the site alone suggested a collection: %+v", got)
	}
	if got := classify("https://www.instagram.com/sam/", "instagram"); !slices.Equal(got.Tags, []string{"instagram"}) || len(got.TagSuggestions) != 0 {
		t.Errorf("a selected tag was offered again: %+v", got)
	}
	for _, url := range []string{"https://example.test/sam", "https://www.imdb.com/name/1"} { // another site, and a tag that few of the site's bookmarks use
		if got := classify(url); len(got.TagSuggestions) != 0 {
			t.Errorf("%s: %+v", url, got.TagSuggestions)
		}
	}
}

func TestAcceptanceCases(t *testing.T) {
	t.Run("photographer profile matches across sites and explains alternatives", func(t *testing.T) {
		vocab := ClassificationVocab{
			Tags: []TagEntry{
				{Name: "photography"},
				{Name: "film-photography", Description: "35mm film and analog camera work"},
				{Name: "portrait", Description: "Portrait photographer studio work"},
				{Name: "instagram"},
				{Name: "curated"},
			},
			Collections: []CollectionBoundary{
				{Name: "photography/photographers", Boundary: "Working portrait photographers across sites."},
				{Name: "photography/film", Boundary: "35mm film photography and analog cameras."},
				{Name: "social/profiles", Boundary: "General social profiles."},
			},
			SiteTags: map[string]string{"instagram": "instagram"},
		}
		for i := range 6 {
			host := []string{"instagram.com", "photo.test", "studio.test"}[i%3]
			kind := ""
			if host == "instagram.com" {
				kind = "profile"
			}
			vocab.Examples = append(vocab.Examples, FiledExample{
				Title:       fmt.Sprintf("Studio %d", i),
				Description: "Portrait photographer working in Brooklyn",
				Host:        host,
				Collection:  "photography/photographers",
				Tags:        []string{"photography", "portrait", "curated"},
				Kind:        kind,
			})
			vocab.Examples = append(vocab.Examples, FiledExample{
				Title:       fmt.Sprintf("Film artist %d", i),
				Description: "35mm film analog camera work",
				Host:        host,
				Collection:  "photography/film",
				Tags:        []string{"photography", "film-photography", "curated"},
				Kind:        kind,
			})
		}
		for i := range 20 {
			vocab.Examples = append(vocab.Examples, FiledExample{
				Title:       fmt.Sprintf("Daily %d", i),
				Description: "Updates in town",
				Host:        "instagram.com",
				Collection:  "social/profiles",
				Tags:        []string{"instagram", "curated"},
				Kind:        "profile",
			})
		}
		meta := ParsePageMetadata("https://www.instagram.com/maya/", "", "text/html", "", []byte(
			`<title>Maya (@maya) • Instagram photos and videos</title><meta name=description content='1K Followers, 2 Following, 3 Posts - Maya (@maya) on Instagram: "Portrait photographer · 35mm film · Based in Brooklyn"'>`), false)
		got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab)
		if got.Collection != "photography/photographers" && got.Collection != "photography/film" &&
			!slices.Contains(got.Candidates, "photography/photographers") {
			t.Fatalf("expected photography collection suggestion, got %+v", got)
		}
		if len(got.Tags) != 0 {
			t.Fatalf("inferred tags became defaults: %v", got.Tags)
		}
		for _, want := range []string{"photography", "film-photography", "portrait"} {
			if !slices.ContainsFunc(got.TagSuggestions, func(s RankedSuggestion) bool { return s.Name == want && s.Reason != "" }) {
				t.Fatalf("missing tag suggestion %q in %+v", want, got.TagSuggestions)
			}
		}
		if slices.ContainsFunc(got.TagSuggestions, func(s RankedSuggestion) bool { return s.Name == "curated" }) {
			t.Fatalf("a generic tag leaked into %+v", got.TagSuggestions)
		}
		// The tag of the site is offered, but every topic ranks above it.
		if last := got.TagSuggestions[len(got.TagSuggestions)-1]; last.Name != "instagram" {
			t.Fatalf("the site tag is not last: %+v", got.TagSuggestions)
		}
		if len(got.CollectionSuggestions) < 2 {
			t.Fatalf("expected winner/candidates with reasons, got %+v", got.CollectionSuggestions)
		}
		for _, s := range got.CollectionSuggestions {
			if s.Reason == "" || strings.Contains(s.Reason, "Alternative collection for review") {
				t.Fatalf("generic or empty collection reason: %+v", s)
			}
		}
	})

	t.Run("tied collections keep distinctive tag and explain each candidate", func(t *testing.T) {
		vocab := ClassificationVocab{
			Tags: []TagEntry{
				{Name: "pottery"},
				{Name: "common"},
			},
			Collections: []CollectionBoundary{
				{Name: "alpha", Boundary: "First group."},
				{Name: "beta", Boundary: "Second group."},
			},
			Examples: []FiledExample{
				{Title: "Ceramic glaze kiln A1", Host: "a.test", Collection: "alpha", Tags: []string{"pottery", "common"}},
				{Title: "Ceramic glaze kiln A2", Host: "b.test", Collection: "alpha", Tags: []string{"pottery", "common"}},
				{Title: "Ceramic glaze kiln B1", Host: "c.test", Collection: "beta", Tags: []string{"pottery", "common"}},
				{Title: "Ceramic glaze kiln B2", Host: "d.test", Collection: "beta", Tags: []string{"pottery", "common"}},
				{Title: "Unrelated one", Host: "e.test", Collection: "alpha", Tags: []string{"common"}},
				{Title: "Unrelated two", Host: "f.test", Collection: "beta", Tags: []string{"common"}},
			},
		}
		got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://x.test/item", Title: "Ceramic glaze kiln", Outcome: "complete"}}, vocab)
		if got.Collection != "" || !slices.Equal(got.Candidates, []string{"alpha", "beta"}) {
			t.Fatalf("expected tie defer, got %+v", got)
		}
		if !slices.ContainsFunc(got.TagSuggestions, func(s RankedSuggestion) bool { return s.Name == "pottery" }) {
			t.Fatalf("expected pottery suggestion: %+v", got.TagSuggestions)
		}
		for _, s := range got.CollectionSuggestions {
			if !strings.Contains(s.Reason, "most similar bookmarks") {
				t.Fatalf("candidate missing evidence reason: %+v", s)
			}
		}
	})

	t.Run("explicit domain rule beats filing habit and equal rules explain conflict", func(t *testing.T) {
		vocab := exampleVocab()
		vocab.DomainRules = []DomainRule{{Domain: "printables.com", Collection: "home/repairs"}}
		got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://printables.com/model", Title: "Gridfinity bin", Outcome: "complete"}}, vocab)
		if got.Collection != "home/repairs" || got.NeedsReview {
			t.Fatalf("domain rule did not beat habit: %+v", got)
		}
		vocab.DomainRules = append(vocab.DomainRules, DomainRule{Domain: "printables.com", Collection: "making/prints"})
		got = ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://printables.com/model", Title: "Gridfinity bin", Outcome: "complete"}}, vocab)
		if got.Collection != "" || len(got.CollectionSuggestions) != 2 {
			t.Fatalf("expected conflict defer: %+v", got)
		}
		for _, s := range got.CollectionSuggestions {
			if !strings.Contains(s.Reason, "equal-priority domain rule") {
				t.Fatalf("conflict candidate missing rule reason: %+v", s)
			}
		}
	})

	t.Run("duplicate examples do not satisfy two-independent-example threshold", func(t *testing.T) {
		vocab := ClassificationVocab{
			Tags:        []TagEntry{{Name: "pottery"}},
			Collections: []CollectionBoundary{{Name: "one"}, {Name: "two"}},
			Examples: []FiledExample{
				{Title: "Ceramic glaze", Host: "a.test", Collection: "one", Tags: []string{"pottery"}},
				{Title: "Ceramic glaze", Host: "a.test", Collection: "one", Tags: []string{"pottery"}},
				{Title: "Unrelated", Host: "b.test", Collection: "two"},
			},
		}
		got := ClassifyCapture(ClassifyInput{Meta: PageMetadata{URL: "https://x.test/p", Title: "Ceramic glaze", Outcome: "complete"}}, vocab)
		if got.Collection != "" || len(got.TagSuggestions) != 0 {
			t.Fatalf("duplicate example counted twice: %+v", got)
		}
	})

	t.Run("fallback descriptions and captions do not leak into filed examples", func(t *testing.T) {
		if !isFallbackDescription("Instagram profile of @sam.") || !isFallbackDescription("Instagram post.") || isFallbackDescription("Portrait photographer") {
			t.Fatalf("fallback description check failed")
		}
		if got := meaningfulURLWords("https://example.test/recipes/sourdough_starter/42", ""); got != "recipes sourdough starter" {
			t.Fatalf("unexpected url words: %q", got)
		}
		if got := meaningfulURLWords("https://instagram.com/portrait_photographer/", "profile"); got != "" {
			t.Fatalf("instagram handle leaked into url words: %q", got)
		}
		v, _ := setupEnrichFixture(t, map[string]string{
			"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nGuides.\n",
			"tags.yaml":      "tags: [{name: pottery}]\n",
			"guides/post.md": "---\nurl: https://instagram.com/p/abc123\ntitle: Post by @sam\ntags: [pottery]\n---\nCaption mentioning cooking.\n<!-- /llm-managed -->\nPrivate.\n",
			"guides/prof.md": "---\nurl: https://instagram.com/sam/\ntitle: Sam\ntags: [pottery]\n---\nActor who loves cooking.\n<!-- /llm-managed -->\nPrivate.\n",
		})
		queue, err := v.EnrichQueue(false)
		if err != nil {
			t.Fatal(err)
		}
		for _, ex := range queue.Vocab.Examples {
			if strings.Contains(strings.ToLower(ex.Description), "cooking") {
				t.Fatalf("caption or hobby leaked into example: %+v", ex)
			}
		}
	})
}

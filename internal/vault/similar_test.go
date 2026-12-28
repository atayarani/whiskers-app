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
		if got.Collection != "social/profiles" || !slices.Equal(got.Tags, []string{"instagram"}) {
			t.Fatalf("got %s %v %v", got.Collection, got.Tags, got.Reasons)
		}
	})
	t.Run("a boundary that excludes a role wins over the site habit", func(t *testing.T) {
		got := classifyProfile(t, "Actor and director")
		if got.Collection != "people/screen" || !slices.Equal(got.Candidates, []string{"social/profiles"}) || !got.NeedsReview {
			t.Fatalf("got %s %v", got.Collection, got.Candidates)
		}
		// Without that exclusion the role is only listed.
		vocab := exampleVocab()
		vocab.Collections[0].Boundary = "The general profile bucket."
		vocab.Collections[2].Boundary = "Home maintenance. **Not:** actors (`people/screen`)."
		meta := PageMetadata{URL: "https://www.instagram.com/sam/", Title: "Sam (@sam)", Kind: "profile", Description: "Actor and director", Outcome: "complete"}
		if got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab); got.Collection != "social/profiles" || !slices.Equal(got.Candidates, []string{"people/screen"}) {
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
		got := classifyProfile(t, "Hello")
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
	if len(queue.Vocab.Examples) != 1 || queue.Vocab.Examples[0] != want {
		t.Fatalf("got %+v", queue.Vocab.Examples)
	}
}

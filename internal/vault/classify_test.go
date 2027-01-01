package vault

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClassifyCapture(t *testing.T) {
	vocab := ClassificationVocab{
		Tags: []TagEntry{
			{Name: "command-line", Description: "CLI tools", Aliases: []string{"cli", "terminal", "shared"}},
			{Name: "atlas", Description: "Maps and trails", Aliases: []string{"maps", "shared"}},
			{Name: "go", Description: "Go language", Aliases: []string{"golang"}},
			{Name: "reference", Description: "Reference docs"},
		},
		Collections: []CollectionBoundary{
			{Name: "guides", Boundary: "General reference guides and handbooks."},
			{Name: "guides/maps", Boundary: "Topographic maps, trail atlases, and hiking routes. **Not:** cooking recipes (kitchen)."},
			{Name: "dev/macos", Boundary: "macOS window managers and menubar apps. **Not:** Linux tooling (dev/linux)."},
			{Name: "dev/linux", Boundary: "Linux kernel and systemd tooling."},
			{Name: "alpha", Boundary: "Synthetic widgets and gadgets."},
			{Name: "beta", Boundary: "Synthetic widgets and gadgets."},
		},
		DomainRules: []DomainRule{
			{Domain: "docs.example", PathPrefix: "/maps", Collection: "guides/maps", Tags: []string{"maps", "unregistered-tag"}},
			{Domain: "docs.example", Collection: "guides", Tags: []string{"reference"}},
			{Domain: "missing.example", Collection: "nonexistent", Tags: []string{"cli"}},
			{Domain: "conflict.example", Collection: "guides"},
			{Domain: "conflict.example", Collection: "dev/linux"},
		},
	}

	t.Run("longest domain rule wins and resolves aliases without creating vocabulary", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://www.docs.example/maps/trail-1",
				Outcome:     "complete",
				Title:       "Trail Map CLI",
				Description: "A terminal utility for hiking maps.",
			},
		}, vocab)
		if got.Action != "file" || got.Collection != "guides/maps" || got.NeedsReview || got.Confidence < 0.9 {
			t.Fatalf("unexpected domain rule classification: %+v", got)
		}
		if !slices.Equal(got.Tags, []string{"atlas", "reference"}) {
			t.Fatalf("unexpected tags: %v", got.Tags)
		}
		if !slices.Equal(got.UnmappedTags, []string{"unregistered-tag"}) {
			t.Fatalf("expected unmapped tag recorded without creation: %v", got.UnmappedTags)
		}
		// /maps-other must NOT match path_prefix /maps; falls back to host-level / rule (guides).
		sibling := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://docs.example/maps-other/item",
				Outcome:     "complete",
				Title:       "Other Page",
				Description: "General docs.",
			},
		}, vocab)
		if sibling.Action != "file" || sibling.Collection != "guides" {
			t.Fatalf("prefix /maps should not match /maps-other: %+v", sibling)
		}
	})

	t.Run("boundary exclusion steers Linux page away from macOS collection", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://other.example/systemd",
				Outcome:     "complete",
				Title:       "Linux systemd tooling",
				Description: "Managing Linux services and kernel modules.",
			},
		}, vocab)
		if got.Action != "file" || got.Collection != "dev/linux" || !got.NeedsReview {
			t.Fatalf("expected dev/linux match, got: %+v", got)
		}
	})

	t.Run("ambiguous tied collections are left for human review", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://other.example/widgets",
				Outcome:     "complete",
				Title:       "Synthetic widgets",
				Description: "A catalog of synthetic gadgets.",
			},
		}, vocab)
		if got.Action != "defer" || !got.NeedsReview || !slices.Equal(got.Candidates, []string{"alpha", "beta"}) {
			t.Fatalf("expected ambiguous defer with candidates, got: %+v", got)
		}
	})

	t.Run("ambiguous alias shared across two tags is not auto-applied", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://other.example/shared",
				Outcome:     "complete",
				Title:       "Shared topic",
				Description: "Unrelated content.",
			},
			ImportedTags: []string{"shared"},
		}, vocab)
		if slices.Contains(got.Tags, "atlas") || slices.Contains(got.Tags, "command-line") {
			t.Fatalf("ambiguous alias should not resolve: %+v", got)
		}
	})

	t.Run("short tag does not false-match inside prose or substrings", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://other.example/story",
				Outcome:     "complete",
				Title:       "Good morning hiking",
				Description: "Topographic maps for trails.",
			},
		}, vocab)
		if slices.Contains(got.Tags, "go") {
			t.Fatalf("short tag matched prose/substring: %+v", got.Tags)
		}
		// Standalone in keywords or title matches cleanly.
		got2 := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://other.example/go-guide",
				Outcome:     "complete",
				Title:       "Go Reference",
				Description: "General reference guide.",
				Keywords:    []string{"go"},
			},
		}, vocab)
		if !slices.ContainsFunc(got2.TagSuggestions, func(s RankedSuggestion) bool { return s.Name == "go" }) {
			t.Fatalf("expected short tag suggestion: %+v", got2.TagSuggestions)
		}
	})

	t.Run("blocked and sparse pages with clear collection are flagged for review", func(t *testing.T) {
		blocked := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://docs.example/maps/gated",
				Outcome:     "blocked",
				Title:       "Saved Trail Title",
				TitleSource: "capture",
			},
		}, vocab)
		if blocked.Action != "file" || blocked.Collection != "guides/maps" || !blocked.NeedsReview || blocked.Confidence >= 0.4 {
			t.Fatalf("expected needs_review filing for blocked matched page: %+v", blocked)
		}
		sparse := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://docs.example/maps/sparse",
				Outcome:     "sparse",
				Title:       "Sparse Map",
				TitleSource: "html",
			},
		}, vocab)
		if sparse.Action != "file" || sparse.Collection != "guides/maps" || !sparse.NeedsReview || sparse.Confidence >= 0.4 {
			t.Fatalf("expected needs_review filing for sparse matched page: %+v", sparse)
		}
	})

	t.Run("domain rule referencing missing collection never invents it", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://missing.example/item",
				Outcome:     "complete",
				Title:       "CLI Overview",
				Description: "Unmatched topic.",
			},
		}, vocab)
		if got.Action != "defer" || got.Collection != "" || got.UnmappedCol != "nonexistent" || !slices.Equal(got.Tags, []string{"command-line"}) {
			t.Fatalf("expected defer with unmapped collection, got: %+v", got)
		}
	})

	t.Run("conflicting equal-specificity domain rules defer for review", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{
				URL:         "https://conflict.example/page",
				Outcome:     "complete",
				Title:       "Conflicting Rule",
				Description: "Test.",
			},
		}, vocab)
		if got.Action != "defer" || !got.NeedsReview || !slices.Equal(got.Candidates, []string{"dev/linux", "guides"}) {
			t.Fatalf("expected conflict defer, got: %+v", got)
		}
	})

	t.Run("empty collections vault defers without inventing collection", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{URL: "https://docs.example/a", Outcome: "complete", Title: "A", Description: "B"},
		}, ClassificationVocab{Tags: vocab.Tags})
		if got.Action != "defer" || !got.NeedsReview {
			t.Fatalf("expected defer on empty collections: %+v", got)
		}
	})

	t.Run("failed fetch stays fail", func(t *testing.T) {
		got := ClassifyCapture(ClassifyInput{
			Meta: PageMetadata{URL: "https://docs.example/a", Outcome: "failed", Error: "HTTP 503"},
		}, vocab)
		if got.Action != "fail" {
			t.Fatalf("expected fail action: %+v", got)
		}
	})
}

func TestReadDomainRules(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"AGENTS.md":         testMarker + "\n",
		"_inbox/CONTEXT.md": "# Inbox\n",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// Missing domain_rules.yaml returns empty list.
	rules, err := v.readDomainRules()
	if err != nil || len(rules) != 0 {
		t.Fatalf("expected empty rules, got %+v (%v)", rules, err)
	}

	// Valid rules normalize host.
	valid := "rules:\n  - domain: WWW.Docs.Example\n    path_prefix: /maps\n    collection: guides/maps\n    tags: [atlas]\n"
	if err := os.WriteFile(filepath.Join(dir, domainRulesPath), []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	rules, err = v.readDomainRules()
	if err != nil || len(rules) != 1 || rules[0].Domain != "docs.example" || rules[0].PathPrefix != "/maps" {
		t.Fatalf("unexpected parsed rules: %+v (%v)", rules, err)
	}

	// Wildcard domain is rejected.
	if err := os.WriteFile(filepath.Join(dir, domainRulesPath), []byte("rules:\n  - domain: '*.example'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.readDomainRules(); !errors.Is(err, ErrDomainRules) {
		t.Fatalf("expected ErrDomainRules for wildcard, got %v", err)
	}

	// Non-leading-slash path_prefix is rejected.
	if err := os.WriteFile(filepath.Join(dir, domainRulesPath), []byte("rules:\n  - domain: docs.example\n    path_prefix: maps\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.readDomainRules(); !errors.Is(err, ErrDomainRules) {
		t.Fatalf("expected ErrDomainRules for invalid path_prefix, got %v", err)
	}
}

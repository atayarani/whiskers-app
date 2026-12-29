package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestBookmarkViewEnrich(t *testing.T) {
	const fixture = "/whiskers-test"
	token := strings.Repeat("34", 32)
	rev := strings.Repeat("a", 64)
	regRev := strings.Repeat("b", 64)

	var postCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Path != "/v1/desktop/enrich" || r.URL.Query().Get("vault") != fixture {
				http.NotFound(w, r)
				return
			}
			items := []vault.EnrichQueueItem{{
				Path:        "_inbox/01.md",
				SourceQueue: "inbox",
				Revision:    rev,
				URL:         "https://docs.example/page",
				Title:       "Saved Title",
			}}
			if r.URL.Query().Get("failed") == "true" {
				items = append(items, vault.EnrichQueueItem{
					Path:        "_failed/fetch/02.md",
					SourceQueue: "failed",
					Revision:    rev,
					URL:         "https://docs.example/retry",
					Title:       "Retry Title",
				})
			}
			_ = json.NewEncoder(w).Encode(vault.EnrichQueue{
				Vault:            fixture,
				Items:            items,
				SkippedPaths:     []string{},
				RegistryRevision: regRev,
				Vocab: vault.ClassificationVocab{
					Tags:        []vault.TagEntry{{Name: "atlas", Aliases: []string{"maps"}}},
					Collections: []vault.CollectionBoundary{{Name: "guides", Boundary: "Reference guides."}},
					DomainRules: []vault.DomainRule{{Domain: "docs.example", Collection: "guides", Tags: []string{"maps"}}},
				},
			})
		case http.MethodPost:
			postCalls++
			var payload struct {
				Vault string            `json:"vault"`
				Apply vault.EnrichApply `json:"apply"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Vault != fixture || payload.Apply.Path != "_inbox/01.md" {
				http.Error(w, "bad payload", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(vault.EnrichApplyResult{Status: "filed", Path: "guides/extracted-page.md"})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	// Read-only views without a desktop token are refused.
	readOnlyView := newBookmarkView(server.URL, fixture, "")
	if _, err := readOnlyView.PreviewEnrich(t.Context(), false, nil); err == nil {
		t.Fatal("expected read-only PreviewEnrich refusal")
	}
	if _, err := readOnlyView.ApplyEnrichment(t.Context(), vault.EnrichApply{}, ""); err == nil {
		t.Fatal("expected read-only ApplyEnrichment refusal")
	}

	view := newBookmarkView(server.URL, fixture, token)
	view.previewEnrich = func(_ context.Context, queue vault.EnrichQueue) ([]vault.EnrichPlanItem, error) {
		plans := make([]vault.EnrichPlanItem, len(queue.Items))
		for i, item := range queue.Items {
			meta := vault.PageMetadata{
				URL:          item.URL,
				CanonicalURL: "https://docs.example/canonical",
				Outcome:      "complete",
				Title:        "Extracted Page",
				TitleSource:  "og",
				Description:  "Factual summary.",
			}
			cls := vault.ClassifyCapture(vault.ClassifyInput{Meta: meta}, queue.Vocab)
			plans[i] = vault.EnrichPlanItem{Item: item, Meta: meta, Classification: cls, Action: cls.Action}
		}
		return plans, nil
	}

	preview, err := view.PreviewEnrich(t.Context(), false, nil)
	if err != nil {
		t.Fatalf("PreviewEnrich failed: %v", err)
	}
	if postCalls != 0 || len(preview.Items) != 1 || preview.Items[0].Apply == nil || preview.Items[0].Apply.Collection != "guides" {
		t.Fatalf("unexpected preview: %+v (postCalls=%d)", preview, postCalls)
	}

	previewWithFailed, err := view.PreviewEnrich(t.Context(), true, nil)
	if err != nil || len(previewWithFailed.Items) != 2 {
		t.Fatalf("PreviewEnrich(includeFailed=true) failed: %+v (%v)", previewWithFailed, err)
	}

	raw, err := view.ApplyEnrichment(t.Context(), *preview.Items[0].Apply, "batch-1")
	if err != nil || postCalls != 1 || !strings.Contains(string(raw), `"guides/extracted-page.md"`) {
		t.Fatalf("ApplyEnrichment failed: %s (%v, postCalls=%d)", raw, err, postCalls)
	}
}

func TestFailedCapturesListAndSelectiveRetry(t *testing.T) {
	const fixture = "/whiskers-test"
	token := strings.Repeat("34", 32)
	rev := strings.Repeat("a", 64)
	item := func(path, url, reason string) vault.EnrichQueueItem {
		return vault.EnrichQueueItem{Path: path, SourceQueue: "failed", Revision: rev, URL: url, FailureCount: 2, LastFailure: reason, FailureKind: vault.FailureKind(reason)}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("failed") != "true" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		_ = json.NewEncoder(w).Encode(vault.EnrichQueue{Vault: fixture, RegistryRevision: rev, Items: []vault.EnrichQueueItem{
			{Path: "_inbox/0.md", SourceQueue: "inbox", Revision: rev, URL: "https://docs.example/inbox"},
			item("_failed/fetch/1.md", "https://docs.example/how-to-plant-seeds", "HTTP 403"),
			item("_failed/fetch/2.md", "https://docs.example/gone", "HTTP 404"),
			item("_failed/fetch/3.md", "https://docs.example/gone", "HTTP 404"),
		}, Vocab: vault.ClassificationVocab{Collections: []vault.CollectionBoundary{{Name: "guides", Boundary: "Guides."}}}})
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, fixture, token)
	fetched := []string{}
	view.previewEnrich = func(_ context.Context, queue vault.EnrichQueue) ([]vault.EnrichPlanItem, error) {
		plans := make([]vault.EnrichPlanItem, len(queue.Items))
		for i, item := range queue.Items {
			fetched = append(fetched, item.Path)
			plans[i] = vault.EnrichPlanItem{Item: item, Meta: vault.PageMetadata{URL: item.URL, Title: "T", Outcome: "failed", Error: "host name not found"}, Action: "fail"}
		}
		return plans, nil
	}

	list, err := view.ListFailed(t.Context())
	if err != nil || len(fetched) != 0 || len(list.Items) != 3 {
		t.Fatalf("got %+v, fetched %v (%v)", list.Items, fetched, err)
	}
	first := list.Items[0]
	if first.Action != "failed" || first.FailureKind != vault.FailureBlocked || first.Apply.Action != "file" || first.Apply.Title != "How to plant seeds (docs.example)" || !first.Apply.NeedsReview {
		t.Fatalf("unexpected first item: %+v", first)
	}
	if second := list.Items[2]; second.Apply == nil || second.Apply.Action != "trash" || second.Manual != nil {
		t.Fatalf("a second capture of one address: %+v", second)
	}

	retry, err := view.PreviewEnrich(t.Context(), true, []string{"_failed/fetch/2.md"})
	if err != nil || strings.Join(fetched, ",") != "_failed/fetch/2.md" || len(retry.Items) != 1 {
		t.Fatalf("got %+v, fetched %v (%v)", retry.Items, fetched, err)
	}
	if got := retry.Items[0]; got.Apply.Action != "fail" || got.Manual.Action != "file" || got.FailureKind != vault.FailureDomain {
		t.Fatalf("unexpected retry: %+v", got)
	}
}

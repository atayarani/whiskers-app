package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/atayarani/whiskers/internal/vault"
)

type EnrichPreviewItem struct {
	vault.EnrichPlanItem
	Apply *vault.EnrichApply `json:"apply,omitempty"`
}

type EnrichPreviewResponse struct {
	Vault            string              `json:"vault"`
	RegistryRevision string              `json:"registry_revision"`
	Items            []EnrichPreviewItem `json:"items"`
	SkippedPaths     []string            `json:"skipped_paths"`
}

// PreviewEnrich fetches the enrichment queue from the companion and extracts/classifies
// pages without writing any vault files.
func (v *BookmarkView) PreviewEnrich(ctx context.Context, includeFailed bool) (EnrichPreviewResponse, error) {
	if !v.CanFileCapture() {
		return EnrichPreviewResponse{}, errors.New("desktop enrichment requires a managed test vault")
	}
	if !v.enriching.CompareAndSwap(false, true) {
		return EnrichPreviewResponse{}, errors.New("an enrichment preview is already running")
	}
	defer v.enriching.Store(false)

	query := url.Values{"vault": {v.vault}, "failed": {strconv.FormatBool(includeFailed)}}
	raw, err := v.desktopRequest(ctx, http.MethodGet, "enrich?"+query.Encode(), nil)
	if err != nil {
		return EnrichPreviewResponse{}, err
	}
	var queue vault.EnrichQueue
	if err := json.Unmarshal(raw, &queue); err != nil {
		return EnrichPreviewResponse{}, err
	}
	if queue.Vault != v.vault {
		return EnrichPreviewResponse{}, errors.New("the enrichment queue does not serve the expected vault")
	}
	previewFn := v.previewEnrich
	if previewFn == nil {
		previewFn = vault.PreviewEnrichment
	}
	plans, err := previewFn(ctx, queue)
	if err != nil {
		return EnrichPreviewResponse{}, err
	}
	items := make([]EnrichPreviewItem, len(plans))
	for i, plan := range plans {
		item := EnrichPreviewItem{EnrichPlanItem: plan}
		if req, ok := vault.PlanToApply(plan, queue.RegistryRevision); ok {
			item.Apply = &req
		}
		items[i] = item
	}
	return EnrichPreviewResponse{
		Vault:            queue.Vault,
		RegistryRevision: queue.RegistryRevision,
		Items:            items,
		SkippedPaths:     queue.SkippedPaths,
	}, nil
}

// ApplyEnrichment sends one validated enrichment decision to the companion.
func (v *BookmarkView) ApplyEnrichment(ctx context.Context, apply vault.EnrichApply) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "enrich", map[string]any{
		"vault": v.vault, "apply": apply,
	})
}

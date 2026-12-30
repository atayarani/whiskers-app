package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *BookmarkView) ReviewQueue(ctx context.Context) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}}
	return v.desktopRequest(ctx, http.MethodGet, "review?"+query.Encode(), nil)
}

func (v *BookmarkView) ApplyReview(ctx context.Context, path, revision string, decision vault.ReviewDecision) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "review", map[string]any{
		"vault": v.vault(), "path": path, "revision": revision, "decision": decision,
	})
}

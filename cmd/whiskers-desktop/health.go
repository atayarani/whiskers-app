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

func (v *BookmarkView) PreviewBrokenMove(ctx context.Context, path, revision string, status int) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault}, "path": {path}, "revision": {revision}, "status": {strconv.Itoa(status)}}
	return v.desktopRequest(ctx, http.MethodGet, "broken?"+query.Encode(), nil)
}

func (v *BookmarkView) ConfirmBrokenMove(ctx context.Context, confirmation string) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "broken", map[string]string{
		"vault": v.vault, "confirmation": confirmation,
	})
}

func (v *BookmarkView) CheckLinks(ctx context.Context) (vault.LinkReport, error) {
	if !v.checkingLinks.CompareAndSwap(false, true) {
		return vault.LinkReport{}, errors.New("a link check is already running")
	}
	defer v.checkingLinks.Store(false)
	body, err := v.List(ctx)
	if err != nil {
		return vault.LinkReport{}, err
	}
	if body == nil {
		return vault.LinkReport{}, errors.New("choose a vault before checking links")
	}
	var data vault.Snapshot
	if err := json.Unmarshal(body, &data); err != nil {
		return vault.LinkReport{}, err
	}
	return vault.CheckLinks(ctx, data)
}

func (v *BookmarkView) HealthReport(ctx context.Context) (vault.HealthReport, error) {
	var report vault.HealthReport
	var body []byte
	var err error
	expected := v.vault
	if p := v.portable; p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		expected = p.vault
		body, err = p.run(ctx, "-health-vault", expected)
	} else {
		body, err = v.getVaultJSON(ctx, "/v1/vault-health")
	}
	if err != nil {
		return report, err
	}
	if expected == "" {
		return report, errors.New("choose a vault before opening the health report")
	}
	if err := json.Unmarshal(body, &report); err != nil {
		return report, err
	}
	if report.Vault != expected {
		return vault.HealthReport{}, errors.New("the health report does not serve the expected vault")
	}
	return report, nil
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (v *BookmarkView) CanFileCapture() bool {
	return v.testMode && v.portable == nil && v.CanManage()
}

func (v *BookmarkView) CaptureURL(ctx context.Context, rawURL, title string) (json.RawMessage, error) {
	return v.filingRequest(ctx, http.MethodPost, "captures", map[string]string{"vault": v.vault, "url": rawURL, "title": title})
}

func (v *BookmarkView) FilingOptions(ctx context.Context) (json.RawMessage, error) {
	return v.filingRequest(ctx, http.MethodGet, "filing-options?vault="+url.QueryEscape(v.vault), nil)
}

func (v *BookmarkView) FileCapture(ctx context.Context, path, revision, collection string, tags []string) (json.RawMessage, error) {
	return v.filingRequest(ctx, http.MethodPost, "filing", map[string]any{
		"vault": v.vault, "path": path, "revision": revision, "collection": collection, "tags": tags,
	})
}

func (v *BookmarkView) filingRequest(ctx context.Context, method, endpoint string, input any) (json.RawMessage, error) {
	if !v.CanFileCapture() {
		return nil, errors.New("desktop capture and filing require a managed test vault")
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.base+"/v1/desktop/"+endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+v.token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("desktop request failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(message)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBookmarkBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBookmarkBytes || !json.Valid(data) {
		return nil, errors.New("invalid desktop response")
	}
	return json.RawMessage(data), nil
}

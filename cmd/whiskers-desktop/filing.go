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
	"time"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *BookmarkView) CanFileCapture() bool {
	return v.CanManage()
}

func (v *BookmarkView) CaptureURL(ctx context.Context, rawURL, title string) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "captures", map[string]string{"vault": v.vault(), "url": rawURL, "title": title})
}

func (v *BookmarkView) FilingOptions(ctx context.Context) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodGet, "filing-options?vault="+url.QueryEscape(v.vault()), nil)
}

func (v *BookmarkView) FileCapture(ctx context.Context, path, revision, collection string, tags []string) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "filing", map[string]any{
		"vault": v.vault(), "path": path, "revision": revision, "collection": collection, "tags": tags,
	})
}

func (v *BookmarkView) MoveToCollection(ctx context.Context, path, revision, collection string) error {
	_, err := v.desktopRequest(ctx, http.MethodPost, "move", map[string]string{
		"vault": v.vault(), "path": path, "revision": revision, "collection": collection,
	})
	return err
}

func (v *BookmarkView) ListTags(ctx context.Context) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}}
	return v.desktopRequest(ctx, http.MethodGet, "tags?"+query.Encode(), nil)
}

func (v *BookmarkView) PreviewTag(ctx context.Context, action, name, target string) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}, "action": {action}, "name": {name}, "target": {target}}
	return v.desktopRequest(ctx, http.MethodGet, "tags?"+query.Encode(), nil)
}

func (v *BookmarkView) AddTag(ctx context.Context, action, name, value, revision string) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "tags", map[string]string{
		"vault": v.vault(), "action": action, "name": name, "value": value, "revision": revision,
	})
}

func (v *BookmarkView) ApplyTag(ctx context.Context, confirmation string) (json.RawMessage, error) {
	return v.applyBulk(ctx, "tags", map[string]string{
		"vault": v.vault(), "action": "apply", "confirmation": confirmation,
	})
}

func (v *BookmarkView) PreviewCollectionMerge(ctx context.Context, from, to string) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}, "from": {from}, "to": {to}}
	return v.desktopRequest(ctx, http.MethodGet, "collection-merge?"+query.Encode(), nil)
}

func (v *BookmarkView) ApplyCollectionMerge(ctx context.Context, confirmation string) (json.RawMessage, error) {
	return v.applyBulk(ctx, "collection-merge", map[string]string{
		"vault": v.vault(), "confirmation": confirmation,
	})
}

func (v *BookmarkView) PreviewCollection(ctx context.Context, path string) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}, "path": {path}}
	return v.desktopRequest(ctx, http.MethodGet, "collection?"+query.Encode(), nil)
}

func (v *BookmarkView) SaveCollection(ctx context.Context, action, path, revision, name, boundary string) (json.RawMessage, error) {
	return v.desktopRequest(ctx, http.MethodPost, "collection", map[string]string{
		"vault": v.vault(), "action": action, "path": path, "revision": revision, "name": name, "boundary": boundary,
	})
}

func (v *BookmarkView) PreviewEdit(ctx context.Context, path, revision string) (json.RawMessage, error) {
	query := url.Values{"vault": {v.vault()}, "path": {path}, "revision": {revision}}
	return v.desktopRequest(ctx, http.MethodGet, "edit?"+query.Encode(), nil)
}

var errBookmarkChanged = errors.New("bookmark changed on disk")

// EditBookmark returns true when the desktop needs to reload before saving.
func (v *BookmarkView) EditBookmark(ctx context.Context, path, revision string, changes vault.BookmarkChanges) (bool, error) {
	_, err := v.desktopRequest(ctx, http.MethodPatch, "edit", map[string]any{
		"vault": v.vault(), "path": path, "revision": revision, "changes": changes,
	})
	if errors.Is(err, errBookmarkChanged) {
		return true, nil
	}
	return false, err
}

const bulkTimeout = 10 * time.Minute

func (v *BookmarkView) backupThroughCompanion(ctx context.Context, parent string) (string, error) {
	client := *v.client
	client.Timeout = bulkTimeout
	raw, err := v.sendDesktop(ctx, &client, http.MethodPost, "backup", map[string]string{"vault": v.vault(), "dir": parent})
	if err != nil {
		return "", err
	}
	var result struct{ Path string }
	err = json.Unmarshal(raw, &result)
	return result.Path, err
}

// applyBulk waits longer than other requests because a bulk change syncs every file to disk.
func (v *BookmarkView) applyBulk(ctx context.Context, endpoint string, input any) (json.RawMessage, error) {
	client := *v.client
	client.Timeout = bulkTimeout
	result, err := v.sendDesktop(ctx, &client, http.MethodPost, endpoint, input)
	var transport *url.Error
	if errors.As(err, &transport) {
		return nil, errors.New("the companion did not answer, so some files may have changed; reload and preview the change again before you retry")
	}
	return result, err
}

func (v *BookmarkView) desktopRequest(ctx context.Context, method, endpoint string, input any) (json.RawMessage, error) {
	return v.sendDesktop(ctx, v.client, method, endpoint, input)
}

func (v *BookmarkView) sendDesktop(ctx context.Context, client *http.Client, method, endpoint string, input any, batch ...string) (json.RawMessage, error) {
	s, err := v.writable()
	if err != nil {
		return nil, fmt.Errorf("desktop writes require a managed companion: %w", err)
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/v1/desktop/"+endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	// Requests with one batch ID are undone together.
	if len(batch) == 1 && batch[0] != "" {
		req.Header.Set("X-Whiskers-Batch", batch[0])
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode == http.StatusConflict && resp.Header.Get("X-Whiskers-Conflict") == "bookmark-changed" {
		return nil, errBookmarkChanged
	}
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

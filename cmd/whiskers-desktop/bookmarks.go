package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxBookmarkBytes = 8 << 20

type BookmarkView struct {
	client   *http.Client
	base     string
	vault    string
	token    string
	portable *portableReader
}

func newBookmarkView(base, vault, token string) *BookmarkView {
	return &BookmarkView{
		client: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     &http.Transport{}, // Do not use environment proxies.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		base:  base,
		vault: vault,
		token: token,
	}
}

func (v *BookmarkView) List(ctx context.Context) (json.RawMessage, error) {
	if p := v.portable; p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.read(ctx, p.vault)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.base+"/bookmarks.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bookmark server returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBookmarkBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBookmarkBytes {
		return nil, errors.New("bookmark response exceeds 8 MiB")
	}
	return validateSnapshot(body, v.vault)
}

func validateSnapshot(body []byte, vault string) (json.RawMessage, error) {
	var data struct {
		Vault     string            `json:"vault"`
		Bookmarks []json.RawMessage `json:"bookmarks"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	if data.Vault != vault {
		return nil, errors.New("bookmark server does not serve the expected vault")
	}
	if data.Bookmarks == nil {
		return nil, errors.New("bookmark server did not return a bookmark list")
	}
	return json.RawMessage(body), nil
}

func (v *BookmarkView) CanManage() bool { return v.token != "" }

func (v *BookmarkView) Move(ctx context.Context, action, path, revision string) error {
	if !v.CanManage() {
		return errors.New("desktop management is not configured")
	}
	if action != "trash" && action != "restore" {
		return errors.New("unknown bookmark action")
	}
	body, err := json.Marshal(map[string]string{"vault": v.vault, "path": path, "revision": revision})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.base+"/v1/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+v.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return fmt.Errorf("move failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(message)))
}

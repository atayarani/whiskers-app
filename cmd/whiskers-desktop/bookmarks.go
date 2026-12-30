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
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	kitclient "github.com/atayarani/desktop-kit/client"
	"github.com/atayarani/whiskers/internal/vault"
)

const maxBookmarkBytes = 8 << 20

type BookmarkView struct {
	client  *http.Client
	current atomic.Pointer[session]
	// portable is set only in the generic app, which lets the user choose the vault.
	portable  *portableReader
	readOnly  bool // the -read-only flag
	port      int  // the -port flag; 0 keeps the saved port
	switching sync.Mutex
	pickDir   func() (string, error)
	changed   func()

	bookmarkLink  atomic.Pointer[string]
	checkingLinks atomic.Bool
	enriching     atomic.Bool
	previewEnrich func(context.Context, vault.EnrichQueue) ([]vault.EnrichPlanItem, error)
}

func newBookmarkView(base, vault, token string) *BookmarkView {
	view := &BookmarkView{client: localClient()}
	view.current.Store(&session{vault: vault, base: base, token: token})
	return view
}

func localClient() *http.Client {
	return kitclient.NewLocal(kitclient.Timeouts{Request: 5 * time.Second})
}

func (v *BookmarkView) List(ctx context.Context) (json.RawMessage, error) {
	s := v.session()
	body, err := v.readVault(ctx, s, "/bookmarks.json", "-snapshot-vault")
	if body == nil || err != nil {
		return nil, err
	}
	return validateSnapshot(body, s.vault)
}

// readVault asks the companion if there is one. The generic app reads through the listener-free helper
// if there is no companion, or if it stopped. It returns nil if no vault is chosen.
func (v *BookmarkView) readVault(ctx context.Context, s *session, endpoint, helperMode string) ([]byte, error) {
	if v.portable == nil || s.base != "" {
		body, err := v.getVaultJSON(ctx, s.base, endpoint)
		if v.portable == nil || !errors.Is(err, syscall.ECONNREFUSED) {
			return body, err
		}
	}
	return v.portable.run(ctx, helperMode, s.vault)
}

func (v *BookmarkView) getVaultJSON(ctx context.Context, base, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+endpoint, nil)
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
		return nil, errors.New("vault response exceeds 8 MiB")
	}
	return body, nil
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

type DesktopStatus struct {
	Mode      string `json:"mode"`
	Companion string `json:"companion,omitempty"`
	// Owner is "app" for a companion that the app started and "service" for an existing one.
	Owner     string `json:"owner,omitempty"`
	Vault     string `json:"vault,omitempty"`
	Writable  bool   `json:"writable"`
	Reason    string `json:"reason,omitempty"`
	Notice    string `json:"notice,omitempty"`
	Test      bool   `json:"test,omitempty"`
	CanChoose bool   `json:"canChoose,omitempty"`
	ReadOnly  bool   `json:"readOnly,omitempty"` // the -read-only flag
	Chosen    bool   `json:"chosen,omitempty"`   // the user chose read-only and can enable editing
}

func (v *BookmarkView) Status() DesktopStatus {
	_, err := v.writable() // first, because it can find that a service stopped
	s := v.session()
	status := DesktopStatus{
		Companion: s.base, Owner: s.owner, Vault: s.vault, Reason: s.reason, Notice: s.notice,
		Test: s.test, CanChoose: v.CanChooseVault(), ReadOnly: v.readOnly, Chosen: s.chosen,
	}
	status.Writable = err == nil
	switch {
	case status.Writable:
		status.Mode = "companion-managed"
	case v.portable != nil:
		status.Mode = "portable"
	case s.tokenErr != nil:
		status.Mode = "companion-token-error"
		status.Reason = "The desktop token file is missing or not private."
	default:
		status.Mode = "companion-read-only"
	}
	if !status.Writable && s.token != "" {
		status.Reason = err.Error()
	}
	if status.Reason == "" && !status.Writable && v.portable == nil {
		status.Reason = "This session has no desktop token."
	}
	if v.readOnly {
		status.Reason = forcedReadOnly
	}
	return status
}

func (v *BookmarkView) CanManage() bool { return !v.readOnly && v.session().token != "" }

func (v *BookmarkView) Move(ctx context.Context, action, path, revision string) error {
	s, err := v.writable()
	if err != nil {
		return err
	}
	if action != "trash" && action != "restore" {
		return errors.New("unknown bookmark action")
	}
	body, err := json.Marshal(map[string]string{"vault": s.vault, "path": path, "revision": revision})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/v1/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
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

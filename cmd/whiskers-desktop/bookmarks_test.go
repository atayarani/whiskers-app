package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestBookmarkView(t *testing.T) {
	const fixture = "/whiskers-test"
	for _, tc := range []struct {
		name      string
		response  string
		redirect  bool
		wantError bool
	}{
		{"test vault", `{"vault":"/whiskers-test","bookmarks":[{"kind":"filed"},{"kind":"inbox"}]}`, false, false},
		{"wrong vault", `{"vault":"/whiskers","bookmarks":[]}`, false, true},
		{"redirect", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/bookmarks.json" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if tc.redirect {
					http.Redirect(w, r, "/unexpected", http.StatusFound)
					return
				}
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			got, err := newBookmarkView(server.URL, fixture, "").List(t.Context())
			if tc.wantError {
				if err == nil || got != nil {
					t.Fatalf("expected refusal, got %s, %v", got, err)
				}
			} else if err != nil || string(got) != tc.response {
				t.Fatalf("unexpected response: %s, %v", got, err)
			}
		})
	}
}

func TestEditBookmarkConflict(t *testing.T) {
	const fixture = "/whiskers-test"
	token := strings.Repeat("12", 32)
	rev := strings.Repeat("a", 64)
	title := "Draft"
	changes := vault.BookmarkChanges{Title: &title}

	for _, tc := range []struct {
		name      string
		status    int
		conflict  string
		body      string
		wantStale bool
		wantError bool
	}{
		{"saved", http.StatusOK, "", "null", false, false},
		{"stale reload", http.StatusConflict, "bookmark-changed", "changed", true, false},
		{"validation conflict", http.StatusConflict, "", "this URL is already in the vault", false, true},
		{"bad request", http.StatusBadRequest, "", "invalid description", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPatch || r.URL.Path != "/v1/desktop/edit" || r.Header.Get("Authorization") != "Bearer "+token {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if tc.conflict != "" {
					w.Header().Set("X-Whiskers-Conflict", tc.conflict)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			view := newBookmarkView(server.URL, fixture, token)
			stale, err := view.EditBookmark(t.Context(), "guides/demo.md", rev, changes)
			if stale != tc.wantStale || (err != nil) != tc.wantError {
				t.Fatalf("got stale=%v err=%v, want stale=%v err=%v", stale, err, tc.wantStale, tc.wantError)
			}
		})
	}

	readOnly := newBookmarkView("http://127.0.0.1:1", fixture, "")
	if stale, err := readOnly.EditBookmark(t.Context(), "guides/demo.md", rev, changes); stale || err == nil {
		t.Fatalf("expected read-only refusal, got stale=%v err=%v", stale, err)
	}
}

func TestBookmarkViewStatus(t *testing.T) {
	token := strings.Repeat("ab", 32)
	readOnly := newBookmarkView("http://127.0.0.1:9876", "/vaults/live", "")
	if got := readOnly.Status(); got != (DesktopStatus{Mode: "companion-read-only", Companion: "http://127.0.0.1:9876", Vault: "/vaults/live", Reason: "This session has no desktop token."}) {
		t.Fatalf("read-only status: %+v", got)
	}
	readOnly.session().tokenErr = errors.New("not private")
	if got := readOnly.Status(); got.Mode != "companion-token-error" || got.Writable || readOnly.CanFileCapture() {
		t.Fatalf("unusable token status: %+v", got)
	}
	managedLive := newBookmarkView("http://127.0.0.1:9876", "/vaults/live", token)
	if got := managedLive.Status(); got != (DesktopStatus{Mode: "companion-managed", Companion: "http://127.0.0.1:9876", Vault: "/vaults/live", Writable: true}) {
		t.Fatalf("managed live status: %+v", got)
	}
	managed := newBookmarkView("http://127.0.0.1:9877", "/vaults/demo", token)
	got := managed.Status()
	if got != (DesktopStatus{Mode: "companion-managed", Companion: "http://127.0.0.1:9877", Vault: "/vaults/demo", Writable: true}) {
		t.Fatalf("managed status: %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), token) {
		t.Fatalf("status JSON leaked token or failed: %s (%v)", raw, err)
	}
}

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopReviewAuthorization(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n", "guides/README.md": "# Guides\nBoundary.\n", "tags.yaml": "tags: [{name: atlas}]\n",
		"guides/item.md": "---\nurl: https://fixture.example/\nneeds_review: true\nproposed_tags: [atlas]\n---\n<!-- /llm-managed -->\nPrivate note.\n",
	}
	for name, content := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	const origin = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	desktop, capture := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	body := `{"vault":` + strconvQuote(v.Name()) + `,"path":"guides/item.md","revision":"` + vault.Revision([]byte(files["guides/item.md"])) + `","decision":{"action":"accept-tags","tags":["atlas"],"registry_revision":"` + vault.Revision([]byte(files["tags.yaml"])) + `"}}`
	call := func(test bool, method, token, source, payload string, want int) string {
		t.Helper()
		selected := v
		if !test {
			selected = &companionVault{Vault: v.Vault}
		}
		h := bookmarksHandler(selected, host, capture, origin, desktop)
		req := httptest.NewRequest(method, "http://"+host+"/v1/desktop/review?vault="+url.QueryEscape(v.Name()), strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if source != "" {
			req.Header.Set("Origin", source)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d want %d: %s", method, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	call(true, http.MethodGet, "", "", "", 401)
	call(true, http.MethodPost, capture, "", body, 401)
	call(true, http.MethodGet, desktop, origin, "", 403)
	call(false, http.MethodPost, desktop, "", body, 404)
	queue := call(true, http.MethodGet, desktop, "", "", 200)
	if strings.Contains(queue, "Private note") || !strings.Contains(queue, "atlas") {
		t.Fatalf("bad queue: %s", queue)
	}
	for name, content := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(raw) != content {
			t.Fatalf("queue changed %s: %v", name, err)
		}
	}
	call(true, http.MethodPost, desktop, "", body, 200)
	call(true, http.MethodPost, desktop, "", body, 409)
	for _, name := range []string{"AGENTS.md", "_inbox/CONTEXT.md", "guides/README.md", "tags.yaml"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(raw) != files[name] {
			t.Fatalf("changed %s: %v", name, err)
		}
	}
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

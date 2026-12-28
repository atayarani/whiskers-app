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

func TestDesktopEnrichAuthorizationAndWrites(t *testing.T) {
	dir := t.TempDir()
	const privateTail = "<!-- /llm-managed -->\nPrivate enrich note.\n"
	files := map[string]string{
		"AGENTS.md":                 testMarker + "\n",
		"_inbox/CONTEXT.md":         "# Inbox\n",
		"tags.yaml":                 "tags: [{name: atlas, description: Maps, aliases: [maps]}]\n",
		"domain_rules.yaml":         "rules:\n  - domain: docs.example\n    collection: guides\n    tags: [maps]\n",
		"web_search_allowlist.yaml": "- docs.example\n",
		"guides/README.md":          "# Guides\nReference guides.\n",
		"guides/existing.md":        "---\nurl: https://docs.example/dup\ntitle: Existing\ntags: [atlas]\n---\nFiled.\n<!-- /llm-managed -->\n",
		"_inbox/01-item.md":         "---\nurl: https://docs.example/item\ntitle: Capture Title\ncaptured: 2026-12-27T10:00:00Z\nsource: bookmarklet\ncustom: keep\nweb_search: false\n---\n" + privateTail,
		"_inbox/02-fail.md":         "---\nurl: https://docs.example/fail\ntitle: Fail Title\ncaptured: 2026-12-27T10:01:00Z\nsource: cli\n---\n" + privateTail,
		"_inbox/03-dup.md":          "---\nurl: https://docs.example/dup\ntitle: Dup\ncaptured: 2026-12-27T10:02:00Z\nsource: cli\n---\n",
		"_failed/fetch/04-old.md":   "---\nurl: https://docs.example/retry\ntitle: Old Fail\ncaptured: 2026-12-27T09:00:00Z\nsource: cli\n---\n\n## Fetch failed (2026-12-27T09:05:00Z)\n\nHTTP 503\n",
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
	call := func(test bool, method, rawQuery, token, source, payload string, want int) string {
		t.Helper()
		selected := v
		if !test {
			selected = &companionVault{Vault: v.Vault}
		}
		h := bookmarksHandler(selected, host, capture, origin, desktop)
		req := httptest.NewRequest(method, "http://"+host+"/v1/desktop/enrich"+rawQuery, strings.NewReader(payload))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if source != "" {
			req.Header.Set("Origin", source)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, rawQuery, w.Code, want, w.Body)
		}
		return w.Body.String()
	}

	vaultQuery := "?vault=" + url.QueryEscape(v.Name())
	// Authorization and live-mode gates.
	call(true, http.MethodGet, vaultQuery, "", "", "", 401)
	call(true, http.MethodGet, vaultQuery, capture, "", "", 401)
	call(true, http.MethodGet, vaultQuery, desktop, origin, "", 403)
	call(false, http.MethodGet, vaultQuery, desktop, "", "", 404)
	call(true, http.MethodGet, "?vault=/wrong", desktop, "", "", 409)
	call(true, http.MethodDelete, vaultQuery, desktop, "", "", 405)

	// GET queue without failed returns only inbox items and never exposes private notes.
	body := call(true, http.MethodGet, vaultQuery, desktop, "", "", 200)
	if strings.Contains(body, "Private enrich note.") {
		t.Fatalf("queue exposed private notes: %s", body)
	}
	var queue vault.EnrichQueue
	if err := json.Unmarshal([]byte(body), &queue); err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 3 || len(queue.Vocab.DomainRules) != 1 || queue.Items[0].SearchConsent.Allowed {
		t.Fatalf("unexpected inbox queue: %+v", queue)
	}

	// GET queue with failed=true explicitly includes _failed/fetch/.
	bodyWithFailed := call(true, http.MethodGet, vaultQuery+"&failed=true", desktop, "", "", 200)
	var queueWithFailed vault.EnrichQueue
	if err := json.Unmarshal([]byte(bodyWithFailed), &queueWithFailed); err != nil {
		t.Fatal(err)
	}
	if len(queueWithFailed.Items) != 4 || queueWithFailed.Items[3].SourceQueue != "failed" || queueWithFailed.Items[3].FailureCount != 1 {
		t.Fatalf("unexpected queue with failed: %+v", queueWithFailed.Items)
	}

	// Verify GET did not mutate the vault.
	for name, content := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(raw) != content {
			t.Fatalf("GET changed %s: %v", name, err)
		}
	}

	// POST file capture.
	postJSON := func(apply vault.EnrichApply) string {
		b, err := json.Marshal(map[string]any{"vault": v.Name(), "apply": apply})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	fileApply := vault.EnrichApply{
		Path:             "_inbox/01-item.md",
		Revision:         queue.Items[0].Revision,
		RegistryRevision: queue.RegistryRevision,
		Action:           "file",
		Collection:       "guides",
		Title:            "Enriched Item",
		Description:      "Extracted description.",
		Tags:             []string{"atlas"},
	}
	// Capture token and live mode rejected on POST.
	call(true, http.MethodPost, "", capture, "", postJSON(fileApply), 401)
	call(false, http.MethodPost, "", desktop, "", postJSON(fileApply), 404)
	// Valid POST files capture and rejects immediate stale replay.
	resBody := call(true, http.MethodPost, "", desktop, "", postJSON(fileApply), 200)
	var res vault.EnrichApplyResult
	if err := json.Unmarshal([]byte(resBody), &res); err != nil || res.Status != "filed" || res.Path != "guides/enriched-item.md" {
		t.Fatalf("unexpected file response: %s (%v)", resBody, err)
	}
	call(true, http.MethodPost, "", desktop, "", postJSON(fileApply), 409)
	filedRaw, err := os.ReadFile(filepath.Join(dir, res.Path))
	if err != nil || !strings.Contains(string(filedRaw), "custom: keep") || !strings.Contains(string(filedRaw), "web_search: false") || !strings.HasSuffix(string(filedRaw), privateTail) {
		t.Fatalf("filed record lost metadata or private notes:\n%s (%v)", filedRaw, err)
	}

	// POST fail moves capture to _failed/fetch/ preserving private notes.
	failRes := call(true, http.MethodPost, "", desktop, "", postJSON(vault.EnrichApply{
		Path:          "_inbox/02-fail.md",
		Revision:      queue.Items[1].Revision,
		Action:        "fail",
		FailureReason: "HTTP 503",
	}), 200)
	if !strings.Contains(failRes, `"_failed/fetch/02-fail.md"`) {
		t.Fatalf("unexpected fail response: %s", failRes)
	}
	failedRaw, err := os.ReadFile(filepath.Join(dir, "_failed/fetch/02-fail.md"))
	if err != nil || !strings.Contains(string(failedRaw), "## Fetch failed (") || !strings.HasSuffix(string(failedRaw), privateTail) {
		t.Fatalf("failed record lost notes:\n%s (%v)", failedRaw, err)
	}

	// POST duplicate moves inbox capture reversibly to _trash/.
	dupRes := call(true, http.MethodPost, "", desktop, "", postJSON(vault.EnrichApply{
		Path:     "_inbox/03-dup.md",
		Revision: queue.Items[2].Revision,
		Action:   "duplicate",
	}), 200)
	if !strings.Contains(dupRes, `"_trash/03-dup.md"`) {
		t.Fatalf("unexpected duplicate response: %s", dupRes)
	}
	if _, err := os.Stat(filepath.Join(dir, "_trash/03-dup.md")); err != nil {
		t.Fatalf("duplicate not in _trash/: %v", err)
	}

	// Vocabulary files untouched.
	for _, untouched := range []string{"tags.yaml", "domain_rules.yaml", "web_search_allowlist.yaml", "guides/README.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, untouched))
		if err != nil || string(raw) != files[untouched] {
			t.Fatalf("mutated %s", untouched)
		}
	}
}

package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadOnlyCompanion(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"AGENTS.md":               testMarker + "\n",
		"guides/nested/README.md": "# Guides\n\nSample references.\n",
		"guides/nested/guide.md":  "---\nurl: https://docs.example/guide\ntitle: \"Guide: a sample\"\ntags: [reference]\n---\nManaged blurb.\n\n<!-- /llm-managed -->\nPrivate notes.\n",
		"_inbox/capture.md":       "---\nurl: https://docs.example/pending\ntitle: Pending\nsource: bookmarklet\n---",
		"_inbox/CONTEXT.md":       "# Inbox docs\n",
		"_archive/README.md":      "# Not a collection\n",
	}
	write := func(dir, name, value string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range files {
		write(dir, name, value)
	}
	other := t.TempDir()
	write(other, "AGENTS.md", "# Bookmarks Vault — not a test fixture\n")
	write(other, "_inbox/outside.md", files["_inbox/capture.md"])
	if vault, err := openTestVault(other); err == nil {
		vault.Close()
		t.Fatal("accepted a vault without the test marker")
	}
	if err := os.Symlink(filepath.Join(other, "_inbox/outside.md"), filepath.Join(dir, "_inbox/linked.md")); err != nil {
		t.Fatal(err)
	}
	vault, err := openTestVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

	const host = "127.0.0.1:12345"
	handler := bookmarksHandler(vault, host, "", "", "")
	request := func(method, address, endpoint string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, "http://"+address+endpoint, nil))
		return rec
	}
	rec := request(http.MethodGet, host, "/bookmarks.json")
	var data snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &data); rec.Code != 200 || err != nil {
		t.Fatalf("list returned %d: %v", rec.Code, err)
	}
	if len(data.Bookmarks) != 2 || data.Totals["filed"] != 1 || data.Totals["inbox"] != 1 || data.Totals["collections"] != 1 {
		t.Fatalf("unexpected payload: %+v", data)
	}
	filed, inbox := data.Bookmarks[0], data.Bookmarks[1]
	if filed.Title != "Guide: a sample" || filed.Blurb != "Managed blurb." || filed.Collection != "guides/nested" || len(filed.Tags) != 1 || filed.Tags[0] != "reference" || inbox.Status != "pending" || inbox.Tags == nil {
		t.Fatalf("unexpected records: %+v", data.Bookmarks)
	}
	for _, tc := range []struct {
		method, address, endpoint string
		status                    int
	}{
		{http.MethodPost, host, "/bookmarks.json", 405},
		{http.MethodGet, host, "/add", 404},
		{http.MethodPost, host, "/add", 404},
		{http.MethodPost, host, "/v1/captures", 404},
		{http.MethodGet, "other.example", "/bookmarks.json", 403},
	} {
		if got := request(tc.method, tc.address, tc.endpoint).Code; got != tc.status {
			t.Errorf("%s %s%s: got %d, want %d", tc.method, tc.address, tc.endpoint, got, tc.status)
		}
	}
}

func TestCapture(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(testMarker+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
		t.Fatal(err)
	}
	vault, err := openTestVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

	const host = "127.0.0.1:12345"
	token := strings.Repeat("a1", 32)
	const origin = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	handler := bookmarksHandler(vault, host, token, origin, "")
	request := func(body, auth, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/v1/captures", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", auth)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	count := func(want int) {
		t.Helper()
		files, err := fs.ReadDir(vault.FS(), "_inbox")
		if err != nil || len(files) != want {
			t.Fatalf("expected %d inbox files: %v, %v", want, files, err)
		}
	}
	const body = `{"url":"https://docs.example/new?keep=1#ref","title":"YAML: \"quoted\"\nexample"}`
	for _, tt := range []struct {
		body, auth, origin string
		status             int
	}{
		{body, "", "", 401},
		{body, "Bearer " + strings.Repeat("b1", 32), "", 401},
		{body, "Bearer " + token, "https://other.example", 403},
		{body, "Bearer " + token, "chrome-extension://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 403},
		{body, "", origin, 401},
		{`{"url":"file:///tmp/local.md"}`, "Bearer " + token, "", 400},
		{body + `{}`, "Bearer " + token, "", 400},
		{`{"url":"https://docs.example","title":"` + strings.Repeat("x", 8192) + `"}`, "Bearer " + token, "", 400},
	} {
		if got := request(tt.body, tt.auth, tt.origin).Code; got != tt.status {
			t.Fatalf("got HTTP %d, want %d", got, tt.status)
		}
	}
	count(0)

	// Simultaneous requests for the same URL must publish only one file.
	responses := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() { responses <- request(body, "Bearer "+token, "") }()
	}
	seen := map[int]captureResult{}
	for i := 0; i < 2; i++ {
		response := <-responses
		var data captureResult
		if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
			t.Fatalf("HTTP %d: %s", response.Code, response.Body)
		}
		seen[response.Code] = data
	}
	if seen[201].Status != "saved" || seen[200].Status != "duplicate" || seen[201].Path != seen[200].Path {
		t.Fatalf("unexpected capture results: %+v", seen)
	}
	count(1)
	data, err := vault.list()
	if err != nil || len(data.Bookmarks) != 1 {
		t.Fatalf("could not read saved capture: %+v, %v", data.Bookmarks, err)
	}
	b := data.Bookmarks[0]
	if b.Source != "cli" || b.Title != `YAML: "quoted" example` || b.URL != "https://docs.example/new?keep=1#ref" || b.Captured == "" || b.Kind != "inbox" {
		t.Fatalf("unexpected inbox record: %+v", b)
	}
	browserResponse := request(`{"url":"https://docs.example/browser"}`, "Bearer "+token, origin)
	if browserResponse.Code != 201 {
		t.Fatalf("extension capture: HTTP %d, %s", browserResponse.Code, browserResponse.Body)
	}
	count(2)
	data, err = vault.list()
	if err != nil || len(data.Bookmarks) != 2 {
		t.Fatalf("browser record not readable: %+v, %v", data.Bookmarks, err)
	}
	for _, b := range data.Bookmarks {
		if b.URL == "https://docs.example/browser" && b.Source != "bookmarklet" {
			t.Fatalf("unexpected source: %+v", b)
		}
	}
}

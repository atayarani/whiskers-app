package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopBookmarkEdit(t *testing.T) {
	const name = "docs/record.md"
	const before = "---\r\nurl: https://docs.example/old\r\ntitle: Before\r\ntags: [legacy]\r\nstatus: broken\r\ncustom: {mode: keep} # retained\r\n---\r\nOld description\r\n<!-- /llm-managed -->\r\nPrivate old  \r\nNo final newline"
	const private = "Private replacement  \nSecond line"
	dir := t.TempDir()
	put := func(name, content string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("AGENTS.md", testMarker+"\n")
	put("_inbox/other.md", "---\nurl: https://docs.example/other\n---\n")
	put("docs/README.md", "# Docs\n")
	put(name, before)
	put("tags.yaml", "tags: [{name: reference}]\n")
	put("live/AGENTS.md", liveMarker+"\n")
	put("live/_inbox/CONTEXT.md", "# Inbox\n")
	open := func(test, live string) *companionVault {
		t.Helper()
		v, err := openConfiguredVault(test, live)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { v.Close() })
		return v
	}
	v := open(dir, "")
	live := open("", filepath.Join(dir, "live"))
	const host = "127.0.0.1:12345"
	const route = "/v1/desktop/edit"
	desktopToken, captureToken := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, captureToken, "chrome-extension://fixture", desktopToken)
	var conflictKind string
	call := func(handler http.Handler, method, path, token, origin string, input any, want int) []byte {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: HTTP %d, want %d: %s", path, w.Code, want, w.Body)
		}
		conflictKind = w.Header().Get("X-Whiskers-Conflict")
		return w.Body.Bytes()
	}
	preview := func(name, revision string) string {
		query := url.Values{"vault": {v.Name()}, "path": {name}, "revision": {revision}}
		return route + "?" + query.Encode()
	}
	originalRevision := vault.Revision([]byte(before))
	initial := preview(name, originalRevision)
	call(bookmarksHandler(live, host, captureToken, "", ""), "GET", initial, desktopToken, "", nil, 404)
	call(bookmarksHandler(live, host, captureToken, "", desktopToken), "GET", initial, desktopToken, "", nil, 409)
	call(bookmarksHandler(v, host, captureToken, "", ""), "GET", initial, desktopToken, "", nil, 404)
	call(h, "GET", initial, captureToken, "", nil, 401)
	call(h, "GET", initial, desktopToken, "chrome-extension://fixture", nil, 403)
	call(h, "GET", preview("../other.md", originalRevision), desktopToken, "", nil, 400)
	inbox, err := v.ReadFile("_inbox/other.md")
	if err != nil {
		t.Fatal(err)
	}
	call(h, "GET", preview("_inbox/other.md", vault.Revision(inbox)), desktopToken, "", nil, 409)
	var draft vault.EditableBookmark
	if err := json.Unmarshal(call(h, "GET", initial, desktopToken, "", nil, 200), &draft); err != nil ||
		draft.Title != "Before" || draft.Description != "Old description" || draft.Notes != "Private old  \nNo final newline" || !slices.Equal(draft.AvailableTags, []string{"reference"}) {
		t.Fatalf("unexpected edit preview: %+v, %v", draft, err)
	}
	changes := map[string]any{"title": "Title: Edited", "url": "https://docs.example/updated", "description": "New description\nSecond paragraph", "tags": []string{"legacy", "reference"}, "notes": private}
	input := map[string]any{"vault": v.Name(), "path": name, "revision": originalRevision, "changes": changes}
	call(h, "PATCH", route, captureToken, "", input, 401)
	call(h, "PATCH", route, desktopToken, "chrome-extension://fixture", input, 403)
	input["vault"] = v.Name() + "/wrong"
	call(h, "PATCH", route, desktopToken, "", input, 409)
	input["vault"] = v.Name()
	for field, value := range map[string]any{"url": "https://docs.example/other", "description": "<!-- /llm-managed -->", "tags": []string{"not-registered"}} {
		old := changes[field]
		changes[field] = value
		want := http.StatusConflict
		if field == "description" {
			want = http.StatusBadRequest
		}
		call(h, "PATCH", route, desktopToken, "", input, want)
		if conflictKind != "" {
			t.Fatalf("validation error for %s incorrectly requires a reload", field)
		}
		changes[field] = old
	}
	updatedOutside := before + "\r\nExternal edit"
	put(name, updatedOutside)
	call(h, "GET", initial, desktopToken, "", nil, 409)
	call(h, "PATCH", route, desktopToken, "", input, 409)
	if conflictKind != "bookmark-changed" {
		t.Fatal("stale save did not signal a reload")
	}
	read := func() []byte {
		t.Helper()
		raw, err := v.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if string(read()) != updatedOutside {
		t.Fatal("a rejected edit changed the record")
	}
	input["revision"] = vault.Revision([]byte(updatedOutside))
	if response := bytes.TrimSpace(call(h, "PATCH", route, desktopToken, "", input, 200)); string(response) != "null" {
		t.Fatalf("edit returned data: %s", response)
	}
	updated := read()
	if !bytes.Contains(updated, []byte("custom: {mode: keep} # retained\r\n")) || !bytes.HasSuffix(updated, []byte("<!-- /llm-managed -->\r\nPrivate replacement  \r\nSecond line")) {
		t.Fatalf("edit did not preserve metadata and write private notes: %q", updated)
	}
	public := call(h, "GET", "/bookmarks.json", "", "", nil, 200)
	captured := call(h, "POST", "/v1/captures", captureToken, "chrome-extension://fixture", map[string]string{"url": "https://docs.example/updated", "title": "example"}, 200)
	if bytes.Contains(public, []byte("Private")) || bytes.Contains(captured, []byte("Private")) || !bytes.Contains(captured, []byte("duplicate")) {
		t.Fatal("public responses exposed notes or did not deduplicate the new URL")
	}
	var snapshot vault.Snapshot
	if err := json.Unmarshal(public, &snapshot); err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(snapshot.Bookmarks, func(b vault.Bookmark) bool { return b.Path == name })
	if idx < 0 {
		t.Fatal("edited bookmark is missing")
	}
	b := snapshot.Bookmarks[idx]
	if b.URL != "https://docs.example/updated" || b.Title != "Title: Edited" || b.Blurb != "New description\nSecond paragraph" || b.Status != "broken" || !slices.Equal(b.Tags, []string{"legacy", "reference"}) || b.Revision != vault.Revision(updated) {
		t.Fatalf("incorrect public bookmark after edit: %+v", b)
	}
	if err := json.Unmarshal(call(h, "GET", preview(name, b.Revision), desktopToken, "", nil, 200), &draft); err != nil || draft.Notes != private {
		t.Fatalf("private notes did not reload: %+v, %v", draft, err)
	}
	input["revision"] = b.Revision
	input["changes"] = map[string]string{"title": "Title only"}
	call(h, "PATCH", route, desktopToken, "", input, 200)
	if !bytes.Equal(bytes.SplitN(read(), []byte("<!-- /llm-managed -->"), 2)[1], bytes.SplitN(updated, []byte("<!-- /llm-managed -->"), 2)[1]) {
		t.Fatal("title edit changed the private notes bytes")
	}
}

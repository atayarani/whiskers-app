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

func TestDesktopCollectionManagement(t *testing.T) {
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
	const oldReadme = "# Heading\r\n\r\nOriginal boundary.\r\n\r\n# More\r\nKeep the rest  "
	const childReadme = "# Independent child\n\nChild boundary.\n"
	const bookmark = "---\nurl: https://example.test/child\ncustom: keep\n---\nDescription.\n<!-- /llm-managed -->\nPrivate bytes  "
	put("AGENTS.md", testMarker+"\n")
	put("_inbox/CONTEXT.md", "# Inbox\n")
	put("parent/README.md", oldReadme)
	put("parent/child/README.md", childReadme)
	put("parent/child/bookmark.md", bookmark)
	put("_live/AGENTS.md", liveMarker+"\n")
	put("_live/_inbox/CONTEXT.md", "# Inbox\n")
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("parent", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	live, err := openConfiguredVault("", filepath.Join(dir, "_live"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	const host = "127.0.0.1:12345"
	const route = "/v1/desktop/collection"
	management, capture := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, capture, "chrome-extension://fixture", management)
	call := func(handler http.Handler, method, endpoint, token, origin string, input any, status int) []byte {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+endpoint, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, endpoint, w.Code, status, w.Body)
		}
		return w.Body.Bytes()
	}
	preview := func(name string) vault.CollectionPreview {
		t.Helper()
		query := url.Values{"vault": {v.Name()}, "path": {name}}
		var p vault.CollectionPreview
		if err := json.Unmarshal(call(h, "GET", route+"?"+query.Encode(), management, "", nil, 200), &p); err != nil || len(p.Revision) != 64 {
			t.Fatalf("bad preview: %+v (%v)", p, err)
		}
		return p
	}
	input := map[string]string{"vault": v.Name(), "action": "create", "path": ".", "name": "new-collection", "boundary": "New boundary."}
	post := func(status int) []byte {
		t.Helper()
		return call(h, "POST", route, management, "", input, status)
	}
	assertFile := func(name, content string) {
		t.Helper()
		raw, err := v.ReadFile(name)
		if err != nil || string(raw) != content {
			t.Fatalf("unexpected bytes at %s: %q (%v)", name, raw, err)
		}
	}
	call(bookmarksHandler(live, host, capture, "", ""), "POST", route, management, "", input, 404)
	call(bookmarksHandler(live, host, capture, "", management), "POST", route, management, "", map[string]string{"vault": live.Name(), "action": "create", "path": ".", "name": "live-collection", "boundary": "Live boundary."}, 201)
	call(h, "POST", route, capture, "", input, 401)
	call(h, "POST", route, management, "chrome-extension://fixture", input, 403)
	for _, name := range []string{"../outside", "_trash", "outputs"} {
		input["name"] = name
		post(400)
	}
	input["name"] = "new-collection"
	input["boundary"] = "# Heading"
	post(400)
	input["boundary"] = "New boundary."
	input["path"] = "alias"
	post(409)
	input["path"] = "."
	post(201)
	post(409)
	assertFile("new-collection/README.md", "# new-collection\n\nNew boundary.\n")
	input["path"], input["name"] = "parent", "new-child"
	post(201)
	assertFile("parent/new-child/README.md", "# new-child\n\nNew boundary.\n")
	p := preview("parent")
	if p.Boundary != "Original boundary." || !slices.Equal(p.Children, []string{"parent/child", "parent/new-child"}) {
		t.Fatalf("incorrect preview: %+v", p)
	}
	input["action"], input["revision"], input["boundary"] = "boundary", p.Revision, "Updated boundary."
	post(200)
	wantReadme := strings.Replace(oldReadme, "Original boundary.", "Updated boundary.", 1)
	assertFile("parent/README.md", wantReadme)
	post(409)
	input["action"], input["name"], input["revision"] = "rename", "renamed", preview("parent").Revision
	put("parent/child/descendant/README.md", "# New independent descendant\n")
	post(409)
	input["revision"], input["name"] = preview("parent").Revision, "empty"
	post(409)
	if stat, err := v.Stat("empty"); err != nil || !stat.IsDir() {
		t.Fatalf("collision changed existing directory: %v", err)
	}
	input["name"] = "renamed"
	if err := v.Trash("parent/child/bookmark.md", vault.Revision([]byte(bookmark))); err != nil {
		t.Fatal(err)
	}
	if response := post(409); !bytes.Contains(response, []byte("restore bookmarks")) {
		t.Fatalf("rename did not report the dependent Trash record: %s", response)
	}
	trashed, err := v.ReadFile("_trash/bookmark.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Restore("_trash/bookmark.md", vault.Revision(trashed)); err != nil {
		t.Fatal(err)
	}
	post(200)
	if _, err := v.Lstat("parent"); !os.IsNotExist(err) {
		t.Fatalf("old parent still exists: %v", err)
	}
	assertFile("renamed/README.md", wantReadme)
	assertFile("renamed/child/README.md", childReadme)
	assertFile("renamed/child/bookmark.md", bookmark)
	assertFile("renamed/child/descendant/README.md", "# New independent descendant\n")
	p = preview("renamed/child")
	if p.Boundary != "Child boundary." || !slices.Equal(p.Children, []string{"renamed/child/descendant"}) {
		t.Fatalf("child did not remain independent: %+v", p)
	}
}

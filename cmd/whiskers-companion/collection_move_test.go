package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopCollectionMove(t *testing.T) {
	const source = "guides/example.md"
	const target = "references/nested"
	const destination = target + "/example.md"
	const trash = "_trash/example.md"
	const original = "---\r\nurl: https://docs.example/example\r\ntitle: Example\r\ntags: [reference]\r\ncustom: {keep: 'verbatim'} # comment\r\n---\r\nPublic.\r\n<!-- /llm-managed -->\r\nPrivate notes  \r\nNo final newline"
	const changed = original + "\r\nExternal edit"
	const route = "/v1/desktop/move"
	dir := t.TempDir()
	put := func(name, contents string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("AGENTS.md", testMarker+"\n")
	put("guides/README.md", "# Guides\n")
	put("references/README.md", "# References\n")
	put(target+"/README.md", "# Nested references\n")
	put("ordinary/CONTEXT.md", "Not a collection\n")
	put("_inbox/capture.md", original)
	put(source, original)
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	liveDir := filepath.Join(dir, "_live")
	put("_live/AGENTS.md", liveMarker+"\n")
	put("_live/_inbox/CONTEXT.md", "# Inbox\n")
	live, err := openConfiguredVault("", liveDir)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if err := os.Symlink("references", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1:12345"
	captureToken, desktopToken := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, captureToken, "chrome-extension://fixture", desktopToken)
	call := func(h http.Handler, endpoint string, input any, token, origin string, want int) {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://"+host+endpoint, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: HTTP %d, want %d: %s", endpoint, w.Code, want, w.Body)
		}
	}
	assertRecord := func(name, contents string) {
		t.Helper()
		got, err := v.ReadFile(name)
		if err != nil || string(got) != contents {
			t.Fatalf("unexpected record at %s: %q (%v)", name, got, err)
		}
	}
	assertMissing := func(name string) {
		t.Helper()
		if _, err := v.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("expected no file at %s: %v", name, err)
		}
	}
	input := map[string]string{"vault": v.Name(), "path": source, "revision": vault.Revision([]byte(original)), "collection": target}
	call(bookmarksHandler(live, host, captureToken, "", ""), route, input, desktopToken, "", 404)
	call(bookmarksHandler(live, host, captureToken, "", desktopToken), route, input, desktopToken, "", 409)
	call(bookmarksHandler(v, host, captureToken, "", ""), route, input, desktopToken, "", 404)
	call(h, route, input, captureToken, "", 401)
	call(h, route, input, desktopToken, "chrome-extension://fixture", 403)
	input["vault"] = v.Name() + "/wrong"
	call(h, route, input, desktopToken, "", 409)
	input["vault"] = v.Name()
	input["path"] = "../example.md"
	call(h, route, input, desktopToken, "", 400)
	input["path"] = "_inbox/capture.md"
	call(h, route, input, desktopToken, "", 409)
	input["path"] = source
	for _, collection := range []string{"guides", "_inbox", "ordinary", "missing", "alias/nested"} {
		input["collection"] = collection
		call(h, route, input, desktopToken, "", 409)
	}
	input["collection"] = "../outside"
	call(h, route, input, desktopToken, "", 400)
	input["collection"] = target
	put(source, changed)
	call(h, route, input, desktopToken, "", 409)
	assertRecord(source, changed)
	assertMissing(destination)
	input["revision"] = vault.Revision([]byte(changed))
	put(destination, "Collision at the same filename\n")
	call(h, route, input, desktopToken, "", 409)
	assertRecord(source, changed)
	assertRecord(destination, "Collision at the same filename\n")
	if err := v.Remove(destination); err != nil {
		t.Fatal(err)
	}
	call(h, route, input, desktopToken, "", 204)
	assertMissing(source)
	assertRecord(destination, changed)
	call(h, route, input, desktopToken, "", 409)
	call(h, "/v1/trash", moveRequest{v.Name(), destination, input["revision"]}, desktopToken, "", 204)
	assertMissing(destination)
	trashed, err := v.ReadFile(trash)
	if err != nil || !bytes.Contains(trashed, []byte("trashed_from: \""+target+"\"\r\n")) {
		t.Fatalf("Trash did not record the new collection: %q (%v)", trashed, err)
	}
	call(h, "/v1/restore", moveRequest{v.Name(), trash, vault.Revision(trashed)}, desktopToken, "", 204)
	assertMissing(trash)
	assertMissing(source)
	assertRecord(destination, changed)
}

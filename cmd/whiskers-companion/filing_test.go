package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	vaultcore "github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopCaptureAndFiling(t *testing.T) {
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
	const collection = "guides/nested"
	put("AGENTS.md", testMarker+"\n")
	put("_inbox/CONTEXT.md", "# Inbox\n")
	put(collection+"/README.md", "# Nested\n")
	put("_archive/README.md", "# Archive\n")
	put("tags.yaml", "tags: [{name: reference, aliases: [ref]}, {name: unused}]\n")
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	desktopToken, captureToken := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	handler := bookmarksHandler(v, host, captureToken, "", desktopToken)
	call := func(h http.Handler, method, route, token, origin string, input any, want int, result any) {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+route, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: HTTP %d, want %d: %s", route, w.Code, want, w.Body)
		}
		if result != nil {
			if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
	}
	capture := map[string]string{"vault": v.Name(), "url": "https://docs.example/desktop", "title": "Desktop example"}
	const captures = "/v1/desktop/captures"
	const filing = "/v1/desktop/filing"
	optionsRoute := "/v1/desktop/filing-options?vault=" + url.QueryEscape(v.Name())
	put("live/AGENTS.md", liveMarker+"\n")
	put("live/_inbox/CONTEXT.md", "# Inbox\n")
	live, err := openConfiguredVault("", filepath.Join(dir, "live"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	liveHandler := bookmarksHandler(live, host, captureToken, "", desktopToken)
	call(bookmarksHandler(live, host, captureToken, "", ""), "POST", captures, desktopToken, "", capture, 404, nil)
	call(liveHandler, "POST", captures, desktopToken, "", capture, 409, nil)
	liveCapture := map[string]string{"vault": live.Name(), "url": "https://docs.example/live-desktop", "title": "Live example"}
	call(liveHandler, "POST", captures, desktopToken, "", liveCapture, 201, nil)
	call(liveHandler, "GET", "/v1/desktop/filing-options?vault="+url.QueryEscape(live.Name()), desktopToken, "", nil, 200, nil)
	call(handler, "POST", captures, captureToken, "", capture, 401, nil)
	call(handler, "POST", captures, desktopToken, "https://docs.example", capture, 403, nil)
	call(bookmarksHandler(v, host, "", "", ""), "POST", captures, desktopToken, "", capture, 404, nil)
	capture["vault"] = dir + "/wrong"
	call(handler, "POST", captures, desktopToken, "", capture, 409, nil)
	capture["vault"] = v.Name()
	var first, duplicate vaultcore.CaptureResult
	call(handler, "POST", captures, desktopToken, "", capture, 201, &first)
	call(handler, "POST", captures, desktopToken, "", capture, 200, &duplicate)
	if first.Status != "saved" || duplicate.Status != "duplicate" || first.Path != duplicate.Path || path.Dir(first.Path) != "_inbox" {
		t.Fatalf("unexpected capture results: %+v, %+v", first, duplicate)
	}
	var options vaultcore.FilingOptions
	call(handler, "GET", optionsRoute, captureToken, "", nil, 401, nil)
	call(handler, "GET", optionsRoute, desktopToken, "", nil, 200, &options)
	if !slices.Equal(options.Collections, []string{collection}) || !slices.Equal(options.Tags, []string{"reference", "unused"}) {
		t.Fatalf("unexpected filing options: %+v", options)
	}
	raw, err := v.ReadFile(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"vault": v.Name(), "path": first.Path, "revision": vaultcore.Revision(raw), "collection": collection, "tags": []string{"reference"}}
	const notes = "Synthetic private notes  \nNo final newline"
	put(first.Path, string(raw)+notes)
	call(handler, "POST", filing, desktopToken, "", input, 409, nil)
	input["revision"] = vaultcore.Revision(append(raw, notes...))
	input["collection"] = "_archive"
	call(handler, "POST", filing, desktopToken, "", input, 409, nil)
	input["collection"] = collection
	input["tags"] = []string{"ref"}
	call(handler, "POST", filing, desktopToken, "", input, 409, nil)
	input["tags"] = []string{"reference", "reference"}
	call(handler, "POST", filing, captureToken, "", input, 401, nil)
	call(handler, "POST", filing, desktopToken, "https://docs.example", input, 403, nil)
	const collision = collection + "/desktop-example.md"
	const existing = "---\nurl: https://docs.example/other\n---\n"
	put(collision, existing)
	var filed vaultcore.CaptureResult
	call(handler, "POST", filing, desktopToken, "", input, 200, &filed)
	if filed.Status != "filed" || path.Dir(filed.Path) != collection || filed.Path == collision {
		t.Fatalf("unexpected filing result: %+v", filed)
	}
	if _, err := v.Lstat(first.Path); !os.IsNotExist(err) {
		t.Fatalf("capture still present after filing: %v", err)
	}
	if content, err := v.ReadFile(filed.Path); err != nil || !bytes.HasSuffix(content, []byte("<!-- /llm-managed -->\n"+notes)) {
		t.Fatalf("filing did not preserve the private notes: %v\n%s", err, content)
	}
	if got, err := v.ReadFile(collision); err != nil || string(got) != existing {
		t.Fatalf("filing replaced a collision: %v", err)
	}
	data, err := v.List()
	if err != nil || data.Totals["inbox"] != 0 || data.Totals["filed"] != 2 {
		t.Fatalf("unexpected final snapshot: %+v (%v)", data, err)
	}
	idx := slices.IndexFunc(data.Bookmarks, func(b vaultcore.Bookmark) bool { return b.Path == filed.Path })
	if idx < 0 || data.Bookmarks[idx].Blurb != "" || !slices.Equal(data.Bookmarks[idx].Tags, []string{"reference"}) {
		t.Fatalf("filed bookmark exposed notes or had wrong tags: %+v", data.Bookmarks)
	}
	if files, err := fs.ReadDir(v.FS(), "_inbox"); err != nil || len(files) != 1 || files[0].Name() != "CONTEXT.md" {
		t.Fatalf("unexpected inbox files: %v (%v)", files, err)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUndo(t *testing.T) {
	root := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	record := func(slug string) string {
		return "---\nurl: https://example.test/" + slug + "\ntitle: " + slug + "\ntags: [cli]\nunknown: kept\n---\n<!-- /llm-managed -->\nPrivate  "
	}
	put("AGENTS.md", testMarker+"\n")
	put("_inbox/CONTEXT.md", "# Inbox\n")
	put("tags.yaml", "# Tags\ntags:\n  - name: cli\n    description: Terminal\n    aliases: []\n\n  - name: web\n    description: Web\n    aliases: []\n")
	put("guides/README.md", "# Guides\nGuides.\n")
	put("guides/one.md", record("one"))
	put("guides/two.md", record("two"))
	put("notes/README.md", "# Notes\nNotes.\n")
	failure := func(slug string) string {
		return "---\nurl: https://example.test/" + slug + "\nimported_tags: [cli, web]\n---\n\n## Fetch failed (2026-05-19T01:43:25-07:00)\n\nHTTP 404\n"
	}
	put("_failed/fetch/a.md", failure("a"))
	put("_failed/fetch/b.md", failure("b"))
	// Every file and directory, so that a leftover directory fails the comparison too.
	inventory := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		if err := fs.WalkDir(os.DirFS(root), ".", func(p string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				out[p+"/"] = ""
				return err
			}
			body, err := os.ReadFile(filepath.Join(root, p))
			out[p] = string(body)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	v, err := openConfiguredVault(root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	token := strings.Repeat("12", 32)
	h := bookmarksHandler(v, host, strings.Repeat("34", 32), "chrome-extension://fixture", token)
	vaultQuery := url.Values{"vault": {v.Name()}}.Encode()
	call := func(method, path, auth, batch string, input any, status int) map[string]any {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+auth)
		if batch != "" {
			r.Header.Set("X-Whiskers-Batch", batch)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), status)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	latest := func() map[string]any {
		t.Helper()
		return call(http.MethodGet, "/v1/desktop/undo?"+vaultQuery, token, "", nil, http.StatusOK)
	}
	undo := func(status int) {
		t.Helper()
		call(http.MethodPost, "/v1/desktop/undo", token, "", map[string]string{"vault": v.Name(), "id": latest()["id"].(string)}, status)
	}
	revision := func(path string) string {
		t.Helper()
		data, err := v.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range data.Bookmarks {
			if b.Path == path {
				return b.Revision
			}
		}
		t.Fatalf("no bookmark %s", path)
		return ""
	}
	edit := func(path, title, batch string) {
		t.Helper()
		call(http.MethodPatch, "/v1/desktop/edit", token, batch, map[string]any{
			"vault": v.Name(), "path": path, "revision": revision(path), "changes": map[string]any{"title": title},
		}, http.StatusOK)
	}
	original := inventory()
	restored := func(step string) {
		t.Helper()
		if got := inventory(); !maps.Equal(got, original) {
			t.Fatalf("%s: vault differs after undo: %v", step, got)
		}
		if latest()["id"] != "" {
			t.Fatalf("%s: history not empty: %v", step, latest())
		}
	}
	restored("start")

	edit("guides/one.md", "Changed", "")
	if got := latest(); got["label"] != "edit" || got["files"] != 1.0 {
		t.Fatalf("status %v", got)
	}
	call(http.MethodPost, "/v1/desktop/undo", strings.Repeat("34", 32), "", map[string]string{}, http.StatusUnauthorized)
	call(http.MethodPost, "/v1/desktop/undo", token, "", map[string]string{"vault": v.Name(), "id": "old"}, http.StatusConflict)
	undo(http.StatusOK)
	restored("edit")

	// Two requests in one batch are one step.
	edit("guides/one.md", "First", "run")
	edit("guides/two.md", "Second", "run")
	if got := latest(); got["files"] != 2.0 {
		t.Fatalf("batch status %v", got)
	}
	undo(http.StatusOK)
	restored("batch")

	// The label of a batch with different changes does not name only the last one.
	edit("guides/one.md", "First", "mixed")
	call(http.MethodPost, "/v1/trash", token, "mixed", map[string]any{"vault": v.Name(), "path": "guides/two.md", "revision": revision("guides/two.md")}, http.StatusNoContent)
	if got := latest(); got["label"] != "group of changes" || got["files"] != 3.0 {
		t.Fatalf("mixed batch status %v", got)
	}
	undo(http.StatusOK)
	restored("mixed batch")

	// A bulk rename changes the registry and every record.
	preview := call(http.MethodGet, "/v1/desktop/tags?"+vaultQuery+"&action=rename&name=cli&target=shell", token, "", nil, http.StatusOK)
	call(http.MethodPost, "/v1/desktop/tags", token, "", map[string]any{"vault": v.Name(), "action": "apply", "confirmation": preview["confirmation"]}, http.StatusOK)
	if got := latest(); got["files"] != 3.0 {
		t.Fatalf("rename status %v", got)
	}
	undo(http.StatusOK)
	restored("tag rename")

	// A merge moves records and removes a collection.
	merge := call(http.MethodGet, "/v1/desktop/collection-merge?"+vaultQuery+"&from=guides&to=notes", token, "", nil, http.StatusOK)
	call(http.MethodPost, "/v1/desktop/collection-merge", token, "", map[string]any{"vault": v.Name(), "confirmation": merge["confirmation"]}, http.StatusOK)
	if _, err := os.Stat(filepath.Join(root, "guides")); !os.IsNotExist(err) {
		t.Fatalf("merge left the source: %v", err)
	}
	undo(http.StatusOK)
	restored("merge")

	// A new record in a new inbox is removed again.
	call(http.MethodPost, "/v1/desktop/captures", token, "", map[string]any{"vault": v.Name(), "url": "https://example.test/new", "title": "New"}, http.StatusCreated)
	undo(http.StatusOK)
	restored("capture")

	// Undo removes a folder that the change created, with its parents.
	call(http.MethodPost, "/v1/desktop/collection", token, "", map[string]any{"vault": v.Name(), "path": ".", "action": "create", "name": "places", "boundary": "Places."}, http.StatusCreated)
	undo(http.StatusOK)
	restored("new collection")

	// Trash and its new directory.
	call(http.MethodPost, "/v1/trash", token, "", map[string]any{"vault": v.Name(), "path": "guides/one.md", "revision": revision("guides/one.md")}, http.StatusNoContent)
	undo(http.StatusOK)
	restored("trash")

	// One run files a failed capture by hand, with a tag left out, and moves another one to Trash.
	queue, err := v.EnrichQueue(true)
	if err != nil {
		t.Fatal(err)
	}
	for i, apply := range []map[string]any{
		{"action": "file", "registry_revision": queue.RegistryRevision, "collection": "guides", "title": "By hand", "tags": []string{"cli"}, "confirmed": true},
		{"action": "trash"},
	} {
		apply["path"], apply["revision"] = queue.Items[i].Path, queue.Items[i].Revision
		if out := call(http.MethodPost, "/v1/desktop/enrich", token, "triage", map[string]any{"vault": v.Name(), "apply": apply}, http.StatusOK); out["needs_review"] != nil {
			t.Fatalf("a confirmed filing was flagged: %v", out)
		}
	}
	if left := inventory(); left["_failed/fetch/a.md"] != "" || left["_failed/fetch/b.md"] != "" || left["_trash/b.md"] == "" {
		t.Fatalf("triage did not move both captures: %v", left)
	}
	undo(http.StatusOK)
	restored("failed captures")

	// A later edit by another program is never overwritten.
	edit("guides/one.md", "Mine", "")
	edit("guides/two.md", "Also mine", "run2")
	put("guides/two.md", record("two")+"edited elsewhere")
	external := inventory()
	undo(http.StatusConflict)
	if !maps.Equal(inventory(), external) {
		t.Fatal("a refused undo changed the vault")
	}

	// A Chrome capture is not an undoable desktop change.
	before := latest()["id"]
	r := httptest.NewRequest(http.MethodPost, "http://"+host+"/v1/captures", strings.NewReader(`{"url":"https://example.test/chrome","title":"Chrome"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "chrome-extension://fixture")
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("34", 32))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusCreated || latest()["id"] != before {
		t.Fatalf("chrome capture: %d %s", w.Code, w.Body.String())
	}
}

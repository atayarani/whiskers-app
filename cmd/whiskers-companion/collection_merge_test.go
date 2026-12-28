package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopCollectionMergePreview(t *testing.T) {
	root := t.TempDir()
	const source, target = "field-guides", "reference"
	record := func(slug, header string) string {
		return "---\nurl: https://example.test/" + slug + "\n" + header + "---\n<!-- /llm-managed -->\nPrivate fixture notes"
	}
	files := map[string]string{
		"AGENTS.md":                       testMarker,
		"_inbox/CONTEXT.md":               "# Inbox",
		"_inbox/hint.md":                  record("hint", "imported_collection: '📚 Field Guides'\n"),
		"_inbox/child.md":                 record("child-hint", "imported_collection: field-guides/maps\n"),
		"_trash/old.md":                   record("trash", "proposed_collection: {name: field-guides}\n"),
		"_broken/check.md":                record("broken", "proposed_collection: {name: field-guides}\n"),
		"field-guides/README.md":          "# Field guides\n\nSource boundary.",
		"field-guides/atlas.md":           record("atlas", "proposed_collection:\n  name: field-guides\n  description: Old boundary\n"),
		"field-guides/directory.md":       record("directory", "title: Legacy: Title\n"),
		"field-guides/notes.md":           record("notes", ""),
		"field-guides/scratch.txt":        "not a bookmark",
		"field-guides/bad.md":             "---\nurl: [\n---\n",
		"field-guides/maps/README.md":     "# Maps\n\nIndependent boundary.",
		"field-guides/maps/kept.md":       record("maps", "proposed_collection: {name: field-guides}\n"),
		"reference/README.md":             "# Reference\n\nDestination boundary.",
		"reference/atlas.md":              record("other-atlas", ""),
		"reference/directory.md/keep.txt": "do not overwrite the directory",
		"reference/proposal.md":           record("proposal", "proposed_collection: {name: field-guides/maps}\n"),
	}
	for name, text := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inventory := func() map[string]string {
		t.Helper()
		result := map[string]string{}
		if err := fs.WalkDir(os.DirFS(root), ".", func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				result[p+"/"] = ""
				return nil
			}
			body, err := os.ReadFile(filepath.Join(root, p))
			result[p] = string(body)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := inventory()
	v, err := openConfiguredVault(root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	management, capture := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, capture, "chrome-extension://fixture", management)
	request := func(method, identity, from, to, token, origin string, status int) []byte {
		t.Helper()
		q := url.Values{"vault": {identity}, "from": {from}, "to": {to}}
		r := httptest.NewRequest(method, "http://"+host+"/v1/desktop/collection-merge?"+q.Encode(), nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, r.URL, w.Code, status, w.Body)
		}
		return w.Body.Bytes()
	}
	request("DELETE", v.Name(), source, target, management, "", http.StatusMethodNotAllowed)
	request("GET", v.Name(), source, target, capture, "", http.StatusUnauthorized)
	request("GET", v.Name(), source, target, management, "chrome-extension://fixture", http.StatusForbidden)
	request("GET", "wrong vault", source, target, management, "", http.StatusConflict)
	request("GET", v.Name(), "../outside", target, management, "", http.StatusBadRequest)
	request("GET", v.Name(), source, source, management, "", http.StatusBadRequest)
	request("GET", v.Name(), source, "_inbox", management, "", http.StatusConflict)
	preview := func(from string) vault.CollectionMergePreview {
		t.Helper()
		body := request("GET", v.Name(), from, target, management, "", http.StatusOK)
		if bytes.Contains(body, []byte("Private fixture notes")) {
			t.Fatal("preview exposed private notes")
		}
		var p vault.CollectionMergePreview
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	want := vault.CollectionMergePreview{
		Moves: []vault.CollectionMergeMove{
			{From: "field-guides/atlas.md", To: "reference/atlas.md", Collision: true},
			{From: "field-guides/directory.md", To: "reference/directory.md", Collision: true},
			{From: "field-guides/notes.md", To: "reference/notes.md"},
		},
		InboxHints: []vault.CollectionMergeReference{{Path: "_inbox/hint.md", Value: "📚 Field Guides"}},
		Proposals: []vault.CollectionMergeReference{
			{Path: "field-guides/atlas.md", Value: source},
			{Path: "field-guides/maps/kept.md", Value: source},
			{Path: "_broken/check.md", Value: source},
		},
		Excluded: []string{"field-guides/bad.md", "field-guides/maps/", "field-guides/scratch.txt"},
		Blocked:  []vault.BulkFailure{}, SkippedPaths: []string{"field-guides/bad.md"},
	}
	if got := preview(source); !reflect.DeepEqual(got, want) {
		t.Fatalf("preview: %+v\nwant: %+v", got, want)
	}
	child := preview("field-guides/maps")
	if len(child.Moves) != 1 || child.Moves[0].From != "field-guides/maps/kept.md" ||
		!reflect.DeepEqual(child.InboxHints, []vault.CollectionMergeReference{{Path: "_inbox/child.md", Value: "field-guides/maps"}}) ||
		!reflect.DeepEqual(child.Proposals, []vault.CollectionMergeReference{{Path: "reference/proposal.md", Value: "field-guides/maps"}}) {
		t.Fatalf("nested preview: %+v", child)
	}
	if !reflect.DeepEqual(inventory(), before) {
		t.Fatal("collection preview changed the vault")
	}

	// Test confirmed collection merge apply, stale rejection, collision safety, and child preservation.
	postMerge := func(token, origin, payload string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/v1/desktop/collection-merge", strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("POST collection-merge: HTTP %d, want %d: %s", w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}
	previewWithConfirm := func(from string) mergePreview {
		t.Helper()
		body := request("GET", v.Name(), from, target, management, "", http.StatusOK)
		var mp mergePreview
		if err := json.Unmarshal(body, &mp); err != nil || mp.Confirmation == "" {
			t.Fatalf("missing confirmation: %s (%v)", body, err)
		}
		return mp
	}
	confirmBody := func(id string) string {
		b, _ := json.Marshal(map[string]string{"vault": v.Name(), "confirmation": id})
		return string(b)
	}

	// Reject unauthenticated, capture token, browser origin, unknown confirmation.
	postMerge(capture, "", confirmBody("bogus"), http.StatusUnauthorized)
	postMerge(management, "chrome-extension://fixture", confirmBody("bogus"), http.StatusForbidden)
	postMerge(management, "", confirmBody("bogus"), http.StatusConflict)

	// Stale preview rejected without writing when a file changes between preview and apply.
	stale := previewWithConfirm(source)
	if err := os.WriteFile(filepath.Join(root, "field-guides/notes.md"), []byte(files["field-guides/notes.md"]+"\nextra"), 0600); err != nil {
		t.Fatal(err)
	}
	postMerge(management, "", confirmBody(stale.Confirmation), http.StatusConflict)
	if _, err := os.Stat(filepath.Join(root, "reference/notes.md")); !os.IsNotExist(err) {
		t.Fatal("stale merge moved files")
	}

	// Fresh preview and confirmed apply.
	fresh := previewWithConfirm(source)
	var applied vault.CollectionMergeResult
	if err := json.Unmarshal(postMerge(management, "", confirmBody(fresh.Confirmation), http.StatusOK), &applied); err != nil {
		t.Fatal(err)
	}
	// Replay of consumed confirmation must fail.
	postMerge(management, "", confirmBody(fresh.Confirmation), http.StatusConflict)

	if len(applied.Moved) != 3 || len(applied.UpdatedHints) != 1 || len(applied.UpdatedProps) != 3 || applied.SourceRemoved || len(applied.Failures) != 0 {
		t.Fatalf("unexpected merge apply result: %+v", applied)
	}
	// Existing colliding files/directories in reference/ must be untouched.
	if got, _ := os.ReadFile(filepath.Join(root, "reference/atlas.md")); string(got) != files["reference/atlas.md"] {
		t.Fatal("existing reference/atlas.md overwritten")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "reference/directory.md/keep.txt")); string(got) != files["reference/directory.md/keep.txt"] {
		t.Fatal("existing reference/directory.md overwritten")
	}
	// Excluded child collection and files remain intact.
	if got, _ := os.ReadFile(filepath.Join(root, "field-guides/maps/README.md")); string(got) != files["field-guides/maps/README.md"] {
		t.Fatal("child collection README changed")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "field-guides/scratch.txt")); string(got) != files["field-guides/scratch.txt"] {
		t.Fatal("excluded scratch.txt changed")
	}
	// Inbox hint and proposals rewritten while preserving private notes and proposal description.
	if got, _ := os.ReadFile(filepath.Join(root, "_inbox/hint.md")); !strings.Contains(string(got), "imported_collection: reference") || !strings.HasSuffix(string(got), "Private fixture notes") {
		t.Fatalf("bad rewritten inbox hint:\n%s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "field-guides/maps/kept.md")); !strings.Contains(string(got), "name: reference") || !strings.HasSuffix(string(got), "Private fixture notes") {
		t.Fatalf("bad rewritten child proposal:\n%s", got)
	}
	// Moved colliding atlas.md also had its proposed_collection updated at its new path.
	atlasDest := ""
	for _, m := range applied.Moved {
		if m.From == "field-guides/atlas.md" {
			atlasDest = m.To
		}
	}
	if atlasDest == "" || atlasDest == "reference/atlas.md" {
		t.Fatalf("expected hash-suffixed atlas destination, got %q", atlasDest)
	}
	if got, _ := os.ReadFile(filepath.Join(root, atlasDest)); !strings.Contains(string(got), "name: reference") || !strings.Contains(string(got), "description: Old boundary") || !strings.HasSuffix(string(got), "Private fixture notes") {
		t.Fatalf("bad moved atlas proposal (%s):\n%s", atlasDest, got)
	}

	// Clean leaf merge (field-guides/maps -> reference) removes the now-empty source collection.
	leafPreview := previewWithConfirm("field-guides/maps")
	var leafApplied vault.CollectionMergeResult
	if err := json.Unmarshal(postMerge(management, "", confirmBody(leafPreview.Confirmation), http.StatusOK), &leafApplied); err != nil {
		t.Fatal(err)
	}
	if !leafApplied.SourceRemoved || len(leafApplied.Moved) != 1 || len(leafApplied.Failures) != 0 {
		t.Fatalf("expected clean leaf removal, got: %+v", leafApplied)
	}
	if _, err := os.Stat(filepath.Join(root, "field-guides/maps")); !os.IsNotExist(err) {
		t.Fatalf("empty merged leaf collection still exists: %v", err)
	}
}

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
	request("POST", v.Name(), source, target, management, "", http.StatusMethodNotAllowed)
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
}

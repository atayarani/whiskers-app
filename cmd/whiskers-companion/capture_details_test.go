package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestCaptureDetails(t *testing.T) {
	root := t.TempDir()
	const notes = "Private fixture notes.\n---\nTrailing space  "
	for file, data := range map[string]string{
		"AGENTS.md":             testMarker,
		"_inbox/CONTEXT.md":     "# Inbox\n",
		"guides/maps/README.md": "# Maps\n\nSynthetic boundary\n",
		"_broken/CONTEXT.md":    "# Broken\n",
		"tags.yaml":             "tags:\n  - name: atlas\n    aliases: [legacy-label]\n  - name: travel\n",
	} {
		name := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := openConfiguredVault(root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	const origin = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	capture, desktop := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, capture, origin, desktop)
	request := func(method, route, token, requestOrigin string, body any, want int) []byte {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+route, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", requestOrigin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, route, w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}
	const route = "/v1/captures"
	const options = route + "/options"
	request("GET", options, "", origin, nil, 401)
	request("GET", options, desktop, origin, nil, 401)
	request("GET", options, capture, "https://example.test", nil, 403)
	request("POST", options, capture, origin, nil, 405)
	request("GET", "/v1/desktop/filing-options", capture, origin, nil, 403)
	request("GET", "/v1/desktop/filing-options", capture, "", nil, 401)
	request("GET", "/bookmarks.json", capture, origin, nil, 403)
	payload := request("GET", options, capture, origin, nil, 200)
	var fields map[string][]string
	if err := json.Unmarshal(payload, &fields); err != nil || !reflect.DeepEqual(fields, map[string][]string{"collections": {"guides/maps"}, "tags": {"atlas", "travel"}}) {
		t.Fatalf("unexpected capture options: %s (%v)", payload, err)
	}
	input := vault.CaptureInput{
		URL: "https://example.test/synthetic", Title: "Custom title", Collection: "guides/maps",
		Tags: []string{"travel", "atlas", "travel"}, Notes: notes,
	}
	invalid := input
	invalid.Collection = "_broken"
	request("POST", route, capture, origin, invalid, 409)
	invalid.Collection = "guides/maps"
	invalid.Tags = []string{"legacy-label"}
	request("POST", route, capture, origin, invalid, 409)
	invalid.Tags = nil
	invalid.Notes = strings.Repeat("é", 2049)
	request("POST", route, capture, origin, invalid, 400)
	invalid.Notes = "invalid\x00notes"
	request("POST", route, capture, origin, invalid, 400)
	data, err := v.List()
	if err != nil || len(data.Bookmarks) != 0 {
		t.Fatalf("invalid details wrote a capture: %+v (%v)", data.Bookmarks, err)
	}
	var saved vault.CaptureResult
	payload = request("POST", route, capture, origin, input, 201)
	if err := json.Unmarshal(payload, &saved); err != nil || saved.Status != "saved" || !strings.HasPrefix(saved.Path, "_inbox/") || bytes.Contains(payload, []byte("Private fixture notes")) {
		t.Fatalf("unexpected save response: %s (%v)", payload, err)
	}
	raw, err := v.ReadFile(saved.Path)
	if err != nil || !bytes.Contains(raw, []byte("imported_tags: [travel, atlas]\n")) || !bytes.HasSuffix(raw, []byte("<!-- /llm-managed -->\n"+notes)) {
		t.Fatalf("unexpected record: %q (%v)", raw, err)
	}
	input.Title, input.Notes = "Replacement", "Do not save"
	var duplicate vault.CaptureResult
	if err := json.Unmarshal(request("POST", route, capture, origin, input, 200), &duplicate); err != nil || duplicate.Status != "duplicate" || duplicate.Path != saved.Path {
		t.Fatalf("unexpected duplicate: %+v (%v)", duplicate, err)
	}
	if disk, err := v.ReadFile(saved.Path); err != nil || !bytes.Equal(disk, raw) {
		t.Fatalf("duplicate changed the saved record: %v", err)
	}
	data, err = v.List()
	if err != nil || len(data.Bookmarks) != 1 {
		t.Fatalf("snapshot: %+v (%v)", data, err)
	}
	b := data.Bookmarks[0]
	if b.Kind != "inbox" || b.Title != "Custom title" || b.ImportedCollection != "guides/maps" || !reflect.DeepEqual([]string(b.Tags), []string{"travel", "atlas"}) {
		t.Fatalf("unexpected inbox fields: %+v", b)
	}
	for _, route := range []string{options, "/bookmarks.json"} {
		if body := request("GET", route, capture, "", nil, 200); bytes.Contains(body, []byte("Private fixture notes")) {
			t.Fatalf("%s exposed private notes: %s", route, body)
		}
	}
	filed, err := v.FileCapture(saved.Path, b.Revision, "guides/maps", []string{"atlas"})
	if err != nil {
		t.Fatal(err)
	}
	if disk, err := v.ReadFile(filed); err != nil || !bytes.HasSuffix(disk, []byte("<!-- /llm-managed -->\n"+notes)) {
		t.Fatalf("filing changed private notes: %q (%v)", disk, err)
	}
}

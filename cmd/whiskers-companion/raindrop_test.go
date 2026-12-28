package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
	"gopkg.in/yaml.v3"
)

func TestDesktopRaindropQueue(t *testing.T) {
	dir := t.TempDir()
	put := func(name, body string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("AGENTS.md", testMarker+"\n")
	put("_inbox/CONTEXT.md", "# Inbox\n")
	put("guides/README.md", "# Guides\nReference works.\n")
	put("guides/existing.md", "---\nurl: https://example.test/filed\n---\n")
	put("_trash/existing.md", "---\nurl: https://example.test/trashed\n---\n")
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	const origin = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	desktopToken, captureToken := strings.Repeat("a1", 32), strings.Repeat("a2", 32)
	h := bookmarksHandler(v, host, captureToken, origin, desktopToken)
	call := func(handler http.Handler, vaultName, token, browserOrigin string, request vault.RaindropPlan, code int) []vault.RaindropQueueResult {
		t.Helper()
		data, err := json.Marshal(struct {
			Vault string `json:"vault"`
			vault.RaindropPlan
		}{vaultName, request})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/v1/desktop/raindrop", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", browserOrigin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("HTTP %d, want %d: %s", w.Code, code, w.Body)
		}
		var result []vault.RaindropQueueResult
		if code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	assertStatuses := func(got []vault.RaindropQueueResult, want ...string) {
		t.Helper()
		var statuses []string
		for _, row := range got {
			statuses = append(statuses, row.Status)
		}
		if !slices.Equal(statuses, want) {
			t.Fatalf("results %+v, want %v", got, want)
		}
	}
	apply := func(batch vault.RaindropPlan) []vault.RaindropQueueResult {
		t.Helper()
		return call(h, v.Name(), desktopToken, "", batch, 200)
	}
	const boundary = "Trip maps, excluding reference atlases."
	const collection = "guides/trips"
	additions := vault.RaindropPlan{Additions: []vault.RaindropMapping{
		{Kind: "tag", Action: "new", Target: "climbing", Detail: "Climbing routes and reports."},
		{Kind: "collection", Action: "new", Target: collection, Detail: boundary},
	}}
	call(h, v.Name(), captureToken, origin, additions, 403)
	call(h, v.Name(), captureToken, "", additions, 401)
	call(h, v.Name()+"-wrong", desktopToken, "", additions, 409)
	call(bookmarksHandler(v, host, captureToken, origin, ""), v.Name(), desktopToken, "", additions, 404)
	call(h, v.Name(), desktopToken, "", vault.RaindropPlan{Rows: make([]vault.RaindropRow, vault.MaxRaindropBatch+1)}, 400)
	if _, err := v.Lstat("tags.yaml"); !os.IsNotExist(err) {
		t.Fatalf("a rejected request changed the registry: %v", err)
	}
	assertStatuses(apply(additions), "saved", "saved")
	assertStatuses(apply(additions), "duplicate", "duplicate")
	changed := vault.RaindropPlan{Additions: slices.Clone(additions.Additions)}
	changed.Additions[1].Detail = "Different boundary."
	assertStatuses(apply(changed), "duplicate", "failed")
	readme, err := v.ReadFile(collection + "/README.md")
	if err != nil || string(readme) != "# trips\n\n"+boundary+"\n" {
		t.Fatalf("unexpected collection boundary: %s (%v)", readme, err)
	}

	const day = "2023-11-14T22:13:20Z"
	const goodURL = "https://example.test/one?x=1#north"
	const blockedURL = "https://example.test/two"
	first := vault.RaindropRow{URL: goodURL, Title: "First bookmark", Status: "new", Captured: day, Collection: collection, Tags: []string{"climbing"}}
	blocked := vault.RaindropRow{URL: blockedURL, Status: "new", Captured: day, Collection: collection}
	batch := vault.RaindropPlan{Rows: []vault.RaindropRow{first, blocked, first,
		{URL: "https://example.test/filed", Status: "new"}, {URL: "https://example.test/trashed", Status: "new"},
		{URL: "https://example.test/not-approved", Status: "skipped"},
	}}
	digest := sha1.Sum([]byte(blockedURL))
	var collisions []string
	for i := range 4 {
		name := fmt.Sprintf("_inbox/20231114-221320-%x.md", digest[3*i:3*i+3])
		put(name, fmt.Sprintf("---\nurl: https://example.test/collision/%d\n---\n", i))
		collisions = append(collisions, name)
	}
	result := apply(batch)
	assertStatuses(result, "saved", "failed", "duplicate", "duplicate", "duplicate", "failed")
	if !strings.Contains(result[1].Error, "filename collision") {
		t.Fatalf("missing row failure: %+v", result[1])
	}
	for i, name := range collisions {
		data, err := v.ReadFile(name)
		if err != nil || string(data) != fmt.Sprintf("---\nurl: https://example.test/collision/%d\n---\n", i) {
			t.Fatalf("collision overwritten: %q %v", data, err)
		}
		if err := v.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	firstDigest := sha1.Sum([]byte(goodURL))
	name := fmt.Sprintf("_inbox/20231114-221320-%x.md", firstDigest[:3])
	raw, err := v.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		URL, Title, Source, Captured string
		Collection                   string   `yaml:"imported_collection"`
		Tags                         []string `yaml:"imported_tags"`
	}
	if err := yaml.Unmarshal(raw, &header); err != nil || header.URL != goodURL || header.Title != first.Title || header.Source != "import" || header.Captured != day || header.Collection != collection || !slices.Equal(header.Tags, []string{"climbing"}) {
		t.Fatalf("incorrect queue frontmatter: %+v %v\n%s", header, err, raw)
	}
	assertStatuses(apply(batch), "duplicate", "saved", "duplicate", "duplicate", "duplicate", "failed")
	assertStatuses(apply(batch), "duplicate", "duplicate", "duplicate", "duplicate", "duplicate", "failed")
	if got, err := v.ReadFile(name); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("retry changed the first bookmark: %v", err)
	}
	files, err := fs.ReadDir(v.FS(), "_inbox")
	if err != nil || len(files) != 3 {
		t.Fatalf("expected two bookmarks and CONTEXT.md: %v %v", files, err)
	}
	files, err = fs.ReadDir(v.FS(), collection)
	if err != nil || len(files) != 1 || files[0].Name() != "README.md" {
		t.Fatalf("import unexpectedly filed or enriched a bookmark: %v %v", files, err)
	}
}

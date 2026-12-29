package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestVaultHealth(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"AGENTS.md":               testMarker + "\n",
		"tags.yaml":               "tags: [{name: map-sets, aliases: [maps]}, {name: mapsets}, {name: novel}, {name: atlas}, {name: atlass}]\n",
		"guides/README.md":        "# Guides\nGuide boundary.\n",
		"guides/first.md":         "---\nurl: https://EXAMPLE.test/atlas?id=1#north\ntitle: First atlas\ntags: [maps, atlas]\nneeds_review: true\n---\n<!-- /llm-managed -->\nPrivate fixture text.\n",
		"guides/broken.md":        "---\nurl: https://example.test/offline\nstatus: broken\nneeds_review: true\n---\n",
		"guides/nested/README.md": "# Nested\nReference boundary.\n",
		"guides/nested/second.md": "---\nurl: https://example.test/atlas/?id=1#south\n---\nManaged description.\n",
		"guides/nested/query.md":  "---\nurl: https://example.test/atlas?id=2#north\n---\nA separate page.\n",
		"empty/README.md":         "# Empty\nEmpty boundary.\n",
		"empty/unreadable.md":     "---\nurl: [\n---\n",
		"_inbox/CONTEXT.md":       "# Inbox\n",
		"_inbox/pending.md":       "---\nurl: https://example.test/atlas?id=1\nimported_tags: [novel]\n---\n",
		"_trash/old.md":           "---\nurl: https://example.test/atlas?id=1\nneeds_review: true\n---\n",
	}
	for name, content := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	const extension = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	token := strings.Repeat("ab", 32)
	h := bookmarksHandler(v, host, token, extension, "")
	call := func(method, address, origin string, code int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+address+"/v1/vault-health", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("HTTP %d, want %d: %s", w.Code, code, w.Body)
		}
		return w.Body.Bytes()
	}
	call(http.MethodPost, host, "", 405)
	call(http.MethodGet, "other.example", "", 403)
	call(http.MethodGet, host, extension, 403)
	body := call(http.MethodGet, host, "", 200)
	if !bytes.Equal(body, call(http.MethodGet, host, "", 200)) || bytes.Contains(body, []byte("Private fixture text.")) {
		t.Fatal("report was not repeatable or exposed private notes")
	}
	var got vault.HealthReport
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	first := vault.HealthBookmark{Path: "guides/first.md", Title: "First atlas"}
	want := vault.HealthReport{
		Vault:               v.Name(),
		Duplicates:          [][]vault.HealthBookmark{{{Path: "_inbox/pending.md"}, first, {Path: "guides/nested/second.md"}}},
		MissingDescriptions: []vault.HealthBookmark{first},
		UnusedTags:          []string{"atlass", "mapsets", "novel"},
		SimilarTags:         [][2]string{{"atlas", "atlass"}, {"map-sets", "mapsets"}},
		SparseCollections:   []vault.Collection{{Name: "empty", Kind: "user", Count: 0}, {Name: "guides", Kind: "user", Count: 1}, {Name: "guides/nested", Kind: "user", Count: 2}},
		PendingReviews:      []vault.HealthBookmark{first},
		Skipped:             1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	gotFiles := map[string]string{}
	if err := fs.WalkDir(v.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := v.ReadFile(name)
		gotFiles[name] = string(raw)
		return err
	}); err != nil || !reflect.DeepEqual(gotFiles, files) {
		t.Fatalf("opening and refreshing changed the fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tags.yaml"), []byte("tags: broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got = vault.HealthReport{}
	if err := json.Unmarshal(call(http.MethodGet, host, "", 200), &got); err != nil || got.TagWarning == "" || len(got.PendingReviews) != 1 || len(got.UnusedTags) != 0 {
		t.Fatalf("invalid tag registry should not hide bookmark findings: %+v (%v)", got, err)
	}
}

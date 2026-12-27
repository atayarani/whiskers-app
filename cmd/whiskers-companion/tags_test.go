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
	"slices"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestDesktopTagManagement(t *testing.T) {
	root := t.TempDir()
	record := func(slug, fields string) string {
		return "---\nurl: https://example.test/" + slug + "\n" + fields + "---\n<!-- /llm-managed -->\nPrivate fixture notes  "
	}
	put := func(name, text string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const registry = "# Controlled tags\nmetadata: {keep: true}\ntags:\n  - name: cli # old name\n    description: Terminal utilities\n    aliases: [shell, 'Command Line']\n    unknown: {nested: keep}\n  - name: tools\n    description: General tools\n    aliases: [utilities, shell]\n  - name: other\n    description: Other subjects\n    aliases: [cli]\n"
	put("AGENTS.md", testMarker)
	put("_inbox/CONTEXT.md", "# Inbox")
	put("_inbox/capture.md", record("inbox", "imported_tags: ['cli', tools, cli]\n"))
	put("guides/README.md", "# Guides")
	put("guides/one.md", record("one", "tags: [cli, tools, cli, other, other]\nproposed_tags:\n  - cli\n  - pending\n"))
	put("guides/two.md", strings.ReplaceAll(record("two", "title: Legacy: Terminal\ntags:\n  - cli\n"), "\n", "\r\n"))
	put("guides/bad.md", "---\nurl: [\n---\n")
	put("_broken/dead.md", record("broken", "tags: [cli]\n"))
	put("_trash/old.md", record("trash", "tags: [cli]\nproposed_tags: [cli]\n"))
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
	v, err := openConfiguredVault(root, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	management, capture := strings.Repeat("12", 32), strings.Repeat("34", 32)
	h := bookmarksHandler(v, host, capture, "chrome-extension://fixture", management)
	catalogQuery := url.Values{"vault": {v.Name()}}.Encode()
	request := func(method, query, token, origin string, input any, status int) []byte {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "http://"+host+"/v1/desktop/tags?"+query, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, r.URL, w.Code, status, w.Body)
		}
		return w.Body.Bytes()
	}
	list := func() vault.TagCatalog {
		t.Helper()
		var c vault.TagCatalog
		if err := json.Unmarshal(request("GET", catalogQuery, management, "", nil, 200), &c); err != nil || len(c.Revision) != 64 {
			t.Fatalf("invalid catalog: %+v (%v)", c, err)
		}
		return c
	}
	add := func(action, name, value, revision string, status int) {
		t.Helper()
		input := map[string]string{"vault": v.Name(), "action": action, "name": name, "value": value, "revision": revision}
		request("POST", "", management, "", input, status)
	}
	preview := func(action, target string, status int) vault.TagPreview {
		t.Helper()
		q := url.Values{"vault": {v.Name()}, "action": {action}, "name": {"cli"}, "target": {target}}
		body := request("GET", q.Encode(), management, "", nil, status)
		var p vault.TagPreview
		if status == http.StatusOK {
			if bytes.Contains(body, []byte("Private fixture notes")) {
				t.Fatal("preview exposed private notes")
			}
			if err := json.Unmarshal(body, &p); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	request("GET", catalogQuery, capture, "", nil, 401)
	request("GET", catalogQuery, management, "chrome-extension://fixture", nil, 403)
	request("GET", "vault=wrong", management, "", nil, 409)
	before := inventory()
	empty := list()
	if len(empty.Tags) != 0 || !reflect.DeepEqual(before, inventory()) {
		t.Fatal("reading a missing registry created a file")
	}
	add("create", "first-tag", "First description", empty.Revision, 201)
	if c := list(); len(c.Tags) != 1 || c.Tags[0].Name != "first-tag" {
		t.Fatalf("missing first tag: %+v", c)
	}
	put("tags.yaml", strings.ReplaceAll(registry, "\n", "\r\n"))
	c := list()
	if c.Skipped != 1 || len(c.Tags) != 3 || c.Tags[0].Name != "cli" || c.Tags[0].Bookmarks != 3 || c.Tags[0].Proposals != 1 || c.Tags[0].Inbox != 1 {
		t.Fatalf("incorrect use counts: %+v", c)
	}
	add("create", "bad tag", "Description", c.Revision, 400)
	add("create", "shell", "Existing alias", c.Revision, 409)
	add("alias", "cli", "Shell", c.Revision, 409)
	add("alias", "cli", "new\nline", c.Revision, 400)
	add("create", "new-tag", "A description", c.Revision, 201)
	add("alias", "new-tag", "New label", c.Revision, 409)
	add("alias", "new-tag", "New label", list().Revision, 201)
	add("merge", "cli", "tools", list().Revision, 400)
	add("rename", "cli", "terminal-tools", list().Revision, 400)
	add("remove", "cli", "", list().Revision, 400)
	afterWrites := inventory()
	raw := afterWrites["tags.yaml"]
	for _, fragment := range []string{"# Controlled tags", "metadata: {keep: true}", "# old name", "unknown: {nested: keep}", "name: new-tag", "description: A description", "New label"} {
		if !strings.Contains(raw, fragment) {
			t.Fatalf("registry missing %q:\n%s", fragment, raw)
		}
	}
	if strings.Contains(strings.ReplaceAll(raw, "\r\n", ""), "\n") {
		t.Fatal("registry lost its CRLF line endings")
	}
	delete(afterWrites, "tags.yaml")
	if !reflect.DeepEqual(before, afterWrites) {
		t.Fatal("tag additions changed non-registry files")
	}
	beforePreview := inventory()
	preview("rename", "shell", 409)
	preview("merge", "not-registered", 409)
	preview("rename", "tools", 409)
	rename := preview("rename", "terminal-tools", 200)
	if len(rename.Registry) != 1 || rename.Registry[0].After.Name != "terminal-tools" || !slices.Equal(rename.Registry[0].Before.Aliases, rename.Registry[0].After.Aliases) || len(rename.References) != 5 || rename.Skipped != 1 {
		t.Fatalf("unexpected rename: %+v", rename)
	}
	merge := preview("merge", "tools", 200)
	if len(merge.Registry) != 2 || merge.Registry[0].After != nil || !slices.Equal(merge.Registry[1].After.Aliases, []string{"utilities", "shell", "cli", "Command Line"}) {
		t.Fatalf("unexpected registry merge: %+v", merge.Registry)
	}
	want := map[string][]string{
		"guides/one.md:tags":              {"tools", "other", "other"},
		"guides/one.md:proposed_tags":     {"tools", "pending"},
		"guides/two.md:tags":              {"tools"},
		"_broken/dead.md:tags":            {"tools"},
		"_inbox/capture.md:imported_tags": {"tools"},
	}
	if len(merge.References) != len(want) {
		t.Fatalf("unexpected reference count: %+v", merge.References)
	}
	for _, change := range merge.References {
		key := change.Path + ":" + change.Field
		if !slices.Contains(change.Before, "cli") || !slices.Equal(change.After, want[key]) {
			t.Fatalf("unexpected merge: %+v", change)
		}
		delete(want, key)
	}
	remove := preview("remove", "", 200)
	if len(remove.Registry) != 2 || remove.Registry[0].After != nil || remove.Registry[1].After.Name != "other" || len(remove.Registry[1].After.Aliases) != 0 {
		t.Fatalf("unexpected registry removal: %+v", remove.Registry)
	}
	for _, change := range remove.References {
		if slices.Contains(change.After, "cli") || (change.Path == "guides/two.md" && (change.After == nil || len(change.After) != 0)) {
			t.Fatalf("unexpected removal: %+v", change)
		}
	}
	if len(remove.References) != 5 || !reflect.DeepEqual(beforePreview, inventory()) {
		t.Fatal("preview missed a reference or changed files")
	}
}

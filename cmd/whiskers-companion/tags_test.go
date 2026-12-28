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

	// Test confirmed bulk tag rename, merge, and remove apply with stale checks and note preservation.
	previewConfirm := func(action, name, target string) tagPreview {
		t.Helper()
		q := url.Values{"vault": {v.Name()}, "action": {action}, "name": {name}, "target": {target}}
		body := request("GET", q.Encode(), management, "", nil, http.StatusOK)
		var tp tagPreview
		if err := json.Unmarshal(body, &tp); err != nil || tp.Confirmation == "" {
			t.Fatalf("missing tag preview confirmation: %s (%v)", body, err)
		}
		return tp
	}
	applyTag := func(confirmation string, want int) vault.TagApplyResult {
		t.Helper()
		body := request("POST", "", management, "", map[string]string{
			"vault": v.Name(), "action": "apply", "confirmation": confirmation,
		}, want)
		var res vault.TagApplyResult
		if want == http.StatusOK {
			if err := json.Unmarshal(body, &res); err != nil {
				t.Fatal(err)
			}
		}
		return res
	}

	// Bogus confirmation rejected without changes.
	applyTag("bogus-token", http.StatusConflict)

	// Stale preview rejected when a referenced bookmark changes between preview and apply.
	staleRename := previewConfirm("rename", "cli", "terminal-tools")
	origBroken, _ := os.ReadFile(filepath.Join(root, "_broken/dead.md"))
	put("_broken/dead.md", string(origBroken)+"\n")
	applyTag(staleRename.Confirmation, http.StatusConflict)
	if got, _ := os.ReadFile(filepath.Join(root, "tags.yaml")); !strings.Contains(string(got), "name: cli") {
		t.Fatal("stale tag apply mutated tags.yaml")
	}

	// A file that cannot be rewritten safely blocks the whole change before any write.
	blockedPlan := previewConfirm("rename", "cli", "terminal-tools")
	if len(blockedPlan.Blocked) != 1 || blockedPlan.Blocked[0].Path != "guides/two.md" {
		t.Fatalf("legacy record not reported as blocked: %+v", blockedPlan.Blocked)
	}
	beforeBlocked := inventory()
	applyTag(blockedPlan.Confirmation, http.StatusConflict)
	if !reflect.DeepEqual(beforeBlocked, inventory()) {
		t.Fatal("a blocked tag change wrote files")
	}
	put("guides/two.md", strings.ReplaceAll(beforeBlocked["guides/two.md"], "title: Legacy: Terminal", "title: 'Legacy: Terminal'"))

	// 1. Confirmed rename: cli -> terminal-tools (preserves comments, unknown fields, and CRLF).
	renamePlan := previewConfirm("rename", "cli", "terminal-tools")
	renameRes := applyTag(renamePlan.Confirmation, http.StatusOK)
	applyTag(renamePlan.Confirmation, http.StatusConflict) // one-time token
	if len(renamePlan.Blocked) != 0 || !renameRes.RegistryUpdated || len(renameRes.UpdatedFiles) != 4 || len(renameRes.Failures) != 0 {
		t.Fatalf("unexpected rename apply result: %+v", renameRes)
	}
	regAfterRename, _ := os.ReadFile(filepath.Join(root, "tags.yaml"))
	for _, wantText := range []string{"# Controlled tags", "metadata: {keep: true}", "name: terminal-tools # old name", "unknown: {nested: keep}"} {
		if !strings.Contains(string(regAfterRename), wantText) {
			t.Fatalf("renamed registry missing %q:\n%s", wantText, regAfterRename)
		}
	}
	if strings.Contains(strings.ReplaceAll(string(regAfterRename), "\r\n", ""), "\n") {
		t.Fatal("renamed registry lost CRLF")
	}
	oneAfterRename, _ := os.ReadFile(filepath.Join(root, "guides/one.md"))
	if !strings.Contains(string(oneAfterRename), "tags: [terminal-tools, tools, other, other]") ||
		!strings.Contains(string(oneAfterRename), "proposed_tags:\n    - terminal-tools\n    - pending\n") ||
		!strings.HasSuffix(string(oneAfterRename), "Private fixture notes  ") {
		t.Fatalf("bad guides/one.md after rename:\n%s", oneAfterRename)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "guides/two.md")); !strings.Contains(string(got), "tags:\r\n    - terminal-tools\r\n") || !strings.HasSuffix(string(got), "Private fixture notes  ") {
		t.Fatalf("bad guides/two.md after rename:\n%s", got)
	}

	// 2. Confirmed merge: terminal-tools -> tools (deduplicates tags, merges aliases into tools).
	mergePlan := previewConfirm("merge", "terminal-tools", "tools")
	mergeRes := applyTag(mergePlan.Confirmation, http.StatusOK)
	if !mergeRes.RegistryUpdated || len(mergeRes.UpdatedFiles) != 4 || len(mergeRes.Failures) != 0 {
		t.Fatalf("unexpected merge apply result: %+v", mergeRes)
	}
	oneAfterMerge, _ := os.ReadFile(filepath.Join(root, "guides/one.md"))
	if !strings.Contains(string(oneAfterMerge), "tags: [tools, other, other]") ||
		!strings.Contains(string(oneAfterMerge), "proposed_tags:\n    - tools\n    - pending\n") ||
		!strings.HasSuffix(string(oneAfterMerge), "Private fixture notes  ") {
		t.Fatalf("bad guides/one.md after merge:\n%s", oneAfterMerge)
	}
	inboxAfterMerge, _ := os.ReadFile(filepath.Join(root, "_inbox/capture.md"))
	if !strings.Contains(string(inboxAfterMerge), "imported_tags: [tools]") || !strings.HasSuffix(string(inboxAfterMerge), "Private fixture notes  ") {
		t.Fatalf("bad _inbox/capture.md after merge:\n%s", inboxAfterMerge)
	}

	// 3. Confirmed remove: other (removes from tags.yaml and bookmarks).
	removePlan := previewConfirm("remove", "other", "")
	removeRes := applyTag(removePlan.Confirmation, http.StatusOK)
	if !removeRes.RegistryUpdated || len(removeRes.UpdatedFiles) != 1 || removeRes.UpdatedFiles[0] != "guides/one.md" {
		t.Fatalf("unexpected remove apply result: %+v", removeRes)
	}
	oneAfterRemove, _ := os.ReadFile(filepath.Join(root, "guides/one.md"))
	if !strings.Contains(string(oneAfterRemove), "tags: [tools]") || strings.Contains(string(oneAfterRemove), "other") {
		t.Fatalf("bad guides/one.md after remove:\n%s", oneAfterRemove)
	}
	// _trash/old.md must remain untouched throughout all bulk tag changes.
	if got, _ := os.ReadFile(filepath.Join(root, "_trash/old.md")); got == nil || !strings.Contains(string(got), "tags: [cli]") {
		t.Fatalf("trash record was modified:\n%s", got)
	}
}

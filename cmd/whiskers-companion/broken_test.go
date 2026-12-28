package main

import (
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

func TestDesktopBrokenMove(t *testing.T) {
	dir := t.TempDir()
	const source = "guides/link.md"
	const destination = "_broken/link.md"
	const body = "\r\nManaged description.\r\n<!-- /llm-managed -->\r\nPrivate fixture notes without a final newline."
	const original = "---\r\nurl: https://fixture.example/missing\r\nstatus: active # Keep this comment\r\nneeds_review: true\r\nunknown: {field: retained}\r\n---\r\n" + body
	files := map[string]string{
		"AGENTS.md": testMarker + "\n", "_inbox/CONTEXT.md": "# Inbox\n",
		"guides/README.md": "# Guides\nGuide boundary.\n", source: original,
		"_inbox/link.md": "---\nurl: https://fixture.example/missing\n---\n",
	}
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		write(name, text)
	}
	v, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const host = "127.0.0.1:12345"
	const extension = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	desktopToken, captureToken := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	call := func(testMode bool, method, query, body, token, origin string, want int) string {
		t.Helper()
		configured := &companionVault{Vault: v.Vault, testMode: false}
		if testMode {
			configured = v
		}
		r := httptest.NewRequest(method, "http://"+host+"/v1/desktop/broken"+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		bookmarksHandler(configured, host, captureToken, extension, desktopToken)(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, query, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	query := func(name, text, status string) string {
		return "?" + url.Values{"vault": {v.Name()}, "path": {name}, "revision": {vault.Revision([]byte(text))}, "status": {status}}.Encode()
	}
	preview := func(text string) brokenPreview {
		t.Helper()
		result := call(true, http.MethodGet, query(source, text, "410"), "", desktopToken, "", 200)
		var p brokenPreview
		if err := json.Unmarshal([]byte(result), &p); err != nil || p.Source != source || p.Destination != destination || p.HTTPStatus != 410 || p.BrokenAt == "" || p.Confirmation == "" || strings.Contains(result, "Private fixture notes") {
			t.Fatalf("incorrect preview: %s (%v)", result, err)
		}
		return p
	}
	post := func(id string, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"vault": v.Name(), "confirmation": id})
		if err != nil {
			t.Fatal(err)
		}
		call(true, http.MethodPost, "", string(body), desktopToken, "", want)
	}
	assertFiles := func(want map[string]string) {
		t.Helper()
		got := map[string]string{}
		if err := fs.WalkDir(v.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			raw, err := v.ReadFile(name)
			got[name] = string(raw)
			return err
		}); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("unexpected fixture state: %q (%v)", got, err)
		}
	}

	q := query(source, original, "410")
	call(true, http.MethodGet, q, "", "", "", 401)
	call(true, http.MethodGet, q, "", captureToken, "", 401)
	call(true, http.MethodGet, q, "", desktopToken, extension, 403)
	call(false, http.MethodGet, q, "", desktopToken, "", 404)
	call(false, http.MethodPost, "", `{}`, desktopToken, "", 404)
	for _, status := range []string{"403", "429", "503"} {
		call(true, http.MethodGet, query(source, original, status), "", desktopToken, "", 409)
	}
	call(true, http.MethodGet, query("_inbox/link.md", files["_inbox/link.md"], "404"), "", desktopToken, "", 409)
	post("not-a-preview", 409)
	first := preview(original)
	assertFiles(files)
	if _, err := v.Lstat("_broken"); !os.IsNotExist(err) {
		t.Fatalf("preview created _broken: %v", err)
	}
	p := preview(original)
	post(first.Confirmation, 409)
	changed := strings.Replace(original, "Managed description.", "Externally edited.", 1)
	write(source, changed)
	files[source] = changed
	post(p.Confirmation, 409)
	assertFiles(files)
	if _, err := v.Lstat("_broken"); !os.IsNotExist(err) {
		t.Fatalf("stale confirmation created _broken: %v", err)
	}

	p = preview(changed)
	write(destination, "Do not overwrite.\n")
	files[destination] = "Do not overwrite.\n"
	post(p.Confirmation, 409)
	assertFiles(files)
	if err := v.Remove(destination); err != nil {
		t.Fatal(err)
	}
	if err := v.Remove("_broken"); err != nil {
		t.Fatal(err)
	}
	delete(files, destination)

	p = preview(changed)
	post(p.Confirmation, 200)
	post(p.Confirmation, 409)
	want := strings.Replace(changed, "status: active", "status: broken", 1)
	want = strings.Replace(want, "---\r\n\r\nExternally edited.", "broken_at: \""+p.BrokenAt+"\"\r\n---\r\n\r\nExternally edited.", 1)
	delete(files, source)
	files[destination] = want
	assertFiles(files)
}

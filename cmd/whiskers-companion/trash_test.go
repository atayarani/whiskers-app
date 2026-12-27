package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	vaultcore "github.com/atayarani/whiskers/internal/vault"
)

func TestTrashAndRestore(t *testing.T) {
	dir := t.TempDir()
	const source = "references/nested/example.md"
	const trash = "_trash/example.md"
	original := []byte("---\r\nurl: https://docs.example/example\r\ntitle: Example\r\ntags: [reference]\r\ncustom_field: {keep: 'verbatim'} # user metadata\r\n---\r\nBlurb.\r\n<!-- /llm-managed -->\r\nKeep my notes  \r\nNo final newline")
	put := func(name string, data []byte) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("AGENTS.md", []byte(testMarker+"\n"))
	put("_inbox/CONTEXT.md", []byte("# Inbox\n"))
	put("references/nested/README.md", []byte("# Nested references\n"))
	put(source, original)
	vault, err := openConfiguredVault(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

	const host = "127.0.0.1:12345"
	captureToken, desktopToken := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	handler := bookmarksHandler(vault, host, captureToken, "", desktopToken)
	call := func(endpoint, file, version, token string, want int) {
		t.Helper()
		body, err := json.Marshal(moveRequest{Vault: vault.Name(), Path: file, Revision: version})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://"+host+endpoint, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: HTTP %d, want %d: %s", endpoint, w.Code, want, w.Body)
		}
	}
	call("/v1/trash", source, vaultcore.Revision(original), captureToken, 401)
	call("/v1/trash", "../example.md", vaultcore.Revision(original), desktopToken, 400)
	edited := bytes.Join([][]byte{original, []byte("\r\nExternal edit.")}, nil)
	put(source, edited)
	call("/v1/trash", source, vaultcore.Revision(original), desktopToken, 409)
	if got, err := fs.ReadFile(vault.FS(), source); err != nil || !bytes.Equal(got, edited) {
		t.Fatalf("stale move changed the external edit: %v", err)
	}
	if _, err := fs.Stat(vault.FS(), trash); !os.IsNotExist(err) {
		t.Fatalf("trash destination after rejected move: %v", err)
	}
	put(source, original)
	call("/v1/trash", source, vaultcore.Revision(original), desktopToken, 204)
	if _, err := fs.Stat(vault.FS(), source); !os.IsNotExist(err) {
		t.Fatalf("active file after trash: %v", err)
	}
	data, err := vault.List()
	if err != nil || data.Totals["bookmarks"] != 0 || data.Totals["trashed"] != 1 || len(data.Bookmarks) != 1 {
		t.Fatalf("unexpected trash list: %+v, %v", data, err)
	}
	b := data.Bookmarks[0]
	if b.Kind != "trash" || b.Path != trash || b.TrashedFrom != "references/nested" {
		t.Fatalf("unexpected trash record: %+v", b)
	}
	raw, err := fs.ReadFile(vault.FS(), trash)
	_, beforeNotes, _ := bytes.Cut(original, []byte("<!-- /llm-managed -->"))
	_, afterNotes, _ := bytes.Cut(raw, []byte("<!-- /llm-managed -->"))
	if err != nil || !bytes.Equal(beforeNotes, afterNotes) {
		t.Fatalf("trash did not preserve notes: %v", err)
	}
	put(source, []byte("collision"))
	call("/v1/restore", trash, b.Revision, desktopToken, 409)
	if got, _ := fs.ReadFile(vault.FS(), source); string(got) != "collision" {
		t.Fatal("restore overwrote the destination")
	}
	if err := vault.Remove(source); err != nil {
		t.Fatal(err)
	}
	const collectionReadme = "references/nested/README.md"
	if err := vault.Remove(collectionReadme); err != nil {
		t.Fatal(err)
	}
	call("/v1/restore", trash, b.Revision, desktopToken, 409)
	if got, err := fs.ReadFile(vault.FS(), trash); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("failed restore changed the trash record: %v", err)
	}
	if _, err := fs.Stat(vault.FS(), source); !os.IsNotExist(err) {
		t.Fatalf("destination after restore to a missing collection: %v", err)
	}
	put(collectionReadme, []byte("# Nested references\n"))
	call("/v1/restore", trash, b.Revision, desktopToken, 204)
	if got, err := fs.ReadFile(vault.FS(), source); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("restored file differs: %q (%v)", got, err)
	}
	const inbox = "_inbox/capture.md"
	const inboxTrash = "_trash/capture.md"
	capture := []byte("---\nurl: https://docs.example/inbox\nimported_tags: [reference]\n---\n")
	put(inbox, capture)
	call("/v1/trash", inbox, vaultcore.Revision(capture), desktopToken, 204)
	if _, err := fs.Stat(vault.FS(), inbox); !os.IsNotExist(err) {
		t.Fatalf("inbox file after trash: %v", err)
	}
	raw, err = fs.ReadFile(vault.FS(), inboxTrash)
	if err != nil {
		t.Fatal(err)
	}
	call("/v1/restore", inboxTrash, vaultcore.Revision(raw), desktopToken, 204)
	if got, err := fs.ReadFile(vault.FS(), inbox); err != nil || !bytes.Equal(got, capture) {
		t.Fatalf("restored capture differs: %q (%v)", got, err)
	}
	if files, err := fs.ReadDir(vault.FS(), "_trash"); err != nil || len(files) != 0 {
		t.Fatalf("trash not empty after restore: %v, %v", files, err)
	}
}

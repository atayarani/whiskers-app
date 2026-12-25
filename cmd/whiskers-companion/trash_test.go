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
)

func TestTrashAndRestore(t *testing.T) {
	dir := t.TempDir()
	const source = "references/nested/example.md"
	const trash = "_trash/example.md"
	original := []byte("---\r\nurl: https://docs.example/example\r\ntitle: Example\r\ntags: [reference]\r\n---\r\nBlurb.\r\n<!-- /llm-managed -->\r\nKeep my notes  \r\nNo final newline")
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
	vault, err := openTestVault(dir)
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
	call("/v1/trash", source, revision(original), captureToken, 401)
	call("/v1/trash", "../example.md", revision(original), desktopToken, 400)
	call("/v1/trash", source, strings.Repeat("0", 64), desktopToken, 409)
	call("/v1/trash", source, revision(original), desktopToken, 204)
	if _, err := fs.Stat(vault.FS(), source); !os.IsNotExist(err) {
		t.Fatalf("active file after trash: %v", err)
	}
	data, err := vault.list()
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
	call("/v1/restore", trash, b.Revision, desktopToken, 204)
	if got, err := fs.ReadFile(vault.FS(), source); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("restored file differs: %q (%v)", got, err)
	}
	if files, err := fs.ReadDir(vault.FS(), "_trash"); err != nil || len(files) != 0 {
		t.Fatalf("trash not empty after restore: %v, %v", files, err)
	}
}

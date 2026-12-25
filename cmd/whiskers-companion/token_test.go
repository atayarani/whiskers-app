package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureTokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "capture-token")
	token := strings.Repeat("a1", 32)
	if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := captureToken("", path); err != nil || got != token {
		t.Fatalf("private file rejected: %v", err)
	}
	if _, err := captureToken(token, path); err == nil {
		t.Fatal("accepted ambiguous capture token sources")
	}
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := captureToken("", link); err == nil {
		t.Fatal("accepted a symlink as the capture token file")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := captureToken("", path); err == nil {
		t.Fatal("accepted a capture token file readable by other users")
	}
}

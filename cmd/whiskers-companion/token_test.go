package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenFile(t *testing.T) {
	read := func(env, path string) (string, error) {
		return tokenFrom(env, path, "WHISKERS_CAPTURE_TOKEN", "-capture-token-file")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "capture-token")
	token := strings.Repeat("a1", 32)
	if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := read("", path); err != nil || got != token {
		t.Fatalf("private file rejected: %v", err)
	}
	if _, err := read(token, path); err == nil {
		t.Fatal("accepted ambiguous capture token sources")
	}
	if _, err := read("", "capture-token"); err == nil {
		t.Fatal("accepted a relative token path")
	}
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("a1a1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read("", short); err == nil {
		t.Fatal("accepted a short token")
	}
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := read("", link); err == nil {
		t.Fatal("accepted a symlink as the capture token file")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := read("", path); err == nil {
		t.Fatal("accepted a capture token file readable by other users")
	}
}

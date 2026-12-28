package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledTarget(t *testing.T) {
	contents := filepath.Join(t.TempDir(), "Whiskers Test.app", "Contents")
	for _, dir := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable := filepath.Join(contents, "MacOS", "whiskers-desktop")
	config := filepath.Join(contents, "Resources", "test-target.json")
	if _, err := bundledTarget(executable); err == nil {
		t.Fatal("accepted a bundle without a test target")
	}
	for _, tc := range []struct {
		name string
		body string
		port int
	}{
		{"test-target.json", `{"port":9877,"vault":"/vaults/sample vault"}`, 9877},
		{"test-target.json", `{"port":9876,"vault":"/vaults/sample vault"}`, 0},
		{"test-target.json", `{"port":9877,"vault":"relative-vault"}`, 0},
		{"live-target.json", `{"port":9876,"vault":"/vaults/sample vault"}`, 9876},
		{"live-target.json", `{"port":9877,"vault":"/vaults/sample vault"}`, 0},
		{"live-target.json", `{"port":9876,"vault":"/vaults/sample vault","tokenFile":"desktop-token"}`, 0},
	} {
		file := filepath.Join(contents, "Resources", tc.name)
		if err := os.WriteFile(file, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := bundledTarget(executable)
		if (err == nil) != (tc.port != 0) || tc.port != 0 && got != (desktopTarget{Port: tc.port, Vault: "/vaults/sample vault"}) {
			t.Fatalf("input %s: got %+v, %v", tc.body, got, err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(config, []byte(`{"port":9877,"vault":"/vaults/test","tokenFile":"/private/desktop-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := bundledTarget(executable); err != nil || got.TokenFile != "/private/desktop-token" {
		t.Fatalf("token file path: %+v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Resources", "live-target.json"), []byte(`{"port":9876,"vault":"/vaults/live"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := bundledTarget(executable); err == nil {
		t.Fatal("accepted a bundle with two targets")
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	testMarker = "# Bookmarks Vault — Test Fixture"
	liveMarker = "# Bookmarks Vault — Agent Contract"
)

func TestConfiguredVault(t *testing.T) {
	fixture := func(marker string, inbox bool) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(marker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if inbox {
			if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	test, live := fixture(testMarker, true), fixture(liveMarker, true)
	for _, tc := range []struct {
		name, test, live string
		ok               bool
	}{
		{"test", test, "", true},
		{"live", "", live, true},
		{"live via test", live, "", false},
		{"test via live", "", test, false},
		{"both", test, live, false},
		{"neither", "", "", false},
		{"relative", "", "relative", false},
		{"wrong marker", "", fixture("# Other Vault", true), false},
		{"missing inbox", "", fixture(liveMarker, false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, err := openConfiguredVault(tc.test, tc.live)
			if err == nil {
				defer vault.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("openConfiguredVault: got %v, expected success: %t", err, tc.ok)
			}
		})
	}
}

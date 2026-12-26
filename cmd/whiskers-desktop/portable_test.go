package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPortableReader(t *testing.T) {
	helper := filepath.Join(t.TempDir(), "whiskers-companion")
	const snapshot = `{"vault":"/demo","bookmarks":[]}`
	script := "#!/bin/sh\n[ \"$1\" = -snapshot-vault ] || exit 1\nprintf '%s' '" + snapshot + "'\n"
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	reader := &portableReader{helper: helper}
	if data, err := reader.read(t.Context(), ""); data != nil || err != nil {
		t.Fatalf("unselected vault returned %s, %v", data, err)
	}
	if data, err := reader.read(t.Context(), "/demo"); string(data) != snapshot || err != nil {
		t.Fatalf("snapshot returned %s, %v", data, err)
	}
	if _, err := reader.read(t.Context(), "/wrong"); err == nil {
		t.Fatal("accepted a snapshot from the wrong vault")
	}
}

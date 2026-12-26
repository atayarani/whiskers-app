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
	view := &BookmarkView{portable: &portableReader{helper: helper}}
	if data, err := view.List(t.Context()); data != nil || err != nil {
		t.Fatalf("unselected vault returned %s, %v", data, err)
	}
	view.portable.vault = "/demo"
	if data, err := view.List(t.Context()); string(data) != snapshot || err != nil {
		t.Fatalf("snapshot returned %s, %v", data, err)
	}
	view.portable.vault = "/wrong"
	if _, err := view.List(t.Context()); err == nil {
		t.Fatal("accepted a snapshot from the wrong vault")
	}
}

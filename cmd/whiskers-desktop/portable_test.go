package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPortableReader(t *testing.T) {
	t.Setenv("WHISKERS_DESKTOP_TOKEN", "synthetic-token-that-must-not-reach-helper")
	helper := filepath.Join(t.TempDir(), "whiskers-companion")
	const snapshot = `{"vault":"/demo","bookmarks":[]}`
	script := `#!/bin/sh
[ "$#" = 2 ] && [ -z "${WHISKERS_DESKTOP_TOKEN+x}" ] || exit 1
case "$1" in
  -snapshot-vault) printf '%s' '` + snapshot + `' ;;
  -health-vault) printf '%s' '{"vault":"/demo","unusedTags":["maps"]}' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	view := &BookmarkView{client: localClient(), portable: &portableReader{helper: helper}}
	if got := view.Status(); got != (DesktopStatus{Mode: "portable", CanChoose: true}) {
		t.Fatalf("unselected portable status: %+v", got)
	}
	if data, err := view.List(t.Context()); data != nil || err != nil {
		t.Fatalf("unselected vault returned %s, %v", data, err)
	}
	view.session().vault = "/demo"
	if got := view.Status(); got != (DesktopStatus{Mode: "portable", Vault: "/demo", CanChoose: true}) {
		t.Fatalf("selected portable status: %+v", got)
	}
	if data, err := view.List(t.Context()); string(data) != snapshot || err != nil {
		t.Fatalf("snapshot returned %s, %v", data, err)
	}
	if report, err := view.HealthReport(t.Context()); err != nil || len(report.UnusedTags) != 1 || report.UnusedTags[0] != "maps" {
		t.Fatalf("portable health report returned %+v, %v", report, err)
	}
	if view.CanManage() {
		t.Fatal("portable browsing enabled management")
	}
	if err := view.Move(t.Context(), "trash", "example.md", "preview-revision"); err == nil || err.Error() != "desktop management is not configured" {
		t.Fatalf("portable move did not stop at the management gate: %v", err)
	}
	view.session().vault = "/wrong"
	if _, err := view.List(t.Context()); err == nil {
		t.Fatal("accepted a snapshot from the wrong vault")
	}
	if _, err := view.HealthReport(t.Context()); err == nil {
		t.Fatal("accepted a health report from the wrong vault")
	}
}

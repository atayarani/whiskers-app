package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestRaindropPreview(t *testing.T) {
	fixture, err := os.ReadFile("testdata/raindrop.html")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/bookmarks.json" || r.Header.Get("Authorization") != "" {
			t.Errorf("preview sent a request outside the read-only snapshot: %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, `{"vault":"/fixture","bookmarks":[{"url":"https://example.test/existing","kind":"trash"}]}`)
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, "/fixture", "unused-management-token")
	rows, err := view.PreviewRaindrop(t.Context(), string(fixture))
	if err != nil {
		t.Fatal(err)
	}
	want := []vault.RaindropRow{
		{URL: "https://example.test/atlas?region=1&zoom=2#north", Title: "Field Atlas <em>", Collection: "Field & Trail", Tags: []string{"maps", "café"}, Captured: "2023-11-14T22:13:20Z", Status: "new"},
		{URL: "https://example.test/existing", Title: "Existing cabin", Collection: "Cabins", Status: "duplicate", Reason: "Already in the vault"},
		{URL: "https://example.test/atlas?region=1&zoom=2#north", Title: "Repeat atlas", Collection: "Cabins", Status: "duplicate", Reason: "Earlier in this export"},
		{URL: "http://", Title: "Invalid URL", Collection: "Cabins", Status: "invalid", Reason: "Invalid HTTP or HTTPS URL"},
		{URL: "javascript:alert(1)", Title: "Not a web bookmark", Collection: "Cabins", Status: "skipped", Reason: "Not an HTTP or HTTPS URL"},
		{Title: "Missing URL", Collection: "Field & Trail", Status: "skipped", Reason: "No URL"},
		{URL: "https://example.test/atlas?region=1&zoom=2#south", Title: "South atlas", Status: "new"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %+v\nwant %+v", rows, want)
	}
	view.vault = "/wrong-vault"
	if rows, err := view.PreviewRaindrop(t.Context(), string(fixture)); err == nil || rows != nil {
		t.Fatal("preview accepted a snapshot from another vault")
	}
	for _, input := range []string{
		"<html><dl><dt><a href='https://example.test/'>Not an export</a></dl></html>",
		"<!DOCTYPE NETSCAPE-Bookmark-file-1>",
		strings.Repeat(" ", vault.MaxRaindropBytes+1),
		"<!DOCTYPE NETSCAPE-Bookmark-file-1><DL>\xff</DL>",
		"<!DOCTYPE NETSCAPE-Bookmark-file-1><DL>" + strings.Repeat("<DT><A>row</A>", 10_001),
	} {
		if rows, err := vault.PreviewRaindrop(input, nil); err == nil || rows != nil {
			t.Fatalf("accepted invalid export of %d bytes", len(input))
		}
	}
	if rows, err := vault.PreviewRaindrop("<!DOCTYPE NETSCAPE-Bookmark-file-1><DL><p></DL>", nil); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty export: %+v, %v", rows, err)
	}
}

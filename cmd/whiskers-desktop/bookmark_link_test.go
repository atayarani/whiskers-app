package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBookmarkLink(t *testing.T) {
	const page = "https://example.com/page?key=1#exact"
	const prefix = "whiskers://bookmark/"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(page)))
	for _, invalid := range []string{
		"whiskers-test://bookmark/" + digest, prefix + digest + "?token=invalid",
		prefix + digest + "#extra", prefix + digest[:63], prefix + digest[:63] + "z",
		"whiskers://user@bookmark/" + digest, "whiskers://edit/" + digest,
	} {
		if bookmarkLinkDigest("whiskers", invalid) != "" {
			t.Fatalf("accepted invalid link: %s", invalid)
		}
	}
	const snapshot = `{"vault":"/fixture","bookmarks":[
		{"url":"https://example.com/page?key=1#other","path":"near.md"},
		{"url":"` + page + `","path":"_trash/exact.md"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != "/bookmarks.json" || r.Header.Get("Authorization") != "" {
			t.Errorf("bookmark link must use the read-only snapshot without a token")
		}
		fmt.Fprint(w, snapshot)
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, "/other-vault", "unused-management-token")
	link := bookmarkLinkDigest("whiskers", prefix+digest)
	if link != digest {
		t.Fatalf("link parsed as %q", link)
	}
	view.bookmarkLink.Store(&link)
	if _, err := view.Load(t.Context()); err == nil {
		t.Fatal("accepted a different vault")
	}
	view.session().vault = "/fixture"
	result, err := view.Load(t.Context())
	if err != nil || result.LinkedPath == nil || *result.LinkedPath != "_trash/exact.md" || string(result.Snapshot) != snapshot {
		t.Fatalf("wrong match: %+v, %v", result, err)
	}
	if result, err := view.Load(t.Context()); err != nil || result.LinkedPath != nil {
		t.Fatalf("link was not consumed: %+v, %v", result, err)
	}
	missing := fmt.Sprintf("%x", sha256.Sum256([]byte("https://example.com/page?key=2#exact")))
	view.bookmarkLink.Store(&missing)
	if result, err := view.Load(t.Context()); err != nil || result.LinkedPath == nil || *result.LinkedPath != "" {
		t.Fatalf("expected no match: %+v, %v", result, err)
	}
}

func TestBookmarkLinkFindsTheSamePage(t *testing.T) {
	bookmarks := `{"url":"https://example.com/a/","path":"_trash/a.md","kind":"trash"},{"url":"https://example.com/a","path":"guides/a.md","kind":"filed"},
		{"url":"https://example.com/b?x=1#y","path":"guides/b.md","kind":"filed"},{"url":"https://example.com/b/?x=1#y","path":"_inbox/b.md","kind":"inbox"},
		{"url":"https://example.com/c/","path":"_trash/c.md","kind":"trash"},{"url":"https://Example.com/D","path":"guides/d.md","kind":"filed"},{"url":"https://example.com/e//","path":"guides/e.md","kind":"filed"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"vault":"/fixture","bookmarks":[`+bookmarks+`]}`)
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, "/fixture", "")
	for address, want := range map[string]string{
		"https://example.com/a/": "guides/a.md", "https://example.com/a": "guides/a.md", // never the copy in Trash
		"https://example.com/b/?x=1#y": "_inbox/b.md", "https://example.com/b?x=1#y": "guides/b.md", // the exact address first
		"https://example.com/c": "_trash/c.md", "https://example.com/D/": "guides/d.md", "https://example.com/e/": "", "https://example.com/e//": "guides/e.md", "https://example.com/a/b": "", "https://example.com/b/?x=1": "",
	} {
		digest := addressDigest(address)
		view.bookmarkLink.Store(&digest)
		if result, err := view.Load(t.Context()); err != nil || result.LinkedPath == nil || *result.LinkedPath != want {
			t.Errorf("%s: got %v (%v), want %q", address, result.LinkedPath, err, want)
		}
	}
}

// The generic app can open both vault types, so the DMG must register both schemes.
func TestDMGRegistersEveryLinkScheme(t *testing.T) {
	script, err := os.ReadFile("../../scripts/build-dmg.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []bool{false, true} {
		view := &BookmarkView{}
		view.session().test = test
		if !strings.Contains(string(script), "<string>"+view.linkScheme()+"</string>") {
			t.Fatalf("the DMG does not register %s://", view.linkScheme())
		}
	}
}

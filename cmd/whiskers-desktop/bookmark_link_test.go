package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	view.vault = "/fixture"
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

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBookmarkView(t *testing.T) {
	const fixture = "/whiskers-test"
	for _, tc := range []struct {
		name      string
		response  string
		redirect  bool
		wantError bool
	}{
		{"test vault", `{"vault":"/whiskers-test","bookmarks":[{"kind":"filed"},{"kind":"inbox"}]}`, false, false},
		{"wrong vault", `{"vault":"/whiskers","bookmarks":[]}`, false, true},
		{"redirect", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/bookmarks.json" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if tc.redirect {
					http.Redirect(w, r, "/unexpected", http.StatusFound)
					return
				}
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			got, err := newBookmarkView(server.URL, fixture, "").List(t.Context())
			if tc.wantError {
				if err == nil || got != nil {
					t.Fatalf("expected refusal, got %s, %v", got, err)
				}
			} else if err != nil || string(got) != tc.response {
				t.Fatalf("unexpected response: %s, %v", got, err)
			}
		})
	}
}

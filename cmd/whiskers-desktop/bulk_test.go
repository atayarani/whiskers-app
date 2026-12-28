package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestApplyBulkOutlastsTheNormalTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/desktop/tags" {
			time.Sleep(100 * time.Millisecond)
			_, _ = w.Write([]byte(`{"registryUpdated":true}`))
			return
		}
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, "/fixture", "token")
	view.client.Timeout = 20 * time.Millisecond
	if got, err := view.ApplyTag(t.Context(), "id"); err != nil || !strings.Contains(string(got), "registryUpdated") {
		t.Fatalf("bulk change timed out: %s (%v)", got, err)
	}
	if _, err := view.ApplyCollectionMerge(t.Context(), "id"); err == nil || !strings.Contains(err.Error(), "some files may have changed") {
		t.Fatalf("a lost response looked like a normal failure: %v", err)
	}
}

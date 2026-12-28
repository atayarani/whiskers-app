package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

func TestWebAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"https://example.test/a?b=c":     true,
		"http://example.test":            true,
		"file:///etc/passwd":             false,
		"javascript:alert(1)":            false,
		"whiskers://bookmark/abc":        false,
		"https://user:pass@example.test": false,
		"https:///nohost":                false,
		"":                               false,
	} {
		if got := webAddress(address); got != want {
			t.Errorf("%q: got %v", address, got)
		}
	}
}

func TestImportAndEnrichmentSendTheirUndoBatch(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+" "+r.Header.Get("X-Whiskers-Batch"))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	view := newBookmarkView(server.URL, "/whiskers-test", strings.Repeat("12", 32))
	if _, err := view.QueueRaindropBatch(t.Context(), vault.RaindropPlan{}, "import-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := view.ApplyEnrichment(t.Context(), vault.EnrichApply{}, "run-1"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/v1/desktop/raindrop import-1", "/v1/desktop/enrich run-1"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}

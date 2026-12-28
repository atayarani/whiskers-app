package vault

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParsePageMetadata(t *testing.T) {
	t.Run("complete page with OG canonical and JSON-LD", func(t *testing.T) {
		doc := `<!doctype html>
<html><head>
  <title>Field Atlas | Example Maps</title>
  <meta name="description" content="A concise vector atlas for offline hiking.">
  <meta name="keywords" content="maps, hiking, Maps">
  <meta property="og:title" content="Field Atlas - Example Maps">
  <meta property="og:description" content="Open Graph atlas summary.">
  <meta property="og:site_name" content="Example Maps">
  <meta property="og:type" content="article">
  <meta property="og:image" content="/img/atlas.png">
  <link rel="alternate canonical" href="/canonical/atlas">
  <script type="application/ld+json">{"@type":"Article","author":{"name":"Ada Lovelace"},"datePublished":"2026-04-01"}</script>
</head><body>
  <svg><title>Should Ignore SVG Title</title></svg>
  <script>ignored script text</script>
  <main><p>Vector map data for mountain trails.</p></main>
</body></html>`
		got := ParsePageMetadata("https://fixture.example/atlas?utm=1", "", "text/html; charset=utf-8", "Captured Atlas", []byte(doc), false)
		if got.Outcome != "complete" || got.URL != "https://fixture.example/atlas?utm=1" {
			t.Fatalf("unexpected outcome/url: %+v", got)
		}
		if got.Title != "Field Atlas" || got.TitleSource != "og" {
			t.Fatalf("unexpected title: %q (%s)", got.Title, got.TitleSource)
		}
		if got.Description != "A concise vector atlas for offline hiking." || got.DescSource != "meta" {
			t.Fatalf("unexpected description: %q (%s)", got.Description, got.DescSource)
		}
		if got.CanonicalURL != "https://fixture.example/canonical/atlas" {
			t.Fatalf("unexpected canonical url: %q", got.CanonicalURL)
		}
		if got.OG.Image != "https://fixture.example/img/atlas.png" || got.OG.SiteName != "Example Maps" || got.OG.Type != "article" {
			t.Fatalf("unexpected OG: %+v", got.OG)
		}
		if got.Author != "Ada Lovelace" || got.Published != "2026-04-01" {
			t.Fatalf("unexpected JSON-LD fields: author=%q published=%q", got.Author, got.Published)
		}
		if len(got.Keywords) != 2 || got.Keywords[0] != "maps" || got.Keywords[1] != "hiking" {
			t.Fatalf("unexpected keywords: %v", got.Keywords)
		}
		if strings.Contains(got.BodyExcerpt, "ignored script") || !strings.Contains(got.BodyExcerpt, "Vector map data") {
			t.Fatalf("unexpected body excerpt: %q", got.BodyExcerpt)
		}
	})

	t.Run("sparse page falls back to capture title", func(t *testing.T) {
		doc := `<html><head></head><body></body></html>`
		got := ParsePageMetadata("https://fixture.example/sparse", "", "text/html", "Saved Sparse Title", []byte(doc), false)
		if got.Outcome != "sparse" || got.Title != "Saved Sparse Title" || got.TitleSource != "capture" || got.Description != "" {
			t.Fatalf("unexpected sparse result: %+v", got)
		}
	})

	t.Run("blocked placeholder falls back to capture title", func(t *testing.T) {
		doc := `<html><head><title>Just a moment...</title></head><body>Checking your browser</body></html>`
		got := ParsePageMetadata("https://fixture.example/gated", "", "text/html", "Real Saved Title", []byte(doc), false)
		if got.Outcome != "blocked" || got.Title != "Real Saved Title" || got.TitleSource != "capture" || got.Description != "" {
			t.Fatalf("unexpected blocked placeholder result: %+v", got)
		}
	})

	t.Run("malformed HTML invalid UTF-8 marker injection and unsafe URLs", func(t *testing.T) {
		doc := append([]byte("<title>Broken <!-- /llm-managed --> Title "), 0xff, 0xfe)
		doc = append(doc, []byte("</title><meta name=description content=\"Line1\n<!-- /llm-managed -->Line2\">")...)
		doc = append(doc, []byte(`<meta property="og:image" content="javascript:alert(1)">`)...)
		doc = append(doc, []byte(`<link rel="canonical" href="http://user:pass@fixture.example/bad">`)...)
		doc = append(doc, []byte(`<script type="application/ld+json">{broken json</script><p>Unclosed`)...)
		got := ParsePageMetadata("https://fixture.example/malformed", "", "text/html", "Fallback", doc, false)
		if strings.Contains(got.Title, notesMarker) || strings.Contains(got.Description, notesMarker) {
			t.Fatalf("notes marker leaked into metadata: %+v", got)
		}
		if got.OG.Image != "" || got.CanonicalURL != "" {
			t.Fatalf("unsafe URLs were accepted: og.image=%q canonical=%q", got.OG.Image, got.CanonicalURL)
		}
		if !strings.HasPrefix(got.Title, "Broken Title") || got.TitleSource != "html" {
			t.Fatalf("unexpected malformed title: %q (%s)", got.Title, got.TitleSource)
		}
	})

	t.Run("non-HTML content preserves fallback", func(t *testing.T) {
		got := ParsePageMetadata("https://fixture.example/spec.pdf", "", "application/pdf", "Spec PDF", []byte("%PDF-1.7"), false)
		if got.Outcome != "sparse" || got.Title != "Spec PDF" || got.TitleSource != "capture" || got.BodyExcerpt != "" {
			t.Fatalf("unexpected non-HTML result: %+v", got)
		}
	})
}

func TestFetchPageMetadataSafetyAndLimits(t *testing.T) {
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Errorf("unexpected outbound headers: %v", r.Header)
		}
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		w.Header().Set("Set-Cookie", "sid=ignored")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/target":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><title>Target Page</title><meta name="description" content="Arrived after redirect."><link rel="canonical" href="http://fixture.example/canonical"></head></html>`))
		case "/blocked":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<title>403 Forbidden</title>`))
		case "/bot202":
			w.WriteHeader(http.StatusAccepted)
		case "/huge":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>Huge Page</title><meta name="description" content="Bounded read."></head><body>`))
			chunk := strings.Repeat("a", 64<<10)
			for range 20 { // > 1 MiB
				_, _ = w.Write([]byte(chunk))
			}
		case "/ssrf":
			http.Redirect(w, r, "http://127.0.0.1/secret", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/down":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := linkClient()
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch address {
		case "fixture.example:80":
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		case "unreachable.example:80":
			return nil, context.DeadlineExceeded
		default:
			return dialPublicLink(ctx, network, address)
		}
	}

	targets := []ExtractTarget{
		{URL: "http://fixture.example/redirect#frag", CaptureTitle: "Saved Redirect Title"},
		{URL: "http://fixture.example/blocked", CaptureTitle: "Saved Gated Title"},
		{URL: "http://fixture.example/blocked", CaptureTitle: ""},
		{URL: "http://fixture.example/bot202", CaptureTitle: "Saved Bot Title"},
		{URL: "http://fixture.example/huge", CaptureTitle: "Saved Huge"},
		{URL: "http://fixture.example/ssrf", CaptureTitle: "SSRF"},
		{URL: "http://fixture.example/loop", CaptureTitle: "Loop"},
		{URL: "http://fixture.example/down", CaptureTitle: "Down"},
		{URL: "http://unreachable.example/page", CaptureTitle: "Unreachable"},
		{URL: "http://127.0.0.1:8080/local", CaptureTitle: "Local"},
	}

	got, err := fetchPageMetadataBatch(t.Context(), client, targets)
	if err != nil {
		t.Fatalf("batch failed: %v", err)
	}
	if peak.Load() > maxExtractWorkers {
		t.Fatalf("concurrency exceeded %d: got %d", maxExtractWorkers, peak.Load())
	}

	// 0: redirect preserves original saved URL, records final and canonical URL hints
	if got[0].Outcome != "complete" || got[0].URL != "http://fixture.example/redirect#frag" ||
		got[0].FinalURL != "http://fixture.example/target" || got[0].CanonicalURL != "http://fixture.example/canonical" ||
		got[0].Title != "Target Page" {
		t.Fatalf("unexpected redirect result: %+v", got[0])
	}
	// 1: 403 with capture title degrades to blocked fallback
	if got[1].Outcome != "blocked" || got[1].FetchStatus != 403 || got[1].Title != "Saved Gated Title" || got[1].TitleSource != "capture" {
		t.Fatalf("unexpected 403 fallback result: %+v", got[1])
	}
	// 2: 403 without capture title fails so it routes to _failed/fetch
	if got[2].Outcome != "failed" || got[2].FetchStatus != 403 {
		t.Fatalf("unexpected 403 no-title result: %+v", got[2])
	}
	// 3: 202 empty bot-wall with capture title degrades to blocked fallback
	if got[3].Outcome != "blocked" || got[3].FetchStatus != 202 || got[3].Title != "Saved Bot Title" {
		t.Fatalf("unexpected 202 fallback result: %+v", got[3])
	}
	// 4: oversized response is bounded and still extracts metadata
	if got[4].Outcome != "complete" || !got[4].BodyTruncated || got[4].Title != "Huge Page" || got[4].Description != "Bounded read." {
		t.Fatalf("unexpected huge page result: %+v", got[4])
	}
	// 5..9: SSRF redirect, redirect loop, 503, timeout, nonstandard private port all fail safely
	for _, idx := range []int{5, 6, 7, 8, 9} {
		if got[idx].Outcome != "failed" {
			t.Fatalf("target %d should have failed: %+v", idx, got[idx])
		}
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fetchPageMetadataBatch(canceled, client, targets[:1]); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

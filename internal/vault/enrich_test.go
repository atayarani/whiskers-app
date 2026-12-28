package vault

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func setupEnrichFixture(t *testing.T, files map[string]string) (*Vault, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v, dir
}

func snapshotVaultFiles(t *testing.T, v *Vault) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := fs.WalkDir(v.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := v.ReadFile(name)
		got[name] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEnrichEndToEndFixtures(t *testing.T) {
	var serverDown atomic.Bool
	serverDown.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/complete":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
				<title>Alpine Trail Atlas | MapCo</title>
				<meta name="description" content="Offline topographic trail maps for mountain hiking.">
				<meta property="og:title" content="Alpine Trail Atlas - MapCo">
				<meta property="og:site_name" content="MapCo">
				<meta property="og:image" content="/img/alpine.png">
				<link rel="canonical" href="http://docs.fixture/canonical/alpine">
				<script type="application/ld+json">{"author":{"name":"Jane Cartographer"},"datePublished":"2026-05-01"}</script>
			</head><body><p>CLI trail data for hikers.</p></body></html>`))
		case "/sparse":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head></head><body></body></html>`))
		case "/blocked", "/blocked-empty":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<title>Attention Required! | Cloudflare</title>`))
		case "/malformed":
			w.Header().Set("Content-Type", "text/html")
			b := append([]byte("<title>Linux Systemd Guide <!-- /llm-managed --> "), 0xff)
			b = append(b, []byte("</title><meta name=description content=\"Kernel and systemd reference <!-- /llm-managed -->.\"><script type=\"application/ld+json\">{bad</script><p>Linux kernel")...)
			_, _ = w.Write(b)
		case "/flaky":
			if serverDown.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>Recovered Map Tool</title><meta name="description" content="Hiking trail maps recovered after retry."></head><body></body></html>`))
		case "/ambiguous":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>Quantum Cooking Poetry</title><meta name="description" content="Unrelated content with no matching collection."></head><body></body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := linkClient()
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch address {
		case "docs.fixture:80", "other.fixture:80":
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		case "timeout.fixture:80":
			return nil, context.DeadlineExceeded
		default:
			return dialPublicLink(ctx, network, address)
		}
	}

	const privateTail = "<!-- /llm-managed -->\nPrivate line 1  \nNo final newline"
	const crlfTail = "<!-- /llm-managed -->\r\nCRLF private note\r\n"

	initial := map[string]string{
		"AGENTS.md":                     testMarker + "\n",
		"_inbox/CONTEXT.md":             "# Inbox\n",
		"tags.yaml":                     "tags:\n  - name: atlas\n    description: Maps and atlases\n    aliases: [maps]\n  - name: command-line\n    description: CLI tools\n    aliases: [cli]\n  - name: reference\n    description: Reference guides\n    aliases: []\n",
		"domain_rules.yaml":             "rules:\n  - domain: docs.fixture\n    collection: guides/maps\n    tags: [maps, unapproved-tag]\n",
		"web_search_allowlist.yaml":     "- docs.fixture\n- other.fixture\n",
		"guides/README.md":              "# Guides\nGeneral reference guides.\n",
		"guides/maps/README.md":         "# Maps\nTopographic maps and trail atlases. **Not:** Linux kernel tooling.\n",
		"dev/linux/README.md":           "# Linux\nLinux kernel and systemd tooling.\n",
		"guides/existing.md":            "---\nurl: http://other.fixture/already\ntitle: Existing\ntags: [reference]\n---\nAlready filed.\n<!-- /llm-managed -->\n",
		"_inbox/01-complete.md":         "---\nurl: http://docs.fixture/complete?ref=saved\ntitle: Original Complete Title\ncaptured: 2026-12-27T10:00:00Z\nsource: bookmarklet\ncustom_meta: keep-me # inline comment\nweb_search: false\n---\n" + privateTail,
		"_inbox/02-sparse.md":           "---\nurl: http://docs.fixture/sparse\ntitle: Saved Sparse Title\ncaptured: 2026-12-27T10:01:00Z\nsource: bookmarklet\n---\n",
		"_inbox/03-blocked.md":          "---\r\nurl: http://docs.fixture/blocked\r\ntitle: Saved Blocked Title\r\ncaptured: 2026-12-27T10:02:00Z\r\nsource: bookmarklet\r\ncustom_crlf: ok\r\n---\r\n" + crlfTail,
		"_inbox/04-malformed.md":        "---\nurl: http://other.fixture/malformed\ntitle: Malformed Fallback\ncaptured: 2026-12-27T10:03:00Z\nsource: cli\n---\n",
		"_inbox/05-flaky.md":            "---\nurl: http://docs.fixture/flaky\ntitle: Flaky Map\ncaptured: 2026-12-27T10:04:00Z\nsource: cli\ncustom_retry: survive\nweb_search: true\n---\n" + privateTail,
		"_inbox/06-ambiguous.md":        "---\nurl: http://other.fixture/ambiguous\ntitle: Ambiguous Page\ncaptured: 2026-12-27T10:05:00Z\nsource: cli\n---\n",
		"_inbox/07-duplicate.md":        "---\nurl: http://other.fixture/already\ntitle: Dup\ncaptured: 2026-12-27T10:06:00Z\nsource: cli\n---\n<!-- /llm-managed -->\nDup note stays in trash.\n",
		"_inbox/08-blocked-no-title.md": "---\nurl: http://docs.fixture/blocked-empty\ncaptured: 2026-12-27T10:07:00Z\nsource: cli\n---\n",
		"_inbox/09-unreachable.md":      "---\nurl: http://timeout.fixture/dead\ntitle: Dead Host\ncaptured: 2026-12-27T10:08:00Z\nsource: cli\n---\n",
	}

	v, _ := setupEnrichFixture(t, initial)

	// 1. Dry-run preview must leave the vault byte-for-byte unchanged and report search consent.
	dry, err := v.enrichWithClient(t.Context(), client, EnrichOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	if !reflect.DeepEqual(snapshotVaultFiles(t, v), initial) {
		t.Fatal("dry run modified vault files")
	}
	if dry.Totals["filed"] != 4 || dry.Totals["needs_review"] != 3 || dry.Totals["failed"] != 3 || dry.Totals["deferred"] != 1 || dry.Totals["duplicates"] != 1 {
		t.Fatalf("unexpected dry run totals: %+v", dry.Totals)
	}
	// Check search consent evaluation: 01 has web_search: false overriding allowlist; 02 uses allowlist; 05 has explicit web_search: true.
	if dry.Items[0].Item.SearchConsent.Allowed || dry.Items[0].Item.SearchConsent.Source != "frontmatter" {
		t.Fatalf("expected frontmatter false override on item 0: %+v", dry.Items[0].Item.SearchConsent)
	}
	if !dry.Items[1].Item.SearchConsent.Allowed || dry.Items[1].Item.SearchConsent.Source != "allowlist" {
		t.Fatalf("expected allowlist consent on item 1: %+v", dry.Items[1].Item.SearchConsent)
	}
	// Canonical hint extracted without replacing original URL.
	if dry.Items[0].Meta.URL != "http://docs.fixture/complete?ref=saved" || dry.Items[0].Meta.CanonicalURL != "http://docs.fixture/canonical/alpine" {
		t.Fatalf("canonical URL hint mismatch: %+v", dry.Items[0].Meta)
	}

	// 2. Apply enrichment pass 1.
	applied, err := v.enrichWithClient(t.Context(), client, EnrichOptions{DryRun: false})
	if err != nil {
		t.Fatalf("apply pass 1 failed: %v", err)
	}
	if applied.Totals["errors"] != 0 || applied.Totals["filed"] != 4 || applied.Totals["failed"] != 3 || applied.Totals["deferred"] != 1 || applied.Totals["duplicates"] != 1 {
		t.Fatalf("unexpected apply pass 1 totals: %+v (items=%+v)", applied.Totals, applied.Items)
	}

	// Verify vocabulary files were never mutated.
	for _, unchanged := range []string{"tags.yaml", "domain_rules.yaml", "web_search_allowlist.yaml", "guides/README.md", "guides/maps/README.md", "dev/linux/README.md"} {
		got, err := v.ReadFile(unchanged)
		if err != nil || string(got) != initial[unchanged] {
			t.Fatalf("enrichment mutated %s", unchanged)
		}
	}

	// Verify 01-complete: saved URL preserved, metadata extracted, alias tags applied, unknown metadata & private notes preserved byte-for-byte.
	completeRaw, err := v.ReadFile(applied.Items[0].ResultPath)
	if err != nil {
		t.Fatalf("read filed complete record: %v", err)
	}
	completeText := string(completeRaw)
	if !strings.HasPrefix(applied.Items[0].ResultPath, "guides/maps/") ||
		!strings.Contains(completeText, "url: http://docs.fixture/complete?ref=saved") ||
		!strings.Contains(completeText, "title: Alpine Trail Atlas") ||
		!strings.Contains(completeText, "tags: [atlas]") ||
		!strings.Contains(completeText, "og_image: http://docs.fixture/img/alpine.png") ||
		!strings.Contains(completeText, "author: Jane Cartographer") ||
		!strings.Contains(completeText, "published: \"2026-05-01\"") ||
		!strings.Contains(completeText, "custom_meta: keep-me # inline comment") ||
		!strings.Contains(completeText, "web_search: false") ||
		strings.Contains(completeText, "needs_review:") ||
		strings.Contains(completeText, "unapproved-tag") ||
		!strings.HasSuffix(completeText, privateTail) {
		t.Fatalf("unexpected complete record (%s):\n%s", applied.Items[0].ResultPath, completeText)
	}

	// Verify 02-sparse: capture title fallback, needs_review: true.
	sparseRaw, err := v.ReadFile(applied.Items[1].ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sparseRaw), "title: Saved Sparse Title") || !strings.Contains(string(sparseRaw), "needs_review: true") {
		t.Fatalf("unexpected sparse record:\n%s", sparseRaw)
	}

	// Verify 03-blocked: capture title fallback, needs_review: true, CRLF and private notes preserved byte-for-byte.
	blockedRaw, err := v.ReadFile(applied.Items[2].ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(blockedRaw), "title: Saved Blocked Title") ||
		!strings.Contains(string(blockedRaw), "needs_review: true") ||
		!strings.Contains(string(blockedRaw), "custom_crlf: ok") ||
		!strings.HasSuffix(string(blockedRaw), crlfTail) {
		t.Fatalf("unexpected blocked record:\n%s", blockedRaw)
	}

	// Verify 04-malformed: filed in dev/linux, marker stripped from title and description.
	malformedRaw, err := v.ReadFile(applied.Items[3].ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(applied.Items[3].ResultPath, "dev/linux/") || strings.Count(string(malformedRaw), notesMarker) != 1 {
		t.Fatalf("unexpected malformed record (%s):\n%s", applied.Items[3].ResultPath, malformedRaw)
	}

	// Verify 06-ambiguous stayed untouched in _inbox/.
	ambRaw, err := v.ReadFile("_inbox/06-ambiguous.md")
	if err != nil || string(ambRaw) != initial["_inbox/06-ambiguous.md"] {
		t.Fatalf("ambiguous capture was mutated or removed: %v", err)
	}

	// Verify 07-duplicate moved reversibly to _trash/ and preserved notes.
	dupTrash, err := v.ReadFile("_trash/07-duplicate.md")
	if err != nil || !strings.Contains(string(dupTrash), "Dup note stays in trash.") {
		t.Fatalf("duplicate not moved reversibly to trash: %v", err)
	}

	// Verify 05-flaky moved to _failed/fetch/05-flaky.md with timestamped stamp above notesMarker and intact private notes.
	failedRaw, err := v.ReadFile("_failed/fetch/05-flaky.md")
	if err != nil {
		t.Fatalf("expected failure record: %v", err)
	}
	if !strings.Contains(string(failedRaw), "## Fetch failed (") ||
		!strings.Contains(string(failedRaw), "HTTP 503") ||
		!strings.Contains(string(failedRaw), "custom_retry: survive") ||
		!strings.Contains(string(failedRaw), "web_search: true") ||
		!strings.HasSuffix(string(failedRaw), privateTail) {
		t.Fatalf("unexpected failure record:\n%s", failedRaw)
	}

	// 3. Ordinary pass without IncludeFailed must NOT touch _failed/fetch/05-flaky.md.
	passNoRetry, err := v.enrichWithClient(t.Context(), client, EnrichOptions{IncludeFailed: false})
	if err != nil || len(passNoRetry.Items) != 1 || passNoRetry.Items[0].Item.Path != "_inbox/06-ambiguous.md" {
		t.Fatalf("pass without IncludeFailed touched failed records: %+v (%v)", passNoRetry, err)
	}

	// 4. Explicit retry while still failing appends a second timestamped failure stamp without losing history or notes.
	retryStillDown, err := v.enrichWithClient(t.Context(), client, EnrichOptions{IncludeFailed: true})
	if err != nil || retryStillDown.Totals["failed"] != 3 {
		t.Fatalf("explicit retry while down failed: %+v (%v)", retryStillDown, err)
	}
	failedRaw2, err := v.ReadFile("_failed/fetch/05-flaky.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(failedRaw2), "## Fetch failed (") != 2 || !strings.HasSuffix(string(failedRaw2), privateTail) {
		t.Fatalf("expected 2 appended failure stamps preserving notes:\n%s", failedRaw2)
	}

	// 5. Server recovers; explicit retry files the record into guides/maps, removes _failed/fetch/05-flaky.md,
	// strips failure stamps from managed region, and preserves unknown frontmatter + private notes byte-for-byte!
	serverDown.Store(false)
	retryRecovered, err := v.enrichWithClient(t.Context(), client, EnrichOptions{IncludeFailed: true})
	if err != nil || retryRecovered.Totals["filed"] != 1 || retryRecovered.Totals["errors"] != 0 {
		t.Fatalf("explicit retry recovery failed: %+v (%v)", retryRecovered, err)
	}
	if _, err := v.Lstat("_failed/fetch/05-flaky.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed capture still exists after recovery filing: %v", err)
	}
	recoveredPath := ""
	for _, it := range retryRecovered.Items {
		if it.Item.Path == "_failed/fetch/05-flaky.md" {
			recoveredPath = it.ResultPath
		}
	}
	recoveredRaw, err := v.ReadFile(recoveredPath)
	if err != nil {
		t.Fatalf("read recovered filed record %q: %v", recoveredPath, err)
	}
	if !strings.HasPrefix(recoveredPath, "guides/maps/") ||
		strings.Contains(string(recoveredRaw), "## Fetch failed") ||
		!strings.Contains(string(recoveredRaw), "title: Recovered Map Tool") ||
		!strings.Contains(string(recoveredRaw), "custom_retry: survive") ||
		!strings.Contains(string(recoveredRaw), "web_search: true") ||
		!strings.HasSuffix(string(recoveredRaw), privateTail) {
		t.Fatalf("unexpected recovered record (%s):\n%s", recoveredPath, recoveredRaw)
	}
}

func TestEnrichConflictAndSafetyGuards(t *testing.T) {
	initial := map[string]string{
		"AGENTS.md":                testMarker + "\n",
		"_inbox/CONTEXT.md":        "# Inbox\n",
		"tags.yaml":                "tags: [{name: atlas, description: Maps}]\n",
		"guides/README.md":         "# Guides\nReference guides.\n",
		"_inbox/collide.md":        "---\nurl: https://docs.fixture/collide\ntitle: Collide\n---\n",
		"_failed/fetch/collide.md": "---\nurl: https://docs.fixture/other\ntitle: Existing Failed\n---\n",
		"_inbox/anchor.md":         "---\nurl: https://docs.fixture/anchor\ncustom: &ref value\n---\n",
		"_inbox/unmarked.md":       "---\nurl: https://docs.fixture/unmarked\ntitle: Unmarked\n---\nUnmarked user paragraph.\n",
		"guides/unmarked.md":       "---\nurl: https://docs.fixture/different\ntitle: Unmarked\n---\nExisting unrelated file.\n",
	}
	v, _ := setupEnrichFixture(t, initial)

	q, err := v.EnrichQueue(false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.SkippedPaths, []string{"_inbox/anchor.md"}) {
		t.Fatalf("expected anchor record in skipped paths, got %v", q.SkippedPaths)
	}

	// A failure must not overwrite a different file in _failed/fetch. It uses a free name, so the inbox drains.
	collideRev := Revision([]byte(initial["_inbox/collide.md"]))
	failed, err := v.ApplyEnrichment(EnrichApply{
		Path: "_inbox/collide.md", Revision: collideRev, Action: "fail", FailureReason: "HTTP 503",
	})
	if err != nil || failed.Path != "_failed/fetch/collide-2.md" {
		t.Fatalf("unexpected failure destination: %+v (%v)", failed, err)
	}
	if got, _ := v.ReadFile("_failed/fetch/collide.md"); string(got) != initial["_failed/fetch/collide.md"] {
		t.Fatal("existing _failed/fetch/collide.md was overwritten")
	}
	if got, _ := v.ReadFile(failed.Path); !strings.Contains(string(got), "docs.fixture/collide") || !strings.Contains(string(got), "HTTP 503") {
		t.Fatalf("bad failure record: %s", got)
	}

	// Stale registry revision must reject filing.
	unmarkedRev := Revision([]byte(initial["_inbox/unmarked.md"]))
	if _, err := v.ApplyEnrichment(EnrichApply{
		Path: "_inbox/unmarked.md", Revision: unmarkedRev, RegistryRevision: strings.Repeat("0", 64),
		Action: "file", Collection: "guides", Title: "Unmarked", Tags: []string{"atlas"},
	}); !errors.Is(err, ErrTagStale) {
		t.Fatalf("expected ErrTagStale, got %v", err)
	}

	// Unregistered tag or missing collection must be rejected without creating vocabulary.
	if _, err := v.ApplyEnrichment(EnrichApply{
		Path: "_inbox/unmarked.md", Revision: unmarkedRev, RegistryRevision: q.RegistryRevision,
		Action: "file", Collection: "guides", Title: "Unmarked", Tags: []string{"invented"},
	}); !errors.Is(err, ErrFilingOptions) {
		t.Fatalf("expected ErrFilingOptions for unknown tag, got %v", err)
	}
	if _, err := v.ApplyEnrichment(EnrichApply{
		Path: "_inbox/unmarked.md", Revision: unmarkedRev, RegistryRevision: q.RegistryRevision,
		Action: "file", Collection: "invented-col", Title: "Unmarked", Tags: []string{"atlas"},
	}); !errors.Is(err, ErrFilingOptions) {
		t.Fatalf("expected ErrFilingOptions for missing collection, got %v", err)
	}

	// Filing with a title collision in guides/ picks hash-suffixed filename without overwriting guides/unmarked.md
	// and preserves unmarked inbox body verbatim below the notes marker.
	res, err := v.ApplyEnrichment(EnrichApply{
		Path: "_inbox/unmarked.md", Revision: unmarkedRev, RegistryRevision: q.RegistryRevision,
		Action: "file", Collection: "guides", Title: "Unmarked", Description: "Extracted summary.", Tags: []string{"atlas"},
	})
	if err != nil {
		t.Fatalf("expected hash-suffixed filing, got %v", err)
	}
	if res.Path == "guides/unmarked.md" || !strings.HasPrefix(res.Path, "guides/unmarked-") {
		t.Fatalf("unexpected collision-safe destination: %s", res.Path)
	}
	if existing, _ := v.ReadFile("guides/unmarked.md"); string(existing) != initial["guides/unmarked.md"] {
		t.Fatal("existing guides/unmarked.md was overwritten")
	}
	filedRaw, _ := v.ReadFile(res.Path)
	if !bytes.Contains(filedRaw, []byte("Extracted summary.\n\n<!-- /llm-managed -->\nUnmarked user paragraph.\n")) {
		t.Fatalf("unmarked body not preserved below marker:\n%s", filedRaw)
	}

	// Wildcard entry in web_search_allowlist.yaml must be rejected.
	if err := os.WriteFile(filepath.Join(v.Name(), searchAllowlistPath), []byte("- '*.example'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.readSearchAllowlist(); !errors.Is(err, ErrSearchAllowlist) {
		t.Fatalf("expected ErrSearchAllowlist for wildcard, got %v", err)
	}
}

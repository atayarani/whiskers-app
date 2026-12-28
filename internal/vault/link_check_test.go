package vault

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLinkCheck(t *testing.T) {
	var requests, active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Referer() != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request metadata: %s %v", r.Method, r.Header)
		}
		requests.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		w.Header().Set("Set-Cookie", "test=not-retained")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/204", http.StatusFound)
		case "/private":
			http.Redirect(w, r, "http://127.0.0.1/404", http.StatusFound)
		default:
			code, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
			if err != nil {
				t.Errorf("unexpected path %s", r.URL.Path)
				return
			}
			w.WriteHeader(code)
		}
	}))
	defer server.Close()
	client := linkClient()
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch address {
		case "fixture.example:80":
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		case "timeout.example:80":
			return nil, context.DeadlineExceeded
		default:
			return dialPublicLink(ctx, network, address)
		}
	}
	const base = "http://fixture.example/"
	files := map[string]string{
		"AGENTS.md":         testMarker + "\n",
		"_inbox/CONTEXT.md": "# Inbox\n",
		"pages/README.md":   "# Pages\nFixture.\n",
	}
	add := func(path, link string) {
		files[path] = "---\nurl: " + link + "\n---\n<!-- /llm-managed -->\nPrivate fixture text.\n"
	}
	cases := map[string]struct {
		link, category string
		status         int
	}{
		"404":      {base + "404#a", "confirmed", 404},
		"410":      {base + "410", "confirmed", 410},
		"451":      {base + "451", "confirmed", 451},
		"401":      {base + "401", "auth", 401},
		"403":      {base + "403", "auth", 403},
		"429":      {base + "429", "rate", 429},
		"408":      {base + "408", "transient", 408},
		"503":      {base + "503", "transient", 503},
		"400":      {base + "400", "other", 400},
		"timeout":  {"http://timeout.example/", "transient", 0},
		"private":  {base + "private", "skipped", 0},
		"userpass": {"http://user:pass@fixture.example/", "skipped", 0},
	}
	for name, tc := range cases {
		add("pages/"+name+".md", tc.link)
	}
	add("_inbox/duplicate.md", base+"404#b")
	add("pages/ok.md", base+"redirect")
	add("_trash/skip.md", base+"418")
	dir := t.TempDir()
	for name, data := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	data, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("snapshot requested a saved link")
	}
	report, err := checkLinks(t.Context(), data, client)
	if err != nil || report.Total != len(cases)+1 || report.OK != 1 || len(report.Findings) != len(cases) || peak.Load() > 4 || requests.Load() != 12 {
		t.Fatalf("unexpected report %+v, requests %d, peak %d, error %v", report, requests.Load(), peak.Load(), err)
	}
	for _, finding := range report.Findings {
		name := ""
		for _, bookmark := range finding.Bookmarks {
			if finding.Category == "confirmed" && strings.HasPrefix(bookmark.Path, "pages/") {
				if bookmark.Revision != Revision([]byte(files[bookmark.Path])) {
					t.Errorf("incorrect correction revision for %s", bookmark.Path)
				}
			} else if bookmark.Revision != "" {
				t.Errorf("offered a correction for %s (%s)", bookmark.Path, finding.Category)
			}
			if strings.HasPrefix(bookmark.Path, "pages/") {
				name = strings.TrimSuffix(filepath.Base(bookmark.Path), ".md")
			}
		}
		want, found := cases[name]
		if !found || finding.Category != want.category || finding.Status != want.status || (len(finding.Bookmarks) == 2) != (name == "404") {
			t.Errorf("unexpected finding: %+v", finding)
		}
		delete(cases, name)
	}
	if len(cases) != 0 {
		t.Fatalf("missing findings: %+v", cases)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := checkLinks(ctx, data, client); !errors.Is(err, context.Canceled) || requests.Load() != 12 {
		t.Fatalf("canceled check sent requests or returned the wrong error: %v", err)
	}
	gotFiles := map[string]string{}
	if err := fs.WalkDir(v.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := v.ReadFile(name)
		gotFiles[name] = string(raw)
		return err
	}); err != nil || !reflect.DeepEqual(gotFiles, files) {
		t.Fatalf("link check changed the fixture: %v", err)
	}
}

func TestLinkCheckCancelInFlight(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	defer server.CloseClientConnections()
	client := linkClient()
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := checkLinks(ctx, Snapshot{Bookmarks: []Bookmark{{URL: "http://fixture.example/slow", Kind: "filed"}}}, client)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("link check did not send the request")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled link check, got %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("the server did not observe request cancellation")
	}
}

func TestLinkCheckAddressPolicy(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.100.100.200", "192.0.2.1", "::1", "::ffff:127.0.0.1", "64:ff9b::a00:1", "fe80::1%en0", "2002:7f00:1::"} {
		if publicLinkIP(netip.MustParseAddr(addr)) {
			t.Errorf("accepted nonpublic address %s", addr)
		}
	}
	for _, addr := range []string{"8.8.8.8", "2606:4700::1111"} {
		if !publicLinkIP(netip.MustParseAddr(addr)) {
			t.Errorf("rejected public address %s", addr)
		}
	}
}

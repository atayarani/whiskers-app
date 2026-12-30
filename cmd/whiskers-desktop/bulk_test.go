package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestParseGitStatus(t *testing.T) {
	out := "# branch.oid abc\n# branch.head main\n# branch.ab +2 -1\n1 .M N... 100644 100644 100644 a b notes/one.md\n? _inbox/new.md\n"
	if got := parseGitStatus(out); got != (GitStatus{Repository: true, Changed: 2, Ahead: 2, Behind: 1}) {
		t.Fatalf("got %+v", got)
	}
	if got := parseGitStatus("# branch.oid abc\n"); got != (GitStatus{Repository: true}) {
		t.Fatalf("clean: %+v", got)
	}
}

// A downloaded folder can name commands that git status runs, so the portable reader must not run git.
func TestPortableReaderRunsNoGit(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	view := &BookmarkView{client: localClient(), portable: &portableReader{}}
	view.session().vault = dir
	if got, err := view.GitStatus(t.Context()); err != nil || got != (GitStatus{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

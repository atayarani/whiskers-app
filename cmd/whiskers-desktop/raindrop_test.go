package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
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
		{URL: "https://example.test/atlas?region=1&zoom=2#north", Title: "Field Atlas <em>", Collection: "Field & Trail", Folders: []string{"Field & Trail"}, Tags: []string{"maps", "café"}, Captured: "2023-11-14T22:13:20Z", Status: "new"},
		{URL: "https://example.test/existing", Title: "Existing cabin", Collection: "Cabins", Folders: []string{"Field & Trail", "Cabins"}, Status: "duplicate", Reason: "Already in the vault"},
		{URL: "https://example.test/atlas?region=1&zoom=2#north", Title: "Repeat atlas", Collection: "Cabins", Folders: []string{"Field & Trail", "Cabins"}, Status: "duplicate", Reason: "Earlier in this export"},
		{URL: "http://", Title: "Invalid URL", Collection: "Cabins", Folders: []string{"Field & Trail", "Cabins"}, Status: "invalid", Reason: "Invalid HTTP or HTTPS URL"},
		{URL: "javascript:alert(1)", Title: "Not a web bookmark", Collection: "Cabins", Folders: []string{"Field & Trail", "Cabins"}, Status: "skipped", Reason: "Not an HTTP or HTTPS URL"},
		{Title: "Missing URL", Collection: "Field & Trail", Folders: []string{"Field & Trail"}, Status: "skipped", Reason: "No URL"},
		{URL: "https://example.test/atlas?region=1&zoom=2#south", Title: "South atlas", Status: "new"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %+v\nwant %+v", rows, want)
	}
	view.session().vault = "/wrong-vault"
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

func TestRaindropMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("mapping attempted a write: %s %s", r.Method, r.URL)
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/bookmarks.json":
			fmt.Fprint(w, `{"vault":"/fixture","bookmarks":[{"url":"https://example.test/duplicate"}],"collections":[{"name":"guides","kind":"user"},{"name":"guides/maps","kind":"user"},{"name":"_inbox","kind":"system"}]}`)
		case "/v1/desktop/tags":
			if r.Header.Get("Authorization") != "Bearer fixture-token" || r.URL.Query().Get("vault") != "/fixture" {
				t.Errorf("incorrect tag catalog authorization")
			}
			fmt.Fprint(w, `{"tags":[{"name":"atlas","aliases":["maps","shared"]},{"name":"reference","aliases":["shared"]}]}`)
		default:
			t.Errorf("unexpected mapping request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	export := `<!DOCTYPE NETSCAPE-Bookmark-file-1><DL>
	  <DT><H3>Guides</H3><DL><DT><H3>Maps</H3><DL>
	    <DT><A HREF="https://example.test/one" TAGS="Maps,atlas,Climbing">One</A>
	  </DL></DL>
	  <DT><H3>Trips</H3><DL><DT><H3>Maps</H3><DL>
	    <DT><A HREF="https://example.test/two" TAGS="shared">Two</A>
	    <DT><A HREF="https://example.test/duplicate" TAGS="ignoreme">Duplicate</A>
	  </DL></DL>
	</DL>`
	readOnly := newBookmarkView(server.URL, "/fixture", "")
	if _, err := readOnly.PrepareRaindropMapping(t.Context(), export); err == nil {
		t.Fatal("allowed mapping without a desktop token")
	}
	view := newBookmarkView(server.URL, "/fixture", "fixture-token")
	preview, err := view.PrepareRaindropMapping(t.Context(), export)
	if err != nil || preview.MappingError != "" {
		t.Fatalf("preview failed: %v %+v", err, preview)
	}
	m := preview.Mappings
	if len(m) != 6 || m[0].Target != "guides/maps" || m[1].Target != "atlas" || m[2].Target != "atlas" || m[3].Action != "" || m[4].Action != "" || m[5].Action != "" {
		t.Fatalf("unexpected mappings: %+v", m)
	}
	if _, err := view.ApproveRaindropMapping(t.Context(), export, m); err == nil {
		t.Fatal("approved unresolved vocabulary")
	}
	m[3].Action, m[3].Target = "new", "climbing"
	m[4].Action, m[4].Target = "new", "guides/trip-maps"
	m[5].Action = "skip"
	if _, err := view.ApproveRaindropMapping(t.Context(), export, m); err == nil || !strings.Contains(err.Error(), "description") {
		t.Fatalf("missing description was not refused: %v", err)
	}
	m[3].Detail = "Climbing routes and trip reports."
	for _, boundary := range []string{"", "# Heading", "One line\nAnother line"} {
		m[4].Detail = boundary
		if _, err := view.ApproveRaindropMapping(t.Context(), export, m); err == nil || !strings.Contains(err.Error(), "boundary") {
			t.Fatalf("invalid boundary was not refused: %q: %v", boundary, err)
		}
	}
	m[4].Detail = "Trip route maps, excluding general reference atlases."
	checks := []struct {
		index          int
		action, target string
	}{
		{0, "existing", "_inbox"}, {3, "new", "maps"}, {4, "new", "guides/maps"}, {4, "new", "absent/trip-maps"},
	}
	for _, check := range checks {
		changed := slices.Clone(m)
		changed[check.index].Action, changed[check.index].Target = check.action, check.target
		if _, err := view.ApproveRaindropMapping(t.Context(), export, changed); err == nil {
			t.Fatalf("accepted invalid or stale target: %+v", check)
		}
	}
	plan, err := view.ApproveRaindropMapping(t.Context(), export, m)
	if err != nil || len(plan.Rows) != 2 || len(plan.Additions) != 2 || plan.Rows[0].Collection != "guides/maps" || !slices.Equal(plan.Rows[0].Tags, []string{"atlas", "climbing"}) || plan.Rows[1].Collection != "guides/trip-maps" || len(plan.Rows[1].Tags) != 0 {
		t.Fatalf("wrong plan: %+v %v", plan, err)
	}
}

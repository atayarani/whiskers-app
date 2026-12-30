package main

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/atayarani/whiskers/internal/vault"
)

// These tests use a temporary HOME, fixture vaults, and ports that the system selects.

var buildHelper = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "whiskers-helper-*")
	if err != nil {
		return "", err
	}
	helper := filepath.Join(dir, "whiskers-companion")
	out, err := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", helper, "../whiskers-companion").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	return helper, nil
})

// TestMain builds the helper before any test changes HOME, so that the build uses the real Go cache.
func TestMain(m *testing.M) {
	_, _ = buildHelper()
	code := m.Run()
	if helper, err := buildHelper(); err == nil {
		_ = os.RemoveAll(filepath.Dir(helper))
	}
	os.Exit(code)
}

const (
	testVaultMarker = "# Bookmarks Vault — Test Fixture"
	liveVaultMarker = "# Bookmarks Vault — Agent Contract"
	atlas           = "---\nurl: https://maps.example/atlas\ntitle: Atlas\ntags: [maps]\n---\nAtlas.\n<!-- /llm-managed -->\nPrivate note.\n"
)

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	return home
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func fixtureVault(t *testing.T, marker string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "Fixture Vault")
	write(t, filepath.Join(dir, "AGENTS.md"), marker+"\n", 0600)
	write(t, filepath.Join(dir, "tags.yaml"), "tags: [{name: maps}]\n", 0600)
	write(t, filepath.Join(dir, "guides", "README.md"), "# Guides\nMaps.\n", 0600)
	write(t, filepath.Join(dir, "guides", "atlas.md"), atlas, 0600)
	if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func treeHash(t *testing.T, dir string) string {
	t.Helper()
	hash := sha256.New()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fmt.Fprintln(hash, path, entry.Type())
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			hash.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func genericView(t *testing.T, port int, folder string) *BookmarkView {
	t.Helper()
	helper, err := buildHelper()
	if err != nil {
		t.Fatal(err)
	}
	view := &BookmarkView{client: localClient(), portable: &portableReader{helper: helper}, port: port,
		pickDir: func() (string, error) { return folder, nil }}
	t.Cleanup(view.close)
	return view
}

func choose(t *testing.T, view *BookmarkView, readOnly bool) DesktopStatus {
	t.Helper()
	if changed, err := view.ChooseVault(t.Context(), readOnly); !changed || err != nil {
		t.Fatalf("choose vault: %v %v", changed, err)
	}
	return view.Status()
}

// service starts a companion that the app does not own, as a LaunchAgent does. The result stops it.
func service(t *testing.T, dir string, port int, args ...string) (stop func()) {
	t.Helper()
	helper, err := buildHelper()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(helper, append([]string{"-test-vault", dir, "-port", strconv.Itoa(port)}, args...)...)
	cmd.Env = []string{}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(stop)
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || !strings.Contains(line, "listening at") {
		t.Fatalf("service did not start: %q %v", line, err)
	}
	return stop
}

func listening(port int) bool {
	conn, err := net.Dial("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err == nil {
		conn.Close()
	}
	return err == nil
}

func locked(t *testing.T, dir string) bool {
	t.Helper()
	held, err := lockHeld(dir)
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func TestDesktopConfig(t *testing.T) {
	isolate(t)
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	path, err := configFile(false)
	if err != nil || path != filepath.Join(base, "whiskers", "desktop.json") {
		t.Fatalf("XDG path: %s %v", path, err)
	}
	if test, _ := configFile(true); test == path {
		t.Fatal("test and live preferences share a file")
	}
	want := desktopConfig{Vault: "/vaults/a", Port: 45000, TokenFile: "/private/token"}
	for range 2 { // a second save replaces the file
		if err := saveDesktopConfig(path, want); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := readDesktopConfig(path); got != want || err != nil {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	for name, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("mode of %s: %v %v", name, info.Mode(), err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary files remain: %v", entries)
	}
	refuse := func(label string) {
		t.Helper()
		if _, err := readDesktopConfig(path); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("accepted %s: %v", label, err)
		}
	}
	for label, body := range map[string]string{
		"unknown field": `{"vault":"/a","port":1,"token":"x"}`,
		"relative path": `{"vault":"a","port":1}`,
		"no port":       `{"vault":"/a"}`,
		"trailing data": `{"vault":"/a","port":1}{}`,
		"too large":     `{"vault":"/` + strings.Repeat("a", configLimit) + `","port":1}`,
	} {
		write(t, path, body, 0600)
		refuse(label)
	}
	write(t, path, `{"vault":"/a","port":1}`, 0600)
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	refuse("a shared file")
	other := filepath.Join(t.TempDir(), "other.json")
	write(t, other, `{"vault":"/a","port":1}`, 0600)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	refuse("a link")
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	refuse("a shared folder")
	if err := saveDesktopConfig(path, want); err == nil {
		t.Fatal("saved into a shared folder")
	}
}

func TestManagedSession(t *testing.T) {
	home := isolate(t)
	dir := fixtureVault(t, testVaultMarker)
	before := treeHash(t, dir)
	port := freePort(t)

	first := genericView(t, port, dir)
	first.restore(t.Context())
	if status := first.Status(); status.Vault != "" || status.Writable || status.Reason != "" {
		t.Fatalf("first launch: %+v", status)
	}
	status := choose(t, first, false)
	if !status.Writable || status.Owner != "app" || !status.Test || status.Vault != dir {
		t.Fatalf("managed session: %+v", status)
	}
	if !locked(t, dir) || treeHash(t, dir) != before {
		t.Fatal("setup must take the writer lock and must not change the vault")
	}
	config := filepath.Join(home, ".config", "whiskers", "desktop-test.json")
	saved, err := readDesktopConfig(config)
	if err != nil || saved.Vault != dir || saved.Port != port || saved.TokenFile != filepath.Join(filepath.Dir(config), "desktop-test-token") {
		t.Fatalf("saved preference: %+v %v", saved, err)
	}
	token, err := desktopToken(saved.TokenFile, true)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(config); strings.Contains(string(raw), token) {
		t.Fatal("the preference holds the token")
	}
	if _, err := os.Lstat(filepath.Join(home, ".config", "whiskers", "desktop.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a test vault changed the live preference: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "Library", "LaunchAgents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup touched LaunchAgents: %v", err)
	}

	if _, err := first.CaptureURL(t.Context(), "https://docs.example/persisted", "Persisted"); err != nil {
		t.Fatal(err)
	}
	backup, err := first.Backup(t.Context())
	if err != nil || !strings.HasPrefix(backup, filepath.Join(home, ".local", "state", "whiskers-test", "backups")+string(filepath.Separator)) {
		t.Fatalf("backup through the companion: %q %v", backup, err)
	}
	for name, part := range map[string]string{"guides/atlas.md": "Private note.", "tags.yaml": "maps"} {
		if data, err := os.ReadFile(filepath.Join(backup, "vault", name)); !strings.Contains(string(data), part) {
			t.Fatalf("backup of %s: %q %v", name, data, err)
		}
	}

	child := first.session().child
	first.close()
	if !child.exited() || listening(port) || locked(t, dir) {
		t.Fatal("the managed companion did not stop with the app")
	}

	// An interrupted move leaves the original only in a staging folder.
	write(t, filepath.Join(dir, "guides", ".whiskers-move-X", "lost.md"), "---\nurl: https://lost.example/\n---\n", 0600)
	second := genericView(t, port, "")
	second.restore(t.Context())
	status = second.Status()
	if !status.Writable || status.Vault != dir || !strings.Contains(status.Notice, "guides/lost.md") {
		t.Fatalf("relaunch: %+v", status)
	}
	data, err := second.List(t.Context())
	if err != nil || !strings.Contains(string(data), "docs.example/persisted") {
		t.Fatalf("the edit did not persist: %v", err)
	}

	// A stale edit cannot replace a newer change.
	revision := vault.Revision([]byte(atlas))
	newer := strings.Replace(atlas, "title: Atlas", "title: Newer", 1)
	write(t, filepath.Join(dir, "guides", "atlas.md"), newer, 0600)
	title := "Older"
	stale, err := second.EditBookmark(t.Context(), "guides/atlas.md", revision, vault.BookmarkChanges{Title: &title})
	if !stale || err != nil {
		t.Fatalf("stale edit: %v %v", stale, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "guides", "atlas.md")); string(got) != newer {
		t.Fatal("a stale edit changed the file")
	}

	// A stopped companion leaves browsing available and can be started again.
	second.session().child.stop()
	if status := second.Status(); status.Writable || !strings.Contains(status.Reason, "stopped") {
		t.Fatalf("stopped companion: %+v", status)
	}
	if data, err := second.List(t.Context()); err != nil || !strings.Contains(string(data), "Newer") {
		t.Fatalf("browsing after the companion stopped: %v", err)
	}
	if err := second.Reconnect(t.Context()); err != nil || !second.Status().Writable {
		t.Fatalf("reconnect: %+v %v", second.Status(), err)
	}

	// Another folder at the same path blocks changes.
	if err := os.Rename(dir, dir+" moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := second.CaptureURL(t.Context(), "https://docs.example/substituted", ""); err == nil || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("substituted folder: %v", err)
	}
}

// changes calls every method that can change a vault.
func changes(t *testing.T, view *BookmarkView) map[string]error {
	ctx := t.Context()
	rev := strings.Repeat("a", 64)
	results := map[string]error{"Move": view.Move(ctx, "trash", "guides/atlas.md", vault.Revision([]byte(atlas)))}
	_, results["CaptureURL"] = view.CaptureURL(ctx, "https://docs.example/no", "")
	_, results["FileCapture"] = view.FileCapture(ctx, "_inbox/a.md", rev, "guides", nil)
	results["MoveToCollection"] = view.MoveToCollection(ctx, "guides/atlas.md", rev, "guides")
	_, results["AddTag"] = view.AddTag(ctx, "create", "new", "New", rev)
	_, results["ApplyTag"] = view.ApplyTag(ctx, "confirmation")
	_, results["ApplyCollectionMerge"] = view.ApplyCollectionMerge(ctx, "confirmation")
	_, results["SaveCollection"] = view.SaveCollection(ctx, "create", ".", rev, "new", "New things.")
	title := "No"
	_, results["EditBookmark"] = view.EditBookmark(ctx, "guides/atlas.md", vault.Revision([]byte(atlas)), vault.BookmarkChanges{Title: &title})
	_, results["ConfirmBrokenMove"] = view.ConfirmBrokenMove(ctx, "confirmation")
	results["Undo"] = view.Undo(ctx, "id")
	_, results["ApplyReview"] = view.ApplyReview(ctx, "guides/atlas.md", rev, vault.ReviewDecision{})
	_, results["ApplyEnrichment"] = view.ApplyEnrichment(ctx, vault.EnrichApply{}, "batch")
	_, results["QueueRaindropBatch"] = view.QueueRaindropBatch(ctx, vault.RaindropPlan{}, "batch")
	return results
}

func TestReadOnly(t *testing.T) {
	home := isolate(t)
	dir := fixtureVault(t, testVaultMarker)
	write(t, filepath.Join(dir, "guides", ".whiskers-move-X", "staged.md"), "---\nurl: https://staged.example/\n---\n", 0600)
	before := treeHash(t, dir)
	port := freePort(t)

	check := func(view *BookmarkView) {
		t.Helper()
		for name, err := range changes(t, view) {
			if err == nil {
				t.Fatalf("%s changed a read-only session", name)
			}
		}
		if view.CanManage() || view.CanFileCapture() || view.Status().Writable || view.Status().Reason == "" {
			t.Fatalf("read-only status: %+v", view.Status())
		}
		if data, err := view.List(t.Context()); err != nil || !strings.Contains(string(data), "maps.example") {
			t.Fatalf("browse: %v", err)
		}
		if _, err := view.HealthReport(t.Context()); err != nil {
			t.Fatal(err)
		}
		if backup, err := view.Backup(t.Context()); err != nil || backup == "" {
			t.Fatalf("read-only backup: %v", err)
		}
		if listening(port) || locked(t, dir) || treeHash(t, dir) != before {
			t.Fatal("a read-only session started a writer or changed the vault")
		}
		if _, err := os.Lstat(filepath.Join(home, ".config", "whiskers", "desktop-test-token")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read-only setup made a token: %v", err)
		}
	}

	chosen := genericView(t, port, dir)
	if status := choose(t, chosen, true); !status.Chosen {
		t.Fatalf("read-only choice: %+v", status)
	}
	check(chosen)

	relaunched := genericView(t, port, "")
	relaunched.restore(t.Context())
	check(relaunched)

	forced := genericView(t, port, dir)
	forced.readOnly = true
	forced.restore(t.Context())
	check(forced)
	if err := forced.SetReadOnly(t.Context(), false); err == nil {
		t.Fatal("-read-only was overridden")
	}
	choose(t, forced, false)
	check(forced)

	// The flag blocks direct calls even if a token is present, and sends no request.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	gated := newBookmarkView(server.URL, dir, strings.Repeat("ab", 32))
	gated.readOnly = true
	for name, err := range changes(t, gated) {
		if err == nil {
			t.Fatalf("%s passed the -read-only gate", name)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("read-only calls sent %d requests", requests.Load())
	}
}

func TestExistingService(t *testing.T) {
	token := strings.Repeat("b2", 32)
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, home, dir string, port int)
		reason string // empty means that the app reuses the service
	}{
		{"compatible", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, ".local", "state", "whiskers-test", "desktop-token")
			write(t, file, token+"\n", 0600)
			service(t, dir, port, "-desktop-token-file", file)
		}, ""},
		{"compatible with its own token file", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, ".local", "state", "whiskers-test", "desktop-token")
			write(t, file, token+"\n", 0600)
			// The saved preference still names the token that the app made earlier.
			old := filepath.Join(home, "old-token")
			write(t, old, strings.Repeat("c3", 32), 0600)
			write(t, filepath.Join(home, ".config", "whiskers", "desktop-test.json"),
				fmt.Sprintf(`{"vault":%q,"port":%d,"tokenFile":%q}`, dir, port, old), 0600)
			if err := os.Chmod(filepath.Join(home, ".config", "whiskers"), 0700); err != nil {
				t.Fatal(err)
			}
			service(t, dir, port, "-desktop-token-file", file)
		}, ""},
		{"token file of the vault-bound app", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, ".local", "state", "custom", "desktop-token")
			write(t, file, token+"\n", 0600)
			// The bound app names port 9877. The -port override keeps the test off that port.
			write(t, filepath.Join(home, "Applications", "Whiskers Test.app", "Contents", "Resources", "test-target.json"),
				fmt.Sprintf(`{"port":9877,"vault":%q,"tokenFile":%q}`, dir, file), 0600)
			service(t, dir, port, "-desktop-token-file", file)
		}, ""},
		{"capture only", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, "capture")
			write(t, file, token, 0600)
			service(t, dir, port, "-capture-token-file", file)
		}, "does not allow desktop editing"},
		{"unknown token", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, "custom")
			write(t, file, token, 0600)
			service(t, dir, port, "-desktop-token-file", file)
		}, "does not accept the desktop token"},
		{"read-only", func(t *testing.T, home, dir string, port int) {
			service(t, dir, port)
		}, "does not hold the writer lock"},
		{"other vault", func(t *testing.T, home, dir string, port int) {
			service(t, fixtureVault(t, testVaultMarker), port)
		}, "could not be verified"},
		{"writer on another port", func(t *testing.T, home, dir string, port int) {
			file := filepath.Join(home, "custom")
			write(t, file, token, 0600)
			service(t, dir, freePort(t), "-desktop-token-file", file)
		}, "another writer holds the vault lock"},
		{"capture token reused", func(t *testing.T, home, dir string, port int) {
			state := filepath.Join(home, ".local", "state", "whiskers-test")
			write(t, filepath.Join(state, "desktop-token"), token, 0600)
			write(t, filepath.Join(state, "capture-token"), token, 0600)
		}, "differ from the capture token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := isolate(t)
			dir := fixtureVault(t, testVaultMarker)
			port := freePort(t)
			tc.setup(t, home, dir, port)
			serving, held := listening(port), locked(t, dir)
			view := genericView(t, port, dir)
			status := choose(t, view, false)
			if tc.reason == "" {
				if !status.Writable || status.Owner != "service" || view.session().child != nil {
					t.Fatalf("reuse: %+v", status)
				}
				if _, err := view.CaptureURL(t.Context(), "https://docs.example/service", ""); err != nil {
					t.Fatal(err)
				}
				if _, err := view.Backup(t.Context()); err != nil {
					t.Fatal(err)
				}
				saved, err := readDesktopConfig(filepath.Join(home, ".config", "whiskers", "desktop-test.json"))
				state := filepath.Join(home, ".local", "state")
				want := filepath.Join(state, "whiskers-test", "desktop-token")
				if tc.name == "token file of the vault-bound app" {
					want = filepath.Join(state, "custom", "desktop-token")
				}
				if err != nil || saved.TokenFile != want {
					t.Fatalf("token file: %+v %v", saved, err)
				}
			} else {
				if status.Writable || view.session().child != nil || !strings.Contains(status.Reason, tc.reason) {
					t.Fatalf("recovery: %+v", status)
				}
				if data, err := view.List(t.Context()); err != nil || !strings.Contains(string(data), "maps.example") {
					t.Fatalf("browse during recovery: %v", err)
				}
			}
			view.close()
			if listening(port) != serving || locked(t, dir) != held {
				t.Fatal("the app changed a service that it does not own")
			}
		})
	}
}

func TestUntrustedServiceGetsNoToken(t *testing.T) {
	isolate(t)
	dir := fixtureVault(t, testVaultMarker)
	var authorized atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			authorized.Add(1)
		}
		fmt.Fprintf(w, `{"vault":%q,"bookmarks":[]}`, dir)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	view := genericView(t, port, dir)
	if status := choose(t, view, false); status.Writable || !strings.Contains(status.Reason, "writer lock") {
		t.Fatalf("status: %+v", status)
	}
	if authorized.Load() != 0 {
		t.Fatal("the app sent the token to an unverified service")
	}
}

func TestSavedVaultProblems(t *testing.T) {
	home := isolate(t)
	preference := func(test bool, dir string, port int) {
		t.Helper()
		path, err := configFile(test)
		if err != nil {
			t.Fatal(err)
		}
		if err := saveDesktopConfig(path, desktopConfig{Vault: dir, Port: port}); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(home, "missing vault")
	testDir, liveDir := fixtureVault(t, testVaultMarker), fixtureVault(t, liveVaultMarker)
	link := filepath.Join(home, "vault-link")
	if err := os.Symlink(liveDir, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir, reason string
		port              int
	}{
		{"missing", missing, "Choose the vault again", freePort(t)},
		{"test vault in the live preference", testDir, "other vault type", freePort(t)},
		{"test port for a live vault", liveDir, "stay separate", testPort},
		{"replaced by a link", link, "another folder", freePort(t)},
	} {
		preference(false, tc.dir, tc.port)
		view := genericView(t, 0, "")
		view.restore(t.Context())
		if status := view.Status(); status.Writable || view.session().child != nil || !strings.Contains(status.Reason, tc.reason) {
			t.Fatalf("%s: %+v", tc.name, status)
		}
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the app created a missing vault: %v", err)
	}
	if _, err := genericView(t, 0, t.TempDir()).ChooseVault(t.Context(), false); err == nil {
		t.Fatal("accepted a folder without a marker")
	}

	// A live vault uses the live preference and a live token.
	view := genericView(t, freePort(t), liveDir)
	if status := choose(t, view, false); !status.Writable || status.Test {
		t.Fatalf("live vault: %+v", status)
	}
	saved, err := readDesktopConfig(filepath.Join(home, ".config", "whiskers", "desktop.json"))
	if err != nil || saved.Vault != liveDir || filepath.Base(saved.TokenFile) != "desktop-token" {
		t.Fatalf("live preference: %+v %v", saved, err)
	}
	if err := view.SetReadOnly(t.Context(), true); err != nil || view.Status().Writable || locked(t, liveDir) {
		t.Fatalf("open read-only: %+v %v", view.Status(), err)
	}
	if err := view.SetReadOnly(t.Context(), false); err != nil || !view.Status().Writable {
		t.Fatalf("enable editing: %+v %v", view.Status(), err)
	}
}

func TestStoppedServiceGetsNoToken(t *testing.T) {
	home := isolate(t)
	dir := fixtureVault(t, testVaultMarker)
	port := freePort(t)
	file := filepath.Join(home, ".local", "state", "whiskers-test", "desktop-token")
	write(t, file, strings.Repeat("b2", 32), 0600)
	// Each call that can be first after the service stops must notice it.
	for name, first := range map[string]func(*testing.T, *BookmarkView){
		"status": func(_ *testing.T, view *BookmarkView) { view.Status() },
		"undo status": func(_ *testing.T, view *BookmarkView) {
			_, _ = view.UndoStatus(t.Context())
		},
		"backup": func(t *testing.T, view *BookmarkView) {
			if backup, err := view.Backup(t.Context()); err != nil || backup == "" {
				t.Fatalf("backup after the service stopped: %v", err)
			}
		},
		"changes": func(t *testing.T, view *BookmarkView) {
			for name, err := range changes(t, view) {
				if err == nil {
					t.Fatalf("%s passed after the service stopped", name)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			stop := service(t, dir, port, "-desktop-token-file", file)
			view := genericView(t, port, dir)
			if status := choose(t, view, false); !status.Writable || status.Owner != "service" {
				t.Fatalf("reuse: %+v", status)
			}
			stop()
			// Another process takes the port of the stopped service.
			listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
			if err != nil {
				t.Fatal(err)
			}
			var authorized atomic.Int32
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					authorized.Add(1)
				}
				fmt.Fprintf(w, `{"vault":%q,"bookmarks":[]}`, dir)
			})}
			go func() { _ = server.Serve(listener) }()
			defer server.Close()

			first(t, view)
			status := view.Status()
			if status.Writable || status.Owner != "" || status.Companion != "" || !strings.Contains(status.Reason, "stopped") || view.CanManage() {
				t.Fatalf("stopped service: %+v", status)
			}
			_, _ = view.UndoStatus(t.Context())
			changes(t, view)
			if _, err := view.Backup(t.Context()); err != nil {
				t.Fatal(err)
			}
			if data, err := view.List(t.Context()); err != nil || !strings.Contains(string(data), "maps.example") {
				t.Fatalf("browse from the files: %v", err)
			}
			if authorized.Load() != 0 {
				t.Fatalf("the app sent the token %d times", authorized.Load())
			}
			server.Close()
			if err := view.Reconnect(t.Context()); err != nil || !view.Status().Writable {
				t.Fatalf("retry: %+v %v", view.Status(), err)
			}
			view.close()
		})
	}
}

func TestRelaunchOpensTheLastChosenVault(t *testing.T) {
	isolate(t)
	testDir, liveDir := fixtureVault(t, testVaultMarker), fixtureVault(t, liveVaultMarker)
	port := freePort(t)
	for _, chosen := range []string{liveDir, testDir, liveDir} {
		view := genericView(t, port, chosen)
		choose(t, view, false)
		view.close()
		relaunched := genericView(t, port, "")
		relaunched.restore(t.Context())
		if status := relaunched.Status(); status.Vault != chosen || !status.Writable {
			t.Fatalf("chose %s, relaunch opened %+v", chosen, status)
		}
		relaunched.close()
	}
}

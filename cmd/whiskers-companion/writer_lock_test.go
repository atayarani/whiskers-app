package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCompanionWriterLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	helper := filepath.Join(t.TempDir(), "whiskers-companion")
	build := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", helper, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build companion: %v\n%s", err, out)
	}
	fixture := func() string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(testMarker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	const url = "https://docs.example/lock-check"
	dir := fixture()
	if err := os.WriteFile(filepath.Join(dir, "_inbox", "sample.md"), []byte("---\nurl: "+url+"\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "vault-alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	capture := "WHISKERS_CAPTURE_TOKEN=" + strings.Repeat("a1", 32)
	management := "WHISKERS_DESKTOP_TOKEN=" + strings.Repeat("b2", 32)
	command := func(path string, env ...string) *exec.Cmd {
		// Each process requests a free port. Only the vault lock can cause contention.
		cmd := exec.CommandContext(ctx, helper, "-test-vault", path, "-port", "0")
		cmd.Env = append([]string{}, env...)
		return cmd
	}
	start := func(cmd *exec.Cmd) (address string, stop func()) {
		t.Helper()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		stop = func() {
			if !stopped {
				stopped = true
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		line, err := bufio.NewReader(stdout).ReadString('\n')
		rest, listening := strings.CutPrefix(line, "Whiskers companion listening at ")
		address, _, found := strings.Cut(rest, " for ")
		if err != nil || !listening || !found {
			t.Fatalf("companion did not start: %q (%v)", line, err)
		}
		return address, stop
	}
	reject := func(cmd *exec.Cmd) {
		t.Helper()
		out, err := cmd.CombinedOutput()
		var exited *exec.ExitError
		if !errors.As(err, &exited) || exited.ExitCode() != 1 || !strings.Contains(string(out), "a write-enabled companion already holds the vault lock") || strings.Contains(string(out), "listening at") {
			t.Fatalf("expected a writer lock rejection before listening: %v\n%s", err, out)
		}
	}

	_, stopWriter := start(command(dir, capture))
	reject(command(dir, management))
	reject(command(alias, management))
	start(command(fixture(), capture))

	reader, _ := start(command(alias))
	client := http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get(reader + "/bookmarks.json")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var data struct{ Bookmarks []struct{ URL string } }
	if err := json.NewDecoder(response.Body).Decode(&data); response.StatusCode != 200 || err != nil || len(data.Bookmarks) != 1 || data.Bookmarks[0].URL != url {
		t.Fatalf("read-only server could not browse a locked vault: HTTP %d, %+v (%v)", response.StatusCode, data, err)
	}
	snapshot := exec.CommandContext(ctx, helper, "-snapshot-vault", alias)
	snapshot.Env = []string{management}
	out, err := snapshot.CombinedOutput()
	if err != nil || !strings.Contains(string(out), url) {
		t.Fatalf("Finder helper could not browse a locked vault: %v\n%s", err, out)
	}

	stopWriter()
	start(command(alias, management))
	reject(command(dir, capture))
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("writer lock left files in the vault: %v (%v)", files, err)
	}
}

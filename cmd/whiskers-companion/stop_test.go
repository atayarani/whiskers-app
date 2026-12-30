package main

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The app reads the log of its companion through a pipe. If the app dies, a later log line must not
// stop the companion, which can be in the middle of a write.
func TestManagedCompanionSurvivesBrokenLogPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	helper := filepath.Join(t.TempDir(), "whiskers-companion")
	build := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", helper, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build companion: %v\n%s", err, out)
	}
	dir := t.TempDir()
	collection := filepath.Join(dir, "guides")
	for _, folder := range []string{filepath.Join(dir, "_inbox"), collection} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		filepath.Join(dir, "AGENTS.md"):        testMarker + "\n",
		filepath.Join(collection, "README.md"): "# Guides\n",
		filepath.Join(dir, "token"):            strings.Repeat("b2", 32),
	} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	logReader, logWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, helper, "-test-vault", dir, "-port", "0",
		"-desktop-token-file", filepath.Join(dir, "token"), "-stop-on-stdin-close")
	cmd.Env = []string{}
	cmd.Stderr = logWriter
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	rest, _ := strings.CutPrefix(line, "Whiskers companion listening at ")
	address, _, found := strings.Cut(rest, " for ")
	if err != nil || !found {
		t.Fatalf("companion did not start: %q %v", line, err)
	}
	logWriter.Close()
	logReader.Close() // the app is gone

	// An unreadable collection makes the companion write a log line.
	if err := os.Chmod(collection, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(collection, 0700) })
	client := http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	for range 2 {
		response, err := client.Get(address + "/bookmarks.json")
		if err != nil {
			t.Fatalf("the companion stopped after a log line: %v", err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected a read error that the companion logs: %d", response.StatusCode)
		}
	}
	client.CloseIdleConnections()
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the companion did not exit cleanly: %v", err)
	}
}

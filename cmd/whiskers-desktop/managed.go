package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// listeningPrefix starts the line that the companion prints when it is ready.
const listeningPrefix = "Whiskers companion listening at "

// managedCompanion is a companion that this app started for the desktop session. The app stops only
// this process. The companion also stops if the app dies, because its standard input then closes.
type managedCompanion struct {
	base   string
	stdin  io.Closer
	done   chan struct{}
	output *tail
}

// tail keeps the last part of the companion log for error messages.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - 4096; extra > 0 {
		t.data = t.data[extra:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.data))
}

// recovery returns the log lines about interrupted moves.
func (m *managedCompanion) recovery() string {
	var lines []string
	for line := range strings.SplitSeq(m.output.String(), "\n") {
		if strings.Contains(line, "recover") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// startCompanion starts the bundled helper with a clean environment. The helper takes the vault writer
// lock before it listens, so it can never become a second writer.
func startCompanion(helper, vaultFlag, vault string, port int, tokenFile string) (*managedCompanion, error) {
	cmd := exec.Command(helper, vaultFlag, vault, "-port", strconv.Itoa(port),
		"-desktop-token-file", tokenFile, "-stop-on-stdin-close")
	cmd.Env = []string{}
	output := &tail{}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// One pipe keeps the order, so that all recovery messages arrive before the ready line.
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	m := &managedCompanion{stdin: stdin, done: make(chan struct{}), output: output}
	ready := make(chan string, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		for {
			line, err := reader.ReadString('\n')
			if strings.HasPrefix(line, listeningPrefix) || err != nil {
				ready <- line
				break
			}
			_, _ = output.Write([]byte(line))
		}
		_, _ = io.Copy(output, reader)
		_ = cmd.Wait()
		close(m.done)
	}()
	select {
	case line := <-ready:
		rest, ok := strings.CutPrefix(line, listeningPrefix)
		address, _, found := strings.Cut(rest, " for ")
		if ok && found {
			m.base = address
			return m, nil
		}
	case <-time.After(30 * time.Second):
	}
	m.stop()
	if message := output.String(); message != "" {
		return nil, fmt.Errorf("the bundled companion did not start: %s", message)
	}
	return nil, errors.New("the bundled companion did not start")
}

func (m *managedCompanion) exited() bool {
	select {
	case <-m.done:
		return true
	default:
		return false
	}
}

// stop asks the companion to finish its requests and exit. It does not kill a companion that is still
// writing. That companion exits when the write is complete.
func (m *managedCompanion) stop() {
	_ = m.stdin.Close()
	select {
	case <-m.done:
	case <-time.After(30 * time.Second):
	}
}

package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"
)

// portableReader reads a vault through the bundled helper without a network listener.
type portableReader struct{ helper string }

func (v *BookmarkView) CanChooseVault() bool { return v.portable != nil }

func (p *portableReader) run(ctx context.Context, mode, vault string) ([]byte, error) {
	if vault == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.helper, mode, vault)
	cmd.Env = []string{}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(stdout, maxBookmarkBytes+1))
	if err != nil || len(body) > maxBookmarkBytes {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil {
		return nil, err
	}
	if len(body) > maxBookmarkBytes {
		return nil, errors.New("bookmark response exceeds 8 MiB")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if waitErr != nil {
		return nil, errors.New("could not read the vault: check the AGENTS.md marker and the _inbox directory")
	}
	return body, nil
}

// backup runs the helper, which takes the writer lock for the time of the copy.
func (p *portableReader) backup(ctx context.Context, vault, parent string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, bulkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.helper, "-backup-vault", vault, "-backup-dir", parent)
	cmd.Env = []string{}
	var stderr tail
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New(cmp.Or(stderr.String(), err.Error()))
	}
	return strings.TrimSpace(string(out)), nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type portableReader struct {
	helper string
	mu     sync.Mutex
	vault  string
}

func (v *BookmarkView) CanChooseVault() bool { return v.portable != nil }

func (v *BookmarkView) ChooseVault(ctx context.Context) (json.RawMessage, error) {
	if !v.CanChooseVault() {
		return nil, errors.New("this app has a fixed vault")
	}
	p := v.portable
	p.mu.Lock()
	defer p.mu.Unlock()
	folder, err := application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).CanChooseFiles(false).
		SetTitle("Choose a Whiskers vault").PromptForSingleSelection()
	if err != nil || folder == "" {
		return nil, err
	}
	vault, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return nil, err
	}
	data, err := p.read(ctx, vault)
	if err == nil {
		p.vault = vault
	}
	return data, err
}

func (p *portableReader) read(ctx context.Context, vault string) (json.RawMessage, error) {
	body, err := p.run(ctx, "-snapshot-vault", vault)
	if body == nil || err != nil {
		return nil, err
	}
	return validateSnapshot(body, vault)
}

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

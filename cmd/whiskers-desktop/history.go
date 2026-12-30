package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type UndoStatus struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Files int    `json:"files"`
}

// UndoStatus reports the latest change that the companion can reverse. An empty ID means none.
func (v *BookmarkView) UndoStatus(ctx context.Context) (UndoStatus, error) {
	var status UndoStatus
	if !v.CanFileCapture() {
		return status, nil
	}
	raw, err := v.desktopRequest(ctx, http.MethodGet, "undo?"+url.Values{"vault": {v.vault()}}.Encode(), nil)
	if err != nil {
		return status, err
	}
	err = json.Unmarshal(raw, &status)
	return status, err
}

// Undo reverses the change with the given ID. The companion refuses if a file changed since then.
func (v *BookmarkView) Undo(ctx context.Context, id string) error {
	_, err := v.applyBulk(ctx, "undo", map[string]string{"vault": v.vault(), "id": id})
	return err
}

type GitStatus struct {
	Repository bool `json:"repository"`
	Changed    int  `json:"changed"`
	Ahead      int  `json:"ahead"`
	Behind     int  `json:"behind"`
}

// GitStatus counts uncommitted files and unpushed commits if the vault is a Git repository. It only
// reads. It never fetches, commits, or pushes, so "behind" reflects the last fetch.
//
// The portable reader reports nothing. git status runs commands that a repository's own settings
// name, such as content filters, and that reader opens any folder, including a downloaded one.
func (v *BookmarkView) GitStatus(ctx context.Context) (GitStatus, error) {
	var status GitStatus
	dir := v.Status().Vault
	if dir == "" || v.portable != nil {
		return status, nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return status, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// --no-optional-locks keeps the index unwritten. A repository's fsmonitor command must not run.
	out, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir,
		"status", "--porcelain=v2", "--branch", "--untracked-files=all", "--ignore-submodules=all").Output()
	if err != nil {
		return status, err
	}
	return parseGitStatus(string(out)), nil
}

func parseGitStatus(out string) GitStatus {
	status := GitStatus{Repository: true}
	for line := range strings.SplitSeq(out, "\n") {
		if counts, ok := strings.CutPrefix(line, "# branch.ab "); ok {
			ahead, behind, _ := strings.Cut(counts, " ")
			status.Ahead, _ = strconv.Atoi(strings.TrimPrefix(ahead, "+"))
			status.Behind, _ = strconv.Atoi(strings.TrimPrefix(behind, "-"))
		} else if line != "" && !strings.HasPrefix(line, "#") {
			status.Changed++
		}
	}
	return status
}

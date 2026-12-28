package vault

import (
	"errors"
	"io/fs"
	"path"
	"time"
)

const brokenDir = "_broken"

// BrokenMove describes one correction without including bookmark contents.
type BrokenMove struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	HTTPStatus  int    `json:"httpStatus"`
	BrokenAt    string `json:"brokenAt"`
	Revision    string `json:"-"`
}

// PreviewBrokenMove validates the source and destination without writing to the vault.
func (v *Vault) PreviewBrokenMove(name, revision string, status int) (BrokenMove, error) {
	if !confirmedBrokenStatus(status) {
		return BrokenMove{}, ErrMoveConflict
	}
	plan := BrokenMove{
		Source: name, Destination: path.Join(brokenDir, path.Base(name)),
		HTTPStatus: status, BrokenAt: time.Now().UTC().Format(time.RFC3339), Revision: revision,
	}
	b, err := v.brokenMoveTarget(plan)
	if err != nil {
		return BrokenMove{}, err
	}
	raw, err := v.ReadFile(b.Path)
	if err != nil {
		return BrokenMove{}, err
	}
	if Revision(raw) != b.Revision {
		return BrokenMove{}, ErrMoveConflict
	}
	if _, err := plan.update(raw); err != nil {
		return BrokenMove{}, err
	}
	return plan, nil
}

// ApplyBrokenMove rechecks a confirmed preview before publishing the changed record.
// The caller must serialize vault writes.
func (v *Vault) ApplyBrokenMove(plan BrokenMove) (err error) {
	b, err := v.brokenMoveTarget(plan)
	if err != nil {
		return err
	}
	if err = v.Mkdir(brokenDir, 0700); err == nil {
		defer func() {
			if err != nil {
				// Remove only the empty directory that this move created.
				_ = v.Remove(brokenDir)
			}
		}()
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, statErr := v.Lstat(brokenDir); statErr != nil || !info.IsDir() {
		return ErrMoveConflict
	}
	return v.moveFile(b, plan.Destination, plan.update)
}

func (v *Vault) brokenMoveTarget(plan BrokenMove) (Bookmark, error) {
	if !confirmedBrokenStatus(plan.HTTPStatus) || plan.Destination != path.Join(brokenDir, path.Base(plan.Source)) {
		return Bookmark{}, ErrMoveConflict
	}
	if info, err := v.Lstat(brokenDir); err == nil && !info.IsDir() {
		return Bookmark{}, ErrMoveConflict
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Bookmark{}, err
	}
	if _, err := v.Lstat(plan.Destination); err == nil {
		return Bookmark{}, ErrMoveConflict
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Bookmark{}, err
	}
	data, err := v.List()
	if err != nil {
		return Bookmark{}, err
	}
	b, err := filedTarget(data, plan.Source, plan.Revision)
	if err != nil || b.Status != "active" {
		return Bookmark{}, ErrMoveConflict
	}
	return b, nil
}

func (p BrokenMove) update(raw []byte) ([]byte, error) {
	return editRecord(raw, map[string]any{"status": "broken", "broken_at": p.BrokenAt}, nil, nil)
}

package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

func (v *Vault) stagedMoves() ([]string, error) {
	var stages []string
	err := fs.WalkDir(v.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), stagePrefix) {
			stages = append(stages, name)
			return fs.SkipDir
		}
		if strings.HasPrefix(entry.Name(), ".") {
			return fs.SkipDir
		}
		return nil
	})
	return stages, err
}

// refuseInterruptedMoves stops bulk changes from missing a record that is only in a staging directory.
func (v *Vault) refuseInterruptedMoves() error {
	stages, err := v.stagedMoves()
	if err == nil && len(stages) > 0 {
		err = ErrInterruptedMove
	}
	return err
}

// RecoverMoves puts back originals that an interrupted moveFile left in staging directories.
// It never overwrites a file. The caller must hold the vault writer lock.
func (v *Vault) RecoverMoves() (restored []string, err error) {
	stages, err := v.stagedMoves()
	if err != nil {
		return nil, err
	}
	var problems []error
	for _, stage := range stages {
		name, err := v.recoverMove(stage)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", stage, err))
		} else if name != "" {
			restored = append(restored, name)
		}
	}
	return restored, errors.Join(problems...)
}

// linkedInVault reports whether the same file also has a path outside the staging directories.
func (v *Vault) linkedInVault(name string) (bool, error) {
	staged, err := v.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	found := false
	err = fs.WalkDir(v.FS(), ".", func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && p != "." && strings.HasPrefix(entry.Name(), ".") {
			return fs.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if os.SameFile(staged, info) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

func (v *Vault) recoverMove(stage string) (restored string, err error) {
	entries, err := fs.ReadDir(v.FS(), stage)
	if err != nil {
		return "", err
	}
	output := path.Join(stage, stageOutput)
	published, err := v.linkedInVault(output)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Name() == stageOutput {
			continue
		}
		original := path.Join(stage, entry.Name())
		if entry.Name() == ".DS_Store" {
			if err := v.Remove(original); err != nil {
				return restored, err
			}
			continue
		}
		if !entry.Type().IsRegular() {
			return "", errors.New("unexpected entry")
		}
		// The same file elsewhere in the vault means that the record is already at its old or new path.
		linked, err := v.linkedInVault(original)
		if err != nil {
			return "", err
		}
		if !published && !linked {
			target := path.Join(path.Dir(stage), entry.Name())
			if err := v.Link(original, target); err != nil {
				return "", err
			}
			restored = target
		}
		if err := v.Remove(original); err != nil {
			return restored, err
		}
	}
	if err := v.Remove(output); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return restored, err
	}
	return restored, v.Remove(stage)
}

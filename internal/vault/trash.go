package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// ErrMoveConflict means a move no longer matches the expected vault state.
var ErrMoveConflict = errors.New("bookmark changed, destination exists, or original collection is missing")

const (
	stagePrefix = ".whiskers-move-"
	stageOutput = ".updated"
)

var (
	errOriginalRetained = errors.New("move failed")
	// ErrInterruptedMove means a staged original still needs recovery.
	ErrInterruptedMove = errors.New("an earlier move did not finish; restart the companion to recover it, or check the .whiskers-move- directories")
)

var (
	frontmatterEnd = regexp.MustCompile(`(?m)^---\r?$`)
	trashFields    = regexp.MustCompile(`(?m)^trashed_(?:from|at):[^\r\n]*\r?\n`)
)

// MoveToCollection moves a filed bookmark without changing its bytes or filename.
// The caller must serialize vault writes.
func (v *Vault) MoveToCollection(name, revision, collection string) error {
	data, err := v.List()
	if err != nil {
		return err
	}
	b, err := filedTarget(data, name, revision)
	if err != nil {
		return err
	}
	if b.Collection == collection || !slices.ContainsFunc(data.Collections, func(c Collection) bool {
		return c.Name == collection && c.Kind == "user"
	}) {
		return ErrMoveConflict
	}
	return v.moveFile(b, path.Join(collection, path.Base(b.Path)), nil)
}

// Trash moves a bookmark into Trash. The caller must serialize vault writes.
func (v *Vault) Trash(name, revision string) error {
	return v.move(name, revision, false)
}

// Restore moves a bookmark back from Trash. The caller must serialize vault writes.
func (v *Vault) Restore(name, revision string) error {
	return v.move(name, revision, true)
}

func (v *Vault) move(name, revision string, restore bool) error {
	data, err := v.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(data.Bookmarks, func(b Bookmark) bool { return b.Path == name })
	if i < 0 {
		return ErrMoveConflict
	}
	b := data.Bookmarks[i]
	if b.Revision == "" || b.Revision != revision || restore != (b.Kind == "trash") {
		return ErrMoveConflict
	}
	dir := "_trash"
	if restore {
		dir = b.TrashedFrom
		if !slices.ContainsFunc(data.Collections, func(c Collection) bool {
			return c.Name == dir && (c.Kind == "user" || dir == "_inbox")
		}) {
			return ErrMoveConflict
		}
	} else {
		if b.TrashedFrom != "" || b.TrashedAt != "" {
			return ErrMoveConflict
		}
		if err := v.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	info, err := v.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrMoveConflict
	}
	destination := path.Join(dir, path.Base(b.Path))
	if !restore {
		// Copies of one page in two collections often have the same file name.
		if destination, err = v.freePath(dir, path.Base(b.Path)); err != nil {
			return err
		}
	}
	return v.moveFile(b, destination, func(raw []byte) ([]byte, error) {
		return updateTrashFields(raw, b.Collection, restore)
	})
}

// Stage the original before publication. A failed move puts it back without overwriting another file.
// With no update, publish the original file in another user collection.
func (v *Vault) moveFile(b Bookmark, destination string, update func([]byte) ([]byte, error)) (err error) {
	if destination != b.Path {
		if _, err := v.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
			if err == nil {
				return ErrMoveConflict
			}
			return err
		}
	}
	stage := path.Join(path.Dir(b.Path), stagePrefix+rand.Text())
	if err := v.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer v.Remove(stage)
	original := path.Join(stage, path.Base(b.Path))
	output := path.Join(stage, stageOutput)
	if err := v.Rename(b.Path, original); err != nil {
		return err
	}
	published := false
	var before *fileState
	defer func() {
		if published {
			v.wrote(b.Path, before)
			if destination != b.Path {
				v.wrote(destination, nil)
			}
		}
		// A panic leaves err nil, so do not use it to decide whether the original is still needed.
		if !published {
			if rollback := v.Link(original, b.Path); rollback != nil {
				// Keep the original in the staging directory if its old path is occupied.
				err = fmt.Errorf("%w: %v; original retained at %s: %v", errOriginalRetained, err, original, rollback)
				return
			}
		}
		if cleanup := v.Remove(original); cleanup != nil {
			log.Printf("could not remove staged bookmark %s: %v", original, cleanup)
			return
		}
		// Remove the output last. RecoverMoves uses it to tell a published move from an interrupted one.
		_ = v.Remove(output)
	}()
	info, err := v.Lstat(original)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrMoveConflict
	}
	raw, err := fs.ReadFile(v.FS(), original)
	if err != nil {
		return err
	}
	if Revision(raw) != b.Revision {
		return ErrMoveConflict
	}
	before = &fileState{raw, info.Mode().Perm()}
	if update == nil {
		dir := path.Dir(destination)
		if info, err := v.Lstat(dir); err != nil || !info.IsDir() {
			return ErrMoveConflict
		}
		if info, err := v.Lstat(path.Join(dir, "README.md")); err != nil || !info.Mode().IsRegular() {
			return ErrMoveConflict
		}
		err = v.Link(original, destination)
		published = err == nil
		return err
	}
	updated, err := update(raw)
	if err != nil {
		return err
	}
	file, err := v.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = file.Write(updated)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	current, err := v.ReadFile(original)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, raw) {
		return ErrMoveConflict
	}
	err = v.Link(output, destination)
	published = err == nil
	return err
}

func updateTrashFields(raw []byte, collection string, restore bool) ([]byte, error) {
	first := bytes.IndexByte(raw, '\n') + 1
	end := frontmatterEnd.FindIndex(raw[first:])
	if first == 0 || end == nil {
		return nil, ErrMoveConflict
	}
	endOffset := first + end[0]
	header := raw[first:endOffset]
	if restore {
		if !trashFields.Match(header) {
			return nil, ErrMoveConflict
		}
		header = trashFields.ReplaceAll(header, nil)
	} else {
		if trashFields.Match(header) {
			return nil, ErrMoveConflict
		}
		eol := "\n"
		if raw[first-2] == '\r' {
			eol = "\r\n"
		}
		fields := "trashed_from: " + strconv.Quote(collection) + eol + "trashed_at: " + time.Now().Format(time.RFC3339) + eol
		header = append(bytes.Clone(header), fields...)
	}
	return bytes.Join([][]byte{raw[:first], header, raw[endOffset:]}, nil), nil
}

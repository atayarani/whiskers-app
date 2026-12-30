package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// ErrUndoStale means a file changed after the operation that undo would reverse.
var ErrUndoStale = errors.New("a file changed after this operation, so nothing was undone")

type fileState struct {
	content []byte
	mode    fs.FileMode
}

// FileChange is one file that an operation changed. A nil side means that the file was absent.
type FileChange struct {
	Path          string
	before, after *fileState
}

// Change is what one operation wrote, and enough to reverse it. Only writes by this package are
// recorded, so that undo never touches the work of another program.
type Change struct {
	Files   []FileChange
	dirs    []string    // directories that the operation created
	renames [][2]string // directories that the operation renamed
	partial bool        // an undo of this change stopped part way
}

// Partial reports that an undo of this change restored some files and then stopped.
func (c Change) Partial() bool { return c.partial }

// Record starts to note the writes. The caller serializes writes.
func (v *Vault) Record() { v.journal = &Change{} }

// Recorded returns the writes since Record and stops.
func (v *Vault) Recorded() Change {
	if v.journal == nil {
		return Change{}
	}
	change := *v.journal
	v.journal = nil
	change.Files = slices.DeleteFunc(change.Files, func(f FileChange) bool { return sameContent(f.before, f.after) })
	return change
}

// wrote notes a file that was just written or removed. before is its earlier state.
func (v *Vault) wrote(name string, before *fileState) {
	if v.journal == nil {
		return
	}
	after, _ := v.state(name)
	if i := v.journal.index(name); i >= 0 {
		v.journal.Files[i].after = after
		return
	}
	v.journal.Files = append(v.journal.Files, FileChange{name, before, after})
}

// madeDir notes a directory that an operation created, so that undo can remove it again.
func (v *Vault) madeDir(name string) {
	if v.journal != nil && !strings.HasPrefix(path.Base(name), ".") {
		v.journal.dirs = append(v.journal.dirs, name)
	}
}

// Mkdir is os.Root.Mkdir, and notes the new directory.
func (v *Vault) Mkdir(name string, perm fs.FileMode) error {
	err := v.Root.Mkdir(name, perm)
	if err == nil {
		v.madeDir(name)
	}
	return err
}

// filesUnder reads the Markdown records below a directory.
func (v *Vault) filesUnder(dir string) (map[string]*fileState, error) {
	files := map[string]*fileState{}
	err := fs.WalkDir(v.FS(), dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || path.Ext(name) != ".md" {
			return err
		}
		files[name], err = v.state(name)
		return err
	})
	return files, err
}

// renamed notes a directory rename. files holds the records as they were before it.
func (v *Vault) renamed(from, to string, files map[string]*fileState) {
	// ponytail: a rename that only changes letter case has no undo. On a case-insensitive disk both
	// names reach the same files, so the records below cannot tell them apart.
	if v.journal == nil || strings.EqualFold(from, to) {
		return
	}
	v.journal.renames = append(v.journal.renames, [2]string{from, to})
	for name, before := range files {
		v.wrote(name, before)
		v.wrote(to+strings.TrimPrefix(name, from), nil)
	}
}

// state returns nil for a file that does not exist.
func (v *Vault) state(name string) (*fileState, error) {
	info, err := v.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrUndoStale
	}
	content, err := v.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &fileState{content, info.Mode().Perm()}, nil
}

func (c Change) index(name string) int {
	return slices.IndexFunc(c.Files, func(f FileChange) bool { return f.Path == name })
}

// Then joins two operations, so that one undo reverses both. It reports false if a file changed
// between them, because one step could then not restore that change, or if c is partly undone.
func (c Change) Then(next Change) (Change, bool) {
	if c.partial {
		return c, false
	}
	files := slices.Clone(c.Files)
	for _, file := range next.Files {
		i := slices.IndexFunc(files, func(f FileChange) bool { return f.Path == file.Path })
		switch {
		case i < 0:
			files = append(files, file)
		case !sameContent(files[i].after, file.before):
			return c, false
		default:
			files[i].after = file.after
		}
	}
	files = slices.DeleteFunc(files, func(f FileChange) bool { return sameContent(f.before, f.after) })
	return Change{Files: files, dirs: append(slices.Clone(c.dirs), next.dirs...), renames: append(slices.Clone(c.renames), next.renames...)}, true
}

func sameContent(a, b *fileState) bool {
	if a == nil || b == nil {
		return a == b
	}
	return bytes.Equal(a.content, b.content)
}

// matches reports whether the file is as given. nil means absent.
func (v *Vault) matches(name string, want *fileState) bool {
	current, err := v.state(name)
	return err == nil && sameContent(current, want)
}

// unrenamed describes the change as it is after a renamed directory is moved back.
func (c Change) unrenamed(from, to string) Change {
	files := slices.Clone(c.Files)
	for i := 0; i < len(files); i++ {
		rest, ok := strings.CutPrefix(files[i].Path, to+"/")
		if !ok {
			continue
		}
		moved := files[i]
		moved.Path = from + "/" + rest
		if j := slices.IndexFunc(files, func(f FileChange) bool { return f.Path == moved.Path }); j >= 0 {
			files[j].after = moved.after
			files = slices.Delete(files, i, i+1)
			i--
		} else {
			files[i] = moved
		}
	}
	c.Files = files
	return c
}

// Undo restores the files that a change touched. It changes nothing if any of them has changed since.
// A second call with the same change finishes an undo that stopped part way. The caller must hold the
// vault writer lock.
func (v *Vault) Undo(record *Change) error {
	change := *record
	exists := func(name string) bool {
		_, err := v.Lstat(name)
		return !errors.Is(err, fs.ErrNotExist)
	}
	var pending [][2]string
	for _, rename := range slices.Backward(record.renames) {
		from, to := rename[0], rename[1]
		switch {
		case record.partial && exists(from) && !exists(to):
			change = change.unrenamed(from, to)
		case !exists(from) && exists(to):
			pending = append(pending, rename)
		default:
			return fmt.Errorf("%w: %s", ErrUndoStale, to)
		}
	}
	for _, file := range change.Files {
		// The earlier state counts only after a partial undo. At other times it means that someone
		// else moved or removed the file.
		if !v.matches(file.Path, file.after) && !(record.partial && v.matches(file.Path, file.before)) {
			return fmt.Errorf("%w: %s", ErrUndoStale, file.Path)
		}
	}
	// Removing a new collection's README would hide whatever else was put in it since.
	for _, file := range change.Files {
		if file.before != nil || path.Base(file.Path) != "README.md" {
			continue
		}
		dir := path.Dir(file.Path)
		if !slices.Contains(change.dirs, dir) {
			continue
		}
		entries, err := fs.ReadDir(v.FS(), dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			// A child folder from the same change has its own check.
			if !strings.HasPrefix(entry.Name(), ".") && change.index(name) < 0 && !slices.Contains(change.dirs, name) {
				return fmt.Errorf("%w: %s was added", ErrUndoStale, name)
			}
		}
	}
	// partial is set only after a step succeeds, so that a run that changed nothing stays strict.
	for _, rename := range pending {
		from, to := rename[0], rename[1]
		parent, err := v.Open(path.Dir(to))
		if err != nil {
			return err
		}
		err = renameCollectionExclusive(parent, path.Base(to), path.Base(from))
		parent.Close()
		if err != nil {
			return fmt.Errorf("undo stopped at %s: %w", to, err)
		}
		record.partial = true
		change = change.unrenamed(from, to)
	}
	// Recreate and rewrite before removing, so that a failure never leaves a record in no file.
	for _, file := range change.Files {
		if file.before != nil && !v.matches(file.Path, file.before) && file.after == nil {
			if err := v.create(file.Path, *file.before); err != nil {
				return fmt.Errorf("undo stopped at %s: %w", file.Path, err)
			}
			record.partial = true
		}
	}
	for _, file := range change.Files {
		if file.before != nil && file.after != nil && !v.matches(file.Path, file.before) {
			content := file.before.content
			err := v.moveFile(Bookmark{Path: file.Path, Revision: Revision(file.after.content)}, file.Path,
				func([]byte) ([]byte, error) { return content, nil })
			if err != nil {
				return fmt.Errorf("undo stopped at %s: %w", file.Path, err)
			}
			record.partial = true
		}
	}
	for _, file := range change.Files {
		if file.before == nil && !v.matches(file.Path, nil) {
			if err := v.removeUnchanged(file.Path, file.after.content); err != nil {
				return fmt.Errorf("undo stopped at %s: %w", file.Path, err)
			}
			record.partial = true
		}
	}
	// Deepest first. Remove fails, and keeps the directory, if something else is in it.
	dirs := slices.Clone(change.dirs)
	slices.Sort(dirs)
	for _, dir := range slices.Backward(dirs) {
		_ = v.Remove(dir)
	}
	return nil
}

func (v *Vault) create(name string, state fileState) error {
	if err := v.MkdirAll(path.Dir(name), 0755); err != nil {
		return err
	}
	file, err := v.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, state.mode)
	if err != nil {
		return err
	}
	_, err = file.Write(state.content)
	// The other copy of a moved record is removed next, so this one must be on disk.
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = v.Remove(name)
	}
	return err
}

// removeUnchanged moves the file aside before it reads it, so that a last-moment edit is kept.
func (v *Vault) removeUnchanged(name string, content []byte) error {
	stage := path.Join(path.Dir(name), stagePrefix+rand.Text())
	if err := v.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer v.Remove(stage)
	held := path.Join(stage, path.Base(name))
	if err := v.Rename(name, held); err != nil {
		return err
	}
	current, err := v.ReadFile(held)
	if err == nil && bytes.Equal(current, content) {
		return v.Remove(held)
	}
	if restore := v.Link(held, name); restore != nil {
		return fmt.Errorf("%w; the file is kept at %s: %v", ErrUndoStale, held, restore)
	}
	_ = v.Remove(held)
	return errors.Join(ErrUndoStale, err)
}

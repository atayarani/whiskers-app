package vault

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// ErrBackupChanged means that a file changed during the copy.
var ErrBackupChanged = errors.New("the vault changed during the backup; close other editors and try again")

// backupEntry identifies one file, folder, or link in a snapshot.
type backupEntry struct {
	Type   fs.FileMode `json:"type"`
	Mode   fs.FileMode `json:"mode"`
	Hash   string      `json:"sha256,omitempty"`
	Target string      `json:"target,omitempty"`
}

// afterBackupCopy lets a test change the vault between the copy and the check.
var afterBackupCopy = func() {}

// Backup copies the whole vault, with private notes, registry files, and hidden files, into a new
// private folder below parent. It verifies the copy and a test restore. The caller must hold the vault
// writer lock. Revision checks detect programs that do not use the lock.
func (v *Vault) Backup(parent string) (dest string, err error) {
	if err := v.backupParent(parent); err != nil {
		return "", err
	}
	dest, err = os.MkdirTemp(parent, filepath.Base(v.Name())+"-"+time.Now().Format("20060102-150405")+"-*")
	if err != nil {
		return "", err
	}
	// Remove only the folder that this call made.
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dest))
			dest = ""
		}
	}()
	before, err := scanSnapshot(v.Root)
	if err != nil {
		return dest, err
	}
	copied := filepath.Join(dest, "vault")
	if err := copySnapshot(v.Root, copied, before); err != nil {
		// A file that disappears or changes type during the copy is also an external change.
		if errors.Is(err, fs.ErrNotExist) {
			err = errors.Join(ErrBackupChanged, err)
		}
		return dest, err
	}
	afterBackupCopy()
	after, err := scanSnapshot(v.Root)
	if err != nil {
		return dest, err
	}
	if !maps.Equal(before, after) {
		return dest, ErrBackupChanged
	}
	if err := verifySnapshot(copied, before); err != nil {
		return dest, fmt.Errorf("verify the backup: %w", err)
	}
	if err := testRestore(copied, filepath.Join(dest, ".restore-test"), before); err != nil {
		return dest, fmt.Errorf("test restore: %w", err)
	}
	manifest, err := json.MarshalIndent(before, "", " ")
	if err != nil {
		return dest, err
	}
	file, err := os.OpenFile(filepath.Join(dest, "manifest.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return dest, err
	}
	_, err = file.Write(manifest)
	return dest, errors.Join(err, file.Sync(), file.Close())
}

// backupParent requires a private folder of this user that is not inside the vault.
func (v *Vault) backupParent(parent string) error {
	if !filepath.IsAbs(parent) {
		return errors.New("use an absolute backup folder")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ok || int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s must be your own folder with mode 0700", parent)
	}
	vaultInfo, err := os.Stat(v.Name())
	if err != nil {
		return err
	}
	// Compare identities, because a disk can ignore letter case.
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	for dir := resolved; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(info, vaultInfo) {
			return errors.New("the backup folder must be outside the vault")
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func scanSnapshot(root *os.Root) (map[string]backupEntry, error) {
	entries := map[string]backupEntry{}
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		// A socket holds no data. Git can keep one in a repository.
		if entry.Type()&fs.ModeSocket != 0 {
			return nil
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		item := backupEntry{Type: info.Mode().Type(), Mode: info.Mode().Perm()}
		switch {
		case info.IsDir():
		case info.Mode()&fs.ModeSymlink != 0:
			if item.Target, err = root.Readlink(name); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			file, err := root.Open(name)
			if err != nil {
				return err
			}
			defer file.Close()
			hash := sha256.New()
			if _, err := io.Copy(hash, file); err != nil {
				return err
			}
			item.Hash = fmt.Sprintf("%x", hash.Sum(nil))
		default:
			return fmt.Errorf("cannot back up the special file %s", name)
		}
		entries[name] = item
		return nil
	})
	return entries, err
}

// copySnapshot writes the listed entries into the new folder dest.
func copySnapshot(source *os.Root, dest string, entries map[string]backupEntry) error {
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}
	target, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer target.Close()
	names := slices.Sorted(maps.Keys(entries)) // a folder sorts before its content
	var links, dirs []string
	for _, name := range names {
		switch entry := entries[name]; {
		case entry.Type.IsDir():
			if err := target.Mkdir(name, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, name)
		case entry.Type&fs.ModeSymlink != 0:
			links = append(links, name)
		default:
			if err := copyFile(source, target, name, entry.Mode); err != nil {
				return err
			}
		}
	}
	// Links come last, so that no file is written through a link.
	for _, name := range links {
		if err := target.Symlink(entries[name].Target, name); err != nil {
			return err
		}
	}
	for _, name := range slices.Backward(dirs) {
		if err := target.Chmod(name, entries[name].Mode|0o700); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(source, target *os.Root, name string, mode fs.FileMode) error {
	in, err := source.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := target.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	err = errors.Join(err, out.Chmod(mode), out.Sync(), out.Close())
	if err != nil {
		return fmt.Errorf("copy %s: %w", path.Clean(name), err)
	}
	return nil
}

// verifySnapshot requires the same names, contents, and links. Folder modes can differ, because the
// copy keeps its folders writable.
func verifySnapshot(dir string, want map[string]backupEntry) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	got, err := scanSnapshot(root)
	if err != nil {
		return err
	}
	same := maps.EqualFunc(want, got, func(a, b backupEntry) bool {
		if a.Type.IsDir() || a.Type&fs.ModeSymlink != 0 {
			a.Mode, b.Mode = 0, 0
		}
		return a == b
	})
	if !same {
		var missing []string
		for name := range want {
			if _, ok := got[name]; !ok {
				missing = append(missing, name)
			}
		}
		return fmt.Errorf("the copy differs from the vault %s", strings.Join(missing, ", "))
	}
	return nil
}

// testRestore restores the copy into a disposable folder, opens it as a vault, and removes it.
func testRestore(copied, dest string, want map[string]backupEntry) (err error) {
	source, err := os.OpenRoot(copied)
	if err != nil {
		return err
	}
	defer source.Close()
	defer func() { err = errors.Join(err, os.RemoveAll(dest)) }()
	if err := copySnapshot(source, dest, want); err != nil {
		return err
	}
	if err := verifySnapshot(dest, want); err != nil {
		return err
	}
	restored, err := OpenSnapshot(dest)
	if err != nil {
		return err
	}
	defer restored.Close()
	_, err = restored.List()
	return err
}

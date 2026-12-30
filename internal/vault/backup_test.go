package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"AGENTS.md":                testMarker + "\n",
		"tags.yaml":                "tags: [{name: maps}]\n",
		"domain_rules.yaml":        "rules: []\n",
		".git/config":              "[core]\n",
		"guides/README.md":         "# Guides\n",
		"guides/atlas.md":          "---\nurl: https://maps.example/atlas\n---\nAtlas.\n<!-- /llm-managed -->\nPrivate note.\n",
		"_trash/old.md":            "---\nurl: https://old.example/\n---\n",
		".whiskers-move-X/held.md": "held\n",
		"notes/plain.txt":          "not a bookmark\n",
	}
	for name, text := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "_inbox"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("guides/atlas.md", filepath.Join(dir, "shortcut.md")); err != nil {
		t.Fatal(err)
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	first, err := v.Backup(parent)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(first); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("backup folder: %v %v", info, err)
	}
	// A restore is a plain copy of the vault folder.
	restored := filepath.Join(t.TempDir(), "restored")
	if err := os.CopyFS(restored, os.DirFS(filepath.Join(first, "vault"))); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if got, err := os.ReadFile(filepath.Join(restored, name)); string(got) != text || err != nil {
			t.Fatalf("restore %s: %q %v", name, got, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(first, "vault", "shortcut.md")); target != "guides/atlas.md" || err != nil {
		t.Fatalf("link: %q %v", target, err)
	}
	if info, err := os.Stat(filepath.Join(first, "vault", "_inbox")); err != nil || !info.IsDir() {
		t.Fatalf("empty folder: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(first, ".restore-test")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("test restore was kept: %v", err)
	}

	defer func() { afterBackupCopy = func() {} }()
	for name, change := range map[string]func() error{
		"edit": func() error { return os.WriteFile(filepath.Join(dir, "tags.yaml"), []byte("tags: []\n"), 0640) },
		"add":  func() error { return os.WriteFile(filepath.Join(dir, "_inbox", "new.md"), nil, 0600) },
		"gone": func() error { return os.Remove(filepath.Join(dir, "notes", "plain.txt")) },
	} {
		afterBackupCopy = func() {
			if err := change(); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := v.Backup(parent); got != "" || !errors.Is(err, ErrBackupChanged) {
			t.Fatalf("%s during backup: %q %v", name, got, err)
		}
	}
	afterBackupCopy = func() {}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(first) {
		t.Fatalf("a failed backup must remove only its own folder: %v %v", entries, err)
	}

	shared := t.TempDir()
	if err := os.Chmod(shared, 0755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(dir, "notes")
	if err := os.Chmod(inside, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range []string{shared, inside, link, "relative", strings.Repeat("/missing", 2)} {
		if got, err := v.Backup(unsafe); got != "" || err == nil {
			t.Fatalf("accepted the backup folder %s", unsafe)
		}
	}
}

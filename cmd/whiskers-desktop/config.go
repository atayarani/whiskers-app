package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/atayarani/desktop-kit/companion"
)

const configLimit = 16 << 10

// desktopConfig is the saved Finder preference. It holds the path of the token file, never the token.
type desktopConfig struct {
	Vault     string `json:"vault"`
	Port      int    `json:"port"`
	TokenFile string `json:"tokenFile,omitempty"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// userDirectory resolves an XDG base directory. The XDG rules treat a relative value as unset.
func userDirectory(variable, fallback, name string) (string, error) {
	base := os.Getenv(variable)
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", fmt.Errorf("set HOME or %s to an absolute path", variable)
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, name), nil
}

// configFile keeps test and live preferences in separate files.
func configFile(test bool) (string, error) {
	dir, err := userDirectory("XDG_CONFIG_HOME", ".config", "whiskers")
	name := "desktop.json"
	if test {
		name = "desktop-test.json"
	}
	return filepath.Join(dir, name), err
}

// stateDirectory is where the companion setup scripts keep tokens, and where backups go.
func stateDirectory(test bool) (string, error) {
	name := "whiskers"
	if test {
		name = "whiskers-test"
	}
	return userDirectory("XDG_STATE_HOME", ".local/state", name)
}

// privateDirectory rejects a link and a directory that other users can access.
func privateDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ok || int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s must be your own directory with mode 0700", dir)
	}
	return nil
}

func makePrivateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return privateDirectory(dir)
}

// readDesktopConfig keeps os.ErrNotExist for a missing preference.
func readDesktopConfig(path string) (desktopConfig, error) {
	var config desktopConfig
	if err := privateDirectory(filepath.Dir(path)); err != nil {
		return config, err
	}
	data, err := companion.ReadPrivateFile(path, configLimit)
	if errors.Is(err, os.ErrNotExist) {
		return config, err
	}
	if err != nil {
		return config, fmt.Errorf("unsafe %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&config)
	if err == nil {
		if _, extra := decoder.Token(); extra != io.EOF {
			err = errors.New("unexpected data after the settings")
		}
	}
	if err == nil && !(desktopTarget{Port: config.Port, Vault: config.Vault, TokenFile: config.TokenFile}).valid() {
		err = errors.New("use an absolute vault path, an absolute token file path, and a valid port")
	}
	if err != nil {
		return desktopConfig{}, fmt.Errorf("invalid %s: %w", path, err)
	}
	return config, nil
}

// saveDesktopConfig replaces the preference atomically with a mode 0600 file.
func saveDesktopConfig(path string, config desktopConfig) error {
	dir := filepath.Dir(path)
	if err := makePrivateDirectory(dir); err != nil {
		return err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".desktop-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

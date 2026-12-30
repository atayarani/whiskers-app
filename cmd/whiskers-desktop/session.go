package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	privatetoken "github.com/atayarani/whiskers/internal/token"
	"github.com/atayarani/whiskers/internal/vault"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	livePort = 9876
	testPort = 9877
)

const forcedReadOnly = "The app started with -read-only. Start it without that flag to edit."

// session is the connection to one vault. A change of vault or mode replaces the whole value.
type session struct {
	vault    string // empty until a vault is chosen
	base     string // companion address; empty for listener-free reads
	token    string // desktop token; empty means no changes
	tokenErr error
	test     bool
	owner    string            // "app" or "service" for a verified companion
	reason   string            // why editing is not available
	notice   string            // interrupted-move recovery report
	child    *managedCompanion // the companion that this app started
	chosen   bool              // the user opened this vault read-only
	dir      os.FileInfo       // identity of the vault folder when editing started
}

var (
	errNoCompanion  = errors.New("no companion answers")
	errTokenRefused = errors.New("the companion does not accept the desktop token")
)

func (v *BookmarkView) session() *session {
	if s := v.current.Load(); s != nil {
		return s
	}
	s := &session{}
	v.current.CompareAndSwap(nil, s)
	return v.current.Load()
}

func (v *BookmarkView) vault() string { return v.session().vault }
func (v *BookmarkView) base() string  { return v.session().base }

// writable is the single gate for every change and every management request, including direct calls
// from the web view.
func (v *BookmarkView) writable() (*session, error) {
	s := v.session()
	switch {
	case v.readOnly:
		return nil, errors.New("desktop management is not configured: " + forcedReadOnly)
	case s.token == "":
		if s.reason != "" {
			return nil, errors.New("desktop management is not configured: " + s.reason)
		}
		return nil, errors.New("desktop management is not configured")
	case s.child != nil && s.child.exited():
		return nil, errors.New("the companion stopped; select Retry")
	case s.dir != nil:
		if info, err := os.Stat(s.vault); err != nil || !os.SameFile(info, s.dir) {
			return nil, errors.New("the vault folder was moved or replaced; select Retry")
		}
	}
	if s.owner == "service" {
		if held, err := lockHeld(s.vault); err != nil || !held {
			// Drop the token until the next connect. A later holder of the lock can be another process,
			// such as our own backup helper, while something else listens on the port.
			lost := *s
			lost.token, lost.base, lost.owner = "", "", ""
			lost.reason = "The companion service stopped. Select Retry editing."
			v.current.CompareAndSwap(s, &lost)
			return nil, errors.New("desktop management is not configured: " + lost.reason)
		}
	}
	return s, nil
}

// vaultKind checks the marker and the inbox without a change to the vault.
func vaultKind(dir string) (resolved string, test bool, err error) {
	if !filepath.IsAbs(dir) {
		return "", false, errors.New("use an absolute vault path")
	}
	if resolved, err = filepath.EvalSymlinks(dir); err != nil {
		return "", false, err
	}
	root, err := vault.OpenLive(resolved)
	if err != nil {
		if root, err = vault.OpenTest(resolved); err != nil {
			_, err = vault.OpenSnapshot(resolved)
			return "", false, err
		}
		test = true
	}
	return resolved, test, root.Close()
}

// lockHeld reports whether a writer holds the vault lock. It releases its own lock at once.
func lockHeld(dir string) (bool, error) {
	file, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// probe reports which vault the service at base serves. It sends no credentials.
func (v *BookmarkView) probe(ctx context.Context, base, dir string) error {
	body, err := v.getVaultJSON(ctx, base, "/bookmarks.json")
	if errors.Is(err, syscall.ECONNREFUSED) {
		return errNoCompanion
	}
	if err != nil {
		return err
	}
	_, err = validateSnapshot(body, dir)
	return err
}

// authorize checks that the companion accepts the token for desktop management of this vault.
func (v *BookmarkView) authorize(ctx context.Context, base, dir, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/desktop/undo?"+url.Values{"vault": {dir}}.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return errTokenRefused
	case http.StatusNotFound:
		return errors.New("the companion does not allow desktop editing (it has no desktop token, or it is too old)")
	}
	return fmt.Errorf("the companion returned HTTP %d", resp.StatusCode)
}

// desktopToken reads the token file and refuses the capture token, which must stay separate.
func desktopToken(path string, test bool) (string, error) {
	token, err := privatetoken.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the desktop token file %q is missing or not private: %w", path, err)
	}
	if state, err := stateDirectory(test); err == nil {
		if capture, err := privatetoken.ReadFile(filepath.Join(state, "capture-token")); err == nil && capture == token {
			return "", errors.New("the desktop token must differ from the capture token")
		}
	}
	return token, nil
}

// prepareTokenFile returns the desktop token file of the persistent companion setup if there is one.
// If not, it creates a private token for the companion that this app starts.
func prepareTokenFile(test bool) (string, error) {
	if state, err := stateDirectory(test); err == nil {
		path := filepath.Join(state, "desktop-token")
		if _, err := os.Lstat(path); err == nil {
			return path, nil
		}
	}
	config, err := configFile(test)
	if err != nil {
		return "", err
	}
	if err := makePrivateDirectory(filepath.Dir(config)); err != nil {
		return "", err
	}
	name := "desktop-token"
	if test {
		name = "desktop-test-token"
	}
	path := filepath.Join(filepath.Dir(config), name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // never fails
	_, err = file.WriteString(hex.EncodeToString(secret) + "\n")
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// connect opens the session for a saved preference. It verifies the vault, then reuses a compatible
// companion or starts the bundled one. Any doubt leaves a listener-free, read-only session.
func (v *BookmarkView) connect(ctx context.Context, config *desktopConfig) *session {
	s := &session{}
	dir, test, err := vaultKind(config.Vault)
	if err == nil && dir != config.Vault {
		err = errors.New("the saved path now leads to another folder")
	}
	if err != nil {
		s.reason = fmt.Sprintf("Could not open the saved vault %s: %v. Choose the vault again.", config.Vault, err)
		return s
	}
	s.vault, s.test = dir, test
	switch {
	case v.readOnly:
		s.reason = forcedReadOnly
		return s
	case config.ReadOnly:
		s.chosen, s.reason = true, "You opened this vault read-only. Select Enable editing to change it."
		return s
	case test && config.Port == livePort, !test && config.Port == testPort:
		s.reason = fmt.Sprintf("Port %d belongs to the other vault type. Test vaults and live vaults stay separate.", config.Port)
		return s
	}
	if err := v.attach(ctx, s, config); err != nil {
		s.reason, s.base, s.token, s.owner = err.Error(), "", "", ""
		if errors.Is(err, errTokenRefused) {
			s.reason += fmt.Sprintf(". Set tokenFile in the preference file to the token file of that service. The app uses %q.", config.TokenFile)
		}
	}
	return s
}

func (v *BookmarkView) attach(ctx context.Context, s *session, config *desktopConfig) error {
	token, err := desktopToken(config.TokenFile, s.test)
	if err != nil {
		return err
	}
	info, err := os.Stat(s.vault)
	if err != nil {
		return err
	}
	base := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(config.Port))
	held, err := lockHeld(s.vault)
	if err != nil {
		return err
	}
	switch err := v.probe(ctx, base, s.vault); {
	case errors.Is(err, errNoCompanion):
		if held {
			return fmt.Errorf("another writer holds the vault lock, but nothing answers on port %d. Stop that companion, then select Retry", config.Port)
		}
		flag := "-live-vault"
		if s.test {
			flag = "-test-vault"
		}
		child, err := startCompanion(v.portable.helper, flag, s.vault, config.Port, config.TokenFile)
		if err != nil {
			return err
		}
		if err := v.authorize(ctx, child.base, s.vault, token); err != nil {
			child.stop()
			return err
		}
		s.child, s.owner, s.base, s.notice = child, "app", child.base, child.recovery()
	case err != nil:
		return fmt.Errorf("the service on port %d could not be verified: %w. Stop it, then select Retry", config.Port, err)
	case !held:
		// Do not send the token to a service that cannot be the writer of this vault.
		return fmt.Errorf("the service on port %d does not hold the writer lock of this vault. It is read-only or too old. Stop or update it, then select Retry", config.Port)
	default:
		err := v.authorize(ctx, base, s.vault, token)
		// A persistent companion can use the token from its own setup.
		if errors.Is(err, errTokenRefused) {
			state, stateErr := stateDirectory(s.test)
			if stateErr != nil {
				return err
			}
			other := filepath.Join(state, "desktop-token")
			second, readErr := desktopToken(other, s.test)
			if readErr != nil || other == config.TokenFile || v.authorize(ctx, base, s.vault, second) != nil {
				return err
			}
			config.TokenFile, token, err = other, second, nil
		}
		if err != nil {
			return fmt.Errorf("the service on port %d cannot be used: %w. Add a desktop token to it or stop it, then select Retry", config.Port, err)
		}
		s.owner, s.base = "service", base
	}
	s.token, s.dir = token, info
	return nil
}

// boundTarget reads the settings of an installed, deprecated vault-bound app for the same vault. It
// changes nothing.
func boundTarget(test bool, dir string) (desktopTarget, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return desktopTarget{}, false
	}
	name := "Whiskers.app"
	if test {
		name = "Whiskers Test.app"
	}
	target, err := bundledTarget(filepath.Join(home, "Applications", name, "Contents", "MacOS", "whiskers-desktop"))
	return target, err == nil && target.Vault == dir
}

// open saves the preference and replaces the session. explicit marks a choice by the user, which
// can create a token that was removed.
func (v *BookmarkView) open(ctx context.Context, config desktopConfig, test, explicit bool) error {
	path, err := configFile(test)
	if err != nil {
		return err
	}
	saved := config
	if !v.readOnly && !config.ReadOnly {
		_, statErr := os.Lstat(config.TokenFile)
		if old, ok := boundTarget(test, config.Vault); ok && config.TokenFile == "" && old.TokenFile != "" {
			// Keep the token and port that the vault-bound app and its service use.
			config.TokenFile = old.TokenFile
			if v.port == 0 {
				config.Port = old.Port
			}
		} else if config.TokenFile == "" || explicit && errors.Is(statErr, fs.ErrNotExist) {
			if config.TokenFile, err = prepareTokenFile(test); err != nil {
				return err
			}
		}
	}
	if explicit || config != saved {
		if err := saveDesktopConfig(path, config); err != nil {
			return fmt.Errorf("could not save the preference: %w", err)
		}
	}
	// Stop our own companion first, so that it releases the lock and the port.
	v.stopCompanion()
	persisted := config
	if v.port != 0 {
		config.Port = v.port
	}
	s := v.connect(ctx, &config)
	// An existing companion can use the token file of its own setup. Remember that file.
	if config.TokenFile != persisted.TokenFile {
		persisted.TokenFile = config.TokenFile
		if err := saveDesktopConfig(path, persisted); err != nil {
			s.notice = "Could not save the preference: " + err.Error()
		}
	}
	v.use(s)
	return nil
}

func (v *BookmarkView) use(s *session) {
	v.current.Store(s)
	if v.changed != nil {
		v.changed()
	}
}

// newestPreferences orders the vault types by the time of their last saved preference, newest first.
func newestPreferences() []bool {
	modified := func(test bool) (at time.Time) {
		if path, err := configFile(test); err == nil {
			if info, err := os.Lstat(path); err == nil {
				at = info.ModTime()
			}
		}
		return at
	}
	if modified(true).After(modified(false)) {
		return []bool{true, false}
	}
	return []bool{false, true}
}

// restore opens the most recently chosen vault at startup. It never creates a vault. Errors become a
// recovery message, so that the user can choose again.
func (v *BookmarkView) restore(ctx context.Context) {
	v.switching.Lock()
	defer v.switching.Unlock()
	for _, test := range newestPreferences() {
		path, err := configFile(test)
		var config desktopConfig
		if err == nil {
			config, err = readDesktopConfig(path)
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			if _, kind, kindErr := vaultKind(config.Vault); kindErr == nil && kind != test {
				err = fmt.Errorf("%s points to the other vault type", path)
			}
		}
		if err == nil {
			err = v.open(ctx, config, test, false)
		}
		if err != nil {
			v.use(&session{reason: "Could not open the saved vault: " + err.Error()})
		}
		return
	}
}

// saved returns the preference for a vault type, or the defaults.
func (v *BookmarkView) saved(test bool) desktopConfig {
	config := desktopConfig{Port: livePort}
	if test {
		config.Port = testPort
	}
	if path, err := configFile(test); err == nil {
		if old, err := readDesktopConfig(path); err == nil {
			config = old
		}
	}
	if v.port != 0 {
		config.Port = v.port
	}
	return config
}

// ChooseVault asks for an existing vault and opens it. It returns false if the user cancels.
func (v *BookmarkView) ChooseVault(ctx context.Context, readOnly bool) (bool, error) {
	if !v.CanChooseVault() {
		return false, errors.New("this app has a fixed vault")
	}
	pick := v.pickDir
	if pick == nil {
		pick = func() (string, error) {
			return application.Get().Dialog.OpenFile().
				CanChooseDirectories(true).CanChooseFiles(false).
				SetTitle("Choose a Whiskers vault").PromptForSingleSelection()
		}
	}
	folder, err := pick()
	if err != nil || folder == "" {
		return false, err
	}
	v.switching.Lock()
	defer v.switching.Unlock()
	dir, test, err := vaultKind(folder)
	if err != nil {
		return false, err
	}
	config := v.saved(test)
	config.Vault, config.ReadOnly = dir, readOnly
	return true, v.open(ctx, config, test, true)
}

// SetReadOnly changes the saved mode of the current vault and opens it again.
func (v *BookmarkView) SetReadOnly(ctx context.Context, readOnly bool) error {
	v.switching.Lock()
	defer v.switching.Unlock()
	s := v.session()
	if !v.CanChooseVault() || s.vault == "" {
		return errors.New("choose a vault first")
	}
	if !readOnly && v.readOnly {
		return errors.New(forcedReadOnly)
	}
	config := v.saved(s.test)
	config.Vault, config.ReadOnly = s.vault, readOnly
	return v.open(ctx, config, s.test, true)
}

// Reconnect checks the vault and the companion again. It keeps the saved mode.
func (v *BookmarkView) Reconnect(ctx context.Context) error {
	v.switching.Lock()
	defer v.switching.Unlock()
	s := v.session()
	if !v.CanChooseVault() || s.vault == "" {
		return errors.New("choose a vault first")
	}
	config := v.saved(s.test)
	config.Vault = s.vault
	return v.open(ctx, config, s.test, false)
}

func (v *BookmarkView) stopCompanion() {
	if child := v.session().child; child != nil {
		child.stop()
	}
}

// close stops the companion that this app started. It leaves other services running. It does not wait
// for a switch in progress: a companion also exits when the app process ends.
func (v *BookmarkView) close() { v.stopCompanion() }

// Backup copies the whole vault into a new private folder and returns its path. A companion that holds
// the writer lock makes the copy, so that its own writes cannot change the files during the copy.
func (v *BookmarkView) Backup(ctx context.Context) (string, error) {
	s := v.session()
	if s.vault == "" {
		return "", errors.New("choose a vault first")
	}
	state, err := stateDirectory(s.test)
	if err != nil {
		return "", err
	}
	parent := filepath.Join(state, "backups")
	if err := makePrivateDirectory(parent); err != nil {
		return "", err
	}
	if _, err := v.writable(); err == nil {
		return v.backupThroughCompanion(ctx, parent)
	}
	if v.portable == nil {
		return "", errors.New("this app cannot back up without desktop editing; use make backup")
	}
	out, err := v.portable.backup(ctx, s.vault, parent)
	if err != nil {
		return "", fmt.Errorf("backup failed: %w", err)
	}
	return out, nil
}

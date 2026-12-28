// Package token reads bearer tokens from private files.
package token

import (
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	"github.com/atayarani/desktop-kit/companion"
)

// ReadFile requires an absolute path to a regular file that other users cannot read.
func ReadFile(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("use an absolute token file path")
	}
	data, err := companion.ReadPrivateFile(path, 65)
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(string(data), "\n")
	if raw, err := hex.DecodeString(token); err != nil || len(raw) != 32 {
		return "", errors.New("the token file must contain 64 hex characters")
	}
	return token, nil
}

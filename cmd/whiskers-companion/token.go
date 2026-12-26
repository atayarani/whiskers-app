package main

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/atayarani/desktop-kit/companion"
)

func captureToken(env, path string) (string, error) {
	if path == "" {
		return env, nil
	}
	if env != "" || !filepath.IsAbs(path) {
		return "", errors.New("use an absolute -capture-token-file without WHISKERS_CAPTURE_TOKEN")
	}
	data, err := companion.ReadPrivateFile(path, 65)
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(string(data), "\n")
	if !validCaptureToken(token) {
		return "", errors.New("capture token file must contain 64 hex characters")
	}
	return token, nil
}

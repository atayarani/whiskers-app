package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func captureToken(env, path string) (string, error) {
	if path == "" {
		return env, nil
	}
	if env != "" || !filepath.IsAbs(path) {
		return "", errors.New("use an absolute -capture-token-file without WHISKERS_CAPTURE_TOKEN")
	}
	private := errors.New("capture token file must be a private regular file")
	entry, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !entry.Mode().IsRegular() || entry.Mode().Perm()&0077 != 0 {
		return "", private
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(entry, info) || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", private
	}
	data, err := io.ReadAll(io.LimitReader(file, 66))
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(string(data), "\n")
	if !validCaptureToken(token) {
		return "", errors.New("capture token file must contain 64 hex characters")
	}
	return token, nil
}

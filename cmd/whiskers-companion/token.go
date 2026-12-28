package main

import (
	"fmt"

	"github.com/atayarani/whiskers/internal/token"
)

// tokenFrom reads a token from the environment or a private file, but not both.
func tokenFrom(env, path, variable, option string) (string, error) {
	if path == "" {
		return env, nil
	}
	if env != "" {
		return "", fmt.Errorf("use %s without %s", option, variable)
	}
	value, err := token.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", option, err)
	}
	return value, nil
}

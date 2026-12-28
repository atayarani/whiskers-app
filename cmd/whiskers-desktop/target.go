package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type desktopTarget struct {
	Port  int    `json:"port"`
	Vault string `json:"vault"`
	// TokenFile is optional. The bundle contains only this path, never the token.
	TokenFile string `json:"tokenFile"`
}

func (t desktopTarget) valid() bool {
	return t.Port >= 1 && t.Port <= 65535 && filepath.IsAbs(t.Vault) && (t.TokenFile == "" || filepath.IsAbs(t.TokenFile))
}

func bundledTarget(executable string) (desktopTarget, error) {
	resources := filepath.Join(filepath.Dir(executable), "..", "Resources")
	var target desktopTarget
	for _, config := range []struct {
		name string
		port int
	}{{"test-target.json", 9877}, {"live-target.json", 9876}} {
		data, err := os.ReadFile(filepath.Join(resources, config.name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return desktopTarget{}, err
		}
		if target.Port != 0 {
			return desktopTarget{}, errors.New("bundle contains both test and live targets")
		}
		if err := json.Unmarshal(data, &target); err != nil {
			return desktopTarget{}, err
		}
		if !target.valid() || target.Port != config.port {
			return desktopTarget{}, errors.New("invalid bundled vault path or port")
		}
	}
	if target.Port == 0 {
		return desktopTarget{}, os.ErrNotExist
	}
	return target, nil
}

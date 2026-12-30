package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

// backupVault is the one-shot backup for a vault that no write-enabled companion holds.
func backupVault(dir, parent string) (string, error) {
	root, err := vault.OpenSnapshot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	lock, err := (&companionVault{Vault: root}).lockWriter()
	if err != nil {
		return "", fmt.Errorf("%w; back up from the app with editing enabled, or stop that companion first", err)
	}
	defer lock.Close()
	return root.Backup(parent)
}

// handleBackup copies the vault. The journal middleware holds v.writes, so no request can change the
// vault during the copy.
func (v *companionVault) handleBackup(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireBearer(w, r, token) {
		return
	}
	if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var input struct {
		Vault string `json:"vault"`
		Dir   string `json:"dir"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || input.Dir == "" {
		http.Error(w, "expected a backup folder", http.StatusBadRequest)
		return
	}
	if input.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	path, err := v.Backup(input.Dir)
	if err != nil {
		log.Printf("backup failed: %v", err)
		http.Error(w, fmt.Sprintf("backup failed: %v", err), http.StatusInternalServerError)
		return
	}
	writeDesktopResult(w, map[string]string{"path": path}, nil, http.StatusOK)
}

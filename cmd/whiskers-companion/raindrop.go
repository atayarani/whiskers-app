package main

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *companionVault) handleRaindrop(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var input struct {
		Vault string `json:"vault"`
		vault.RaindropPlan
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, vault.MaxRaindropBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "expected one import batch of at most 8 MiB", http.StatusBadRequest)
		return
	}
	if input.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	v.mu.Lock()
	results, err := v.QueueRaindropBatch(r.Context(), input.RaindropPlan)
	v.mu.Unlock()
	if errors.Is(err, vault.ErrRaindropBatch) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeDesktopResult(w, results, err, http.StatusOK)
}

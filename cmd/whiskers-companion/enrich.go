package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *companionVault) handleEnrich(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		if q.Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		includeFailed := false
		switch q.Get("failed") {
		case "", "false":
		case "true":
			includeFailed = true
		default:
			http.Error(w, "expected failed=true or failed=false", http.StatusBadRequest)
			return
		}
		v.mu.Lock()
		queue, err := v.EnrichQueue(includeFailed)
		v.mu.Unlock()
		writeDesktopResult(w, queue, err, http.StatusOK)
	case http.MethodPost:
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Vault string            `json:"vault"`
			Apply vault.EnrichApply `json:"apply"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
			!fs.ValidPath(input.Apply.Path) || input.Apply.Path == "." || len(input.Apply.Revision) != 64 {
			http.Error(w, "expected an enrichment action and capture revision", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		result, err := v.ApplyEnrichment(input.Apply)
		v.mu.Unlock()
		writeDesktopResult(w, result, err, http.StatusOK)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

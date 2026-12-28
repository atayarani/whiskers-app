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
		queue, err := locked(v, func() (vault.EnrichQueue, error) { return v.EnrichQueue(includeFailed) })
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
		result, err := locked(v, func() (vault.EnrichApplyResult, error) { return v.ApplyEnrichment(input.Apply) })
		writeDesktopResult(w, result, err, http.StatusOK)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// locked releases the vault mutex even if fn panics. net/http recovers the panic, so a mutex that
// stays locked would block every later request.
func locked[T any](v *companionVault, fn func() (T, error)) (T, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return fn()
}

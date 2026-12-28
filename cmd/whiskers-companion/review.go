package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *companionVault) handleReview(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		queue, err := v.ReviewQueue("", 0)
		var options vault.FilingOptions
		if err == nil {
			options, err = v.FilingOptions()
		}
		v.mu.Unlock()
		writeDesktopResult(w, map[string]any{"items": queue.Items, "skipped_paths": queue.SkippedPaths, "collections": options.Collections, "tags": queue.RegisteredTags, "registry_revision": queue.RegistryRevision}, err, http.StatusOK)
	case http.MethodPost:
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Vault    string               `json:"vault"`
			Path     string               `json:"path"`
			Revision string               `json:"revision"`
			Decision vault.ReviewDecision `json:"decision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || !fs.ValidPath(input.Path) || input.Path == "." || len(input.Revision) != 64 {
			http.Error(w, "expected a review decision and bookmark revision", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		name, err := v.Review(input.Path, input.Revision, input.Decision)
		v.mu.Unlock()
		writeDesktopResult(w, map[string]string{"path": name}, err, http.StatusOK)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

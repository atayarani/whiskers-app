package main

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *companionVault) handleDesktopEdit(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	var input struct {
		moveRequest
		Changes *vault.BookmarkChanges `json:"changes"`
	}
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		input.Vault, input.Path, input.Revision = q.Get("vault"), q.Get("path"), q.Get("revision")
	case http.MethodPatch:
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || input.Changes == nil {
			http.Error(w, "expected one edit JSON object of at most 2 MiB", http.StatusBadRequest)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PATCH")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !fs.ValidPath(input.Path) || len(input.Revision) != 64 {
		http.Error(w, "expected a bookmark path and revision", http.StatusBadRequest)
		return
	}
	if input.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	if r.Method == http.MethodGet {
		v.mu.Lock()
		result, err := v.PreviewEdit(input.Path, input.Revision)
		v.mu.Unlock()
		writeDesktopResult(w, result, err, http.StatusOK)
		return
	}
	v.mu.Lock()
	err := v.Edit(input.Path, input.Revision, *input.Changes)
	v.mu.Unlock()
	if errors.Is(err, vault.ErrMoveConflict) || errors.Is(err, fs.ErrNotExist) {
		w.Header().Set("X-Whiskers-Conflict", "bookmark-changed")
	}
	writeDesktopResult(w, nil, err, http.StatusOK)
}

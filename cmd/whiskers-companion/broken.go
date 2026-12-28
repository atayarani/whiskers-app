package main

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strconv"

	"github.com/atayarani/whiskers/internal/vault"
)

type brokenPreview struct {
	vault.BrokenMove
	Confirmation string `json:"confirmation"`
}

func (v *companionVault) handleBrokenMove(w http.ResponseWriter, r *http.Request, token string) {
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
		name, revision := q.Get("path"), q.Get("revision")
		status, statusErr := strconv.Atoi(q.Get("status"))
		if !fs.ValidPath(name) || name == "." || len(revision) != 64 || statusErr != nil {
			http.Error(w, "expected a bookmark path, revision, and HTTP status", http.StatusBadRequest)
			return
		}
		v.mu.Lock()
		plan, err := v.PreviewBrokenMove(name, revision, status)
		var preview *brokenPreview
		if err == nil {
			preview = &brokenPreview{BrokenMove: plan, Confirmation: rand.Text()}
			v.brokenPreview = preview
		}
		v.mu.Unlock()
		writeDesktopResult(w, preview, err, http.StatusOK)
	case http.MethodPost:
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Vault        string `json:"vault"`
			Confirmation string `json:"confirmation"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || input.Confirmation == "" {
			http.Error(w, "expected a preview confirmation", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		preview := v.brokenPreview
		if preview == nil || input.Confirmation != preview.Confirmation {
			v.mu.Unlock()
			http.Error(w, "preview the correction again", http.StatusConflict)
			return
		}
		v.brokenPreview = nil
		err := v.ApplyBrokenMove(preview.BrokenMove)
		v.mu.Unlock()
		writeDesktopResult(w, map[string]string{"path": preview.Destination}, err, http.StatusOK)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

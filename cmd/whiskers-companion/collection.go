package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strings"
)

func (v *companionVault) handleCollectionMerge(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "read only", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	if query.Get("vault") != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	from, to := query.Get("from"), query.Get("to")
	if !fs.ValidPath(from) || !fs.ValidPath(to) || from == "." || to == "." || from == to {
		http.Error(w, "expected two different collection paths", http.StatusBadRequest)
		return
	}
	v.mu.Lock()
	preview, err := v.PreviewCollectionMerge(from, to)
	v.mu.Unlock()
	writeDesktopResult(w, preview, err, http.StatusOK)
}

func (v *companionVault) handleCollection(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	if r.Method == http.MethodGet {
		query := r.URL.Query()
		if query.Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		if name := query.Get("path"); fs.ValidPath(name) && name != "." {
			v.mu.Lock()
			preview, err := v.PreviewCollection(name)
			v.mu.Unlock()
			writeDesktopResult(w, preview, err, http.StatusOK)
		} else {
			http.Error(w, "expected a collection path", http.StatusBadRequest)
		}
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var input struct {
		moveRequest
		Action   string `json:"action"`
		Name     string `json:"name"`
		Boundary string `json:"boundary"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || !fs.ValidPath(input.Path) ||
		(input.Action != "create" && (input.Path == "." || len(input.Revision) != 64)) {
		http.Error(w, "expected a collection path and, for edits, a revision", http.StatusBadRequest)
		return
	}
	if input.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	var err error
	name := input.Path
	status := http.StatusOK
	v.mu.Lock()
	switch input.Action {
	case "create":
		name, err = v.CreateCollection(input.Path, input.Name, strings.TrimSpace(input.Boundary))
		status = http.StatusCreated
	case "rename":
		name, err = v.RenameCollection(input.Path, input.Revision, input.Name)
	case "boundary":
		err = v.EditCollectionBoundary(input.Path, input.Revision, strings.TrimSpace(input.Boundary))
	default:
		v.mu.Unlock()
		http.Error(w, "unknown collection action", http.StatusBadRequest)
		return
	}
	v.mu.Unlock()
	writeDesktopResult(w, map[string]string{"path": name}, err, status)
}

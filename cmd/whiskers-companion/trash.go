package main

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

type moveRequest struct {
	Vault    string `json:"vault"`
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

func (v *companionVault) handleMove(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireBearer(w, r, token) {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var request struct {
		moveRequest
		Collection string `json:"collection"`
	}
	collectionMove := r.URL.Path == "/v1/desktop/move"
	var input any = &request.moveRequest
	if collectionMove {
		input = &request
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
		!fs.ValidPath(request.Path) || len(request.Revision) != 64 {
		http.Error(w, "expected a bookmark path and revision", http.StatusBadRequest)
		return
	}
	if collectionMove && (!fs.ValidPath(request.Collection) || request.Collection == ".") {
		http.Error(w, "expected a destination collection", http.StatusBadRequest)
		return
	}
	if request.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	v.mu.Lock()
	var err error
	switch r.URL.Path {
	case "/v1/desktop/move":
		err = v.MoveToCollection(request.Path, request.Revision, request.Collection)
	case "/v1/restore":
		err = v.Restore(request.Path, request.Revision)
	default:
		err = v.Trash(request.Path, request.Revision)
	}
	v.mu.Unlock()
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, vault.ErrMoveConflict), errors.Is(err, fs.ErrExist), errors.Is(err, fs.ErrNotExist):
		http.Error(w, vault.ErrMoveConflict.Error(), http.StatusConflict)
	default:
		log.Printf("bookmark move: %v", err)
		http.Error(w, "could not move the bookmark", http.StatusInternalServerError)
	}
}

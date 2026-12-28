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

func (v *companionVault) handleDesktopFiling(w http.ResponseWriter, r *http.Request, token string) {
	options := r.URL.Path == "/v1/desktop/filing-options"
	method := http.MethodPost
	if options {
		method = http.MethodGet
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireBearer(w, r, token) {
		return
	}
	if options {
		if r.URL.Query().Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		result, err := v.FilingOptions()
		v.mu.Unlock()
		writeDesktopResult(w, result, err, http.StatusOK)
		return
	}

	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if r.URL.Path == "/v1/desktop/captures" {
		var input struct {
			Vault string `json:"vault"`
			captureRequest
		}
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "expected one capture JSON object", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		result, err := v.Capture(vault.CaptureInput{URL: input.URL, Title: input.Title}, "cli")
		v.mu.Unlock()
		status := http.StatusOK
		if result.Status == "saved" {
			status = http.StatusCreated
		}
		writeDesktopResult(w, result, err, status)
		return
	}

	var input struct {
		moveRequest
		Collection string   `json:"collection"`
		Tags       []string `json:"tags"`
	}
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
		!fs.ValidPath(input.Path) || !fs.ValidPath(input.Collection) || len(input.Revision) != 64 {
		http.Error(w, "expected a capture path, revision, and collection", http.StatusBadRequest)
		return
	}
	if input.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	v.mu.Lock()
	filed, err := v.FileCapture(input.Path, input.Revision, input.Collection, input.Tags)
	v.mu.Unlock()
	writeDesktopResult(w, vault.CaptureResult{Status: "filed", Path: filed}, err, http.StatusOK)
}

func writeDesktopResult(w http.ResponseWriter, result any, err error, status int) {
	switch {
	case errors.Is(err, vault.ErrInvalidCaptureURL), errors.Is(err, vault.ErrDescriptionMarker), errors.Is(err, vault.ErrCollectionName), errors.Is(err, vault.ErrCollectionBoundary):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, vault.ErrFilingOptions), errors.Is(err, vault.ErrEditTags), errors.Is(err, vault.ErrDuplicateURL), errors.Is(err, vault.ErrCollectionTrash):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, vault.ErrTagInput), errors.Is(err, vault.ErrReviewDecision), errors.Is(err, vault.ErrEnrichInput):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, vault.ErrTagConflict), errors.Is(err, vault.ErrTagRegistry), errors.Is(err, vault.ErrTagStale), errors.Is(err, vault.ErrBulkBlocked), errors.Is(err, vault.ErrInterruptedMove), errors.Is(err, errPreviewAgain), errors.Is(err, vault.ErrDomainRules), errors.Is(err, vault.ErrSearchAllowlist):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, vault.ErrMoveConflict), errors.Is(err, fs.ErrExist), errors.Is(err, fs.ErrNotExist):
		http.Error(w, "bookmark changed, destination exists, or collection is missing; reload before trying again", http.StatusConflict)
	case err != nil:
		log.Printf("desktop management request failed: %v", err)
		http.Error(w, "could not complete the desktop request", http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(result); err != nil {
			log.Printf("send desktop result: %v", err)
		}
	}
}

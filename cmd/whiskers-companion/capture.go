package main

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

type captureRequest struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

func validCaptureToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

func requireBearer(w http.ResponseWriter, r *http.Request, token string) bool {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) == 1 {
		return true
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "bearer token required", http.StatusUnauthorized)
	return false
}

func (v *companionVault) handleCaptureOptions(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireBearer(w, r, token) {
		return
	}
	v.mu.Lock()
	options, err := v.FilingOptions()
	v.mu.Unlock()
	if err != nil {
		log.Printf("capture options could not be read: %v", err)
		http.Error(w, "could not read capture options", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(options); err != nil {
		log.Printf("send capture options: %v", err)
	}
}

// decodeCaptureJSON limits capture requests and rejects fields outside the route schema.
func decodeCaptureJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "expected one capture JSON object", http.StatusBadRequest)
		return false
	}
	return true
}

func (v *companionVault) handleCaptureCheck(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var input struct {
		URL string `json:"url"`
	}
	if !requireBearer(w, r, token) || !decodeCaptureJSON(w, r, &input) {
		return
	}
	v.mu.Lock()
	duplicate, err := v.CaptureExists(input.URL)
	v.mu.Unlock()
	if errors.Is(err, vault.ErrInvalidCaptureURL) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Printf("capture URL could not be checked: %v", err)
		http.Error(w, "could not check capture URL", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		Duplicate bool `json:"duplicate"`
	}{duplicate}); err != nil {
		log.Printf("send capture URL check: %v", err)
	}
}

func captureHandler(v *companionVault, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var input vault.CaptureInput
		if !requireBearer(w, r, token) || !decodeCaptureJSON(w, r, &input) {
			return
		}
		source := "cli"
		if r.Header.Get("Origin") != "" {
			source = "bookmarklet"
		}
		v.mu.Lock()
		result, err := v.Capture(input, source)
		v.mu.Unlock()
		if errors.Is(err, vault.ErrInvalidCaptureURL) || errors.Is(err, vault.ErrCaptureNotes) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if errors.Is(err, vault.ErrFilingOptions) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			log.Printf("capture could not be saved: %v", err)
			http.Error(w, "could not save capture", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if result.Status == "saved" {
			w.WriteHeader(http.StatusCreated)
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			log.Printf("send capture result: %v", err)
		}
	}
}

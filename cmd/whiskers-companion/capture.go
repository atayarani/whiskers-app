package main

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

type captureRequest struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

type captureResult struct {
	Status string `json:"status"`
	Path   string `json:"path"`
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

func captureHandler(vault *companionVault, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !requireBearer(w, r, token) {
			return
		}
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input captureRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "expected one capture JSON object", http.StatusBadRequest)
			return
		}
		input.URL = strings.TrimSpace(input.URL)
		link, err := url.Parse(input.URL)
		if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Hostname() == "" || link.User != nil || strings.ContainsFunc(input.URL, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		}) {
			http.Error(w, "expected an HTTP or HTTPS URL without credentials", http.StatusBadRequest)
			return
		}
		input.Title = strings.Join(strings.Fields(input.Title), " ")
		source := "cli"
		if r.Header.Get("Origin") != "" {
			source = "bookmarklet"
		}
		vault.mu.Lock()
		result, err := vault.capture(input, source)
		vault.mu.Unlock()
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

func (v *companionVault) capture(input captureRequest, source string) (captureResult, error) {
	data, err := v.List()
	if err != nil {
		return captureResult{}, err
	}
	for _, bookmark := range data.Bookmarks {
		if bookmark.URL == input.URL {
			return captureResult{Status: "duplicate", Path: bookmark.Path}, nil
		}
	}
	inbox, err := v.OpenRoot("_inbox")
	if err != nil {
		return captureResult{}, err
	}
	defer inbox.Close()

	now := time.Now()
	header, err := yaml.Marshal(struct {
		URL      string `yaml:"url"`
		Title    string `yaml:"title,omitempty"`
		Captured string `yaml:"captured"`
		Source   string `yaml:"source"`
	}{input.URL, input.Title, now.Format(time.RFC3339), source})
	if err != nil {
		return captureResult{}, err
	}
	temp := ".capture-" + rand.Text()
	file, err := inbox.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return captureResult{}, err
	}
	defer inbox.Remove(temp)
	_, err = fmt.Fprintf(file, "---\n%s---\n", header)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return captureResult{}, err
	}

	// The first six SHA-1 hex digits match the existing inbox filename convention.
	digest := sha1.Sum([]byte(input.URL))
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("%s-%x.md", now.Format("20060102-150405"), digest[i*3:i*3+3])
		if err := inbox.Link(temp, name); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return captureResult{}, err
		}
		return captureResult{Status: "saved", Path: path.Join("_inbox", name)}, nil
	}
	return captureResult{}, errors.New("capture filename collision")
}

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/atayarani/whiskers/internal/vault"
)

var errPreviewAgain = errors.New("this preview was replaced or already used; preview the change again")

type tagPreview struct {
	vault.TagPreview
	Action       string `json:"-"`
	Name         string `json:"-"`
	Target       string `json:"-"`
	Confirmation string `json:"confirmation"`
}

// allowBulkWrite extends the server's write deadline. A bulk change syncs every file to disk.
func allowBulkWrite(w http.ResponseWriter) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Printf("extend bulk write deadline: %v", err)
	}
}

func (v *companionVault) handleTags(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	var result any
	var err error
	status := http.StatusOK
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		if q.Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.mu.Lock()
		if action := q.Get("action"); action != "" {
			name, target := q.Get("name"), strings.TrimSpace(q.Get("target"))
			var preview vault.TagPreview
			preview, err = v.PreviewTag(action, name, target)
			if err == nil {
				out := &tagPreview{TagPreview: preview, Action: action, Name: name, Target: target, Confirmation: rand.Text()}
				v.tagPreview = out
				result = out
			}
		} else {
			result, err = v.ListTags()
		}
		v.mu.Unlock()
	case http.MethodPost:
		contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Vault        string `json:"vault"`
			Action       string `json:"action"`
			Name         string `json:"name"`
			Value        string `json:"value"`
			Revision     string `json:"revision"`
			Confirmation string `json:"confirmation"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "expected tag details and a registry revision", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		switch input.Action {
		case "create", "alias":
			if len(input.Revision) != 64 || input.Confirmation != "" {
				http.Error(w, "expected tag details and a registry revision", http.StatusBadRequest)
				return
			}
			v.mu.Lock()
			err = v.AddTag(input.Action, input.Name, input.Value, input.Revision)
			v.mu.Unlock()
			result, status = map[string]string{"path": "tags.yaml"}, http.StatusCreated
		case "apply":
			if input.Confirmation == "" || input.Name != "" || input.Value != "" || input.Revision != "" {
				http.Error(w, "expected a tag preview confirmation", http.StatusBadRequest)
				return
			}
			allowBulkWrite(w)
			result, err = locked(v, func() (vault.TagApplyResult, error) {
				preview := v.tagPreview
				if preview == nil || input.Confirmation != preview.Confirmation {
					return vault.TagApplyResult{}, errPreviewAgain
				}
				v.tagPreview = nil
				return v.ApplyTag(preview.Action, preview.Name, preview.Target, preview.TagPreview)
			})
		default:
			http.Error(w, "only tag creation, alias addition, and confirmed preview apply are writable", http.StatusBadRequest)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeDesktopResult(w, result, err, status)
}

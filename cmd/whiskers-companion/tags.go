package main

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
)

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
			result, err = v.PreviewTag(action, q.Get("name"), strings.TrimSpace(q.Get("target")))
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
			Vault    string `json:"vault"`
			Action   string `json:"action"`
			Name     string `json:"name"`
			Value    string `json:"value"`
			Revision string `json:"revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || len(input.Revision) != 64 {
			http.Error(w, "expected tag details and a registry revision", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		if input.Action != "create" && input.Action != "alias" {
			http.Error(w, "only tag creation and alias addition are writable", http.StatusBadRequest)
			return
		}
		v.mu.Lock()
		err = v.AddTag(input.Action, input.Name, input.Value, input.Revision)
		v.mu.Unlock()
		result, status = map[string]string{"path": "tags.yaml"}, http.StatusCreated
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeDesktopResult(w, result, err, status)
}

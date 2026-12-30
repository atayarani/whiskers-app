package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/atayarani/whiskers/internal/vault"
)

// ponytail: the undo history is in memory, so a companion restart clears it. Persist it in private
// state if users need undo across restarts.
const (
	undoLimit    = 20
	writeTimeout = 10 * time.Minute
)

type undoEntry struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	Files int       `json:"files"`
	At    time.Time `json:"at"`

	batch  string
	change vault.Change
}

var undoLabels = map[string]string{
	"/v1/desktop/captures":         "added bookmark",
	"/v1/desktop/filing":           "filing",
	"/v1/desktop/move":             "move",
	"/v1/desktop/edit":             "edit",
	"/v1/desktop/tags":             "tag change",
	"/v1/desktop/collection":       "collection change",
	"/v1/desktop/collection-merge": "collection merge",
	"/v1/desktop/raindrop":         "import",
	"/v1/desktop/broken":           "broken link move",
	"/v1/desktop/review":           "review decision",
	"/v1/desktop/enrich":           "enrichment",
	"/v1/trash":                    "move to Trash",
	"/v1/restore":                  "restore from Trash",
}

// journal runs one write request and records what it wrote. It serializes every write, so that an
// entry holds only that request. A Chrome capture takes the same lock, so that it is never recorded
// as part of a desktop change. Requests without the desktop token go straight on, to be refused.
func (v *companionVault) journal(w http.ResponseWriter, r *http.Request, desktopToken string, next func(http.ResponseWriter)) {
	label := undoLabels[r.URL.Path]
	authorized := desktopToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+desktopToken)) == 1
	switch {
	case authorized && (label != "" || r.URL.Path == "/v1/desktop/undo" || r.URL.Path == "/v1/desktop/backup"):
		// Bulk changes outlast the server's default write timeout.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeTimeout))
	case r.URL.Path != "/v1/captures":
		next(w)
		return
	}
	v.writes.Lock()
	defer v.writes.Unlock()
	if label == "" {
		next(w)
		return
	}
	_, _ = locked(v, func() (struct{}, error) { v.Record(); return struct{}{}, nil })
	// A request that fails part way still returns, so its partial change is recorded. A panic loses
	// the record, and the next request starts a new one.
	next(w)
	change, _ := locked(v, func() (vault.Change, error) { return v.Recorded(), nil })
	v.record(change, label, r.Header.Get("X-Whiskers-Batch"))
}

// record keeps a change. The caller holds v.writes.
func (v *companionVault) record(change vault.Change, label, batch string) {
	if len(change.Files) == 0 {
		return
	}
	if n := len(v.history); n > 0 && batch != "" && v.history[n-1].batch == batch {
		if joined, ok := v.history[n-1].change.Then(change); ok {
			change = joined
			if label != v.history[n-1].Label {
				label = "group of changes" // one kind would hide what else an undo reverses
			}
			v.history = v.history[:n-1]
			if len(change.Files) == 0 {
				return
			}
		}
	}
	v.history = append(v.history, undoEntry{
		ID: rand.Text(), Label: label, Files: len(change.Files), At: time.Now(), batch: batch, change: change,
	})
	if len(v.history) > undoLimit {
		v.history = slices.Delete(v.history, 0, len(v.history)-undoLimit)
	}
}

// handleUndo reports and reverses the latest change. The journal middleware holds v.writes for POST.
func (v *companionVault) handleUndo(w http.ResponseWriter, r *http.Request, token string) {
	if !requireBearer(w, r, token) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("vault") != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		v.writes.Lock()
		defer v.writes.Unlock()
		latest := undoEntry{}
		if n := len(v.history); n > 0 {
			latest = v.history[n-1]
		}
		writeDesktopResult(w, latest, nil, http.StatusOK)
	case http.MethodPost:
		if contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); contentType != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			Vault string `json:"vault"`
			ID    string `json:"id"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF || strings.TrimSpace(input.ID) == "" {
			http.Error(w, "expected the change to undo", http.StatusBadRequest)
			return
		}
		if input.Vault != v.Name() {
			http.Error(w, "wrong vault", http.StatusConflict)
			return
		}
		n := len(v.history)
		if n == 0 || v.history[n-1].ID != input.ID {
			http.Error(w, "that change is no longer the latest one; reload before trying again", http.StatusConflict)
			return
		}
		entry := &v.history[n-1]
		_, err := locked(v, func() (struct{}, error) { return struct{}{}, v.Undo(&entry.change) })
		if err != nil {
			log.Printf("undo failed: %v", err)
			message := "could not undo"
			if entry.change.Partial() {
				message = "undo is incomplete: some files were restored and others were not; select Undo again to finish"
			}
			http.Error(w, fmt.Sprintf("%s: %v", message, err), http.StatusConflict)
			return
		}
		restored := entry.Files
		v.history = v.history[:n-1]
		writeDesktopResult(w, map[string]int{"restored": restored}, nil, http.StatusOK)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

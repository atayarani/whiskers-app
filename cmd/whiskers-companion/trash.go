package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/atayarani/whiskers/internal/vault"
)

var (
	errMoveConflict = errors.New("bookmark changed, destination exists, or original collection is missing")
	frontmatterEnd  = regexp.MustCompile(`(?m)^---\r?$`)
	trashFields     = regexp.MustCompile(`(?m)^trashed_(?:from|at):[^\r\n]*\r?\n`)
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
	var request moveRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
		!fs.ValidPath(request.Path) || len(request.Revision) != 64 {
		http.Error(w, "expected a bookmark path and revision", http.StatusBadRequest)
		return
	}
	if request.Vault != v.Name() {
		http.Error(w, "wrong vault", http.StatusConflict)
		return
	}
	v.mu.Lock()
	err := v.move(request, r.URL.Path == "/v1/restore")
	v.mu.Unlock()
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errMoveConflict), errors.Is(err, fs.ErrExist), errors.Is(err, fs.ErrNotExist):
		http.Error(w, errMoveConflict.Error(), http.StatusConflict)
	default:
		log.Printf("bookmark move: %v", err)
		http.Error(w, "could not move the bookmark", http.StatusInternalServerError)
	}
}

func (v *companionVault) move(request moveRequest, restore bool) error {
	data, err := v.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(data.Bookmarks, func(b vault.Bookmark) bool { return b.Path == request.Path })
	if i < 0 {
		return errMoveConflict
	}
	b := data.Bookmarks[i]
	if b.Revision == "" || b.Revision != request.Revision || restore != (b.Kind == "trash") {
		return errMoveConflict
	}
	dir := "_trash"
	if restore {
		dir = b.TrashedFrom
		if !slices.ContainsFunc(data.Collections, func(c vault.Collection) bool {
			return c.Name == dir && (c.Kind == "user" || dir == "_inbox")
		}) {
			return errMoveConflict
		}
	} else {
		if b.TrashedFrom != "" || b.TrashedAt != "" {
			return errMoveConflict
		}
		if err := v.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	info, err := v.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errMoveConflict
	}
	return v.moveFile(b, path.Join(dir, path.Base(b.Path)), restore)
}

// Stage the original before publication. A failed move puts it back without overwriting another file.
func (v *companionVault) moveFile(b vault.Bookmark, destination string, restore bool) (err error) {
	if _, err := v.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			return errMoveConflict
		}
		return err
	}
	stage := path.Join(path.Dir(b.Path), ".whiskers-move-"+rand.Text())
	if err := v.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer v.Remove(stage)
	original := path.Join(stage, path.Base(b.Path))
	if err := v.Rename(b.Path, original); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rollback := v.Link(original, b.Path); rollback != nil {
				// Keep the original in the staging directory if its old path is occupied.
				err = fmt.Errorf("move failed: %v; original retained at %s: %v", err, original, rollback)
				return
			}
		}
		if cleanup := v.Remove(original); cleanup != nil {
			log.Printf("could not remove staged bookmark %s: %v", original, cleanup)
		}
	}()
	info, err := v.Lstat(original)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errMoveConflict
	}
	raw, err := fs.ReadFile(v.FS(), original)
	if err != nil {
		return err
	}
	if vault.Revision(raw) != b.Revision {
		return errMoveConflict
	}
	updated, err := updateTrashFields(raw, b.Collection, restore)
	if err != nil {
		return err
	}
	output := path.Join(stage, ".updated")
	file, err := v.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer v.Remove(output)
	_, err = file.Write(updated)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return v.Link(output, destination)
}

func updateTrashFields(raw []byte, collection string, restore bool) ([]byte, error) {
	first := bytes.IndexByte(raw, '\n') + 1
	end := frontmatterEnd.FindIndex(raw[first:])
	if first == 0 || end == nil {
		return nil, errMoveConflict
	}
	endOffset := first + end[0]
	header := raw[first:endOffset]
	if restore {
		if !trashFields.Match(header) {
			return nil, errMoveConflict
		}
		header = trashFields.ReplaceAll(header, nil)
	} else {
		if trashFields.Match(header) {
			return nil, errMoveConflict
		}
		eol := "\n"
		if raw[first-2] == '\r' {
			eol = "\r\n"
		}
		fields := "trashed_from: " + strconv.Quote(collection) + eol + "trashed_at: " + time.Now().Format(time.RFC3339) + eol
		header = append(bytes.Clone(header), fields...)
	}
	return bytes.Join([][]byte{raw[:first], header, raw[endOffset:]}, nil), nil
}

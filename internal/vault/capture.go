package vault

import (
	"crypto/rand"
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ErrInvalidCaptureURL means the capture URL is not an HTTP or HTTPS URL without credentials.
var (
	ErrInvalidCaptureURL = errors.New("expected an HTTP or HTTPS URL without credentials")
	ErrCaptureNotes      = errors.New("notes must be at most 4096 bytes and cannot contain a null character")
)

type CaptureInput struct {
	URL        string   `json:"url"`
	Title      string   `json:"title"`
	Collection string   `json:"collection,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Notes      string   `json:"notes,omitempty"`
}

type CaptureResult struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

func validCaptureURL(rawURL string) bool {
	link, err := url.Parse(rawURL)
	return err == nil && (link.Scheme == "http" || link.Scheme == "https") && link.Hostname() != "" && link.User == nil && !strings.ContainsFunc(rawURL, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// captureMatch finds a saved bookmark for the page. A record in Trash counts only when no other exists.
func captureMatch(data Snapshot, rawURL string) string {
	match, key := "", pageKey(rawURL)
	for _, bookmark := range data.Bookmarks {
		if pageKey(bookmark.URL) != key {
			continue
		}
		if bookmark.Kind != "trash" {
			return bookmark.Path
		}
		if match == "" {
			match = bookmark.Path
		}
	}
	return match
}

// CaptureExists checks the same page and records as Capture without writing.
func (v *Vault) CaptureExists(rawURL string) (bool, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !validCaptureURL(rawURL) {
		return false, ErrInvalidCaptureURL
	}
	data, err := v.List()
	return err == nil && captureMatch(data, rawURL) != "", err
}

// Capture saves a URL to the inbox unless the vault already contains it.
// The caller must serialize writes for this vault.
func (v *Vault) Capture(input CaptureInput, source string) (CaptureResult, error) {
	rawURL := strings.TrimSpace(input.URL)
	if !validCaptureURL(rawURL) {
		return CaptureResult{}, ErrInvalidCaptureURL
	}
	if len(input.Notes) > 4096 || strings.ContainsRune(input.Notes, 0) {
		return CaptureResult{}, ErrCaptureNotes
	}
	title := strings.Join(strings.Fields(input.Title), " ")
	data, err := v.List()
	if err != nil {
		return CaptureResult{}, err
	}
	if match := captureMatch(data, rawURL); match != "" {
		return CaptureResult{Status: "duplicate", Path: match}, nil
	}
	if input.Collection != "" || len(input.Tags) > 0 {
		options, err := v.filingOptions(data.Collections)
		if err != nil {
			return CaptureResult{}, err
		}
		input.Tags, err = captureTags(input.Collection, input.Tags, options)
		if err != nil {
			return CaptureResult{}, err
		}
	}
	input.URL, input.Title = rawURL, title
	return v.writeCapture(input, source, time.Now())
}

func captureTags(collection string, tags []string, options FilingOptions) ([]string, error) {
	if collection != "" && !slices.Contains(options.Collections, collection) {
		return nil, ErrFilingOptions
	}
	var selected []string
	for _, tag := range tags {
		if _, ok := slices.BinarySearch(options.Tags, tag); !ok {
			return nil, ErrFilingOptions
		}
		if !slices.Contains(selected, tag) {
			selected = append(selected, tag)
		}
	}
	return selected, nil
}

func (v *Vault) writeCapture(input CaptureInput, source string, captured time.Time) (CaptureResult, error) {
	inbox, err := v.OpenRoot("_inbox")
	if err != nil {
		return CaptureResult{}, err
	}
	defer inbox.Close()

	header, err := marshalHeader(struct {
		URL        string   `yaml:"url"`
		Title      string   `yaml:"title,omitempty"`
		Captured   string   `yaml:"captured"`
		Source     string   `yaml:"source"`
		Collection string   `yaml:"imported_collection,omitempty"`
		Tags       []string `yaml:"imported_tags,omitempty,flow"`
	}{input.URL, input.Title, captured.Format(time.RFC3339), source, input.Collection, input.Tags})
	if err != nil {
		return CaptureResult{}, err
	}
	temp := ".capture-" + rand.Text()
	file, err := inbox.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return CaptureResult{}, err
	}
	defer inbox.Remove(temp)
	_, err = fmt.Fprintf(file, "---\n%s---\n", header)
	if err == nil && input.Notes != "" {
		_, err = fmt.Fprintf(file, "%s\n%s", notesMarker, input.Notes)
	}
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return CaptureResult{}, err
	}

	// The first six SHA-1 hex digits match the existing inbox filename convention.
	digest := sha1.Sum([]byte(input.URL))
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("%s-%x.md", captured.Format("20060102-150405"), digest[i*3:i*3+3])
		if err := inbox.Link(temp, name); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return CaptureResult{}, err
		}
		v.wrote(path.Join("_inbox", name), nil)
		return CaptureResult{Status: "saved", Path: path.Join("_inbox", name)}, nil
	}
	return CaptureResult{}, errors.New("capture filename collision")
}

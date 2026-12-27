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
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

// ErrInvalidCaptureURL means the capture URL is not an HTTP or HTTPS URL without credentials.
var ErrInvalidCaptureURL = errors.New("expected an HTTP or HTTPS URL without credentials")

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

// Capture saves a URL to the inbox unless the vault already contains it.
// The caller must serialize writes for this vault.
func (v *Vault) Capture(rawURL, title, source string) (CaptureResult, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !validCaptureURL(rawURL) {
		return CaptureResult{}, ErrInvalidCaptureURL
	}
	title = strings.Join(strings.Fields(title), " ")
	data, err := v.List()
	if err != nil {
		return CaptureResult{}, err
	}
	for _, bookmark := range data.Bookmarks {
		if bookmark.URL == rawURL {
			return CaptureResult{Status: "duplicate", Path: bookmark.Path}, nil
		}
	}
	inbox, err := v.OpenRoot("_inbox")
	if err != nil {
		return CaptureResult{}, err
	}
	defer inbox.Close()

	now := time.Now()
	header, err := yaml.Marshal(struct {
		URL      string `yaml:"url"`
		Title    string `yaml:"title,omitempty"`
		Captured string `yaml:"captured"`
		Source   string `yaml:"source"`
	}{rawURL, title, now.Format(time.RFC3339), source})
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
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return CaptureResult{}, err
	}

	// The first six SHA-1 hex digits match the existing inbox filename convention.
	digest := sha1.Sum([]byte(rawURL))
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("%s-%x.md", now.Format("20060102-150405"), digest[i*3:i*3+3])
		if err := inbox.Link(temp, name); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return CaptureResult{}, err
		}
		return CaptureResult{Status: "saved", Path: path.Join("_inbox", name)}, nil
	}
	return CaptureResult{}, errors.New("capture filename collision")
}

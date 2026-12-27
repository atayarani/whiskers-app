package vault

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var ErrFilingOptions = errors.New("choose an existing collection and registered tags")

type FilingOptions struct {
	Collections []string `json:"collections"`
	Tags        []string `json:"tags"`
}

func (v *Vault) FilingOptions() (FilingOptions, error) {
	data, err := v.List()
	if err != nil {
		return FilingOptions{}, err
	}
	return v.filingOptions(data.Collections)
}

func (v *Vault) filingOptions(collections []Collection) (FilingOptions, error) {
	options := FilingOptions{Collections: []string{}, Tags: []string{}}
	for _, c := range collections {
		if c.Kind == "user" {
			options.Collections = append(options.Collections, c.Name)
		}
	}
	raw, err := v.ReadFile("tags.yaml")
	if errors.Is(err, fs.ErrNotExist) {
		return options, nil
	}
	if err != nil {
		return FilingOptions{}, err
	}
	var vocab struct {
		Tags []struct {
			Name string `yaml:"name"`
		} `yaml:"tags"`
	}
	if err := yaml.Unmarshal(raw, &vocab); err != nil {
		return FilingOptions{}, fmt.Errorf("read tag vocabulary: %w", err)
	}
	for _, tag := range vocab.Tags {
		if tag.Name != "" {
			options.Tags = append(options.Tags, tag.Name)
		}
	}
	slices.Sort(options.Tags)
	options.Tags = slices.Compact(options.Tags)
	return options, nil
}

// FileCapture files one inbox record. The caller must serialize vault writes.
func (v *Vault) FileCapture(name, revision, collection string, tags []string) (string, error) {
	data, err := v.List()
	if err != nil {
		return "", err
	}
	idx := slices.IndexFunc(data.Bookmarks, func(b Bookmark) bool { return b.Path == name })
	if idx < 0 {
		return "", ErrMoveConflict
	}
	b := data.Bookmarks[idx]
	if b.Collection != "_inbox" || b.Revision == "" || b.Revision != revision || b.TrashedFrom != "" || b.TrashedAt != "" {
		return "", ErrMoveConflict
	}
	for i, other := range data.Bookmarks {
		if i != idx && other.Kind != "trash" && other.URL == b.URL {
			return "", ErrMoveConflict
		}
	}
	options, err := v.filingOptions(data.Collections)
	if err != nil {
		return "", err
	}
	if !slices.Contains(options.Collections, collection) {
		return "", ErrFilingOptions
	}
	selected := []string{}
	for _, tag := range tags {
		if _, ok := slices.BinarySearch(options.Tags, tag); !ok {
			return "", ErrFilingOptions
		}
		if !slices.Contains(selected, tag) {
			selected = append(selected, tag)
		}
	}
	if info, err := v.Lstat(collection); err != nil || !info.IsDir() {
		return "", ErrFilingOptions
	}
	if info, err := v.Lstat(path.Join(collection, "README.md")); err != nil || !info.Mode().IsRegular() {
		return "", ErrFilingOptions
	}
	slug := strings.Join(strings.FieldsFunc(strings.ToLower(b.Title), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
	digest := sha1.Sum([]byte(b.URL))
	if slug == "" {
		slug = fmt.Sprintf("%x", digest[:6])
	}
	slug = strings.TrimRight(slug[:min(len(slug), 80)], "-")
	destination := path.Join(collection, slug+".md")
	if _, err := v.Lstat(destination); err == nil {
		destination = path.Join(collection, fmt.Sprintf("%s-%x.md", slug, digest[:3]))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	err = v.moveFile(b, destination, func(raw []byte) ([]byte, error) { return fileCaptureFields(raw, selected) })
	if err != nil {
		return "", err
	}
	return destination, nil
}

func fileCaptureFields(raw []byte, tags []string) ([]byte, error) {
	start := bytes.IndexByte(raw, '\n') + 1
	end := frontmatterEnd.FindIndex(raw[start:])
	if start == 0 || end == nil {
		return nil, ErrMoveConflict
	}
	var header map[string]yaml.Node
	if err := yaml.Unmarshal(raw[start:start+end[0]], &header); err != nil {
		return nil, ErrMoveConflict
	}
	if _, exists := header["tags"]; exists {
		return nil, ErrMoveConflict
	}
	eol := []byte("\n")
	if raw[start-2] == '\r' {
		eol = []byte("\r\n")
	}
	line, err := json.Marshal(tags) // A JSON string array is a YAML flow sequence.
	if err != nil {
		return nil, err
	}
	closing := start + end[1]
	if closing < len(raw) && raw[closing] == '\n' {
		closing++
	}
	body := raw[closing:]
	if len(body) == 0 || bytes.Contains(body, []byte("<!-- /llm-managed -->")) {
		return bytes.Join([][]byte{raw[:start+end[0]], []byte("tags: "), line, eol, raw[start+end[0]:]}, nil), nil
	}
	return bytes.Join([][]byte{raw[:start+end[0]], []byte("tags: "), line, eol, raw[start+end[0] : closing], []byte("<!-- /llm-managed -->"), eol, body}, nil), nil
}

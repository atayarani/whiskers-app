package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	testMarker = "# Bookmarks Vault — Test Fixture"
	liveMarker = "# Bookmarks Vault — Agent Contract"
)

var errMalformedBookmark = errors.New("malformed bookmark")

type testVault struct {
	*os.Root
	// This lock covers one companion process. Use a vault lock before supporting multiple writers.
	mu sync.Mutex
}

func openTestVault(dir string) (*testVault, error) {
	return openVault(dir, testMarker)
}

func openConfiguredVault(test, live string) (*testVault, error) {
	if test != "" && live == "" {
		return openTestVault(test)
	}
	if live != "" && test == "" {
		return openVault(live, liveMarker)
	}
	return nil, errors.New("pass exactly one of -test-vault or -live-vault")
}

func openVault(dir, expectedMarker string) (*testVault, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("pass an absolute vault path")
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	marker, markerErr := fs.ReadFile(root.FS(), "AGENTS.md")
	firstLine, _, _ := strings.Cut(string(marker), "\n")
	inbox, inboxErr := fs.Stat(root.FS(), "_inbox")
	firstLine = strings.TrimSuffix(firstLine, "\r")
	if expectedMarker == "" && (firstLine == testMarker || firstLine == liveMarker) {
		expectedMarker = firstLine
	}
	if markerErr != nil || expectedMarker == "" || firstLine != expectedMarker || inboxErr != nil || !inbox.IsDir() {
		root.Close()
		if expectedMarker == "" {
			return nil, errors.New("select a Whiskers vault with a supported AGENTS.md marker and an existing _inbox directory")
		}
		return nil, fmt.Errorf("select a vault with the marker %q and an existing _inbox directory", expectedMarker)
	}
	return &testVault{Root: root}, nil
}

type bookmarkTags []string

func (tags *bookmarkTags) UnmarshalYAML(node *yaml.Node) error {
	// Match the Python reader and vault schema: only inline tag lists count.
	if node.Kind == yaml.SequenceNode && node.Style&yaml.FlowStyle == 0 {
		*tags = nil
		return nil
	}
	var values []string
	if err := node.Decode(&values); err != nil {
		return err
	}
	*tags = slices.DeleteFunc(values, func(value string) bool { return value == "" })
	return nil
}

type bookmark struct {
	Kind               string       `json:"kind" yaml:"-"`
	URL                string       `json:"url" yaml:"url"`
	Title              string       `json:"title" yaml:"title"`
	Tags               bookmarkTags `json:"tags" yaml:"tags"`
	Captured           string       `json:"captured" yaml:"captured"`
	Status             string       `json:"status" yaml:"status"`
	Source             string       `json:"source" yaml:"source"`
	NeedsReview        bool         `json:"needs_review" yaml:"needs_review"`
	ImportedTags       bookmarkTags `json:"-" yaml:"imported_tags"`
	ImportedCollection string       `json:"imported_collection" yaml:"imported_collection"`
	Blurb              string       `json:"blurb" yaml:"blurb"`
	Host               string       `json:"host" yaml:"-"`
	Collection         string       `json:"collection" yaml:"-"`
	Path               string       `json:"path" yaml:"-"`
	Revision           string       `json:"revision" yaml:"-"`
	TrashedFrom        string       `json:"trashed_from,omitempty" yaml:"trashed_from"`
	TrashedAt          string       `json:"-" yaml:"trashed_at"`
}

type collection struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type tagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type hostCount struct {
	Host  string `json:"host"`
	Count int    `json:"count"`
}

type snapshot struct {
	Vault       string         `json:"vault"`
	Bookmarks   []bookmark     `json:"bookmarks"`
	Collections []collection   `json:"collections"`
	Tags        []tagCount     `json:"tags"`
	Hosts       []hostCount    `json:"hosts"`
	Totals      map[string]int `json:"totals"`
}

func (v *testVault) list() (snapshot, error) {
	tree := v.FS()
	data := snapshot{
		Vault:       v.Name(),
		Bookmarks:   []bookmark{},
		Collections: []collection{},
		Tags:        []tagCount{},
		Hosts:       []hostCount{},
	}
	tagCounts, hostCounts := map[string]int{}, map[string]int{}
	skipped := 0
	addCollection := func(dir, kind string) error {
		entries, err := fs.ReadDir(tree, dir)
		if err != nil {
			return err
		}
		item := collection{Name: dir, Kind: "user"}
		if kind != "filed" || dir == "_broken" || dir == "_unsorted" {
			item.Kind = "system"
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || path.Ext(name) != ".md" || name == "README.md" || name == "CONTEXT.md" {
				continue
			}
			b, err := readBookmark(tree, path.Join(dir, name), dir, kind)
			if errors.Is(err, errMalformedBookmark) {
				skipped++
				continue
			}
			if err != nil {
				return err
			}
			if b.URL == "" {
				continue
			}
			if kind == "filed" && item.Kind == "system" {
				b.Revision = ""
			}
			data.Bookmarks = append(data.Bookmarks, b)
			item.Count++
			if kind != "trash" {
				hostCounts[b.Host]++
			}
			if kind == "filed" {
				for _, tag := range b.Tags {
					tagCounts[tag]++
				}
			}
		}
		data.Collections = append(data.Collections, item)
		return nil
	}

	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && name != "." && (strings.HasPrefix(entry.Name(), "_") || name == "outputs" || strings.HasPrefix(entry.Name(), ".")) {
			return fs.SkipDir
		}
		if entry.Type().IsRegular() && entry.Name() == "README.md" && path.Dir(name) != "." {
			return addCollection(path.Dir(name), "filed")
		}
		return nil
	})
	if err != nil {
		return snapshot{}, err
	}
	collections := len(data.Collections)
	for _, dir := range []string{"_unsorted", "_broken"} {
		if err := addCollection(dir, "filed"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return snapshot{}, err
		}
	}
	filed := len(data.Bookmarks)
	if err := addCollection("_inbox", "inbox"); err != nil {
		return snapshot{}, err
	}

	inbox := len(data.Bookmarks) - filed
	if err := addCollection("_trash", "trash"); errors.Is(err, fs.ErrNotExist) {
		data.Collections = append(data.Collections, collection{Name: "_trash", Kind: "system"})
	} else if err != nil {
		return snapshot{}, err
	}

	for tag, count := range tagCounts {
		data.Tags = append(data.Tags, tagCount{tag, count})
	}
	slices.SortFunc(data.Tags, func(a, b tagCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Name, b.Name)
	})
	for host, count := range hostCounts {
		data.Hosts = append(data.Hosts, hostCount{host, count})
	}
	slices.SortFunc(data.Hosts, func(a, b hostCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Host, b.Host)
	})
	data.Totals = map[string]int{
		"bookmarks": filed + inbox, "filed": filed, "inbox": inbox, "trashed": len(data.Bookmarks) - filed - inbox,
		"collections": collections, "tags": len(data.Tags), "hosts": len(data.Hosts), "skipped": skipped,
	}
	return data, nil
}

func revision(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func readBookmark(tree fs.FS, name, dir, kind string) (bookmark, error) {
	raw, err := fs.ReadFile(tree, name)
	if err != nil {
		return bookmark{}, err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return bookmark{}, nil
	}
	header, body, ok := strings.Cut(text+"\n", "\n---\n")
	if !ok {
		return bookmark{}, errMalformedBookmark
	}
	var b bookmark
	if err := yaml.Unmarshal([]byte(header), &b); err == nil {
		b.Revision = revision(raw)
	} else {
		b = bookmark{}
		header, ok = quoteLegacyTitle(header)
		if !ok || yaml.Unmarshal([]byte(header), &b) != nil {
			return bookmark{}, errMalformedBookmark
		}
	}
	b.Kind, b.Collection, b.Path = kind, dir, name
	if b.URL == "" {
		return bookmark{}, nil
	}
	link, err := url.Parse(b.URL)
	if err != nil || link.Hostname() == "" || (link.Scheme != "http" && link.Scheme != "https") {
		return bookmark{}, errMalformedBookmark
	}
	b.Host = strings.TrimPrefix(strings.ToLower(link.Hostname()), "www.")
	if kind == "inbox" {
		b.Status, b.Blurb, b.NeedsReview, b.Tags = "pending", "", false, b.ImportedTags
	} else {
		if kind == "trash" {
			b.Status = "trashed"
		} else if b.Status == "" {
			b.Status = "active"
		}
		managed, _, _ := strings.Cut(body, "<!-- /llm-managed -->")
		if managed = strings.TrimSpace(managed); managed != "" {
			b.Blurb = managed
		}
	}
	if b.Tags == nil {
		b.Tags = []string{}
	}
	return b, nil
}

// Older records can have plain titles with a colon and space, which YAML rejects.
// Quote the title only in memory. Leave the revision empty to disable moves.
func quoteLegacyTitle(header string) (string, bool) {
	lines := strings.Split(header, "\n")
	for i, line := range lines {
		value, ok := strings.CutPrefix(line, "title: ")
		value = strings.TrimSpace(value)
		if ok && strings.Contains(value, ": ") && !strings.HasPrefix(value, "\"") && !strings.HasPrefix(value, "'") {
			lines[i] = "title: " + strconv.Quote(value)
			return strings.Join(lines, "\n"), true
		}
	}
	return "", false
}

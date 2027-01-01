// Package vault reads and writes Whiskers Markdown vaults.
package vault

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

	"gopkg.in/yaml.v3"
)

const (
	testMarker  = "# Bookmarks Vault — Test Fixture"
	liveMarker  = "# Bookmarks Vault — Agent Contract"
	notesMarker = "<!-- /llm-managed -->"
)

var errMalformedBookmark = errors.New("malformed bookmark")

// Vault is an open Markdown vault rooted at a checked directory.
type Vault struct {
	*os.Root
	journal *Change // the writes of the request that is being recorded
}

// OpenTest requires the test fixture marker.
func OpenTest(dir string) (*Vault, error) {
	return openVault(dir, testMarker)
}

// OpenLive requires the live vault marker.
func OpenLive(dir string) (*Vault, error) {
	return openVault(dir, liveMarker)
}

// OpenSnapshot accepts either known marker for the one-shot reader.
func OpenSnapshot(dir string) (*Vault, error) {
	return openVault(dir, "")
}

func openVault(dir, expectedMarker string) (*Vault, error) {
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
	return &Vault{Root: root}, nil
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

type Bookmark struct {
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
	proposedCollection string
	author             string
}

type Collection struct {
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

type Snapshot struct {
	Vault       string         `json:"vault"`
	Bookmarks   []Bookmark     `json:"bookmarks"`
	Collections []Collection   `json:"collections"`
	Tags        []tagCount     `json:"tags"`
	Hosts       []hostCount    `json:"hosts"`
	Totals      map[string]int `json:"totals"`
	// skippedPaths names records that bulk changes cannot check: malformed records and records without a URL.
	skippedPaths []string
}

// List returns a snapshot without changing vault files.
func (v *Vault) List() (Snapshot, error) {
	tree := v.FS()
	data := Snapshot{
		Vault:       v.Name(),
		Bookmarks:   []Bookmark{},
		Collections: []Collection{},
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
		item := Collection{Name: dir, Kind: "user"}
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
				data.skippedPaths = append(data.skippedPaths, path.Join(dir, name))
				continue
			}
			if err != nil {
				return err
			}
			if b.URL == "" {
				if b.Path != "" {
					data.skippedPaths = append(data.skippedPaths, b.Path)
				}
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
		return Snapshot{}, err
	}
	collections := len(data.Collections)
	for _, dir := range []string{"_unsorted", "_broken"} {
		if err := addCollection(dir, "filed"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Snapshot{}, err
		}
	}
	filed := len(data.Bookmarks)
	if err := addCollection("_inbox", "inbox"); err != nil {
		return Snapshot{}, err
	}

	inbox := len(data.Bookmarks) - filed
	if err := addCollection("_trash", "trash"); errors.Is(err, fs.ErrNotExist) {
		data.Collections = append(data.Collections, Collection{Name: "_trash", Kind: "system"})
	} else if err != nil {
		return Snapshot{}, err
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

// Revision identifies the exact bytes of a bookmark record.
func Revision(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func readBookmark(tree fs.FS, name, dir, kind string) (Bookmark, error) {
	raw, err := fs.ReadFile(tree, name)
	if err != nil {
		return Bookmark{}, err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return Bookmark{}, nil
	}
	header, body, ok := strings.Cut(text+"\n", "\n---\n")
	if !ok {
		return Bookmark{}, errMalformedBookmark
	}
	type bookmarkHeader struct {
		Bookmark           `yaml:",inline"`
		ProposedCollection yaml.Node `yaml:"proposed_collection"`
		Author             yaml.Node `yaml:"author"`
	}
	var fields bookmarkHeader
	if err := yaml.Unmarshal([]byte(header), &fields); err == nil {
		fields.Revision = Revision(raw)
	} else {
		fields = bookmarkHeader{}
		header, ok = quoteLegacyTitle(header)
		if !ok || yaml.Unmarshal([]byte(header), &fields) != nil {
			return Bookmark{}, errMalformedBookmark
		}
	}
	b := fields.Bookmark
	if fields.Author.Kind == yaml.ScalarNode && fields.Author.Tag == "!!str" {
		b.author = cleanSingleLine(fields.Author.Value, 200)
	}
	var proposal struct {
		Name string `yaml:"name"`
	}
	if kind == "filed" && fields.ProposedCollection.Kind != 0 && fields.ProposedCollection.Decode(&proposal) == nil {
		b.proposedCollection = proposal.Name
	}
	b.Kind, b.Collection, b.Path = kind, dir, name
	if b.URL == "" {
		return Bookmark{Path: name}, nil
	}
	link, err := url.Parse(b.URL)
	if err != nil || link.Hostname() == "" || (link.Scheme != "http" && link.Scheme != "https") {
		return Bookmark{}, errMalformedBookmark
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
		managed, _, _ := strings.Cut(body, notesMarker)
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

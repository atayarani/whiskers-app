package vault

import (
	"net/url"
	"slices"
	"strings"
	"unicode"
)

const sparseCollectionThreshold = 3

type HealthBookmark struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Revision string `json:"revision,omitempty"`
}

type HealthReport struct {
	Vault               string             `json:"vault"`
	Duplicates          [][]HealthBookmark `json:"duplicates"`
	MissingDescriptions []HealthBookmark   `json:"missingDescriptions"`
	UnusedTags          []string           `json:"unusedTags"`
	SimilarTags         [][2]string        `json:"similarTags"`
	SparseCollections   []Collection       `json:"sparseCollections"`
	PendingReviews      []HealthBookmark   `json:"pendingReviews"`
	Skipped             int                `json:"skipped"`
	TagWarning          string             `json:"tagWarning,omitempty"`
}

// Health reads a fresh snapshot and vocabulary. It makes no network requests and writes no files.
func (v *Vault) Health() (HealthReport, error) {
	data, err := v.List()
	if err != nil {
		return HealthReport{}, err
	}
	_, _, _, tags, tagErr := v.readTagRegistry()
	report := summarizeHealth(data, tags)
	if tagErr != nil {
		report.TagWarning = "Tag checks are unavailable because tags.yaml could not be read as a tag registry."
	}
	return report, nil
}

func summarizeHealth(data Snapshot, tags []TagEntry) HealthReport {
	report := HealthReport{Vault: data.Vault, Skipped: data.Totals["skipped"]}
	collections := make(map[string]int, len(data.Collections))
	for _, c := range data.Collections {
		if c.Kind == "user" {
			collections[c.Name] = 0
		}
	}
	byURL := make(map[string][]HealthBookmark, len(data.Bookmarks))
	usedTags := map[string]bool{}
	for _, b := range data.Bookmarks {
		_, user := collections[b.Collection]
		filed := user && b.Kind == "filed" && b.Status != "broken" && b.Status != "trashed"
		if !filed && b.Kind != "inbox" {
			continue
		}
		item := HealthBookmark{Path: b.Path, Title: b.Title}
		if link, err := url.Parse(b.URL); err == nil {
			// A fragment can be a place in a page, so these are only possible duplicates.
			link.Host = strings.ToLower(link.Host)
			link.Fragment, link.RawFragment = "", ""
			key := pageKey(link.String())
			byURL[key] = append(byURL[key], item)
		}
		if !filed {
			continue
		}
		collections[b.Collection]++
		if strings.TrimSpace(b.Blurb) == "" {
			report.MissingDescriptions = append(report.MissingDescriptions, item)
		}
		if b.NeedsReview {
			report.PendingReviews = append(report.PendingReviews, item)
		}
		for _, tag := range b.Tags {
			usedTags[strings.ToLower(tag)] = true
		}
	}
	sortBookmarks := func(a, b HealthBookmark) int { return strings.Compare(a.Path, b.Path) }
	slices.SortFunc(report.MissingDescriptions, sortBookmarks)
	slices.SortFunc(report.PendingReviews, sortBookmarks)
	for _, group := range byURL {
		if len(group) > 1 {
			slices.SortFunc(group, sortBookmarks)
			report.Duplicates = append(report.Duplicates, group)
		}
	}
	slices.SortFunc(report.Duplicates, func(a, b []HealthBookmark) int { return sortBookmarks(a[0], b[0]) })
	for name, count := range collections {
		if count < sparseCollectionThreshold {
			report.SparseCollections = append(report.SparseCollections, Collection{Name: name, Kind: "user", Count: count})
		}
	}
	slices.SortFunc(report.SparseCollections, func(a, b Collection) int { return strings.Compare(a.Name, b.Name) })

	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		names = append(names, tag.Name)
		if !usedTags[strings.ToLower(tag.Name)] && !slices.ContainsFunc(tag.Aliases, func(alias string) bool {
			return usedTags[strings.ToLower(alias)]
		}) {
			report.UnusedTags = append(report.UnusedTags, tag.Name)
		}
	}
	slices.Sort(report.UnusedTags)
	slices.Sort(names)
	spelling := make([][]rune, len(names))
	for i, name := range names {
		spelling[i] = []rune(strings.Map(func(r rune) rune {
			if r == '-' || r == '_' || unicode.IsSpace(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, name))
	}
	for i, a := range spelling {
		for j, b := range spelling[:i] {
			shortest := min(len(a), len(b))
			if shortest > 0 && (slices.Equal(a, b) || shortest >= 4 && oneSpellingEdit(a, b)) {
				report.SimilarTags = append(report.SimilarTags, [2]string{names[j], names[i]})
			}
		}
	}
	return report
}

// oneSpellingEdit reports whether one insertion, deletion, or substitution is sufficient.
func oneSpellingEdit(a, b []rune) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			if len(a) == len(b) {
				return slices.Equal(a[i+1:], b[i+1:])
			}
			return slices.Equal(a[i:], b[i+1:])
		}
	}
	return true
}

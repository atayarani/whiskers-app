package vault

import (
	"errors"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

type CollectionMergePreview struct {
	Moves      []CollectionMergeMove      `json:"moves"`
	InboxHints []CollectionMergeReference `json:"inboxHints"`
	Proposals  []CollectionMergeReference `json:"proposals"`
	Excluded   []string                   `json:"excluded"`
}

type CollectionMergeMove struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Collision bool   `json:"collision"`
}

type CollectionMergeReference struct {
	Path  string `json:"path"`
	Value string `json:"value"`
}

var importCollectionSeparators = regexp.MustCompile(`[^a-z0-9]+`)

func importCollectionSlug(value string) string {
	value = strings.TrimLeftFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	slug := strings.Trim(importCollectionSeparators.ReplaceAllString(strings.ToLower(value), "-"), "-")
	return slug[:min(len(slug), 60)]
}

// PreviewCollectionMerge reports possible moves and reference changes. It never writes files.
func (v *Vault) PreviewCollectionMerge(from, to string) (CollectionMergePreview, error) {
	result := CollectionMergePreview{
		Moves: []CollectionMergeMove{}, InboxHints: []CollectionMergeReference{},
		Proposals: []CollectionMergeReference{}, Excluded: []string{},
	}
	data, err := v.List()
	if err != nil {
		return result, err
	}
	if from == to || !userCollection(data, from) || !userCollection(data, to) {
		return result, ErrMoveConflict
	}
	collections := make(map[string]bool, len(data.Collections))
	for _, c := range data.Collections {
		collections[c.Name] = true
	}
	canonicalFrom := importCollectionSlug(from)
	matchImport := func(hint string) bool {
		// Prefer an exact path, including a nested collection, over an import label.
		return hint == from || (!collections[hint] && !strings.Contains(from, "/") && canonicalFrom != "" && importCollectionSlug(hint) == canonicalFrom)
	}
	sourceFiles := make(map[string]bool)
	for _, b := range data.Bookmarks {
		switch b.Kind {
		case "filed":
			if b.Collection == from {
				destination := path.Join(to, path.Base(b.Path))
				_, err := v.Lstat(destination)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return result, err
				}
				result.Moves = append(result.Moves, CollectionMergeMove{From: b.Path, To: destination, Collision: err == nil})
				sourceFiles[path.Base(b.Path)] = true
			}
			if b.proposedCollection == from {
				result.Proposals = append(result.Proposals, CollectionMergeReference{Path: b.Path, Value: b.proposedCollection})
			}
		case "inbox":
			if matchImport(b.ImportedCollection) {
				result.InboxHints = append(result.InboxHints, CollectionMergeReference{Path: b.Path, Value: b.ImportedCollection})
			}
		}
	}
	entries, err := fs.ReadDir(v.FS(), from)
	if err != nil {
		return result, err
	}
	for _, entry := range entries {
		if entry.Name() != "README.md" && !sourceFiles[entry.Name()] {
			name := path.Join(from, entry.Name())
			if entry.IsDir() {
				name += "/"
			}
			result.Excluded = append(result.Excluded, name)
		}
	}
	return result, nil
}

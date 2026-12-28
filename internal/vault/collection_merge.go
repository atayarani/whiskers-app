package vault

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type BulkFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type CollectionMergePreview struct {
	Moves        []CollectionMergeMove      `json:"moves"`
	InboxHints   []CollectionMergeReference `json:"inboxHints"`
	Proposals    []CollectionMergeReference `json:"proposals"`
	Excluded     []string                   `json:"excluded"`
	revisions    map[string]string
	readmeRev    string
	hasTrashDeps bool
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

type CollectionMergeResult struct {
	Moved         []CollectionMergeMove `json:"moved"`
	UpdatedHints  []string              `json:"updatedHints"`
	UpdatedProps  []string              `json:"updatedProposals"`
	SourceRemoved bool                  `json:"sourceRemoved"`
	Failures      []BulkFailure         `json:"failures"`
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
		revisions: map[string]string{},
	}
	data, err := v.List()
	if err != nil {
		return result, err
	}
	if from == to || !userCollection(data, from) || !userCollection(data, to) {
		return result, ErrMoveConflict
	}
	readmeRaw, err := v.collectionReadme(data, from)
	if err != nil {
		return result, err
	}
	result.readmeRev = Revision(readmeRaw)
	if _, err := v.collectionReadme(data, to); err != nil {
		return result, err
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
	recordRev := func(p string) error {
		if _, exists := result.revisions[p]; exists {
			return nil
		}
		raw, err := v.ReadFile(p)
		if err != nil {
			return err
		}
		result.revisions[p] = Revision(raw)
		return nil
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
				if err := recordRev(b.Path); err != nil {
					return result, err
				}
			}
			if b.proposedCollection == from {
				result.Proposals = append(result.Proposals, CollectionMergeReference{Path: b.Path, Value: b.proposedCollection})
				if err := recordRev(b.Path); err != nil {
					return result, err
				}
			}
		case "inbox":
			if matchImport(b.ImportedCollection) {
				result.InboxHints = append(result.InboxHints, CollectionMergeReference{Path: b.Path, Value: b.ImportedCollection})
				if err := recordRev(b.Path); err != nil {
					return result, err
				}
			}
		case "trash":
			if b.TrashedFrom == from {
				result.hasTrashDeps = true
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

// ApplyCollectionMerge revalidates every previewed file and applies the confirmed merge.
// The caller must serialize vault writes.
func (v *Vault) ApplyCollectionMerge(from, to string, preview CollectionMergePreview) (CollectionMergeResult, error) {
	result := CollectionMergeResult{
		Moved:        []CollectionMergeMove{},
		UpdatedHints: []string{},
		UpdatedProps: []string{},
		Failures:     []BulkFailure{},
	}
	current, err := v.PreviewCollectionMerge(from, to)
	if err != nil {
		return result, err
	}
	if !mergePreviewsEqual(preview, current) {
		return result, ErrMoveConflict
	}

	movedTo := map[string]string{}
	for _, move := range preview.Moves {
		rev := preview.revisions[move.From]
		dest := move.To
		if move.Collision {
			raw, err := v.ReadFile(move.From)
			if err != nil {
				result.Failures = append(result.Failures, BulkFailure{Path: move.From, Error: err.Error()})
				continue
			}
			if Revision(raw) != rev {
				result.Failures = append(result.Failures, BulkFailure{Path: move.From, Error: ErrMoveConflict.Error()})
				continue
			}
			dest, err = v.collisionMergeDestination(to, path.Base(move.From), raw)
			if err != nil {
				result.Failures = append(result.Failures, BulkFailure{Path: move.From, Error: err.Error()})
				continue
			}
		}
		if err := v.moveFile(Bookmark{Path: move.From, Revision: rev}, dest, nil); err != nil {
			result.Failures = append(result.Failures, BulkFailure{Path: move.From, Error: err.Error()})
			continue
		}
		movedTo[move.From] = dest
		result.Moved = append(result.Moved, CollectionMergeMove{From: move.From, To: dest, Collision: move.Collision})
	}

	for _, hint := range preview.InboxHints {
		rev := preview.revisions[hint.Path]
		if err := v.moveFile(Bookmark{Path: hint.Path, Revision: rev}, hint.Path, func(raw []byte) ([]byte, error) {
			return updateCollectionReference(raw, "imported_collection", to)
		}); err != nil {
			result.Failures = append(result.Failures, BulkFailure{Path: hint.Path, Error: err.Error()})
			continue
		}
		result.UpdatedHints = append(result.UpdatedHints, hint.Path)
	}

	for _, prop := range preview.Proposals {
		targetPath := prop.Path
		if moved, ok := movedTo[prop.Path]; ok {
			targetPath = moved
		}
		rev := preview.revisions[prop.Path]
		if err := v.moveFile(Bookmark{Path: targetPath, Revision: rev}, targetPath, func(raw []byte) ([]byte, error) {
			return updateCollectionReference(raw, "proposed_collection", to)
		}); err != nil {
			result.Failures = append(result.Failures, BulkFailure{Path: targetPath, Error: err.Error()})
			continue
		}
		result.UpdatedProps = append(result.UpdatedProps, targetPath)
	}

	// Remove the empty source collection only when nothing remains (no failures, excluded files, child collections, or Trash deps).
	if len(result.Failures) == 0 && len(preview.Excluded) == 0 && !current.hasTrashDeps {
		entries, err := fs.ReadDir(v.FS(), from)
		if err == nil && len(entries) == 1 && entries[0].Name() == "README.md" && entries[0].Type().IsRegular() {
			readme := path.Join(from, "README.md")
			if raw, err := v.ReadFile(readme); err == nil && Revision(raw) == preview.readmeRev {
				if err := v.Remove(readme); err == nil {
					if err := v.Remove(from); err == nil {
						result.SourceRemoved = true
					}
				}
			}
		}
	}
	return result, nil
}

func mergePreviewsEqual(a, b CollectionMergePreview) bool {
	if a.readmeRev == "" || a.readmeRev != b.readmeRev || a.hasTrashDeps != b.hasTrashDeps {
		return false
	}
	if !slices.Equal(a.Moves, b.Moves) || !slices.Equal(a.InboxHints, b.InboxHints) ||
		!slices.Equal(a.Proposals, b.Proposals) || !slices.Equal(a.Excluded, b.Excluded) {
		return false
	}
	if len(a.revisions) != len(b.revisions) {
		return false
	}
	for k, v := range a.revisions {
		if b.revisions[k] != v {
			return false
		}
	}
	return true
}

func (v *Vault) collisionMergeDestination(to, base string, raw []byte) (string, error) {
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	key := string(raw)
	if _, fm, _, err := parseCaptureRecord(raw); err == nil && fm.URL != "" {
		key = fm.URL
	}
	digest := sha1.Sum([]byte(key))
	candidates := []string{path.Join(to, fmt.Sprintf("%s-%x%s", stem, digest[:3], ext))}
	for i := 2; i <= 100; i++ {
		candidates = append(candidates, path.Join(to, fmt.Sprintf("%s-%x-%d%s", stem, digest[:3], i, ext)))
	}
	for _, candidate := range candidates {
		if _, err := v.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", ErrMoveConflict
}

func updateCollectionReference(raw []byte, field, to string) ([]byte, error) {
	opening, header, closing, body, eol, ok := splitEditRecord(raw)
	if !ok {
		return nil, ErrMoveConflict
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || reviewUnsupportedYAML(&doc) {
		return nil, ErrMoveConflict
	}
	mapping := doc.Content[0]
	var targetNode *yaml.Node
	switch field {
	case "imported_collection":
		targetNode = yamlField(mapping, "imported_collection")
	case "proposed_collection":
		prop := yamlField(mapping, "proposed_collection")
		if prop == nil || prop.Kind != yaml.MappingNode {
			return nil, ErrMoveConflict
		}
		targetNode = yamlField(prop, "name")
	default:
		return nil, ErrMoveConflict
	}
	if targetNode == nil || targetNode.Kind != yaml.ScalarNode {
		return nil, ErrMoveConflict
	}
	var updated yaml.Node
	if err := updated.Encode(to); err != nil {
		return nil, err
	}
	updated.HeadComment, updated.LineComment, updated.FootComment = targetNode.HeadComment, targetNode.LineComment, targetNode.FootComment
	*targetNode = updated
	encoded, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return []byte(opening + strings.ReplaceAll(string(encoded), "\n", eol) + closing + body), nil
}

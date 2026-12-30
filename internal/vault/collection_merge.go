package vault

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	ErrBulkBlocked = errors.New("some affected files cannot be updated; preview the change to see them, then fix those files")
	errRewrite     = errors.New("cannot rewrite this frontmatter safely; edit the file by hand, for example by quoting a title that contains a colon")
)

type BulkFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type CollectionMergePreview struct {
	Moves      []CollectionMergeMove      `json:"moves"`
	InboxHints []CollectionMergeReference `json:"inboxHints"`
	Proposals  []CollectionMergeReference `json:"proposals"`
	Excluded   []string                   `json:"excluded"`
	// Blocked lists affected files that cannot be rewritten safely. ApplyCollectionMerge refuses the merge.
	Blocked       []BulkFailure `json:"blocked"`
	SkippedPaths  []string      `json:"skippedPaths"`
	RemovesSource bool          `json:"removesSource"`
	revisions     map[string]string
	readmeRev     string
	hasTrashDeps  bool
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
	// Remaining lists planned steps that did not run or did not finish.
	Remaining []string `json:"remaining,omitempty"`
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
		Blocked: []BulkFailure{}, SkippedPaths: []string{},
		revisions: map[string]string{},
	}
	if err := v.refuseInterruptedMoves(); err != nil {
		return result, err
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
	result.SkippedPaths = append(result.SkippedPaths, data.skippedPaths...)
	// Record the revision and, for a reference, check now that the file can be rewritten.
	record := func(p, field string) error {
		raw, err := v.ReadFile(p)
		if err != nil {
			return err
		}
		if known, exists := result.revisions[p]; exists && known != Revision(raw) {
			return ErrMoveConflict
		}
		result.revisions[p] = Revision(raw)
		if field == "" {
			return nil
		}
		if _, err := updateCollectionReference(raw, field, to); err != nil {
			result.Blocked = append(result.Blocked, BulkFailure{Path: p, Error: errRewrite.Error()})
		}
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
				if err := record(b.Path, ""); err != nil {
					return result, err
				}
			}
			if b.proposedCollection == from {
				result.Proposals = append(result.Proposals, CollectionMergeReference{Path: b.Path, Value: b.proposedCollection})
				if err := record(b.Path, "proposed_collection"); err != nil {
					return result, err
				}
			}
		case "inbox":
			if matchImport(b.ImportedCollection) {
				result.InboxHints = append(result.InboxHints, CollectionMergeReference{Path: b.Path, Value: b.ImportedCollection})
				if err := record(b.Path, "imported_collection"); err != nil {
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
	result.RemovesSource = len(result.Excluded) == 0 && !result.hasTrashDeps
	return result, nil
}

// ApplyCollectionMerge revalidates every previewed file and applies the confirmed merge.
// The caller must serialize vault writes.
func (v *Vault) ApplyCollectionMerge(from, to string, preview CollectionMergePreview) (result CollectionMergeResult, err error) {
	result = CollectionMergeResult{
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
	if len(current.Blocked) > 0 {
		return result, ErrBulkBlocked
	}
	// fail reports whether to stop because an original is only in a staging directory.
	fail := func(p string, err error) bool {
		result.Failures = append(result.Failures, BulkFailure{Path: p, Error: err.Error()})
		return errors.Is(err, errOriginalRetained)
	}

	movedTo := map[string]string{}
	defer func() {
		for _, move := range preview.Moves {
			if _, ok := movedTo[move.From]; !ok {
				result.Remaining = append(result.Remaining, "move "+move.From)
			}
		}
		for _, hint := range preview.InboxHints {
			if !slices.Contains(result.UpdatedHints, hint.Path) {
				result.Remaining = append(result.Remaining, "update the inbox hint in "+hint.Path)
			}
		}
		for _, prop := range preview.Proposals {
			target := prop.Path
			if moved, ok := movedTo[prop.Path]; ok {
				target = moved
			}
			if !slices.Contains(result.UpdatedProps, target) {
				result.Remaining = append(result.Remaining, "update the proposal in "+target)
			}
		}
		if preview.RemovesSource && !result.SourceRemoved {
			result.Remaining = append(result.Remaining, "remove the source collection "+from)
		}
	}()
	for _, move := range preview.Moves {
		rev := preview.revisions[move.From]
		dest := move.To
		if move.Collision {
			raw, err := v.ReadFile(move.From)
			if err == nil && Revision(raw) != rev {
				err = ErrMoveConflict
			}
			if err == nil {
				dest, err = v.collisionMergeDestination(to, path.Base(move.From), raw)
			}
			if err != nil {
				fail(move.From, err)
				continue
			}
		}
		if err := v.moveFile(Bookmark{Path: move.From, Revision: rev}, dest, nil); err != nil {
			if fail(move.From, err) {
				return result, nil
			}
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
			if fail(hint.Path, err) {
				return result, nil
			}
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
			if fail(targetPath, err) {
				return result, nil
			}
			continue
		}
		result.UpdatedProps = append(result.UpdatedProps, targetPath)
	}

	if len(result.Failures) == 0 && preview.RemovesSource {
		if err := v.removeMergedSource(from, preview.readmeRev); err != nil {
			fail(from, err)
		} else {
			result.SourceRemoved = true
		}
	}
	return result, nil
}

// removeMergedSource removes a collection that contains only its previewed README.
// If the directory cannot be removed, it puts the README back so the collection stays visible.
func (v *Vault) removeMergedSource(from, readmeRev string) error {
	entries, err := fs.ReadDir(v.FS(), from)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != "README.md" || !entries[0].Type().IsRegular() {
		return errors.New("the source collection has new files, so it was kept")
	}
	readme := path.Join(from, "README.md")
	info, err := v.Lstat(readme)
	if err != nil {
		return err
	}
	raw, err := v.ReadFile(readme)
	if err != nil {
		return err
	}
	if Revision(raw) != readmeRev {
		return errors.New("the source README changed, so the collection was kept")
	}
	if err := v.Remove(readme); err != nil {
		return err
	}
	// Deferred, so that it sees a README that is put back.
	defer v.wrote(readme, &fileState{raw, info.Mode().Perm()})
	if err := v.Remove(from); err != nil {
		file, restoreErr := v.OpenFile(readme, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if restoreErr == nil {
			_, restoreErr = file.Write(raw)
			restoreErr = errors.Join(restoreErr, file.Sync(), file.Close())
		}
		return errors.Join(fmt.Errorf("could not remove the empty source collection: %w", err), restoreErr)
	}
	return nil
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
	encoded, err := marshalHeader(&doc)
	if err != nil {
		return nil, err
	}
	return []byte(opening + strings.ReplaceAll(string(encoded), "\n", eol) + closing + body), nil
}

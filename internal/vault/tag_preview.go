package vault

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type TagUsage struct {
	TagEntry
	Bookmarks int `json:"bookmarks"`
	Proposals int `json:"proposals"`
	Inbox     int `json:"inbox"`
}

type TagCatalog struct {
	Revision string     `json:"revision"`
	Tags     []TagUsage `json:"tags"`
	Skipped  int        `json:"skipped"`
}

type TagRegistryChange struct {
	Before TagEntry  `json:"before"`
	After  *TagEntry `json:"after"`
}

type TagReferenceChange struct {
	Path   string   `json:"path"`
	Field  string   `json:"field"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

type TagPreview struct {
	Registry     []TagRegistryChange  `json:"registry"`
	References   []TagReferenceChange `json:"references"`
	Skipped      int                  `json:"skipped"`
	SkippedPaths []string             `json:"skippedPaths"`
	// Blocked lists affected files that cannot be rewritten safely. ApplyTag refuses the whole change.
	Blocked          []BulkFailure `json:"blocked"`
	registryRevision string
	fileRevisions    map[string]string
}

type TagApplyResult struct {
	RegistryUpdated bool          `json:"registryUpdated"`
	UpdatedFiles    []string      `json:"updatedFiles"`
	Failures        []BulkFailure `json:"failures"`
	// Remaining lists planned files that were not changed and have no failure of their own.
	Remaining []string `json:"remaining,omitempty"`
}

func (v *Vault) scanTagReferences(visit func(name, rev, field string, values []string)) ([]string, error) {
	data, err := v.List()
	if err != nil {
		return nil, err
	}
	skipped := append([]string{}, data.skippedPaths...)
	for _, b := range data.Bookmarks {
		var fields []string
		switch b.Kind {
		case "filed":
			fields = []string{"tags", "proposed_tags"}
		case "inbox":
			fields = []string{"imported_tags"}
		default:
			continue
		}
		raw, err := v.ReadFile(b.Path)
		if err != nil {
			return skipped, err
		}
		rawRev := Revision(raw)
		if b.Revision != "" && b.Revision != rawRev {
			return skipped, ErrTagStale
		}
		start := bytes.IndexByte(raw, '\n') + 1
		end := frontmatterEnd.FindIndex(raw[start:])
		if start == 0 || strings.TrimRight(string(raw[:start]), "\r\n") != "---" || end == nil {
			skipped = append(skipped, b.Path)
			continue
		}
		header := string(raw[start : start+end[0]])
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(header), &doc); err != nil {
			fixed, ok := quoteLegacyTitle(header)
			if !ok || yaml.Unmarshal([]byte(fixed), &doc) != nil {
				skipped = append(skipped, b.Path)
				continue
			}
		}
		if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			skipped = append(skipped, b.Path)
			continue
		}
		// Decode lists independently of the browsing reader, which only uses inline tags.
		for _, field := range fields {
			var values []string
			node := yamlField(doc.Content[0], field)
			if node == nil {
				continue
			}
			if node.Decode(&values) != nil {
				skipped = append(skipped, b.Path)
			} else if len(values) > 0 {
				visit(b.Path, rawRev, field, values)
			}
		}
	}
	return skipped, nil
}

// ListTags reports registered tags and exact-name use counts, one per record and field.
func (v *Vault) ListTags() (TagCatalog, error) {
	raw, _, _, tags, err := v.readTagRegistry()
	if err != nil {
		return TagCatalog{}, err
	}
	catalog := TagCatalog{Revision: Revision(raw), Tags: make([]TagUsage, len(tags))}
	slices.SortFunc(tags, func(a, b TagEntry) int { return strings.Compare(a.Name, b.Name) })
	index := make(map[string]int, len(tags))
	for i, tag := range tags {
		catalog.Tags[i].TagEntry = tag
		index[tag.Name] = i
	}
	skipped, err := v.scanTagReferences(func(_, _, field string, values []string) {
		seen := map[string]bool{}
		for _, value := range values {
			i, ok := index[value]
			if !ok || seen[value] {
				continue
			}
			seen[value] = true
			switch field {
			case "tags":
				catalog.Tags[i].Bookmarks++
			case "proposed_tags":
				catalog.Tags[i].Proposals++
			case "imported_tags":
				catalog.Tags[i].Inbox++
			}
		}
	})
	catalog.Skipped = len(skipped)
	return catalog, err
}

// PreviewTag reports changes but never publishes files.
func (v *Vault) PreviewTag(action, name, target string) (TagPreview, error) {
	result := TagPreview{
		Registry:      []TagRegistryChange{},
		References:    []TagReferenceChange{},
		Blocked:       []BulkFailure{},
		fileRevisions: map[string]string{},
	}
	if err := v.refuseInterruptedMoves(); err != nil {
		return result, err
	}
	raw, _, _, tags, err := v.readTagRegistry()
	if err != nil {
		return result, err
	}
	result.registryRevision = Revision(raw)
	i := tagIndex(tags, name)
	if i < 0 || name == target {
		return result, ErrTagConflict
	}
	source := tags[i]
	switch action {
	case "rename":
		if !validTagName(target) {
			return result, ErrTagInput
		}
		if tagNameTaken(tags, target) {
			return result, ErrTagConflict
		}
		renamed := source
		renamed.Name = target
		result.Registry = append(result.Registry, TagRegistryChange{Before: source, After: &renamed})
	case "merge":
		j := tagIndex(tags, target)
		if j < 0 {
			return result, ErrTagConflict
		}
		merged := tags[j]
		merged.Aliases = append([]string{}, merged.Aliases...)
		for _, alias := range append([]string{name}, source.Aliases...) {
			if !tagNameTaken([]TagEntry{merged}, alias) {
				merged.Aliases = append(merged.Aliases, alias)
			}
		}
		result.Registry = append(result.Registry, TagRegistryChange{Before: source}, TagRegistryChange{Before: tags[j], After: &merged})
	case "remove":
		target = ""
		result.Registry = append(result.Registry, TagRegistryChange{Before: source})
		for j, tag := range tags {
			if i != j && slices.Contains(tag.Aliases, name) {
				changed := tag
				changed.Aliases = slices.DeleteFunc(append([]string{}, tag.Aliases...), func(alias string) bool { return alias == name })
				result.Registry = append(result.Registry, TagRegistryChange{Before: tag, After: &changed})
			}
		}
	default:
		return result, ErrTagInput
	}
	result.SkippedPaths, err = v.scanTagReferences(func(path, rev, field string, values []string) {
		if !slices.Contains(values, name) {
			return
		}
		updated := make([]string, 0, len(values))
		hasTarget := false
		for _, value := range values {
			if value == name {
				if target == "" {
					continue
				}
				value = target
			}
			if value == target && target != "" {
				if hasTarget {
					continue
				}
				hasTarget = true
			}
			updated = append(updated, value)
		}
		result.fileRevisions[path] = rev
		result.References = append(result.References, TagReferenceChange{Path: path, Field: field, Before: values, After: updated})
	})
	if err != nil {
		return result, err
	}
	result.Skipped = len(result.SkippedPaths)
	paths, changes := result.changesByPath()
	for _, p := range paths {
		raw, err := v.ReadFile(p)
		if err != nil {
			return result, err
		}
		if Revision(raw) != result.fileRevisions[p] {
			return result, ErrTagStale
		}
		if _, err := applyTagFieldUpdates(raw, changes[p]); err != nil {
			result.Blocked = append(result.Blocked, BulkFailure{Path: p, Error: errRewrite.Error()})
		}
	}
	return result, nil
}

// changesByPath groups changes so each file is updated in one atomic move.
func (p TagPreview) changesByPath() ([]string, map[string][]TagReferenceChange) {
	byPath := map[string][]TagReferenceChange{}
	for _, ref := range p.References {
		byPath[ref.Path] = append(byPath[ref.Path], ref)
	}
	return slices.Sorted(maps.Keys(byPath)), byPath
}

// ApplyTag revalidates the tag registry and every affected file before applying a confirmed preview.
// It writes the registry last, and only after every file succeeds. The old tag stays registered
// after a failure or interruption, so the same change can be previewed and applied again.
// The caller must serialize vault writes.
func (v *Vault) ApplyTag(action, name, target string, preview TagPreview) (result TagApplyResult, err error) {
	result = TagApplyResult{UpdatedFiles: []string{}, Failures: []BulkFailure{}}
	current, err := v.PreviewTag(action, name, target)
	if err != nil {
		return result, err
	}
	if !tagPreviewsEqual(preview, current) {
		return result, ErrTagStale
	}
	if len(current.Blocked) > 0 {
		return result, ErrBulkBlocked
	}
	raw, doc, list, tags, err := v.readTagRegistry()
	if err != nil {
		return result, err
	}
	if raw == nil || Revision(raw) != preview.registryRevision {
		return result, ErrTagStale
	}
	if reviewUnsupportedYAML(doc) {
		return result, ErrTagRegistry
	}
	updatedRegistry, err := buildUpdatedTagRegistry(raw, doc, list, tags, action, name, target)
	if err != nil {
		return result, err
	}

	paths, changes := preview.changesByPath()
	defer func() {
		for _, p := range append(slices.Clone(paths), registryPath) {
			done := slices.Contains(result.UpdatedFiles, p) || p == registryPath && result.RegistryUpdated
			if !done && !slices.ContainsFunc(result.Failures, func(f BulkFailure) bool { return f.Path == p }) {
				result.Remaining = append(result.Remaining, p)
			}
		}
	}()
	for _, p := range paths {
		if err := v.moveFile(Bookmark{Path: p, Revision: preview.fileRevisions[p]}, p, func(raw []byte) ([]byte, error) {
			return applyTagFieldUpdates(raw, changes[p])
		}); err != nil {
			result.Failures = append(result.Failures, BulkFailure{Path: p, Error: err.Error()})
			if errors.Is(err, errOriginalRetained) {
				return result, nil
			}
			continue
		}
		result.UpdatedFiles = append(result.UpdatedFiles, p)
	}
	if len(result.Failures) > 0 {
		return result, nil
	}
	if err := v.moveFile(Bookmark{Path: registryPath, Revision: preview.registryRevision}, registryPath, func([]byte) ([]byte, error) {
		return updatedRegistry, nil
	}); err != nil {
		result.Failures = append(result.Failures, BulkFailure{Path: registryPath, Error: err.Error()})
		return result, nil
	}
	result.RegistryUpdated = true
	return result, nil
}

func tagPreviewsEqual(a, b TagPreview) bool {
	if a.registryRevision == "" || a.registryRevision != b.registryRevision || !slices.Equal(a.SkippedPaths, b.SkippedPaths) {
		return false
	}
	if len(a.Registry) != len(b.Registry) || len(a.References) != len(b.References) || len(a.fileRevisions) != len(b.fileRevisions) {
		return false
	}
	for i := range a.Registry {
		if !tagEntryEqual(a.Registry[i].Before, b.Registry[i].Before) {
			return false
		}
		if (a.Registry[i].After == nil) != (b.Registry[i].After == nil) {
			return false
		}
		if a.Registry[i].After != nil && !tagEntryEqual(*a.Registry[i].After, *b.Registry[i].After) {
			return false
		}
	}
	for i := range a.References {
		if a.References[i].Path != b.References[i].Path || a.References[i].Field != b.References[i].Field ||
			!slices.Equal(a.References[i].Before, b.References[i].Before) || !slices.Equal(a.References[i].After, b.References[i].After) {
			return false
		}
	}
	for k, v := range a.fileRevisions {
		if b.fileRevisions[k] != v {
			return false
		}
	}
	return true
}

func tagEntryEqual(a, b TagEntry) bool {
	return a.Name == b.Name && a.Description == b.Description && slices.Equal(a.Aliases, b.Aliases)
}

func buildUpdatedTagRegistry(raw []byte, doc, list *yaml.Node, tags []TagEntry, action, name, target string) ([]byte, error) {
	i := tagIndex(tags, name)
	if i < 0 {
		return nil, ErrTagConflict
	}
	switch action {
	case "rename":
		nameNode := yamlField(list.Content[i], "name")
		if nameNode == nil {
			return nil, ErrTagRegistry
		}
		// An unquoted number has a different YAML type.
		nameNode.Tag, nameNode.Value = "!!str", target
	case "merge":
		j := tagIndex(tags, target)
		if j < 0 {
			return nil, ErrTagConflict
		}
		merged := tags[j]
		merged.Aliases = append([]string{}, merged.Aliases...)
		var added []string
		for _, alias := range append([]string{name}, tags[i].Aliases...) {
			if !tagNameTaken([]TagEntry{merged}, alias) {
				merged.Aliases = append(merged.Aliases, alias)
				added = append(added, alias)
			}
		}
		destEntry := list.Content[j]
		aliasesNode := yamlField(destEntry, "aliases")
		if aliasesNode == nil {
			aliasesNode = &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
			destEntry.Content = append(destEntry.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "aliases"}, aliasesNode)
		} else if aliasesNode.Kind != yaml.SequenceNode {
			return nil, ErrTagRegistry
		}
		for _, alias := range added {
			var n yaml.Node
			if err := n.Encode(alias); err != nil {
				return nil, err
			}
			aliasesNode.Content = append(aliasesNode.Content, &n)
		}
		list.Content = append(list.Content[:i], list.Content[i+1:]...)
	case "remove":
		list.Content = append(list.Content[:i], list.Content[i+1:]...)
		for _, entry := range list.Content {
			aliasesNode := yamlField(entry, "aliases")
			if aliasesNode == nil || aliasesNode.Kind != yaml.SequenceNode {
				continue
			}
			kept := make([]*yaml.Node, 0, len(aliasesNode.Content))
			for _, item := range aliasesNode.Content {
				if item.Value != name {
					kept = append(kept, item)
				}
			}
			aliasesNode.Content = kept
		}
	default:
		return nil, ErrTagInput
	}
	var updated bytes.Buffer
	encoder := yaml.NewEncoder(&updated)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(doc), encoder.Close()); err != nil {
		return nil, err
	}
	data := updated.Bytes()
	if bytes.Contains(raw, []byte("\r\n")) && !bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) {
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	return data, nil
}

func applyTagFieldUpdates(raw []byte, changes []TagReferenceChange) ([]byte, error) {
	opening, header, closing, body, eol, ok := splitEditRecord(raw)
	if !ok {
		return nil, ErrMoveConflict
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || reviewUnsupportedYAML(&doc) {
		return nil, ErrMoveConflict
	}
	mapping := doc.Content[0]
	for _, change := range changes {
		var node yaml.Node
		if err := node.Encode(change.After); err != nil {
			return nil, err
		}
		found := false
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == change.Field {
				old := mapping.Content[i+1]
				if slices.ContainsFunc(old.Content, func(n *yaml.Node) bool { return n.HeadComment+n.LineComment+n.FootComment != "" }) {
					return nil, ErrMoveConflict
				}
				node.Style = old.Style
				node.HeadComment, node.LineComment, node.FootComment = old.HeadComment, old.LineComment, old.FootComment
				mapping.Content[i+1] = &node
				found = true
				break
			}
		}
		if !found {
			return nil, ErrMoveConflict
		}
	}
	encoded, err := marshalHeader(&doc)
	if err != nil {
		return nil, err
	}
	return []byte(opening + strings.ReplaceAll(string(encoded), "\n", eol) + closing + body), nil
}

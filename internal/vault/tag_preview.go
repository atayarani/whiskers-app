package vault

import (
	"bytes"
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
	Registry   []TagRegistryChange  `json:"registry"`
	References []TagReferenceChange `json:"references"`
	Skipped    int                  `json:"skipped"`
}

func (v *Vault) scanTagReferences(visit func(name, field string, values []string)) (int, error) {
	data, err := v.List()
	if err != nil {
		return 0, err
	}
	skipped := data.Totals["skipped"]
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
		if b.Revision != "" && b.Revision != Revision(raw) {
			return skipped, ErrTagStale
		}
		start := bytes.IndexByte(raw, '\n') + 1
		end := frontmatterEnd.FindIndex(raw[start:])
		if start == 0 || strings.TrimRight(string(raw[:start]), "\r\n") != "---" || end == nil {
			skipped++
			continue
		}
		header := string(raw[start : start+end[0]])
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(header), &doc); err != nil {
			fixed, ok := quoteLegacyTitle(header)
			if !ok || yaml.Unmarshal([]byte(fixed), &doc) != nil {
				skipped++
				continue
			}
		}
		if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			skipped++
			continue
		}
		// Decode lists independently of the browsing reader, which only uses inline tags.
		for _, field := range fields {
			var values []string
			if node := yamlField(doc.Content[0], field); node != nil && node.Decode(&values) == nil && len(values) > 0 {
				visit(b.Path, field, values)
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
	catalog.Skipped, err = v.scanTagReferences(func(_, field string, values []string) {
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
	return catalog, err
}

// PreviewTag reports changes but never publishes files.
func (v *Vault) PreviewTag(action, name, target string) (TagPreview, error) {
	result := TagPreview{Registry: []TagRegistryChange{}, References: []TagReferenceChange{}}
	_, _, _, tags, err := v.readTagRegistry()
	if err != nil {
		return result, err
	}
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
	result.Skipped, err = v.scanTagReferences(func(path, field string, values []string) {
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
		result.References = append(result.References, TagReferenceChange{Path: path, Field: field, Before: values, After: updated})
	})
	return result, err
}

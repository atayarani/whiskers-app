package vault

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

type RaindropVocabulary struct {
	Tags        []TagEntry `json:"tags"`
	Collections []string   `json:"collections"`
}

type RaindropMapping struct {
	Kind   string   `json:"kind"`
	Source []string `json:"source"`
	Action string   `json:"action"`
	Target string   `json:"target"`
	Detail string   `json:"detail"`
}

type RaindropPlan struct {
	Rows      []RaindropRow     `json:"rows"`
	Additions []RaindropMapping `json:"additions"`
}

type raindropKey struct{ kind, source string }

func (m RaindropMapping) key() raindropKey {
	return raindropKey{m.Kind, strings.Join(m.Source, "\x00")}
}

// RaindropMappings lists vocabulary from new rows only, in export order.
func RaindropMappings(rows []RaindropRow, vocab RaindropVocabulary) ([]RaindropMapping, error) {
	mappings := []RaindropMapping{}
	seen := map[raindropKey]bool{}
	add := func(kind string, source []string) error {
		m := RaindropMapping{Kind: kind, Source: source}
		key := m.key()
		if seen[key] {
			return nil
		}
		if len(mappings) >= 1000 || len(key.source) > 1024 {
			return errors.New("mapping supports up to 1,000 distinct names and paths of up to 1,024 bytes")
		}
		seen[key] = true
		if kind == "tag" {
			name := source[0]
			for _, tag := range vocab.Tags {
				if strings.EqualFold(tag.Name, name) {
					m.Target = tag.Name
					break
				}
			}
			if m.Target == "" {
				for _, tag := range vocab.Tags {
					if slices.ContainsFunc(tag.Aliases, func(alias string) bool { return strings.EqualFold(alias, name) }) {
						if m.Target != "" {
							m.Target = ""
							break
						}
						m.Target = tag.Name
					}
				}
			}
		} else {
			for _, name := range vocab.Collections {
				parts := strings.Split(name, "/")
				if slices.EqualFunc(parts, source, strings.EqualFold) {
					if m.Target != "" {
						m.Target = ""
						break
					}
					m.Target = name
				}
			}
		}
		if m.Target != "" {
			m.Action = "existing"
		}
		mappings = append(mappings, m)
		return nil
	}
	for _, row := range rows {
		if row.Status != "new" {
			continue
		}
		if len(row.Folders) > 0 {
			if err := add("collection", row.Folders); err != nil {
				return nil, err
			}
		}
		for _, tag := range row.Tags {
			if err := add("tag", []string{tag}); err != nil {
				return nil, err
			}
		}
	}
	return mappings, nil
}

// ApproveRaindropPlan resolves new rows and validates the explicitly selected additions.
// It does not change the registry, create collections, or queue bookmarks.
func ApproveRaindropPlan(rows []RaindropRow, vocab RaindropVocabulary, required, decisions []RaindropMapping) (RaindropPlan, error) {
	plan := RaindropPlan{Rows: []RaindropRow{}, Additions: []RaindropMapping{}}
	if len(decisions) != len(required) {
		return plan, errors.New("choose a mapping or skip each imported tag and folder, or reload the export if the vault changed")
	}
	available := make(map[raindropKey][]string, len(required))
	for _, m := range required {
		available[m.key()] = m.Source
	}
	resolved := make(map[raindropKey]string, len(required))
	additions := map[raindropKey]string{}
	for _, m := range decisions {
		key := m.key()
		if !slices.Equal(available[key], m.Source) || len(m.Source) == 0 {
			return plan, errors.New("the mapping has an unknown or repeated source")
		}
		delete(available, key)
		m.Target, m.Detail = strings.TrimSpace(m.Target), strings.TrimSpace(m.Detail)
		label := strings.Join(m.Source, " › ")
		switch m.Action {
		case "skip":
			continue
		case "existing":
			if m.Kind == "tag" && tagIndex(vocab.Tags, m.Target) < 0 || m.Kind == "collection" && !slices.Contains(vocab.Collections, m.Target) {
				return plan, fmt.Errorf("choose an existing target for %q", label)
			}
		case "new":
			if m.Kind == "tag" {
				if !validTagName(m.Target) || !validTagText(m.Detail, 512) {
					return plan, fmt.Errorf("%q: %w", label, ErrTagInput)
				}
				if tagNameTaken(vocab.Tags, m.Target) {
					return plan, fmt.Errorf("the new tag %q is already a name or alias", m.Target)
				}
			} else {
				parent, leaf := path.Split(m.Target)
				if !collectionLeaf.MatchString(leaf) || leaf == "outputs" || len(leaf) > 255 {
					return plan, fmt.Errorf("%q: %w", label, ErrCollectionName)
				}
				if parent != "" && !slices.Contains(vocab.Collections, strings.TrimSuffix(parent, "/")) {
					return plan, fmt.Errorf("choose an existing parent collection for %q", m.Target)
				}
				if len(m.Detail) > 512 || !validBoundary(m.Detail) {
					return plan, fmt.Errorf("%q: %w", label, ErrCollectionBoundary)
				}
				if slices.ContainsFunc(vocab.Collections, func(name string) bool { return strings.EqualFold(name, m.Target) }) {
					return plan, fmt.Errorf("the collection %q already exists", m.Target)
				}
			}
			addition := raindropKey{m.Kind, m.Target}
			if detail, exists := additions[addition]; exists {
				if detail != m.Detail {
					return plan, fmt.Errorf("conflicting descriptions or boundaries for %q", m.Target)
				}
			} else {
				additions[addition] = m.Detail
				plan.Additions = append(plan.Additions, m)
			}
		default:
			return plan, fmt.Errorf("choose a mapping or skip %q", label)
		}
		resolved[key] = m.Target
	}
	for _, row := range rows {
		if row.Status != "new" {
			continue
		}
		row.Collection = resolved[raindropKey{"collection", strings.Join(row.Folders, "\x00")}]
		tags := []string{}
		for _, tag := range row.Tags {
			if target := resolved[raindropKey{"tag", tag}]; target != "" && !slices.Contains(tags, target) {
				tags = append(tags, target)
			}
		}
		row.Tags = tags
		plan.Rows = append(plan.Rows, row)
	}
	return plan, nil
}

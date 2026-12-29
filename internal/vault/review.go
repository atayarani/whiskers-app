package vault

import (
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var ErrReviewDecision = errors.New("choose a valid review decision")

type ReviewCollectionProposal struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
}
type ReviewItem struct {
	Bookmark           Bookmark                  `json:"bookmark"`
	Enriched           string                    `json:"enriched"`
	Confidence         *float64                  `json:"confidence"`
	ProposedTags       []string                  `json:"proposed_tags"`
	ProposedCollection *ReviewCollectionProposal `json:"proposed_collection"`
}
type ReviewQueueResult struct {
	Items            []ReviewItem      `json:"items"`
	SkippedPaths     []string          `json:"skipped_paths"`
	RegisteredTags   map[string]string `json:"registered_tags"`
	RegistryRevision string            `json:"registry_revision"`
}

type ReviewDecision struct {
	Action           string   `json:"action"`
	Tags             []string `json:"tags"`
	Collection       string   `json:"collection"`
	RegistryRevision string   `json:"registry_revision"`
}

type reviewFields struct {
	Enriched           string                    `yaml:"enriched"`
	Confidence         *float64                  `yaml:"confidence"`
	ProposedTags       []string                  `yaml:"proposed_tags"`
	ProposedCollection *ReviewCollectionProposal `yaml:"proposed_collection"`
}

func reviewUnsupportedYAML(node *yaml.Node) bool {
	if node.Anchor != "" || node.Kind == yaml.AliasNode || node.Tag == "!!merge" {
		return true
	}
	for _, child := range node.Content {
		if reviewUnsupportedYAML(child) {
			return true
		}
	}
	return false
}

func reviewRecord(raw []byte) (*yaml.Node, reviewFields, error) {
	_, header, _, _, _, ok := splitEditRecord(raw)
	if !ok {
		return nil, reviewFields{}, ErrMoveConflict
	}
	var doc yaml.Node
	var fields reviewFields
	if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || reviewUnsupportedYAML(&doc) || doc.Decode(&fields) != nil {
		return nil, reviewFields{}, ErrMoveConflict
	}
	return &doc, fields, nil
}

func reviewTime(value string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t
		}
	}
	return time.Time{}
}

// reviewRegisteredTags excludes strings that identify more than one canonical tag.
func reviewRegisteredTags(registry []TagEntry) map[string]string {
	result := map[string]string{}
	ambiguous := map[string]bool{}
	for _, entry := range registry {
		for _, value := range append([]string{entry.Name}, entry.Aliases...) {
			if value == "" || ambiguous[value] {
				continue
			}
			if canonical, ok := result[value]; ok && canonical != entry.Name {
				delete(result, value)
				ambiguous[value] = true
			} else {
				result[value] = entry.Name
			}
		}
	}
	return result
}

// ReviewQueue returns filed review records, newest enriched first. A zero limit means no limit.
// SkippedPaths contains incompatible review records, including records without a safe revision.
func (v *Vault) ReviewQueue(collection string, limit int) (ReviewQueueResult, error) {
	if limit < 0 {
		return ReviewQueueResult{}, ErrReviewDecision
	}
	data, err := v.List()
	if err != nil {
		return ReviewQueueResult{}, err
	}
	registryRaw, _, _, registry, err := v.readTagRegistry()
	if err != nil {
		return ReviewQueueResult{}, err
	}
	result := ReviewQueueResult{Items: []ReviewItem{}, SkippedPaths: []string{}, RegisteredTags: reviewRegisteredTags(registry), RegistryRevision: Revision(registryRaw)}
	for _, b := range data.Bookmarks {
		if b.Kind != "filed" || !b.NeedsReview || !userCollection(data, b.Collection) || (collection != "" && !withinCollection(b.Collection, collection)) {
			continue
		}
		if b.Revision == "" {
			result.SkippedPaths = append(result.SkippedPaths, b.Path)
			continue
		}
		raw, err := v.ReadFile(b.Path)
		if err != nil {
			return ReviewQueueResult{}, err
		}
		if Revision(raw) != b.Revision {
			return ReviewQueueResult{}, ErrMoveConflict
		}
		_, f, err := reviewRecord(raw)
		if err != nil {
			result.SkippedPaths = append(result.SkippedPaths, b.Path)
			continue
		}
		if f.ProposedTags == nil {
			f.ProposedTags = []string{}
		}
		result.Items = append(result.Items, ReviewItem{b, f.Enriched, f.Confidence, f.ProposedTags, f.ProposedCollection})
	}
	slices.SortFunc(result.Items, func(a, b ReviewItem) int {
		at, bt := reviewTime(a.Enriched), reviewTime(b.Enriched)
		if !at.Equal(bt) {
			if at.After(bt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Bookmark.Path, b.Bookmark.Path)
	})
	slices.Sort(result.SkippedPaths)
	if limit > 0 && len(result.Items) > limit {
		result.Items = result.Items[:limit]
	}
	return result, nil
}

// Review applies a decision to a review record. The caller serializes vault writes.
func (v *Vault) Review(name, revision string, decision ReviewDecision) (string, error) {
	data, err := v.List()
	if err != nil {
		return "", err
	}
	b, err := filedTarget(data, name, revision)
	if err != nil {
		return "", err
	}
	if !b.NeedsReview || !userCollection(data, b.Collection) {
		return "", ErrMoveConflict
	}
	raw, err := v.ReadFile(name)
	if err != nil {
		return "", err
	}
	if Revision(raw) != revision {
		return "", ErrMoveConflict
	}
	doc, f, err := reviewRecord(raw)
	if err != nil {
		return "", err
	}
	if decision.Action == "skip" {
		if len(decision.Tags) != 0 || decision.Collection != "" {
			return "", ErrReviewDecision
		}
		return name, nil
	}
	if decision.Action != "accept-tags" && len(decision.Tags) != 0 || decision.Action != "place-collection" && decision.Collection != "" {
		return "", ErrReviewDecision
	}
	destination := name
	mapping := doc.Content[0]
	remove := func(key string) {
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
				return
			}
		}
	}
	set := func(key string, value any) error {
		var n yaml.Node
		if err := n.Encode(value); err != nil {
			return err
		}
		if key == "tags" {
			n.Style = yaml.FlowStyle
		}
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				old := mapping.Content[i+1]
				n.HeadComment, n.LineComment, n.FootComment = old.HeadComment, old.LineComment, old.FootComment
				mapping.Content[i+1] = &n
				return nil
			}
		}
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &n)
		return nil
	}
	switch decision.Action {
	case "accept-tags":
		if len(decision.Tags) == 0 || f.ProposedCollection != nil {
			return "", ErrReviewDecision
		}
		registryRaw, _, _, registry, err := v.readTagRegistry()
		if err != nil {
			return "", err
		}
		if decision.RegistryRevision != Revision(registryRaw) {
			return "", ErrTagStale
		}
		registered := reviewRegisteredTags(registry)
		tags := slices.Clone([]string(b.Tags))
		for _, tag := range decision.Tags {
			if !slices.Contains(f.ProposedTags, tag) {
				return "", ErrReviewDecision
			}
			canonical, ok := registered[tag]
			if !ok {
				return "", ErrReviewDecision
			}
			if !slices.Contains(tags, canonical) {
				tags = append(tags, canonical)
			}
		}
		if err := set("tags", tags); err != nil {
			return "", err
		}
		remove("proposed_tags")
		f.ProposedTags = nil
	case "reject-proposals":
		remove("proposed_tags")
		remove("proposed_collection")
		f.ProposedTags = nil
		f.ProposedCollection = nil
	case "place-collection":
		if _, err := v.collectionReadme(data, decision.Collection); err != nil {
			return "", err
		}
		destination = path.Join(decision.Collection, path.Base(name))
		remove("proposed_collection")
		f.ProposedCollection = nil
	case "confirm-placement":
		if len(f.ProposedTags) != 0 || f.ProposedCollection != nil {
			return "", ErrReviewDecision
		}
		remove("needs_review")
		remove("confidence")
	default:
		return "", ErrReviewDecision
	}
	if decision.Action != "confirm-placement" {
		if len(f.ProposedTags) > 0 || f.ProposedCollection != nil || f.Confidence != nil && *f.Confidence < 0.4 {
			if err := set("needs_review", true); err != nil {
				return "", err
			}
		} else {
			remove("needs_review")
			remove("confidence")
		}
	}
	encoded, err := marshalHeader(doc)
	if err != nil {
		return "", err
	}
	err = v.moveFile(b, destination, func(current []byte) ([]byte, error) {
		opening, _, closing, body, eol, ok := splitEditRecord(current)
		if !ok {
			return nil, ErrMoveConflict
		}
		if decision.Action == "accept-tags" {
			registryRaw, _, _, _, err := v.readTagRegistry()
			if err != nil {
				return nil, err
			}
			if decision.RegistryRevision != Revision(registryRaw) {
				return nil, ErrTagStale
			}
		}
		if destination != name {
			if _, err := v.collectionReadme(data, decision.Collection); err != nil {
				return nil, err
			}
		}
		return []byte(opening + strings.ReplaceAll(string(encoded), "\n", eol) + closing + body), nil
	})
	if err != nil {
		return "", err
	}
	return destination, nil
}

package vault

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

const MaxRaindropBatch = 32

var ErrRaindropBatch = errors.New("send 1 to 32 bookmarks or vocabulary additions per batch")

type RaindropQueueResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// QueueRaindropBatch applies one batch in input order. The caller must hold the vault writer lock.
func (v *Vault) QueueRaindropBatch(ctx context.Context, batch RaindropPlan) ([]RaindropQueueResult, error) {
	count := len(batch.Rows) + len(batch.Additions)
	if count == 0 || count > MaxRaindropBatch || len(batch.Rows) > 0 && len(batch.Additions) > 0 {
		return nil, ErrRaindropBatch
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := v.List()
	if err != nil {
		return nil, err
	}
	results := make([]RaindropQueueResult, 0, count)
	for _, addition := range batch.Additions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		status, err := v.addRaindropVocabulary(&data, addition)
		results = append(results, queueResult(status, err))
	}
	if len(batch.Rows) == 0 {
		return results, nil
	}

	seen := make(map[string]bool, len(data.Bookmarks))
	for _, bookmark := range data.Bookmarks {
		seen[pageKey(bookmark.URL)] = true
	}
	options, optionsErr := v.filingOptions(data.Collections)
	for _, row := range batch.Rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row.URL = strings.TrimSpace(row.URL)
		status, err := v.queueRaindropRow(row, seen, options, optionsErr)
		if status == "saved" {
			seen[pageKey(row.URL)] = true
		}
		results = append(results, queueResult(status, err))
	}
	return results, nil
}

func queueResult(status string, err error) RaindropQueueResult {
	if err != nil {
		return RaindropQueueResult{Status: "failed", Error: err.Error()}
	}
	return RaindropQueueResult{Status: status}
}

func (v *Vault) queueRaindropRow(row RaindropRow, seen map[string]bool, options FilingOptions, optionsErr error) (string, error) {
	if row.Status != "new" {
		return "", errors.New("queue only approved new bookmarks")
	}
	if !validCaptureURL(row.URL) {
		return "", ErrInvalidCaptureURL
	}
	if seen[pageKey(row.URL)] {
		return "duplicate", nil
	}
	if optionsErr != nil && (row.Collection != "" || len(row.Tags) > 0) {
		return "", optionsErr
	}
	tags, err := captureTags(row.Collection, row.Tags, options)
	if err != nil {
		return "", err
	}
	captured := time.Now()
	if row.Captured != "" {
		captured, err = time.Parse(time.RFC3339, row.Captured)
		if err != nil || captured.Year() < 1970 {
			return "", errors.New("invalid capture date")
		}
	}
	result, err := v.writeCapture(CaptureInput{
		URL: row.URL, Title: strings.Join(strings.Fields(row.Title), " "), Collection: row.Collection, Tags: tags,
	}, "import", captured)
	return result.Status, err
}

func (v *Vault) addRaindropVocabulary(data *Snapshot, m RaindropMapping) (string, error) {
	m.Target, m.Detail = strings.TrimSpace(m.Target), strings.TrimSpace(m.Detail)
	if m.Action != "new" {
		return "", errors.New("apply only approved vocabulary additions")
	}
	switch m.Kind {
	case "tag":
		if !validTagName(m.Target) || !validTagText(m.Detail, 512) {
			return "", ErrTagInput
		}
		raw, _, _, tags, err := v.readTagRegistry()
		if err != nil {
			return "", err
		}
		if i := tagIndex(tags, m.Target); i >= 0 && tags[i].Description == m.Detail {
			return "duplicate", nil
		}
		if err := v.AddTag("create", m.Target, m.Detail, Revision(raw)); err != nil {
			return "", err
		}
	case "collection":
		parent, leaf := path.Split(m.Target)
		if !collectionLeaf.MatchString(leaf) || leaf == "outputs" || len(leaf) > 255 {
			return "", ErrCollectionName
		}
		if len(m.Detail) > 512 || !validBoundary(m.Detail) {
			return "", ErrCollectionBoundary
		}
		if userCollection(*data, m.Target) {
			raw, err := v.collectionReadme(*data, m.Target)
			if err != nil {
				return "", err
			}
			if _, _, boundary := filingBoundary(string(raw)); boundary == m.Detail {
				return "duplicate", nil
			}
			return "", errors.New("an existing collection has a different filing boundary")
		}
		if slices.ContainsFunc(data.Collections, func(c Collection) bool { return strings.EqualFold(c.Name, m.Target) }) {
			return "", fs.ErrExist
		}
		parent = strings.TrimSuffix(parent, "/")
		if parent == "" {
			if m.Target != leaf {
				return "", ErrCollectionName
			}
			parent = "."
		} else if !userCollection(*data, parent) {
			return "", ErrFilingOptions
		}
		if _, err := v.CreateCollection(parent, leaf, m.Detail); err != nil {
			return "", err
		}
		data.Collections = append(data.Collections, Collection{Name: m.Target, Kind: "user"})
	default:
		return "", errors.New("unknown vocabulary type")
	}
	return "saved", nil
}

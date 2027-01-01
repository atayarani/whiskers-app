package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/atayarani/whiskers/internal/vault"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// OpenLink opens a saved address in the default browser. Only web addresses are opened, because a
// vault record can hold any text.
func (v *BookmarkView) OpenLink(address string) error {
	if !webAddress(address) {
		return errors.New("only http and https addresses can be opened")
	}
	return application.Get().Browser.OpenURL(address)
}

func webAddress(address string) bool {
	link, err := url.Parse(address)
	return err == nil && (link.Scheme == "http" || link.Scheme == "https") && link.Hostname() != "" && link.User == nil
}

type FilingSuggestion struct {
	TagSuggestions        []vault.RankedSuggestion `json:"tag_suggestions"`
	CollectionSuggestions []vault.RankedSuggestion `json:"collection_suggestions"`
	Collections           []string                 `json:"collections"`
	Tags                  []string                 `json:"tags"`
	Reason                string                   `json:"reason"`
}

// SuggestFiling suggests where an inbox capture belongs from its title and address alone. It does not
// fetch the page.
func (v *BookmarkView) SuggestFiling(ctx context.Context, path string) (FilingSuggestion, error) {
	suggestion := FilingSuggestion{Collections: []string{}, Tags: []string{}, TagSuggestions: []vault.RankedSuggestion{}, CollectionSuggestions: []vault.RankedSuggestion{}}
	if !v.CanFileCapture() {
		return suggestion, nil
	}
	raw, err := v.desktopRequest(ctx, http.MethodGet, "enrich?"+url.Values{"vault": {v.vault()}, "failed": {"false"}}.Encode(), nil)
	if err != nil {
		return suggestion, err
	}
	var queue vault.EnrichQueue
	if err := json.Unmarshal(raw, &queue); err != nil {
		return suggestion, err
	}
	i := slices.IndexFunc(queue.Items, func(item vault.EnrichQueueItem) bool { return item.Path == path })
	if i < 0 {
		return suggestion, nil
	}
	item := queue.Items[i]
	meta := vault.ParsePageMetadata(item.URL, "", "text/html", item.Title, nil, false)
	result := vault.ClassifyCapture(vault.ClassifyInput{
		Meta: meta, ImportedCollection: item.ImportedCollection, ImportedTags: item.ImportedTags,
	}, queue.Vocab)
	if result.Collection != "" {
		suggestion.Collections = append(suggestion.Collections, result.Collection)
		suggestion.Reason = result.Evidence
	}
	suggestion.Collections = append(suggestion.Collections, result.Candidates...)
	suggestion.Tags = append(suggestion.Tags, result.Tags...)
	suggestion.TagSuggestions = append(suggestion.TagSuggestions, result.TagSuggestions...)
	suggestion.CollectionSuggestions = append(suggestion.CollectionSuggestions, result.CollectionSuggestions...)
	return suggestion, nil
}

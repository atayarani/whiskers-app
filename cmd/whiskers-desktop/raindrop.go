package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *BookmarkView) PreviewRaindrop(ctx context.Context, source string) ([]vault.RaindropRow, error) {
	rows, _, err := v.previewRaindrop(ctx, source)
	return rows, err
}

func (v *BookmarkView) previewRaindrop(ctx context.Context, source string) ([]vault.RaindropRow, []vault.Collection, error) {
	if len(source) > vault.MaxRaindropBytes {
		return nil, nil, errors.New("the export exceeds 8 MiB")
	}
	data, err := v.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	if data == nil {
		return nil, nil, errors.New("choose a vault before you preview an export")
	}
	var snapshot struct {
		Bookmarks   []vault.Bookmark
		Collections []vault.Collection
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, nil, err
	}
	rows, err := vault.PreviewRaindrop(source, snapshot.Bookmarks)
	return rows, snapshot.Collections, err
}

type raindropMappingPreview struct {
	Rows         []vault.RaindropRow      `json:"rows"`
	Vocabulary   vault.RaindropVocabulary `json:"vocabulary"`
	Mappings     []vault.RaindropMapping  `json:"mappings"`
	MappingError string                   `json:"mappingError,omitempty"`
}

func (v *BookmarkView) PrepareRaindropMapping(ctx context.Context, source string) (raindropMappingPreview, error) {
	var preview raindropMappingPreview
	if !v.CanFileCapture() {
		return preview, errors.New("import mapping requires a managed companion")
	}
	rows, collections, err := v.previewRaindrop(ctx, source)
	if err != nil {
		return preview, err
	}
	preview.Rows = rows
	data, err := v.ListTags(ctx)
	if err != nil {
		preview.MappingError = err.Error()
		return preview, nil
	}
	var tags struct{ Tags []vault.TagEntry }
	if err := json.Unmarshal(data, &tags); err != nil {
		return preview, err
	}
	vocab := vault.RaindropVocabulary{Tags: tags.Tags, Collections: []string{}}
	for _, collection := range collections {
		if collection.Kind == "user" {
			vocab.Collections = append(vocab.Collections, collection.Name)
		}
	}
	preview.Vocabulary = vocab
	preview.Mappings, err = vault.RaindropMappings(rows, vocab)
	if err != nil {
		preview.MappingError = err.Error()
	}
	return preview, nil
}

func (v *BookmarkView) ApproveRaindropMapping(ctx context.Context, source string, decisions []vault.RaindropMapping) (vault.RaindropPlan, error) {
	preview, err := v.PrepareRaindropMapping(ctx, source)
	if err != nil {
		return vault.RaindropPlan{}, err
	}
	if preview.MappingError != "" {
		return vault.RaindropPlan{}, errors.New(preview.MappingError)
	}
	return vault.ApproveRaindropPlan(preview.Rows, preview.Vocabulary, preview.Mappings, decisions)
}

// QueueRaindropBatch queues part of an import. Calls with the same undoID are undone together.
func (v *BookmarkView) QueueRaindropBatch(ctx context.Context, batch vault.RaindropPlan, undoID string) (json.RawMessage, error) {
	return v.sendDesktop(ctx, v.client, http.MethodPost, "raindrop", struct {
		Vault string `json:"vault"`
		vault.RaindropPlan
	}{v.vault(), batch}, undoID)
}

package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/atayarani/whiskers/internal/vault"
)

func (v *BookmarkView) PreviewRaindrop(ctx context.Context, source string) ([]vault.RaindropRow, error) {
	if len(source) > vault.MaxRaindropBytes {
		return nil, errors.New("the export exceeds 8 MiB")
	}
	data, err := v.List(ctx)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, errors.New("choose a vault before you preview an export")
	}
	var snapshot struct{ Bookmarks []vault.Bookmark }
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, err
	}
	return vault.PreviewRaindrop(source, snapshot.Bookmarks)
}

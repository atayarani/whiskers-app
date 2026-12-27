package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

func bookmarkLinkDigest(scheme, raw string) string {
	digest, ok := strings.CutPrefix(raw, scheme+"://bookmark/")
	if !ok || len(digest) != sha256.Size*2 {
		return ""
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return ""
	}
	return strings.ToLower(digest)
}

type bookmarkLoad struct {
	Snapshot   json.RawMessage `json:"snapshot"`
	LinkedPath *string         `json:"linkedPath,omitempty"`
}

// Load reads the current vault and consumes a pending desktop link after a successful read.
func (v *BookmarkView) Load(ctx context.Context) (bookmarkLoad, error) {
	digest := v.bookmarkLink.Load()
	data, err := v.List(ctx)
	result := bookmarkLoad{Snapshot: data}
	if err != nil || digest == nil {
		return result, err
	}
	var snapshot struct {
		Bookmarks []struct{ URL, Path string }
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return result, err
	}
	if !v.bookmarkLink.CompareAndSwap(digest, nil) {
		return result, nil
	}
	path := ""
	for _, bookmark := range snapshot.Bookmarks {
		sum := sha256.Sum256([]byte(bookmark.URL))
		if hex.EncodeToString(sum[:]) == *digest {
			path = bookmark.Path
			break
		}
	}
	result.LinkedPath = &path
	return result, nil
}

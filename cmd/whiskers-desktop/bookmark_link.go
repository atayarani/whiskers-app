package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/atayarani/whiskers/internal/vault"
)

// linkScheme keeps the links of test vaults and live vaults apart.
func (v *BookmarkView) linkScheme() string {
	if v.session().test {
		return "whiskers-test"
	}
	return "whiskers"
}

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
		Bookmarks []struct{ URL, Path, Kind string }
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return result, err
	}
	if !v.bookmarkLink.CompareAndSwap(digest, nil) {
		return result, nil
	}
	// Chrome sends a digest of the tab's address, which can differ from the saved one by a final
	// slash or the case of the host.
	// Prefer the exact address, and prefer any other record to one in Trash.
	path, best := "", 0
	for _, bookmark := range snapshot.Bookmarks {
		rank := 0
		if addressDigest(bookmark.URL) == *digest {
			rank = 2
		} else if slices.ContainsFunc(vault.PageAddresses(bookmark.URL), func(address string) bool { return addressDigest(address) == *digest }) {
			rank = 1
		} else {
			continue
		}
		if bookmark.Kind != "trash" {
			rank += 2
		}
		if rank > best {
			path, best = bookmark.Path, rank
		}
	}
	result.LinkedPath = &path
	return result, nil
}

func addressDigest(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:])
}

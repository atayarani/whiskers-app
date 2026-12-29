package vault

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	ErrDuplicateURL      = errors.New("this URL is already in the vault")
	ErrEditTags          = errors.New("new tags must be registered in the vault")
	ErrDescriptionMarker = errors.New("the description cannot contain the private notes marker")
)

type EditableBookmark struct {
	Title         string   `json:"title"`
	URL           string   `json:"url"`
	Description   string   `json:"description"`
	Tags          []string `json:"tags"`
	Notes         string   `json:"notes"`
	AvailableTags []string `json:"available_tags"`
}

type BookmarkChanges struct {
	Title       *string   `json:"title"`
	URL         *string   `json:"url"`
	Description *string   `json:"description"`
	Tags        *[]string `json:"tags"`
	Notes       *string   `json:"notes"`
}

func filedTarget(data Snapshot, name, revision string) (Bookmark, error) {
	i := slices.IndexFunc(data.Bookmarks, func(b Bookmark) bool { return b.Path == name })
	if i < 0 {
		return Bookmark{}, ErrMoveConflict
	}
	b := data.Bookmarks[i]
	if b.Kind != "filed" || b.Revision == "" || b.Revision != revision || b.TrashedFrom != "" || b.TrashedAt != "" {
		return Bookmark{}, ErrMoveConflict
	}
	return b, nil
}

// PreviewEdit returns private notes. Only an authorized desktop caller can request it.
func (v *Vault) PreviewEdit(name, revision string) (EditableBookmark, error) {
	data, err := v.List()
	if err != nil {
		return EditableBookmark{}, err
	}
	b, err := filedTarget(data, name, revision)
	if err != nil {
		return EditableBookmark{}, err
	}
	raw, err := v.ReadFile(b.Path)
	if err != nil {
		return EditableBookmark{}, err
	}
	if Revision(raw) != b.Revision {
		return EditableBookmark{}, ErrMoveConflict
	}
	options, err := v.filingOptions(data.Collections)
	if err != nil {
		return EditableBookmark{}, err
	}
	_, _, _, body, _, ok := splitEditRecord(raw)
	if !ok {
		return EditableBookmark{}, ErrMoveConflict
	}
	_, notes, _ := strings.Cut(body, notesMarker)
	return EditableBookmark{
		Title: b.Title, URL: b.URL, Description: b.Blurb, Tags: b.Tags,
		Notes: newlineLF(stripLineBreak(notes)), AvailableTags: options.Tags,
	}, nil
}

// Edit applies changes to a filed bookmark at its existing path. The caller serializes writes.
func (v *Vault) Edit(name, revision string, changes BookmarkChanges) error {
	data, err := v.List()
	if err != nil {
		return err
	}
	b, err := filedTarget(data, name, revision)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if changes.Title != nil && *changes.Title != b.Title {
		fields["title"] = strings.Join(strings.Fields(*changes.Title), " ")
	}
	if changes.URL != nil && strings.TrimSpace(*changes.URL) != b.URL {
		link := strings.TrimSpace(*changes.URL)
		if !validCaptureURL(link) {
			return ErrInvalidCaptureURL
		}
		// Within one page, only an identical address outside Trash is a conflict.
		samePage := pageKey(link) == pageKey(b.URL)
		if slices.ContainsFunc(data.Bookmarks, func(other Bookmark) bool {
			return other.Path != b.Path && pageKey(other.URL) == pageKey(link) && (!samePage || other.Kind != "trash" && other.URL == link)
		}) {
			return ErrDuplicateURL
		}
		fields["url"] = link
	}
	if changes.Tags != nil && !slices.Equal(*changes.Tags, b.Tags) {
		options, err := v.filingOptions(data.Collections)
		if err != nil {
			return err
		}
		tags := []string{}
		for _, tag := range *changes.Tags {
			if !slices.Contains(b.Tags, tag) && !slices.Contains(options.Tags, tag) {
				return ErrEditTags
			}
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		fields["tags"] = tags
	}
	if changes.Description != nil && newlineLF(*changes.Description) != newlineLF(b.Blurb) {
		if strings.Contains(*changes.Description, notesMarker) {
			return ErrDescriptionMarker
		}
		// Clear the legacy frontmatter fallback when the description is empty.
		fields["blurb"] = ""
	} else {
		changes.Description = nil
	}
	return v.moveFile(b, b.Path, func(raw []byte) ([]byte, error) {
		return editRecord(raw, fields, changes.Description, changes.Notes)
	})
}

func newlineLF(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func stripLineBreak(s string) string {
	return strings.TrimPrefix(strings.TrimPrefix(s, "\r"), "\n")
}

var escapedRune = regexp.MustCompile(`\\\\|\\U[0-9A-F]{8}`)

// marshalHeader encodes frontmatter. yaml.v3 always writes an emoji as an escape, such as
// "\U0001F331". This restores the emoji when the result still reads as the same document.
func marshalHeader(fields any) ([]byte, error) {
	encoded, err := yaml.Marshal(fields)
	if err != nil || !bytes.Contains(encoded, []byte(`\U`)) {
		return encoded, err
	}
	readable := escapedRune.ReplaceAllFunc(encoded, func(match []byte) []byte {
		code, err := strconv.ParseUint(string(match[2:]), 16, 32)
		if err != nil {
			return match // an escaped backslash
		}
		return []byte(string(rune(code)))
	})
	var check yaml.Node
	if yaml.Unmarshal(readable, &check) != nil {
		return encoded, nil
	}
	if again, err := yaml.Marshal(&check); err != nil || !bytes.Equal(again, encoded) {
		return encoded, nil
	}
	return readable, nil
}

func splitEditRecord(raw []byte) (opening, header, closing, body, eol string, ok bool) {
	start := bytes.IndexByte(raw, '\n') + 1
	if start == 0 || strings.TrimSuffix(string(raw[:start-1]), "\r") != "---" {
		return "", "", "", "", "", false
	}
	end := frontmatterEnd.FindIndex(raw[start:])
	if end == nil {
		return "", "", "", "", "", false
	}
	eol = "\n"
	if raw[start-2] == '\r' {
		eol = "\r\n"
	}
	body = stripLineBreak(string(raw[start+end[1]:]))
	return string(raw[:start]), string(raw[start : start+end[0]]), string(raw[start+end[0] : len(raw)-len(body)]), body, eol, true
}

func editRecord(raw []byte, fields map[string]any, description, notes *string) ([]byte, error) {
	opening, header, closing, body, eol, ok := splitEditRecord(raw)
	if !ok {
		return nil, ErrMoveConflict
	}
	if len(fields) != 0 {
		var doc yaml.Node
		if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
			return nil, ErrMoveConflict
		}
		mapping := doc.Content[0]
		changed := false
		// Keep key order, comments, and unknown fields in the YAML document.
		for _, key := range []string{"title", "url", "tags", "blurb", "status", "broken_at"} {
			value, present := fields[key]
			if !present {
				continue
			}
			var node yaml.Node
			if err := node.Encode(value); err != nil {
				return nil, err
			}
			if key == "tags" {
				node.Style = yaml.FlowStyle
			}
			found := false
			for i := 0; i < len(mapping.Content); i += 2 {
				if mapping.Content[i].Value != key {
					continue
				}
				old := mapping.Content[i+1]
				if old.Anchor != "" {
					return nil, ErrMoveConflict
				}
				node.HeadComment, node.LineComment, node.FootComment = old.HeadComment, old.LineComment, old.FootComment
				mapping.Content[i+1] = &node
				changed, found = true, true
				break
			}
			if !found && (key != "blurb" || slices.ContainsFunc(mapping.Content, func(n *yaml.Node) bool { return n.Tag == "!!merge" })) {
				mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &node)
				changed = true
			}
		}
		if changed {
			encoded, err := marshalHeader(&doc)
			if err != nil {
				return nil, err
			}
			header = strings.ReplaceAll(string(encoded), "\n", eol)
		}
	}
	managed, private, marked := strings.Cut(body, notesMarker)
	if description != nil {
		managed = strings.TrimSpace(newlineLF(*description))
		if managed != "" {
			managed = eol + strings.ReplaceAll(managed, "\n", eol) + eol + eol
		}
	}
	if notes != nil && newlineLF(*notes) != newlineLF(stripLineBreak(private)) {
		if !marked && managed != "" && !strings.HasSuffix(managed, "\n") {
			managed += eol
		}
		marked = true
		private = eol + strings.ReplaceAll(newlineLF(*notes), "\n", eol)
	}
	if marked {
		managed += notesMarker + private
	}
	if managed != "" && !strings.HasSuffix(closing, "\n") {
		closing = "---" + eol
	}
	return []byte(opening + header + closing + managed), nil
}

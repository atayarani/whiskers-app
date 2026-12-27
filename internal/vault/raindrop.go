package vault

import (
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	MaxRaindropBytes = 8 << 20
	maxRaindropRows  = 10_000
)

type RaindropRow struct {
	URL        string   `json:"url"`
	Title      string   `json:"title"`
	Collection string   `json:"collection"`
	Tags       []string `json:"tags,omitempty"`
	Captured   string   `json:"captured,omitempty"`
	Status     string   `json:"status"`
	Reason     string   `json:"reason,omitempty"`
}

// PreviewRaindrop reads the Netscape bookmark format without fetching pages or writing files.
func PreviewRaindrop(source string, existing []Bookmark) ([]RaindropRow, error) {
	if len(source) > MaxRaindropBytes {
		return nil, errors.New("the export exceeds 8 MiB")
	}
	if !utf8.ValidString(source) {
		return nil, errors.New("the export must use UTF-8")
	}
	seen := make(map[string]bool, len(existing))
	for _, bookmark := range existing {
		seen[bookmark.URL] = true
	}
	rows := []RaindropRow{}
	var folders []string
	var heading, title strings.Builder
	var row *RaindropRow
	var pending string
	var inHeading, format, list bool
	finish := func() {
		if row != nil {
			row.Title = strings.Join(strings.Fields(title.String()), " ")
			row = nil
			title.Reset()
		}
		if inHeading {
			pending = strings.Join(strings.Fields(heading.String()), " ")
			inHeading = false
			heading.Reset()
		}
	}
	tokens := html.NewTokenizer(strings.NewReader(source))
	for {
		typ := tokens.Next()
		switch typ {
		case html.ErrorToken:
			if err := tokens.Err(); err != io.EOF {
				return nil, err
			}
			finish()
			if !format || !list {
				return nil, errors.New("choose a Raindrop HTML export in Netscape bookmark format")
			}
			return rows, nil
		case html.DoctypeToken:
			format = format || strings.EqualFold(strings.TrimSpace(string(tokens.Text())), "netscape-bookmark-file-1")
		case html.TextToken:
			if row != nil {
				title.Write(tokens.Text())
			} else if inHeading {
				heading.Write(tokens.Text())
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "dl":
				finish()
				list = true
				name := pending
				if name == "" && len(folders) > 0 {
					name = folders[len(folders)-1]
				}
				folders = append(folders, name)
				pending = ""
			case "dt", "dd":
				finish()
			case "h3":
				finish()
				pending = ""
				inHeading = len(folders) > 0
			case "a":
				finish()
				pending = ""
				if len(folders) == 0 {
					continue
				}
				if len(rows) == maxRaindropRows {
					return nil, errors.New("the export exceeds 10,000 entries")
				}
				next := RaindropRow{Collection: folders[len(folders)-1]}
				for key, value, more := tokens.TagAttr(); len(key) != 0; key, value, more = tokens.TagAttr() {
					switch string(key) {
					case "href":
						next.URL = string(value)
					case "tags":
						for tag := range strings.SplitSeq(string(value), ",") {
							if tag = strings.TrimSpace(tag); tag != "" {
								next.Tags = append(next.Tags, tag)
							}
						}
					case "add_date":
						if seconds, err := strconv.ParseInt(string(value), 10, 64); err == nil && seconds >= 0 && seconds <= 253402300799 {
							next.Captured = time.Unix(seconds, 0).UTC().Format(time.RFC3339)
						}
					}
					if !more {
						break
					}
				}
				next.Status, next.Reason = raindropStatus(next.URL, seen)
				rows = append(rows, next)
				row = &rows[len(rows)-1]
				if typ == html.SelfClosingTagToken {
					finish()
				}
			}
		case html.EndTagToken:
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "a", "h3", "dt":
				finish()
			case "dl":
				finish()
				pending = ""
				if len(folders) > 0 {
					folders = folders[:len(folders)-1]
				}
			}
		}
	}
}

func raindropStatus(raw string, seen map[string]bool) (string, string) {
	if strings.TrimSpace(raw) == "" {
		return "skipped", "No URL"
	}
	if link, err := url.Parse(raw); err == nil && link.IsAbs() && link.Scheme != "http" && link.Scheme != "https" {
		return "skipped", "Not an HTTP or HTTPS URL"
	}
	if !validCaptureURL(raw) {
		return "invalid", "Invalid HTTP or HTTPS URL"
	}
	status, present := seen[raw]
	if present {
		if status {
			return "duplicate", "Already in the vault"
		}
		return "duplicate", "Earlier in this export"
	}
	seen[raw] = false
	return "new", ""
}

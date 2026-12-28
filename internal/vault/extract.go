package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	maxExtractBodyBytes = 1 << 20
	maxExtractExcerpt   = 4096
	maxJSONLDBytes      = 64 << 10
	maxExtractWorkers   = 4
	extractUserAgent    = "Whiskers/1.0"
)

type OpenGraph struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	SiteName    string `json:"site_name,omitempty"`
	Type        string `json:"type,omitempty"`
	Image       string `json:"image,omitempty"`
	URL         string `json:"url,omitempty"`
}

type PageMetadata struct {
	URL           string    `json:"url"`
	FinalURL      string    `json:"final_url,omitempty"`
	CanonicalURL  string    `json:"canonical_url,omitempty"`
	FetchStatus   int       `json:"fetch_status,omitempty"`
	Outcome       string    `json:"outcome"`
	Error         string    `json:"error,omitempty"`
	ContentType   string    `json:"content_type,omitempty"`
	BodyTruncated bool      `json:"body_truncated,omitempty"`
	PageTitle     string    `json:"page_title,omitempty"`
	MetaDesc      string    `json:"meta_description,omitempty"`
	Keywords      []string  `json:"keywords,omitempty"`
	OG            OpenGraph `json:"og,omitempty"`
	Author        string    `json:"author,omitempty"`
	Published     string    `json:"published,omitempty"`
	BodyExcerpt   string    `json:"body_excerpt,omitempty"`
	Title         string    `json:"title"`
	TitleSource   string    `json:"title_source"`
	Description   string    `json:"description,omitempty"`
	DescSource    string    `json:"description_source,omitempty"`
}

type ExtractTarget struct {
	URL          string
	CaptureTitle string
}

// FetchPageMetadata fetches one public web page under the link-check network safety rules.
// The original saved URL is always preserved in PageMetadata.URL.
func FetchPageMetadata(ctx context.Context, savedURL, captureTitle string) (PageMetadata, error) {
	client := linkClient()
	defer client.CloseIdleConnections()
	return fetchPageMetadata(ctx, client, savedURL, captureTitle)
}

// FetchPageMetadataBatch fetches pages with bounded concurrency under the link-check network safety rules.
func FetchPageMetadataBatch(ctx context.Context, targets []ExtractTarget) ([]PageMetadata, error) {
	client := linkClient()
	defer client.CloseIdleConnections()
	return fetchPageMetadataBatch(ctx, client, targets)
}

func fetchPageMetadataBatch(ctx context.Context, client *http.Client, targets []ExtractTarget) ([]PageMetadata, error) {
	results := make([]PageMetadata, len(targets))
	if len(targets) == 0 {
		return results, ctx.Err()
	}
	var wg sync.WaitGroup
	for worker := range min(maxExtractWorkers, len(targets)) {
		wg.Go(func() {
			for i := worker; i < len(targets) && ctx.Err() == nil; i += maxExtractWorkers {
				meta, err := fetchPageMetadata(ctx, client, targets[i].URL, targets[i].CaptureTitle)
				if err != nil {
					return
				}
				results[i] = meta
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func fetchPageMetadata(ctx context.Context, client *http.Client, savedURL, captureTitle string) (PageMetadata, error) {
	if err := ctx.Err(); err != nil {
		return PageMetadata{}, err
	}
	cleanCapture := cleanSingleLine(captureTitle, 300)
	fallback := PageMetadata{
		URL:         savedURL,
		Title:       cleanCapture,
		TitleSource: "capture",
	}
	if fallback.Title == "" {
		fallback.Title = fallbackTitleFromURL(savedURL)
		fallback.TitleSource = "url"
	}

	link, err := url.Parse(savedURL)
	if err != nil || !eligibleLink(link) {
		fallback.Outcome = "failed"
		fallback.Error = "URL is skipped by network safety policy"
		return fallback, nil
	}
	requestURL := *link
	requestURL.Fragment, requestURL.RawFragment = "", ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		fallback.Outcome = "failed"
		fallback.Error = "could not create HTTP request"
		return fallback, nil
	}
	req.Header.Set("User-Agent", extractUserAgent)
	req.Header.Set("Accept", "text/html, application/xhtml+xml;q=0.9, */*;q=0.1")

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return PageMetadata{}, ctx.Err()
		}
		fallback.Outcome = "failed"
		if errors.Is(err, errNonPublicLink) {
			fallback.Error = "destination blocked by network safety policy"
		} else {
			fallback.Error = cleanSingleLine(err.Error(), 240)
		}
		return fallback, nil
	}
	defer resp.Body.Close()

	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		final := *resp.Request.URL
		final.Fragment, final.RawFragment = "", ""
		if final.String() != requestURL.String() {
			finalURL = final.String()
		}
	}
	contentType := resp.Header.Get("Content-Type")
	code := resp.StatusCode

	if code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusTooManyRequests {
		fallback.FetchStatus = code
		fallback.FinalURL = finalURL
		fallback.ContentType = contentType
		if cleanCapture != "" {
			fallback.Outcome = "blocked"
			fallback.Error = fmt.Sprintf("HTTP %d (access restricted; using capture title fallback)", code)
		} else {
			fallback.Outcome = "failed"
			fallback.Error = fmt.Sprintf("HTTP %d (access restricted)", code)
		}
		return fallback, nil
	}
	if code < 200 || code >= 300 {
		fallback.FetchStatus = code
		fallback.FinalURL = finalURL
		fallback.ContentType = contentType
		fallback.Outcome = "failed"
		fallback.Error = fmt.Sprintf("HTTP %d", code)
		return fallback, nil
	}

	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType != "" && mediaType != "text/html" && mediaType != "application/xhtml+xml" {
		meta := ParsePageMetadata(savedURL, finalURL, contentType, captureTitle, nil, false)
		meta.FetchStatus = code
		return meta, nil
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxExtractBodyBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return PageMetadata{}, ctx.Err()
		}
		fallback.FetchStatus = code
		fallback.FinalURL = finalURL
		fallback.ContentType = contentType
		fallback.Outcome = "failed"
		fallback.Error = "could not read response body"
		return fallback, nil
	}
	truncated := len(raw) > maxExtractBodyBytes
	if truncated {
		raw = raw[:maxExtractBodyBytes]
	}

	meta := ParsePageMetadata(savedURL, finalURL, contentType, captureTitle, raw, truncated)
	meta.FetchStatus = code
	if code == http.StatusAccepted && meta.PageTitle == "" && meta.OG.Title == "" && meta.Description == "" {
		if cleanCapture != "" {
			meta.Outcome = "blocked"
			meta.Error = "HTTP 202 (empty bot-wall response; using capture title fallback)"
		} else {
			meta.Outcome = "failed"
			meta.Error = "HTTP 202 (empty bot-wall response)"
		}
	} else if meta.Outcome == "blocked" && cleanCapture == "" {
		meta.Outcome = "failed"
		if meta.Error == "" {
			meta.Error = "blocked placeholder page without capture title fallback"
		}
	}
	return meta, nil
}

// ParsePageMetadata extracts HTML, Open Graph, JSON-LD, and canonical URL metadata without network I/O.
// The original saved URL is always preserved in PageMetadata.URL.
func ParsePageMetadata(savedURL, finalURL, contentType, captureTitle string, body []byte, truncated bool) PageMetadata {
	meta := PageMetadata{
		URL:           savedURL,
		FinalURL:      finalURL,
		ContentType:   contentType,
		BodyTruncated: truncated,
	}
	if meta.FinalURL == savedURL {
		meta.FinalURL = ""
	}
	cleanCapture := cleanSingleLine(captureTitle, 300)

	mediaType, params, _ := mime.ParseMediaType(contentType)
	isHTML := mediaType == "" || mediaType == "text/html" || mediaType == "application/xhtml+xml"
	var jsonLDTitle, jsonLDDesc, twitterDesc, ogImageURL string
	var placeholderSeen bool

	if isHTML && len(body) > 0 {
		decoded := decodeHTMLBytes(body, params["charset"])
		baseURL, _ := url.Parse(savedURL)
		if finalURL != "" {
			if parsed, err := url.Parse(finalURL); err == nil {
				baseURL = parsed
			}
		}

		tokens := html.NewTokenizer(strings.NewReader(decoded))
		var titleBuf, jsonLDBuf, bodyBuf strings.Builder
		var inTitle, inJSONLD, inHead bool
		skip := map[string]int{}
		skipping := func() bool {
			for _, n := range skip {
				if n > 0 {
					return true
				}
			}
			return false
		}
		recordSkip := func(tag string, delta int) bool {
			switch tag {
			case "script", "style", "noscript", "template", "svg", "iframe":
				skip[tag] = max(0, skip[tag]+delta)
				return true
			default:
				return false
			}
		}

		for {
			typ := tokens.Next()
			if typ == html.ErrorToken {
				break
			}
			switch typ {
			case html.TextToken:
				text := tokens.Text()
				if inTitle && skip["svg"] == 0 {
					if titleBuf.Len() < 1024 {
						titleBuf.Write(text)
					}
				} else if inJSONLD {
					if jsonLDBuf.Len() < maxJSONLDBytes {
						jsonLDBuf.Write(text)
					}
				} else if !inHead && !skipping() && bodyBuf.Len() < maxExtractExcerpt*2 {
					if bodyBuf.Len() > 0 {
						bodyBuf.WriteByte(' ')
					}
					bodyBuf.Write(text)
				}
			case html.StartTagToken, html.SelfClosingTagToken:
				rawTag, hasAttr := tokens.TagName()
				tag := string(rawTag)
				var attrs map[string]string
				if hasAttr && (tag == "meta" || tag == "link" || tag == "script") {
					attrs = map[string]string{}
					for {
						k, v, more := tokens.TagAttr()
						if len(k) > 0 {
							key := string(k)
							if _, exists := attrs[key]; !exists {
								attrs[key] = string(v)
							}
						}
						if !more {
							break
						}
					}
				}
				switch tag {
				case "head":
					if typ == html.StartTagToken {
						inHead = true
					}
				case "body":
					inHead = false
				case "title":
					if typ == html.StartTagToken && meta.PageTitle == "" && skip["svg"] == 0 && !skipping() {
						inTitle = true
						titleBuf.Reset()
					}
				case "script":
					if typ == html.StartTagToken {
						recordSkip(tag, 1)
						if scriptType, _, _ := mime.ParseMediaType(attrs["type"]); strings.EqualFold(scriptType, "application/ld+json") {
							inJSONLD = true
							jsonLDBuf.Reset()
						}
					}
				case "meta":
					name := strings.ToLower(strings.TrimSpace(attrs["name"]))
					prop := strings.ToLower(strings.TrimSpace(attrs["property"]))
					content := cleanSingleLine(attrs["content"], 1000)
					if content == "" {
						continue
					}
					ogKey := ""
					if strings.HasPrefix(prop, "og:") {
						ogKey = strings.TrimPrefix(prop, "og:")
					} else if strings.HasPrefix(name, "og:") {
						ogKey = strings.TrimPrefix(name, "og:")
					}
					switch ogKey {
					case "title":
						if meta.OG.Title == "" {
							meta.OG.Title = truncateUTF8(content, 300)
						}
					case "description":
						if meta.OG.Description == "" {
							meta.OG.Description = truncateUTF8(content, 500)
						}
					case "site_name":
						if meta.OG.SiteName == "" {
							meta.OG.SiteName = truncateUTF8(content, 160)
						}
					case "type":
						if meta.OG.Type == "" {
							meta.OG.Type = truncateUTF8(content, 80)
						}
					case "image":
						if meta.OG.Image == "" {
							meta.OG.Image = resolveHTTPURL(baseURL, content)
						}
					case "image:url":
						if ogImageURL == "" {
							ogImageURL = resolveHTTPURL(baseURL, content)
						}
					case "url":
						if meta.OG.URL == "" {
							meta.OG.URL = resolveHTTPURL(baseURL, content)
						}
					}
					switch name {
					case "description":
						if meta.MetaDesc == "" {
							meta.MetaDesc = truncateUTF8(content, 500)
						}
					case "twitter:description":
						if twitterDesc == "" {
							twitterDesc = truncateUTF8(content, 500)
						}
					case "author":
						if meta.Author == "" {
							meta.Author = truncateUTF8(content, 200)
						}
					case "keywords":
						for part := range strings.SplitSeq(content, ",") {
							kw := cleanSingleLine(part, 80)
							if kw != "" && !slices.ContainsFunc(meta.Keywords, func(existing string) bool { return strings.EqualFold(existing, kw) }) {
								meta.Keywords = append(meta.Keywords, kw)
							}
						}
					}
					if prop == "article:published_time" && meta.Published == "" {
						meta.Published = truncateUTF8(content, 80)
					}
				case "link":
					if meta.CanonicalURL == "" && hasRelToken(attrs["rel"], "canonical") {
						meta.CanonicalURL = resolveHTTPURL(baseURL, attrs["href"])
					}
				default:
					if typ == html.StartTagToken {
						recordSkip(tag, 1)
					}
				}
			case html.EndTagToken:
				rawTag, _ := tokens.TagName()
				tag := string(rawTag)
				switch tag {
				case "head":
					inHead = false
				case "title":
					if inTitle {
						inTitle = false
						if meta.PageTitle == "" {
							meta.PageTitle = cleanSingleLine(titleBuf.String(), 300)
						}
					}
				case "script":
					if inJSONLD {
						inJSONLD = false
						ldTitle, ldDesc, ldAuthor, ldPublished := parseJSONLD([]byte(jsonLDBuf.String()))
						if jsonLDTitle == "" {
							jsonLDTitle = ldTitle
						}
						if jsonLDDesc == "" {
							jsonLDDesc = ldDesc
						}
						if meta.Author == "" {
							meta.Author = ldAuthor
						}
						if meta.Published == "" {
							meta.Published = ldPublished
						}
					}
					recordSkip(tag, -1)
				default:
					recordSkip(tag, -1)
				}
			}
		}
		if inTitle && meta.PageTitle == "" {
			meta.PageTitle = cleanSingleLine(titleBuf.String(), 300)
		}
		if meta.OG.Image == "" && ogImageURL != "" {
			meta.OG.Image = ogImageURL
		}
		if meta.CanonicalURL == "" && meta.OG.URL != "" {
			meta.CanonicalURL = meta.OG.URL
		}
		if meta.MetaDesc == "" && twitterDesc != "" {
			meta.MetaDesc = twitterDesc
		}
		meta.BodyExcerpt = cleanSingleLine(bodyBuf.String(), maxExtractExcerpt)
	}

	// Resolve title with placeholder detection and capture-title fallback.
	ogTitle := stripSiteSuffix(meta.OG.Title, meta.OG.SiteName)
	htmlTitle := stripSiteSuffix(meta.PageTitle, meta.OG.SiteName)
	ldTitle := stripSiteSuffix(jsonLDTitle, meta.OG.SiteName)

	placeholderSeen = isPlaceholderTitle(meta.OG.Title) || isPlaceholderTitle(meta.PageTitle) || isPlaceholderTitle(jsonLDTitle)

	switch {
	case usablePageTitle(ogTitle, meta.OG.SiteName, cleanCapture):
		meta.Title, meta.TitleSource = ogTitle, "og"
	case usablePageTitle(htmlTitle, meta.OG.SiteName, cleanCapture):
		meta.Title, meta.TitleSource = htmlTitle, "html"
	case usablePageTitle(ldTitle, meta.OG.SiteName, cleanCapture):
		meta.Title, meta.TitleSource = ldTitle, "json-ld"
	case cleanCapture != "":
		meta.Title, meta.TitleSource = cleanCapture, "capture"
	default:
		meta.Title, meta.TitleSource = fallbackTitleFromURL(savedURL), "url"
	}

	// Resolve description without inventing content.
	switch {
	case meta.MetaDesc != "" && meta.OG.Description != "":
		if len(meta.MetaDesc) < 25 && len(meta.OG.Description) > len(meta.MetaDesc) {
			meta.Description, meta.DescSource = meta.OG.Description, "og"
		} else {
			meta.Description, meta.DescSource = meta.MetaDesc, "meta"
		}
	case meta.MetaDesc != "":
		meta.Description, meta.DescSource = meta.MetaDesc, "meta"
	case meta.OG.Description != "":
		meta.Description, meta.DescSource = meta.OG.Description, "og"
	case jsonLDDesc != "":
		meta.Description, meta.DescSource = jsonLDDesc, "json-ld"
	case !placeholderSeen && meta.BodyExcerpt != "":
		if summary := excerptSummary(meta.BodyExcerpt, meta.Title); summary != "" {
			meta.Description, meta.DescSource = summary, "body"
		}
	}

	switch {
	case placeholderSeen && meta.TitleSource != "og" && meta.TitleSource != "html" && meta.TitleSource != "json-ld" && meta.Description == "":
		meta.Outcome = "blocked"
		meta.Error = "page returned a bot-wall or error placeholder"
	case meta.TitleSource == "capture" || meta.TitleSource == "url" || meta.Description == "":
		meta.Outcome = "sparse"
	default:
		meta.Outcome = "complete"
	}
	return meta
}

func decodeHTMLBytes(body []byte, charset string) string {
	cs := strings.ToLower(strings.TrimSpace(charset))
	if cs == "iso-8859-1" || cs == "latin1" || cs == "latin-1" {
		runes := make([]rune, len(body))
		for i, b := range body {
			runes[i] = rune(b)
		}
		return string(runes)
	}
	return strings.ToValidUTF8(string(body), "\uFFFD")
}

func cleanSingleLine(value string, maxBytes int) string {
	if value == "" {
		return ""
	}
	value = strings.ToValidUTF8(value, "\uFFFD")
	value = strings.ReplaceAll(value, notesMarker, "")
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	return truncateUTF8(value, maxBytes)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return strings.TrimSpace(s[:maxBytes])
}

func resolveHTTPURL(base *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) }) {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		parsed = base.ResolveReference(parsed)
	}
	out := parsed.String()
	if !validCaptureURL(out) {
		return ""
	}
	return out
}

func hasRelToken(rel, want string) bool {
	for token := range strings.FieldsSeq(rel) {
		if strings.EqualFold(token, want) {
			return true
		}
	}
	return false
}

func parseJSONLD(raw []byte) (title, desc, author, published string) {
	if len(raw) == 0 || len(raw) > maxJSONLDBytes {
		return "", "", "", ""
	}
	var root any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &root); err != nil {
		return "", "", "", ""
	}
	var walk func(node any, depth int)
	walk = func(node any, depth int) {
		if depth > 6 || (title != "" && desc != "" && author != "" && published != "") {
			return
		}
		switch v := node.(type) {
		case []any:
			for _, item := range v {
				walk(item, depth+1)
			}
		case map[string]any:
			if title == "" {
				if s, ok := v["headline"].(string); ok {
					title = cleanSingleLine(s, 300)
				} else if s, ok := v["name"].(string); ok {
					title = cleanSingleLine(s, 300)
				}
			}
			if desc == "" {
				if s, ok := v["description"].(string); ok {
					desc = cleanSingleLine(s, 500)
				}
			}
			if author == "" {
				author = extractJSONLDAuthor(v["author"])
			}
			if published == "" {
				if s, ok := v["datePublished"].(string); ok {
					published = cleanSingleLine(s, 80)
				}
			}
			if graph, ok := v["@graph"]; ok {
				walk(graph, depth+1)
			}
		}
	}
	walk(root, 0)
	return title, desc, author, published
}

func extractJSONLDAuthor(node any) string {
	switch v := node.(type) {
	case string:
		return cleanSingleLine(v, 200)
	case map[string]any:
		if s, ok := v["name"].(string); ok {
			return cleanSingleLine(s, 200)
		}
	case []any:
		for _, item := range v {
			if name := extractJSONLDAuthor(item); name != "" {
				return name
			}
		}
	}
	return ""
}

func stripSiteSuffix(title, siteName string) string {
	title = strings.TrimSpace(title)
	siteName = strings.TrimSpace(siteName)
	if title == "" || siteName == "" || strings.EqualFold(title, siteName) {
		return title
	}
	for _, sep := range []string{" | ", " - ", " — ", " – ", " · ", " :: "} {
		suffix := sep + siteName
		if len(title) > len(suffix) && strings.EqualFold(title[len(title)-len(suffix):], suffix) {
			trimmed := strings.TrimSpace(title[:len(title)-len(suffix)])
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return title
}

func usablePageTitle(title, siteName, captureTitle string) bool {
	if title == "" || isPlaceholderTitle(title) {
		return false
	}
	if siteName != "" && strings.EqualFold(title, siteName) && captureTitle != "" && !strings.EqualFold(captureTitle, siteName) {
		return false
	}
	return true
}

func isPlaceholderTitle(title string) bool {
	s := strings.ToLower(strings.TrimSpace(title))
	if s == "" {
		return false
	}
	candidates := []string{s}
	for _, sep := range []string{" | ", " - ", " — ", " – ", " · "} {
		if before, _, ok := strings.Cut(s, sep); ok {
			candidates = append(candidates, strings.TrimSpace(before))
		}
	}
	for _, c := range candidates {
		c = strings.TrimRight(c, ".!?… ")
		switch c {
		case "just a moment", "attention required", "access denied", "403 forbidden", "forbidden",
			"401 unauthorized", "unauthorized", "404 not found", "page not found", "not found",
			"cloudflare", "verify you are human", "are you a robot", "robot or human",
			"security check", "checking your browser", "please wait", "ddos-guard",
			"untitled", "sign in", "log in", "login", "error", "service unavailable",
			"too many requests", "bad gateway", "gateway timeout":
			return true
		}
	}
	return false
}

func fallbackTitleFromURL(rawURL string) string {
	link, err := url.Parse(rawURL)
	if err != nil || link.Hostname() == "" {
		return cleanSingleLine(rawURL, 300)
	}
	host := strings.TrimPrefix(strings.ToLower(link.Hostname()), "www.")
	p := strings.Trim(link.Path, "/")
	if p == "" {
		return host
	}
	return truncateUTF8(host+"/"+p, 300)
}

func excerptSummary(excerpt, title string) string {
	excerpt = strings.TrimSpace(excerpt)
	if excerpt == "" || strings.EqualFold(excerpt, title) || isPlaceholderTitle(excerpt) {
		return ""
	}
	if len(excerpt) <= 240 {
		return excerpt
	}
	// Prefer a sentence boundary within 240 bytes.
	head := truncateUTF8(excerpt, 240)
	for i := len(head) - 1; i >= 40; i-- {
		if (head[i] == '.' || head[i] == '!' || head[i] == '?') && (i+1 == len(head) || head[i+1] == ' ') {
			return strings.TrimSpace(head[:i+1])
		}
	}
	if idx := strings.LastIndexByte(head, ' '); idx >= 40 {
		return strings.TrimSpace(head[:idx]) + "…"
	}
	return head
}

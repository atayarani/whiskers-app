package vault

import (
	"net/url"
	"regexp"
	"strings"
)

// Some sites add their own name, or a notification count, to page and tab titles. A blocked fetch
// leaves only the tab title, so these rules apply to the capture title too.
var titleNoise = map[string]*regexp.Regexp{
	"github.com":     regexp.MustCompile(`^GitHub - |\s*·\s*GitHub$`),
	"imdb.com":       regexp.MustCompile(`\s+-\s+IMDb$`),
	"instagram.com":  regexp.MustCompile(`\s*•\s*Instagram(?: (?:photos and videos|profile))?$`),
	"makerworld.com": regexp.MustCompile(`\s+-\s+MakerWorld(?::[^|]*)?$`),
	"printables.com": regexp.MustCompile(`(?:\s*\|\s*Download free [^|]*)?\s*\|\s*Printables\.com$`),
	"youtube.com":    regexp.MustCompile(`\s+-\s+YouTube$`),
}

// A tab title can start with a notification count, such as "(3) ". A longer number is part of a
// name, as in "(500) Days of Summer".
var notificationCount = regexp.MustCompile(`^\(\d{1,2}\+?\)\s*`)

var (
	contactEmail     = regexp.MustCompile(`(?i)(?:\b(?:e-?mail|contact|business|bookings?|inquiries|enquiries|collabs?|pr)\s*:\s*|[✉📧📩📬📮💌]\x{FE0F}?\s*)*(?:mailto:)?\b[a-z0-9._%+-]+@(?:[a-z0-9-]+\.)+[a-z]{2,}\b(?:\s*[✉📧📩📬📮💌]\x{FE0F}?)?`)
	githubContribute = regexp.MustCompile(`\s*Contribute to \S+ development by creating an account on GitHub\.?`)

	instagramHandle = regexp.MustCompile(`^[A-Za-z0-9._]{1,30}$`)
	instagramQuote  = regexp.MustCompile(`(?:\bon Instagram|- [A-Za-z0-9._]+ on [A-Z][a-z]+ \d{1,2}, \d{4}):\s*["“]`)
	instagramAuthor = regexp.MustCompile(`(?:likes?|comments?) - ([A-Za-z0-9._]{1,30}) on `)
	instagramStats  = regexp.MustCompile(`^(?:[\d.,]+[KMB]? (?:Followers?|Following|Posts?|likes?|comments?)(?:, | - |: )?)+`)
	instagramTitle  = regexp.MustCompile(`^(.*?) on Instagram(?::\s*["“]?(.*?)["”]?)?$`)
)

// cleanMetadata removes platform noise from the generated title and description. It runs once for
// each page. It never changes the saved URL or the raw page fields.
func cleanMetadata(meta *PageMetadata) {
	link, err := url.Parse(meta.URL)
	if err != nil {
		return
	}
	host := siteHost(link)
	if meta.TitleSource == "capture" && (host == "instagram.com" || host == "youtube.com") {
		meta.Title = notificationCount.ReplaceAllString(meta.Title, "")
	}
	if noise := titleNoise[host]; noise != nil {
		if title := strings.TrimSpace(noise.ReplaceAllString(meta.Title, "")); title != "" {
			meta.Title = title
		}
	}
	switch host {
	case "instagram.com":
		cleanInstagram(meta, link)
		return
	case "github.com":
		cleanGitHub(meta, link)
	}
	meta.Title = siteTitle(meta, link)
	meta.Description = removeCallToAction(removeContacts(meta.Description))
}

var (
	titleSeparator = regexp.MustCompile(`\s*[|·•–—:]\s+|\s+-\s+`)
	// These titles say nothing without the name of the site.
	genericTitle = regexp.MustCompile(`(?i)^(?:home ?page|home|index|welcome|pricing|plans|features|about|about us|contact|download|downloads|documentation|docs|blog)$`)
	callToAction = regexp.MustCompile(`(?i)^(?:try|get started|sign up|start|join|download|shop|buy|order)\b.*\b(?:free|now|today)\b`)
	sentenceEnd  = regexp.MustCompile(`[.!?]\s+`)
)

// siteTitle removes the slogan from a home page title, and adds the site name to a title such as
// "Pricing". The page's own title stays in PageTitle.
func siteTitle(meta *PageMetadata, link *url.URL) string {
	label := siteLabel(link.Hostname())
	home := isHomePage(meta.URL)
	generic := genericTitle.MatchString(strings.TrimSpace(meta.Title))
	if label == "" || !home && !generic {
		return meta.Title
	}
	name := ""
	for _, part := range append(titleSeparator.Split(meta.Title, -1), meta.OG.SiteName) {
		// "PlantPal AI" is the name of plantpal.ai.
		if text := lettersAndDigits(part); name == "" && (text == label || text == lettersAndDigits(normalizeBareHost(link.Hostname()))) {
			name = strings.TrimSpace(part)
		}
	}
	switch {
	case name == "" && generic:
		name = label
	case name == "":
		return meta.Title
	}
	if home {
		return name
	}
	return name + " – " + strings.TrimSpace(meta.Title)
}

// removeCallToAction drops a short last sentence such as "Try free today."
func removeCallToAction(text string) string {
	ends := sentenceEnd.FindAllStringIndex(text, -1)
	if len(ends) == 0 {
		return text
	}
	start := ends[len(ends)-1][1]
	if last := text[start:]; len(strings.Fields(last)) <= 12 && callToAction.MatchString(last) {
		return strings.TrimSpace(text[:start])
	}
	return text
}

// siteHost returns the titleNoise key for a host or one of its subdomains.
func siteHost(link *url.URL) string {
	host := normalizeBareHost(link.Hostname())
	for site := range titleNoise {
		if host == site || strings.HasSuffix(host, "."+site) {
			return site
		}
	}
	return host
}

func cleanGitHub(meta *PageMetadata, link *url.URL) {
	desc := strings.TrimSpace(githubContribute.ReplaceAllString(meta.Description, ""))
	if parts := strings.Split(strings.Trim(link.Path, "/"), "/"); len(parts) >= 2 {
		suffix := " - " + parts[0] + "/" + parts[1]
		if len(desc) >= len(suffix) && strings.EqualFold(desc[len(desc)-len(suffix):], suffix) {
			desc = strings.TrimSpace(desc[:len(desc)-len(suffix)])
		}
	}
	if desc == "" && meta.Description != "" && meta.Outcome == "complete" {
		meta.Outcome = "sparse"
	}
	meta.Description = desc
}

// instagramPage reports the kind of page and, when the path names it, the account.
func instagramPage(urlPath string) (kind, handle string) {
	parts := strings.Split(strings.Trim(urlPath, "/"), "/")
	kinds := map[string]string{"p": "post", "tv": "post", "reel": "reel", "reels": "reel"}
	switch {
	case len(parts) >= 2 && kinds[parts[0]] != "":
		return kinds[parts[0]], ""
	case len(parts) >= 3 && kinds[parts[1]] != "" && instagramHandle.MatchString(parts[0]):
		return kinds[parts[1]], parts[0]
	case len(parts) == 1 && instagramHandle.MatchString(parts[0]):
		switch parts[0] {
		case "accounts", "direct", "explore", "p", "reel", "reels", "stories", "tv":
			return "", ""
		}
		return "profile", parts[0]
	}
	return "", ""
}

func cleanInstagram(meta *PageMetadata, link *url.URL) {
	kind, handle := instagramPage(link.Path)
	if kind == "" {
		meta.Description = removeContacts(meta.Description)
		return
	}
	meta.Kind = kind
	raw := []string{meta.Description, meta.MetaDesc, meta.OG.Description}

	if handle == "" {
		for _, text := range raw {
			if match := instagramAuthor.FindStringSubmatch(text); match != nil {
				handle = match[1]
				break
			}
		}
	}
	if kind != "profile" {
		if handle != "" {
			meta.ProfileURL = "https://www.instagram.com/" + handle + "/"
		}
		if match := instagramTitle.FindStringSubmatch(meta.Title); match != nil {
			meta.Title = map[string]string{"post": "Post", "reel": "Reel"}[kind] + " by " + match[1]
			if caption := removeContacts(match[2]); caption != "" {
				if short := truncateUTF8(caption, 100); short != caption {
					caption = short + "…"
				}
				meta.Title += ": " + caption
			}
		}
	}
	if meta.Title == "" || strings.EqualFold(meta.Title, "instagram") || meta.TitleSource == "url" {
		meta.TitleSource = "url"
		switch {
		case kind == "profile":
			meta.Title = "@" + handle
		default:
			meta.Title = "Instagram " + kind
		}
	}
	// A failed or blocked fetch read nothing from the page, so it gets no description.
	if meta.Outcome == "failed" || meta.Outcome == "blocked" {
		return
	}

	// The bio or caption is the quoted text. Counts and "See photos from" are platform text.
	desc := ""
	for _, text := range raw {
		if desc = instagramQuotedText(text); desc != "" {
			break
		}
	}
	if desc == "" {
		rest := instagramStats.ReplaceAllString(meta.Description, "")
		if !strings.HasPrefix(rest, "See Instagram ") && !instagramQuote.MatchString(rest) && !instagramAuthor.MatchString(meta.Description) {
			desc = rest
		}
	}
	if desc = removeContacts(desc); desc != "" {
		meta.Description = desc
		return
	}
	switch {
	case kind == "profile" && strings.Contains(meta.Title, "(@"):
		meta.Description = "Instagram profile of " + meta.Title + "."
	case kind == "profile":
		meta.Description = "Instagram profile of @" + handle + "."
	case handle != "":
		meta.Description = "Instagram " + kind + " by @" + handle + "."
	default:
		meta.Description = "Instagram " + kind + "."
	}
	meta.DescSource = "fallback"
	if meta.Outcome == "complete" {
		meta.Outcome = "sparse"
	}
}

func instagramQuotedText(text string) string {
	start := instagramQuote.FindStringIndex(text)
	if start == nil {
		return ""
	}
	quoted := strings.TrimSpace(text[start[1]:])
	if strings.HasSuffix(quoted, `".`) || strings.HasSuffix(quoted, "”.") {
		quoted = strings.TrimSuffix(quoted, ".")
	}
	if rest, ok := strings.CutSuffix(quoted, `"`); ok {
		quoted = rest
	} else {
		quoted = strings.TrimSuffix(quoted, "”")
	}
	return strings.TrimSpace(quoted)
}

// removeContacts drops email addresses and their labels from a generated description.
func removeContacts(text string) string {
	var out strings.Builder
	last := 0
	for _, match := range contactEmail.FindAllStringIndex(text, -1) {
		// "git@host:owner/repo" addresses a repository, not a person.
		if end := match[1]; end+1 < len(text) && (text[end] == ':' || text[end] == '/') && text[end+1] != ' ' {
			continue
		}
		out.WriteString(text[last:match[0]])
		out.WriteByte(' ')
		last = match[1]
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	return strings.Trim(strings.Join(strings.Fields(out.String()), " "), " •|·,;:-–—/")
}

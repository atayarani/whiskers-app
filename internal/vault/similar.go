package vault

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// FiledExample is one filed bookmark, used as evidence for where a similar page belongs. It holds
// no private notes.
type FiledExample struct {
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Host        string   `json:"host"`
	Collection  string   `json:"collection"`
	Tags        []string `json:"tags,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	URLWords    string   `json:"url_words,omitempty"`
	Creator     string   `json:"creator,omitempty"`
}

// These limits come from a replay of about 1,900 filed bookmarks through an earlier classifier, which
// also counted the site. They were not measured again on a real library after that signal was removed,
// so every suggestion still needs review.
const (
	similarNeighbours = 15
	similarMinScore   = 0.05
	similarMinShare   = 0.4
	wordsOnlyLimit    = 50 // below this many filings, boundary words are the only evidence
)

// ponytail: the preview sends every example to the desktop and compares each capture with all of
// them. Move classification into the companion if a library outgrows the 8 MiB response limit.
const maxExampleDescription = 300

type collectionSuggestion struct {
	collection string
	strength   string // "strong", "fair", or "weak"
	reason     string
	note       string // why an alternative is listed
	role       string // the profile role that led here
}

// inferredConfidence stays below 0.4. At 0.4 and above, resolving an unrelated tag proposal would
// clear needs_review although nobody confirmed the placement.
var inferredConfidence = map[string]float64{"strong": 0.39, "fair": 0.3, "weak": 0.2}

func shareStrength(share float64) string {
	switch {
	case share >= 0.8:
		return "strong"
	case share >= 0.6:
		return "fair"
	default:
		return "weak"
	}
}

func exampleTerms(title, description string) []string {
	return uniqueMeaningfulTerms(title + " " + description)
}

type neighbour struct {
	score        float64
	example      FiledExample
	words        []string
	creatorMatch bool
}

func normalizeCreator(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
}

func exampleIdentity(example FiledExample, withCollection bool) string {
	base := example.Host + "\x00" + strings.ToLower(strings.TrimSpace(example.Title)) + "\x00" + example.URLWords
	if withCollection {
		return base + "\x00" + example.Collection
	}
	return base
}

func isFallbackDescription(desc string) bool {
	return strings.HasPrefix(desc, "Instagram profile of ") ||
		strings.HasPrefix(desc, "Instagram post by ") ||
		strings.HasPrefix(desc, "Instagram reel by ") ||
		desc == "Instagram post." || desc == "Instagram reel."
}

func nearestExamples(title, description, host, kind, urlWords, creator string, examples []FiledExample, allowed map[string]bool) []neighbour {
	terms := func(title, description, host string) []string {
		words := exampleTerms(title, description)
		return slices.DeleteFunc(words, func(word string) bool { return word == siteLabel(host) || word == "instagram" })
	}
	docs := make([][]string, len(examples))
	frequency := map[string]int{}
	for i, example := range examples {
		desc := example.Description
		if isFallbackDescription(desc) {
			desc = ""
		}
		if example.Kind == "post" || example.Kind == "reel" {
			desc = ""
		}
		docs[i] = terms(example.Title, desc+" "+example.URLWords, example.Host)
		for _, term := range docs[i] {
			frequency[term]++
		}
	}
	// Terms in much of the library say nothing about a collection. In small vaults, keep topical
	// terms that appear in several examples and let IDF downweight broader ones.
	common := max(3, len(examples)*15/100)
	if len(examples) < wordsOnlyLimit {
		common = max(3, len(examples)-1)
	}
	weight := func(term string) float64 {
		n := frequency[term]
		if n == 0 {
			return 0
		}
		w := math.Log(float64(len(examples)+1) / float64(n))
		return w * w
	}
	norm := func(terms []string) (sum float64) {
		for _, term := range terms {
			sum += weight(term)
		}
		return math.Sqrt(sum)
	}
	queryTerms := terms(title, description+" "+urlWords, host)
	query := map[string]bool{}
	for _, term := range queryTerms {
		if n := frequency[term]; n > 0 && n <= common {
			query[term] = true
		}
	}
	queryNorm := norm(queryTerms)
	if len(query) == 0 || queryNorm == 0 {
		return nil
	}
	queryCreator := ""
	if kind != "profile" {
		queryCreator = normalizeCreator(creator)
	}
	var nearest []neighbour
	for i, example := range examples {
		if !allowed[example.Collection] || kind != "" && example.Kind != "" && example.Kind != kind {
			continue
		}
		var shared float64
		var words []string
		for _, term := range docs[i] {
			if query[term] {
				words = append(words, term)
				shared += weight(term)
			}
		}
		if shared == 0 {
			continue
		}
		if score := shared / (queryNorm * norm(docs[i])); score >= similarMinScore {
			creatorMatch := queryCreator != "" && example.Creator != "" && queryCreator == normalizeCreator(example.Creator)
			if creatorMatch {
				score = min(score*1.1, 1.0)
			}
			nearest = append(nearest, neighbour{score: score, example: example, words: words, creatorMatch: creatorMatch})
		}
	}
	slices.SortStableFunc(nearest, func(a, b neighbour) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.example.Collection+"\x00"+a.example.Title+"\x00"+a.example.Host, b.example.Collection+"\x00"+b.example.Title+"\x00"+b.example.Host)
	})
	return nearest[:min(len(nearest), similarNeighbours)]
}

type neighbourSummary struct {
	votes        map[string]float64
	count        map[string]int
	closest      map[string]string
	words        map[string][]string
	creatorMatch map[string]bool
	total        float64
	uniqueTotal  int
}

func summarizeNeighbours(nearest []neighbour) neighbourSummary {
	summary := neighbourSummary{
		votes:        map[string]float64{},
		count:        map[string]int{},
		closest:      map[string]string{},
		words:        map[string][]string{},
		creatorMatch: map[string]bool{},
	}
	seen := map[string]bool{}
	for _, n := range nearest {
		id := exampleIdentity(n.example, true)
		if seen[id] {
			continue
		}
		seen[id] = true
		c := n.example.Collection
		summary.votes[c] += n.score
		summary.total += n.score
		summary.count[c]++
		summary.uniqueTotal++
		if summary.closest[c] == "" {
			summary.closest[c] = n.example.Title
		}
		if n.creatorMatch {
			summary.creatorMatch[c] = true
		}
		for _, word := range n.words {
			if len(summary.words[c]) < 3 && !slices.Contains(summary.words[c], word) {
				summary.words[c] = append(summary.words[c], word)
			}
		}
	}
	return summary
}

func formatNeighbourReason(collection string, s neighbourSummary) string {
	reason := fmt.Sprintf("%d of your %d most similar bookmarks are in %s, such as %s",
		s.count[collection], s.uniqueTotal, collection, strconv.Quote(truncateUTF8(s.closest[collection], 80)))
	if words := s.words[collection]; len(words) > 0 {
		reason += fmt.Sprintf(" (matched: %s)", strings.Join(words, ", "))
	}
	if s.creatorMatch[collection] {
		reason += "; same creator"
	}
	return reason
}

var urlBoilerplate = map[string]bool{
	"www": true, "article": true, "articles": true, "post": true, "posts": true, "blog": true,
	"index": true, "about": true, "contact": true, "home": true, "category": true, "categories": true,
	"tag": true, "tags": true, "user": true, "users": true, "author": true, "authors": true,
	"archive": true, "archives": true, "wiki": true, "docs": true, "doc": true, "item": true,
	"items": true, "story": true, "stories": true, "news": true, "feed": true, "search": true,
	"login": true, "signup": true, "account": true, "accounts": true, "profile": true, "profiles": true,
	"watch": true, "video": true, "videos": true, "photo": true, "photos": true, "guide": true,
	"guides": true, "page": true, "pages": true, "html": true, "php": true, "aspx": true,
	"json": true, "rss": true, "xml": true, "pdf": true, "png": true, "jpg": true,
}

// meaningfulURLWords keeps descriptive path words, not handles, boilerplate, or opaque IDs.
func meaningfulURLWords(rawURL, kind string) string {
	if kind != "" {
		return ""
	}
	link, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	hostLabel := siteLabel(link.Hostname())
	var words []string
	seen := map[string]bool{}
	for _, segment := range strings.Split(link.Path, "/") {
		compound := strings.ContainsAny(segment, "-_")
		if !compound && len(segment) < 4 {
			continue
		}
		for _, word := range uniqueMeaningfulTerms(segment) {
			if (!compound && len(word) < 4) || strings.ContainsAny(word, "0123456789") || urlBoilerplate[word] || word == hostLabel || seen[word] {
				continue
			}
			seen[word] = true
			words = append(words, word)
		}
	}
	return truncateUTF8(strings.Join(words, " "), 160)
}

// filedExamples returns the evidence for suggestions: each filed bookmark's title, generated
// description, site, canonical tags, and collection.
func filedExamples(data Snapshot, tags []TagEntry) []FiledExample {
	lookup, _ := buildTagMatcher(tags)
	examples := []FiledExample{}
	for _, b := range data.Bookmarks {
		if b.Kind != "filed" || b.NeedsReview || !userCollection(data, b.Collection) {
			continue
		}
		var canonicalTags []string
		for _, tag := range b.Tags {
			canonical := lookup[strings.ToLower(strings.TrimSpace(tag))]
			if canonical != "" && !slices.Contains(canonicalTags, canonical) {
				canonicalTags = append(canonicalTags, canonical)
			}
		}
		kind, handle := "", ""
		if siteLabel(b.Host) == "instagram" {
			if link, err := url.Parse(b.URL); err == nil {
				kind, handle = instagramPage(link.Path)
			}
		}
		desc := truncateUTF8(b.Blurb, maxExampleDescription)
		if isFallbackDescription(desc) {
			desc = ""
		}
		if kind == "profile" {
			desc = withoutInterests(desc)
		} else if kind == "post" || kind == "reel" {
			desc = ""
		}
		creator := normalizeCreator(b.author)
		if creator == "" && kind != "profile" && handle != "" {
			creator = normalizeCreator(handle)
		}
		examples = append(examples, FiledExample{
			Title:       b.Title,
			Description: desc,
			Host:        b.Host,
			Collection:  b.Collection,
			Tags:        canonicalTags,
			Kind:        kind,
			URLWords:    meaningfulURLWords(b.URL, kind),
			Creator:     creator,
		})
	}
	return examples
}

// siteTagShare is the share of a tag's bookmarks that must be on the site with the same name.
const siteTagShare = 0.8

// One bookmark says nothing about a tag.
const siteTagMinCount = 2

// siteTags finds the tags that name one site, such as "imdb". A topic such as "docker" also has a
// site, but most of its bookmarks are elsewhere.
func siteTags(data Snapshot) map[string]string {
	total, onSite := map[string]int{}, map[string]int{}
	for _, b := range data.Bookmarks {
		if b.Kind != "filed" || b.NeedsReview || !userCollection(data, b.Collection) {
			continue
		}
		site := siteLabel(b.Host)
		for _, tag := range b.Tags {
			total[tag]++
			if site != "" && lettersAndDigits(tag) == site {
				onSite[tag]++
			}
		}
	}
	tags := map[string]string{}
	for tag, n := range onSite {
		if total[tag] >= siteTagMinCount && float64(n) >= siteTagShare*float64(total[tag]) {
			tags[tag] = lettersAndDigits(tag)
		}
	}
	return tags
}

// siteLabel returns the name part of a host: "imdb" for "m.imdb.com".
func siteLabel(host string) string {
	domain, err := publicsuffix.EffectiveTLDPlusOne(normalizeBareHost(host))
	if err != nil {
		return ""
	}
	label, _, _ := strings.Cut(domain, ".")
	return lettersAndDigits(label)
}

func lettersAndDigits(text string) string { return strings.Join(tokenizeText(text), "") }

func isHomePage(rawURL string) bool {
	link, err := url.Parse(rawURL)
	return err == nil && strings.Trim(link.Path, "/") == "" && link.RawQuery == ""
}

func bareHost(rawURL string) string {
	link, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return normalizeBareHost(link.Hostname())
}

// A role in a profile bio names what the account is. Other bio words are only interests.
var profileRoles = []string{"actor", "actress", "author", "chef", "comedian", "dancer", "illustrator", "musician", "photographer", "rapper", "singer"}

var profileClauseSplit = regexp.MustCompile(`[·•|\n;,.]+`)
var profileInterestCut = regexp.MustCompile(`(?i)\b(?:who|loves?|likes?|enjoys?|passionate|obsessed|enthusiast|addict|fan of|hobb(?:y|ies)|based in|living in|lives in|located|dm\b|bookings?|collabs?|contact|follow|watch(?:ing)?|weekends?)\b`)

var bioSentenceSplit = regexp.MustCompile(`[·•|\n;.]+`)

// withoutInterests removes what a bio says after a phrase such as "loves" or "based in", up to the end
// of that sentence. The rest can show which filed profiles are similar, but a hobby cannot.
func withoutInterests(bio string) string {
	var kept []string
	for _, sentence := range bioSentenceSplit.Split(bio, -1) {
		if cut := profileInterestCut.FindStringIndex(sentence); cut != nil {
			sentence = sentence[:cut[0]]
		}
		if sentence = strings.TrimSpace(sentence); sentence != "" {
			kept = append(kept, sentence)
		}
	}
	return strings.Join(kept, " · ")
}

// profileEvidence returns the stated role and work descriptors from a profile bio. If no role
// appears near the start of the bio, it returns empty strings so hobbies never steer suggestions.
func profileEvidence(bio string) (role, text string) {
	words := tokenizeText(bio)
	head := words[:min(len(words), 4)]
	for _, candidate := range profileRoles {
		if slices.Contains(head, candidate) {
			role = candidate
			break
		}
	}
	if role == "" {
		return "", ""
	}
	var kept []string
	for _, clause := range profileClauseSplit.Split(bio, -1) {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		if loc := profileInterestCut.FindStringIndex(clause); loc != nil {
			clause = strings.TrimSpace(clause[:loc[0]])
			if clause == "" {
				continue
			}
			if slices.Contains(tokenizeText(clause), role) {
				kept = append(kept, clause)
			}
			break
		}
		kept = append(kept, clause)
		if len(kept) >= 2 && len(strings.Join(kept, " ")) >= 60 {
			break
		}
	}
	if len(kept) == 0 {
		return role, role
	}
	return role, truncateUTF8(strings.Join(kept, " "), 120)
}

// boundaryRedirect matches "actor accounts (`people/film-stars`)" in a "Not:" clause.
var boundaryRedirect = regexp.MustCompile("([^,;:()`]+)\\(\\s*`([^`]+)`")

// roleCollection follows the redirects that collection boundaries give for a role. A role counts only
// near the start of a bio, where an account states what it is.
func roleCollection(bio string, collections []CollectionBoundary, allowed map[string]bool) (collectionSuggestion, bool) {
	role, _ := profileEvidence(bio)
	if role == "" {
		return collectionSuggestion{}, false
	}
	mentions := map[string]int{}
	for _, c := range collections {
		_, exclude := splitBoundaryExclusions(c.Boundary)
		for _, match := range boundaryRedirect.FindAllStringSubmatch(exclude, -1) {
			terms := tokenizeText(match[1])
			target := strings.Trim(match[2], "/")
			if allowed[target] && (slices.Contains(terms, role+"s") || slices.Contains(terms, role)) {
				mentions[target]++
			}
		}
	}
	best, tied := "", false
	for target, n := range mentions {
		switch {
		case best == "" || n > mentions[best]:
			best, tied = target, false
		case n == mentions[best]:
			tied = true
		}
	}
	if best != "" && !tied {
		return collectionSuggestion{
			collection: best,
			role:       role,
			reason:     fmt.Sprintf("the profile says %q, and your collection boundaries send %ss to %s", role, role, best),
		}, true
	}
	return collectionSuggestion{}, false
}

// excludesRole reports whether a collection's own boundary sends this role elsewhere.
func excludesRole(name string, role collectionSuggestion, collections []CollectionBoundary) bool {
	for _, c := range collections {
		if c.Name != name {
			continue
		}
		_, exclude := splitBoundaryExclusions(c.Boundary)
		for _, match := range boundaryRedirect.FindAllStringSubmatch(exclude, -1) {
			terms := tokenizeText(match[1])
			if strings.Trim(match[2], "/") == role.collection && (slices.Contains(terms, role.role) || slices.Contains(terms, role.role+"s")) {
				return true
			}
		}
	}
	return false
}

// rankTagSuggestions compares neighbor support with the reviewed library frequency.
func rankTagSuggestions(direct []RankedSuggestion, selected []string, nearest []neighbour, vocab ClassificationVocab, host, kind string) []RankedSuggestion {
	type ranked struct {
		suggestion RankedSuggestion
		score      float64
	}
	lookup, _ := buildTagMatcher(vocab.Tags)
	counts := map[string]int{}
	seenVault := map[string]bool{}
	totalExamples := 0
	for _, example := range vocab.Examples {
		id := exampleIdentity(example, false)
		if seenVault[id] {
			continue
		}
		seenVault[id] = true
		totalExamples++
		seen := map[string]bool{}
		for _, name := range example.Tags {
			canonical := lookup[strings.ToLower(strings.TrimSpace(name))]
			if canonical != "" && !seen[canonical] {
				counts[canonical]++
				seen[canonical] = true
			}
		}
	}
	support, weights := map[string]int{}, map[string]float64{}
	seenNearest := map[string]bool{}
	uniqueNeighbors := 0
	var total float64
	for _, n := range nearest {
		id := exampleIdentity(n.example, false)
		if seenNearest[id] {
			continue
		}
		seenNearest[id] = true
		uniqueNeighbors++
		total += n.score
		seen := map[string]bool{}
		for _, name := range n.example.Tags {
			canonical := lookup[strings.ToLower(strings.TrimSpace(name))]
			if canonical != "" && !seen[canonical] {
				support[canonical]++
				weights[canonical] += n.score
				seen[canonical] = true
			}
		}
	}
	hostLabel := siteLabel(host)
	results := map[string]ranked{}
	eligible := func(name string, fromHistory bool) bool {
		if name == "" || slices.Contains(selected, name) || vocab.SiteTags[name] != "" {
			return false
		}
		if (fromHistory || kind != "") && hostLabel != "" && lettersAndDigits(name) == hostLabel {
			return false
		}
		return true
	}
	for _, suggestion := range direct {
		if !eligible(suggestion.Name, false) {
			continue
		}
		if existing, ok := results[suggestion.Name]; ok {
			if suggestion.Reason != "" && !strings.Contains(existing.suggestion.Reason, suggestion.Reason) {
				existing.suggestion.Reason += "; " + suggestion.Reason
			}
			results[suggestion.Name] = existing
			continue
		}
		results[suggestion.Name] = ranked{suggestion, 2}
	}
	for name, count := range support {
		if count < 2 || total == 0 || totalExamples == 0 || !eligible(name, true) {
			continue
		}
		share := weights[name] / total
		frequency := float64(counts[name]) / float64(totalExamples)
		lift := share * math.Log((share+0.01)/(frequency+0.01))
		if existing, ok := results[name]; ok {
			if share > frequency {
				existing.score += max(lift, 0)
			}
			existing.suggestion.Reason += fmt.Sprintf("; %d of %d similar bookmarks use this tag", count, uniqueNeighbors)
			results[name] = existing
			continue
		}
		if share <= frequency || share < 0.25 || lift < 0.15 {
			continue
		}
		results[name] = ranked{RankedSuggestion{
			Name:   name,
			Reason: fmt.Sprintf("%d of %d similar bookmarks use this tag (%d%% of vault)", count, uniqueNeighbors, int(math.Round(frequency*100))),
		}, lift}
	}
	siteTag := ownSiteTag(selected, vocab, hostLabel)
	var ordered []ranked
	for _, item := range results {
		ordered = append(ordered, item)
	}
	slices.SortFunc(ordered, func(a, b ranked) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		return strings.Compare(a.suggestion.Name, b.suggestion.Name)
	})
	out := []RankedSuggestion{}
	limit := maxTagSuggestions
	if siteTag.Name != "" {
		limit--
	}
	for _, item := range ordered[:min(limit, len(ordered))] {
		out = append(out, item.suggestion)
	}
	if siteTag.Name != "" {
		out = append(out, siteTag) // last, because the topic says more than the site
	}
	return out
}

const maxTagSuggestions = 5

// ownSiteTag finds the tag that names the site of this page, such as "imdb" on imdb.com. It is a fact
// about the page and not a guess about its topic. It counts only if most bookmarks from the site use it.
func ownSiteTag(selected []string, vocab ClassificationVocab, site string) RankedSuggestion {
	best, bestUsed, total := "", 0, 0
	used := map[string]int{}
	for _, example := range vocab.Examples {
		if site == "" || siteLabel(example.Host) != site {
			continue
		}
		total++
		for _, tag := range example.Tags {
			if vocab.SiteTags[tag] == site {
				used[tag]++
			}
		}
	}
	for tag, n := range used {
		if n > bestUsed || n == bestUsed && tag < best {
			best, bestUsed = tag, n
		}
	}
	if best == "" || 2*bestUsed < total || slices.Contains(selected, best) {
		return RankedSuggestion{}
	}
	return RankedSuggestion{Name: best, Reason: fmt.Sprintf("names this site; %d of your %d bookmarks from it use this tag", bestUsed, total)}
}

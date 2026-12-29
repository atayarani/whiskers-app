package vault

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const domainRulesPath = "domain_rules.yaml"

var ErrDomainRules = errors.New("domain_rules.yaml must be a regular YAML file with a valid rules list")

type DomainRule struct {
	Domain     string   `yaml:"domain" json:"domain"`
	PathPrefix string   `yaml:"path_prefix,omitempty" json:"path_prefix,omitempty"`
	Collection string   `yaml:"collection,omitempty" json:"collection,omitempty"`
	Tags       []string `yaml:"tags,omitempty" json:"tags,omitempty"`
}

type CollectionBoundary struct {
	Name     string `json:"name"`
	Heading  string `json:"heading,omitempty"` // the display name in the README
	Boundary string `json:"boundary"`
}

type ClassificationVocab struct {
	Tags        []TagEntry           `json:"tags"`
	Collections []CollectionBoundary `json:"collections"`
	DomainRules []DomainRule         `json:"domain_rules"`
	Examples    []FiledExample       `json:"examples,omitempty"`
	SiteTags    map[string]string    `json:"site_tags,omitempty"` // tags that belong to one site
}

type ClassifyInput struct {
	Meta               PageMetadata `json:"meta"`
	ImportedCollection string       `json:"imported_collection,omitempty"`
	ImportedTags       []string     `json:"imported_tags,omitempty"`
}

type Classification struct {
	Action       string   `json:"action"` // "file", "defer", "fail"
	Collection   string   `json:"collection,omitempty"`
	Tags         []string `json:"tags"`
	NeedsReview  bool     `json:"needs_review"`
	Confidence   float64  `json:"confidence"`
	Strength     string   `json:"strength,omitempty"` // of an inferred placement: "strong", "fair", or "weak"
	Evidence     string   `json:"evidence,omitempty"` // why this collection
	Candidates   []string `json:"candidates,omitempty"`
	UnmappedTags []string `json:"unmapped_tags,omitempty"`
	UnmappedCol  string   `json:"unmapped_collection,omitempty"`
	Reasons      []string `json:"reasons,omitempty"`
	ReviewNeeds  []string `json:"review_reasons,omitempty"` // why a filing would be marked needs_review
}

func (v *Vault) readDomainRules() ([]DomainRule, error) {
	info, err := v.Lstat(domainRulesPath)
	if errors.Is(err, fs.ErrNotExist) {
		return []DomainRule{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrDomainRules
	}
	raw, err := v.ReadFile(domainRulesPath)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&doc) != nil || decoder.Decode(new(yaml.Node)) != io.EOF || len(doc.Content) != 1 || reviewUnsupportedYAML(&doc) {
		return nil, ErrDomainRules
	}
	list := yamlField(doc.Content[0], "rules")
	var decoded struct {
		Rules []DomainRule `yaml:"rules"`
	}
	if list == nil || list.Kind != yaml.SequenceNode || doc.Decode(&decoded) != nil {
		return nil, ErrDomainRules
	}
	rules := make([]DomainRule, 0, len(decoded.Rules))
	for _, rule := range decoded.Rules {
		domain := normalizeBareHost(rule.Domain)
		if domain == "" {
			return nil, ErrDomainRules
		}
		prefix := strings.TrimSpace(rule.PathPrefix)
		if prefix != "" && (!strings.HasPrefix(prefix, "/") || strings.ContainsFunc(prefix, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })) {
			return nil, ErrDomainRules
		}
		tags := []string{}
		for _, tag := range rule.Tags {
			if tag = strings.TrimSpace(tag); tag != "" {
				tags = append(tags, tag)
			}
		}
		rules = append(rules, DomainRule{
			Domain:     domain,
			PathPrefix: prefix,
			Collection: strings.TrimSpace(rule.Collection),
			Tags:       tags,
		})
	}
	return rules, nil
}

func normalizeBareHost(raw string) string {
	host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "www.")
	if host == "" || strings.ContainsAny(host, "*/:?#@\\") || strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return ""
	}
	return host
}

func pathMatchesPrefix(urlPath, prefix string) bool {
	if prefix == "" {
		return true
	}
	if urlPath == "" {
		urlPath = "/"
	}
	if strings.HasSuffix(prefix, "/") {
		return strings.HasPrefix(urlPath, prefix)
	}
	return urlPath == prefix || strings.HasPrefix(urlPath, prefix+"/")
}

// suggestByExample prefers what similar bookmarks show over the general collection for a site. It
// also lists other collections that the user can choose. A role in a profile replaces a suggestion
// only when that collection's own boundary excludes the role. Otherwise it is only listed, because in
// a replay of a real library a role rarely matched where the user had filed the account.
func suggestByExample(meta PageMetadata, host string, vocab ClassificationVocab, allowed map[string]bool) (collectionSuggestion, []string, bool) {
	description := meta.Description
	if meta.DescSource == "fallback" {
		description = ""
	}
	var others []string
	suggestion, ok := similarCollection(meta.Title, description, host, vocab.Examples, allowed)
	general, hasGeneral := siteCollection(host, vocab.Examples, allowed)
	if !ok {
		suggestion, ok = general, hasGeneral
	}
	if meta.Kind == "profile" {
		if role, found := roleCollection(description, vocab.Collections, allowed); found && role.collection != suggestion.collection {
			if ok && excludesRole(suggestion.collection, role, vocab.Collections) {
				others = append(others, suggestion.collection)
				role.runnersUp, role.strength = suggestion.runnersUp, "fair"
				suggestion = role
			} else {
				others = append(others, role.collection)
				suggestion.note = role.reason
			}
		}
	}
	others = append(others, suggestion.runnersUp...)
	if hasGeneral {
		others = append(others, general.collection)
	}
	var alternatives []string
	for _, name := range others {
		if name != suggestion.collection && !slices.Contains(alternatives, name) {
			alternatives = append(alternatives, name)
		}
	}
	return suggestion, alternatives[:min(len(alternatives), 3)], ok
}

// ClassifyCapture deterministically selects registered tags and an existing collection.
// It never invents or creates tags or collections, and leaves ambiguous captures for review.
func ClassifyCapture(input ClassifyInput, vocab ClassificationVocab) Classification {
	if input.Meta.Outcome == "failed" {
		reasons := []string{}
		if input.Meta.Error != "" {
			reasons = append(reasons, input.Meta.Error)
		}
		// The address and the import hints still suggest a placement, for a user who files it by hand.
		input.Meta.Outcome, input.Meta.Description = "blocked", ""
		result := ClassifyCapture(input, vocab)
		result.Action = "fail"
		result.Reasons = append(reasons, result.Reasons...)
		return result
	}

	result := Classification{Tags: []string{}}
	tagLookup, tagPhrases := buildTagMatcher(vocab.Tags)
	collectionSet := make(map[string]bool, len(vocab.Collections))
	for _, c := range vocab.Collections {
		collectionSet[c.Name] = true
	}

	addTag := func(raw, source string) {
		key := strings.ToLower(strings.TrimSpace(raw))
		if key == "" {
			return
		}
		canonical, ok := tagLookup[key]
		if !ok {
			if !slices.Contains(result.UnmappedTags, raw) {
				result.UnmappedTags = append(result.UnmappedTags, raw)
			}
			return
		}
		if !slices.Contains(result.Tags, canonical) {
			result.Tags = append(result.Tags, canonical)
			if key != strings.ToLower(canonical) {
				result.Reasons = append(result.Reasons, source+" alias "+raw+" → "+canonical)
			} else {
				result.Reasons = append(result.Reasons, source+" tag "+canonical)
			}
		}
	}

	// 1. Evaluate explicit domain rules.
	var host, urlPath string
	if parsed, err := url.Parse(input.Meta.URL); err == nil {
		host = normalizeBareHost(parsed.Hostname())
		urlPath = parsed.Path
	}
	var domainCollection string
	var domainBestPrefix int = -1
	var domainConflict []string
	for _, rule := range vocab.DomainRules {
		if normalizeBareHost(rule.Domain) != host || !pathMatchesPrefix(urlPath, rule.PathPrefix) {
			continue
		}
		for _, tag := range rule.Tags {
			addTag(tag, "domain rule")
		}
		if rule.Collection == "" {
			continue
		}
		if !collectionSet[rule.Collection] {
			if result.UnmappedCol == "" {
				result.UnmappedCol = rule.Collection
			}
			result.Reasons = append(result.Reasons, "domain rule collection not found: "+rule.Collection)
			continue
		}
		prefixLen := len(rule.PathPrefix)
		switch {
		case prefixLen > domainBestPrefix:
			domainBestPrefix = prefixLen
			domainCollection = rule.Collection
			domainConflict = nil
		case prefixLen == domainBestPrefix && rule.Collection != domainCollection:
			if len(domainConflict) == 0 {
				domainConflict = append(domainConflict, domainCollection)
			}
			if !slices.Contains(domainConflict, rule.Collection) {
				domainConflict = append(domainConflict, rule.Collection)
			}
		}
	}

	// 2. Apply capture / import tag hints through canonical names and unambiguous aliases.
	unmappedBefore := len(result.UnmappedTags)
	leftOut := false
	for _, hint := range input.ImportedTags {
		canonical := tagLookup[strings.ToLower(strings.TrimSpace(hint))]
		if platform := platformTag(canonical, tagLookup); platform != "" && isHomePage(input.Meta.URL) {
			result.Reasons = append(result.Reasons, "import hint "+hint+" → "+platform+", because this is the home page of a site")
			hint, leftOut = platform, true
		} else if site := vocab.SiteTags[canonical]; site != "" && site != siteLabel(host) && !mentionsTag(input.Meta, canonical) {
			result.Reasons = append(result.Reasons, "left out import hint "+hint+", because it names another site")
			leftOut = true
			continue
		}
		addTag(hint, "import hint")
	}
	unmappedHint := len(result.UnmappedTags) > unmappedBefore
	// Raindrop uses "Unsorted" for bookmarks without a collection, so it is not a filing hint.
	if isUnsortedHint(input.ImportedCollection) {
		input.ImportedCollection = ""
	}

	// 3. Match registered tags in page metadata. Never use body text: menus and prose contain common words.
	titleTokens := tokenizeText(strings.Join([]string{input.Meta.Title, input.Meta.OG.Title, strings.Join(input.Meta.Keywords, " ")}, " "))
	descTokens := tokenizeText(input.Meta.Description)
	siteTokens := tokenizeText(input.Meta.OG.SiteName + " " + urlPath)
	if input.Meta.Kind != "" {
		// A bio or caption lists interests, not what the account or post is filed for. Take tags and
		// boundary words only from the site and, for a profile, its name.
		site, _, _ := strings.Cut(host, ".")
		identity := site
		if input.Meta.Kind == "profile" {
			identity += " " + input.Meta.Title
		}
		titleTokens, descTokens = tokenizeText(identity), nil
	}
	for _, entry := range tagPhrases {
		if slices.Contains(result.Tags, entry.canonical) {
			continue
		}
		short := len(entry.phrase) == 1 && len(entry.phrase[0]) <= 2
		matched := containsTokenSequence(titleTokens, entry.phrase)
		if !matched && !short && entry.alias == "" {
			matched = containsTokenSequence(descTokens, entry.phrase)
		}
		if matched {
			result.Tags = append(result.Tags, entry.canonical)
			if entry.alias != "" {
				result.Reasons = append(result.Reasons, "matched alias "+entry.alias+" → "+entry.canonical)
			} else {
				result.Reasons = append(result.Reasons, "matched tag "+entry.canonical)
			}
		}
	}
	slices.Sort(result.Tags)

	// 4. Select an existing collection without creating vocabulary.
	if len(vocab.Collections) == 0 {
		result.Action = "defer"
		result.NeedsReview = true
		result.Reasons = append(result.Reasons, "vault has no existing collections")
		return result
	}
	if len(domainConflict) > 0 {
		slices.Sort(domainConflict)
		result.Action = "defer"
		result.NeedsReview = true
		result.Candidates = domainConflict
		result.Reasons = append(result.Reasons, "conflicting domain rules")
		return result
	}

	if domainCollection != "" {
		if hint, _ := matchExistingCollection(input.ImportedCollection, vocab.Collections); input.ImportedCollection != "" && hint != domainCollection {
			result.UnmappedCol = input.ImportedCollection
		}
		result.Action = "file"
		result.Collection = domainCollection
		result.Confidence = 0.95
		result.Evidence = "matched domain rule for " + host
		result.Reasons = append(result.Reasons, result.Evidence)
	} else if matched, ok := matchExistingCollection(input.ImportedCollection, vocab.Collections); ok {
		result.Action = "file"
		result.Collection = matched
		result.Confidence = 0.85
		result.Evidence = "matched imported collection " + matched
		result.Reasons = append(result.Reasons, result.Evidence)
	} else {
		named, byName := matchCollectionHeading(input.ImportedCollection, vocab.Collections)
		if input.ImportedCollection != "" && !byName {
			result.UnmappedCol = input.ImportedCollection
			result.Reasons = append(result.Reasons, "imported collection not found: "+input.ImportedCollection)
		}
		suggestion, alternatives, ok := suggestByExample(input.Meta, host, vocab, collectionSet)
		if byName {
			// A folder name is good evidence, but a collection can get a narrower boundary after an export.
			if ok && suggestion.collection != named {
				alternatives = append([]string{suggestion.collection}, alternatives...)
			}
			alternatives = slices.DeleteFunc(alternatives, func(name string) bool { return name == named })
			suggestion = collectionSuggestion{collection: named, strength: "fair",
				reason: "the imported folder “" + strings.TrimSpace(input.ImportedCollection) + "” is the name of " + named}
			ok = true
		}
		if !ok {
			col, candidates, reason := scoreCollections(result.Tags, vocab.Collections, titleTokens, descTokens, siteTokens)
			if col == "" {
				result.Action = "defer"
				result.NeedsReview = true
				result.Candidates = candidates
				result.Reasons = append(result.Reasons, reason)
				return result
			}
			// With a real library to learn from, shared words alone were right one time in three.
			if len(vocab.Examples) >= wordsOnlyLimit {
				result.Action = "defer"
				result.NeedsReview = true
				result.Candidates = []string{col}
				for _, name := range alternatives {
					if name != col {
						result.Candidates = append(result.Candidates, name)
					}
				}
				result.Reasons = append(result.Reasons, reason+"; too little evidence, left for human review")
				return result
			}
			suggestion = collectionSuggestion{collection: col, strength: "weak", reason: reason}
		}
		result.Action = "file"
		result.Collection = suggestion.collection
		result.Strength = suggestion.strength
		result.Confidence = inferredConfidence[suggestion.strength]
		result.Evidence = suggestion.reason
		result.Reasons = append(result.Reasons, suggestion.reason)
		if suggestion.note != "" {
			result.Reasons = append(result.Reasons, suggestion.note)
		}
		result.Candidates = alternatives
		// Only a rule or an imported folder can place a bookmark without review.
		result.NeedsReview = true
		result.ReviewNeeds = append(result.ReviewNeeds, "the collection is a suggestion")
	}

	// 5. Lower confidence and require review for sparse, blocked, or partially unmapped captures.
	switch input.Meta.Outcome {
	case "blocked":
		result.Confidence = min(result.Confidence, 0.2)
		result.NeedsReview = true
		result.Reasons = append(result.Reasons, "blocked page metadata; fallback used")
		result.ReviewNeeds = append(result.ReviewNeeds, "the site blocked the page")
	case "sparse":
		result.Confidence = min(result.Confidence, 0.3)
		result.NeedsReview = true
		result.Reasons = append(result.Reasons, "sparse page metadata")
		result.ReviewNeeds = append(result.ReviewNeeds, "the page gave little information")
	}
	if result.UnmappedCol != "" || unmappedHint {
		result.Confidence = min(result.Confidence, 0.35)
		result.NeedsReview = true
		result.ReviewNeeds = append(result.ReviewNeeds, "an imported tag or folder is not in your vault")
	}
	if leftOut {
		result.Confidence = min(result.Confidence, 0.35)
		result.NeedsReview = true
		result.ReviewNeeds = append(result.ReviewNeeds, "an imported tag was changed or left out")
	}
	if result.Confidence < 0.4 {
		result.NeedsReview = true
	}
	return result
}

// platformTag returns "creator-platform" for "creators" when the vault has that tag. It returns "" for
// all other tags.
func platformTag(canonical string, lookup map[string]string) string {
	if canonical == "" {
		return ""
	}
	return lookup[strings.ToLower(strings.TrimSuffix(canonical, "s"))+"-platform"]
}

// mentionsTag reports whether the page or its address uses the words of a tag.
func mentionsTag(meta PageMetadata, tag string) bool {
	return containsTokenSequence(tokenizeText(meta.Title+" "+meta.Description+" "+meta.URL), tokenizeText(tag))
}

type tagPhrase struct {
	canonical string
	alias     string
	phrase    []string
}

func buildTagMatcher(tags []TagEntry) (map[string]string, []tagPhrase) {
	lookup := map[string]string{}
	ambiguous := map[string]bool{}
	for _, tag := range tags {
		if tag.Name != "" {
			lookup[strings.ToLower(tag.Name)] = tag.Name
		}
	}
	for _, tag := range tags {
		for _, alias := range tag.Aliases {
			key := strings.ToLower(strings.TrimSpace(alias))
			if key == "" || ambiguous[key] {
				continue
			}
			if existing, exists := lookup[key]; exists && existing != tag.Name {
				// Keep canonical names intact; only suppress ambiguous aliases.
				if !slices.ContainsFunc(tags, func(t TagEntry) bool { return strings.EqualFold(t.Name, key) }) {
					delete(lookup, key)
					ambiguous[key] = true
				}
				continue
			}
			lookup[key] = tag.Name
		}
	}

	var phrases []tagPhrase
	seen := map[string]bool{}
	addPhrase := func(canonical, alias, raw string) {
		tokens := tokenizeText(raw)
		if len(tokens) == 0 {
			return
		}
		sig := canonical + "\x00" + strings.Join(tokens, " ")
		if seen[sig] {
			return
		}
		seen[sig] = true
		phrases = append(phrases, tagPhrase{canonical: canonical, alias: alias, phrase: tokens})
	}
	for _, tag := range tags {
		if tag.Name == "" {
			continue
		}
		addPhrase(tag.Name, "", tag.Name)
		for _, alias := range tag.Aliases {
			key := strings.ToLower(strings.TrimSpace(alias))
			if lookup[key] == tag.Name {
				addPhrase(tag.Name, alias, alias)
			}
		}
	}
	// Sort longer phrases first and then by canonical name for deterministic matching.
	slices.SortFunc(phrases, func(a, b tagPhrase) int {
		if len(a.phrase) != len(b.phrase) {
			return len(b.phrase) - len(a.phrase)
		}
		if a.canonical != b.canonical {
			return strings.Compare(a.canonical, b.canonical)
		}
		return strings.Compare(a.alias, b.alias)
	})
	return lookup, phrases
}

func matchExistingCollection(hint string, collections []CollectionBoundary) (string, bool) {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return "", false
	}
	hintParts := strings.Split(hint, "/")
	var matched string
	for _, c := range collections {
		parts := strings.Split(c.Name, "/")
		if slices.EqualFunc(parts, hintParts, strings.EqualFold) {
			if matched != "" {
				return "", false
			}
			matched = c.Name
		}
	}
	return matched, matched != ""
}

// matchCollectionHeading finds the one collection whose README heading is the imported folder name.
// Only letters and digits count, because folder names often start with an emoji.
func matchCollectionHeading(hint string, collections []CollectionBoundary) (string, bool) {
	want := strings.Join(tokenizeText(hint), " ")
	if want == "" {
		return "", false
	}
	matched := ""
	for _, c := range collections {
		if isUnsortedHint(c.Name) || strings.Join(tokenizeText(c.Heading), " ") != want {
			continue
		}
		if matched != "" {
			return "", false
		}
		matched = c.Name
	}
	return matched, matched != ""
}

func isUnsortedHint(hint string) bool { return strings.EqualFold(strings.TrimSpace(hint), "unsorted") }

func scoreCollections(matchedTags []string, collections []CollectionBoundary, titleTokens, descTokens, siteTokens []string) (collection string, candidates []string, reason string) {
	docWeights := map[string]int{}
	addDoc := func(tokens []string, weight int) {
		for _, tok := range tokens {
			if len(tok) >= 3 && !isStopWord(tok) {
				docWeights[tok] = max(docWeights[tok], weight)
			}
		}
	}
	addDoc(titleTokens, 3)
	addDoc(descTokens, 2)
	addDoc(tokenizeText(strings.Join(matchedTags, " ")), 2)
	addDoc(siteTokens, 1)

	if len(docWeights) == 0 {
		return "", nil, "insufficient text to match a collection boundary"
	}

	type scored struct {
		name  string
		score int
	}
	scores := make([]scored, 0, len(collections))
	for _, c := range collections {
		if isUnsortedHint(c.Name) {
			continue
		}
		includeText, excludeText := splitBoundaryExclusions(c.Boundary)
		score := 0

		// Leaf collection name terms carry strong signal.
		leaf := path.Base(c.Name)
		leafMatched := false
		for _, tok := range uniqueMeaningfulTerms(leaf) {
			if w := docWeights[tok]; w > 0 {
				score += w + 2
				leafMatched = true
			}
		}

		// Boundary inclusion terms.
		boundaryMatched := false
		for _, tok := range uniqueMeaningfulTerms(includeText) {
			if w := docWeights[tok]; w > 0 {
				score += w
				boundaryMatched = true
			}
		}

		// Parent path segments only add small specificity when leaf or boundary already matched.
		if (leafMatched || boundaryMatched) && strings.Contains(c.Name, "/") {
			parent := path.Dir(c.Name)
			for _, tok := range uniqueMeaningfulTerms(parent) {
				if docWeights[tok] > 0 {
					score++
				}
			}
		}

		// Explicit "Not:" exclusions penalize false matches into neighboring collections.
		for _, tok := range uniqueMeaningfulTerms(stripParentheticalPaths(excludeText)) {
			if w := docWeights[tok]; w >= 2 {
				score -= w + 1
			}
		}

		if score > 0 {
			scores = append(scores, scored{name: c.Name, score: score})
		}
	}
	if len(scores) == 0 {
		return "", nil, "no collection boundary matched; left for human review"
	}
	slices.SortFunc(scores, func(a, b scored) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return strings.Compare(a.name, b.name)
	})

	best := scores[0]
	secondScore := 0
	if len(scores) > 1 {
		secondScore = scores[1].score
	}
	if best.score < 2 {
		return "", []string{best.name}, "weak ambiguous collection fit; left for human review"
	}
	// Tied or close runner-up -> leave ambiguous capture in inbox for human review.
	if secondScore > 0 && best.score*2 < secondScore*3 {
		for _, s := range scores {
			if best.score*2 < s.score*3 || s.score == best.score {
				candidates = append(candidates, s.name)
			}
		}
		return "", candidates, "ambiguous collection fit; left for human review"
	}
	// Shared words suggest a collection but do not prove it. Measured against a real library, the best
	// match was right only about half the time.
	return best.name, nil, "suggested by words shared with the boundary of " + best.name
}

func splitBoundaryExclusions(boundary string) (include, exclude string) {
	lower := strings.ToLower(boundary)
	for _, marker := range []string{"**not:**", "**not**:", "not:"} {
		if idx := strings.Index(lower, marker); idx >= 0 {
			return strings.TrimSpace(boundary[:idx]), strings.TrimSpace(boundary[idx+len(marker):])
		}
	}
	return boundary, ""
}

func stripParentheticalPaths(s string) string {
	var out strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				out.WriteRune(r)
			}
		}
	}
	return out.String()
}

func tokenizeText(text string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func containsTokenSequence(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

func uniqueMeaningfulTerms(text string) []string {
	var terms []string
	seen := map[string]bool{}
	for _, tok := range tokenizeText(text) {
		if len(tok) < 3 || isStopWord(tok) || seen[tok] {
			continue
		}
		seen[tok] = true
		terms = append(terms, tok)
	}
	return terms
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"that": true, "this": true, "are": true, "was": true, "were": true,
	"not": true, "into": true, "about": true, "your": true, "have": true,
	"has": true, "had": true, "will": true, "can": true, "but": true,
	"all": true, "any": true, "our": true, "out": true, "use": true,
	"using": true, "used": true, "more": true, "only": true, "also": true,
	"other": true, "page": true, "pages": true, "site": true, "web": true,
	"bookmark": true, "bookmarks": true, "link": true, "links": true,
	"collection": true, "imported": true, "general": true, "misc": true,
	"http": true, "https": true, "www": true, "com": true, "org": true, "net": true, "html": true,
}

func isStopWord(tok string) bool { return stopWords[tok] }

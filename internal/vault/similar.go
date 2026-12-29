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
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Host        string `json:"host"`
	Collection  string `json:"collection"`
}

// The limits and weights below were chosen by replaying a library of about 1,900 filed bookmarks
// through the classifier. With them, a strong vote was right about 85% of the time and a weak one
// about 60%, so every suggestion still needs review.
const (
	similarNeighbours = 15
	similarMinScore   = 0.05
	similarMinShare   = 0.4
	siteMinShare      = 0.5
	siteMinCount      = 3
	sameSiteBonus     = 1.5
	wordsOnlyLimit    = 50 // below this many filings, boundary words are the only evidence
)

// ponytail: the preview sends every example to the desktop and compares each capture with all of
// them. Move classification into the companion if a library outgrows the 8 MiB response limit.
const maxExampleDescription = 300

type collectionSuggestion struct {
	collection string
	strength   string // "strong", "fair", or "weak"
	reason     string
	note       string   // why an alternative is listed
	role       string   // the profile role that led here
	runnersUp  []string // other collections that similar bookmarks are in, best first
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

// similarCollection lets the most similar filed bookmarks vote on a collection.
func similarCollection(title, description, host string, examples []FiledExample, allowed map[string]bool) (collectionSuggestion, bool) {
	docs := make([][]string, len(examples))
	frequency := map[string]int{}
	for i, example := range examples {
		docs[i] = exampleTerms(example.Title, example.Description)
		for _, term := range docs[i] {
			frequency[term]++
		}
	}
	// Terms in much of the library say nothing about a collection.
	common := max(3, len(examples)*15/100)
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
	query := map[string]bool{}
	for _, term := range exampleTerms(title, description) {
		if n := frequency[term]; n > 0 && n <= common {
			query[term] = true
		}
	}
	queryNorm := norm(exampleTerms(title, description))
	if len(query) == 0 || queryNorm == 0 {
		return collectionSuggestion{}, false
	}
	type neighbour struct {
		score   float64
		example FiledExample
	}
	var nearest []neighbour
	for i, example := range examples {
		if !allowed[example.Collection] {
			continue
		}
		var shared float64
		for _, term := range docs[i] {
			if query[term] {
				shared += weight(term)
			}
		}
		if shared == 0 {
			continue
		}
		if score := shared / (queryNorm * norm(docs[i])); score >= similarMinScore {
			nearest = append(nearest, neighbour{score, example})
		}
	}
	slices.SortStableFunc(nearest, func(a, b neighbour) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.example.Collection+"\x00"+a.example.Title, b.example.Collection+"\x00"+b.example.Title)
	})
	nearest = nearest[:min(len(nearest), similarNeighbours)]

	votes := map[string]float64{}
	count := map[string]int{}
	closest := map[string]string{}
	var total float64
	for _, n := range nearest {
		score := n.score
		if n.example.Host == host {
			score *= sameSiteBonus
		}
		collection := n.example.Collection
		votes[collection] += score
		total += score
		count[collection]++
		if closest[collection] == "" {
			closest[collection] = n.example.Title
		}
	}
	best := ""
	for collection, score := range votes {
		if best == "" || score > votes[best] || score == votes[best] && collection < best {
			best = collection
		}
	}
	if best == "" || count[best] < 2 || votes[best]/total < similarMinShare {
		return collectionSuggestion{}, false
	}
	var runnersUp []string
	for collection := range votes {
		if collection != best && count[collection] >= 2 {
			runnersUp = append(runnersUp, collection)
		}
	}
	slices.SortFunc(runnersUp, func(a, b string) int {
		if votes[a] != votes[b] {
			if votes[a] > votes[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return collectionSuggestion{
		runnersUp:  runnersUp,
		collection: best,
		strength:   shareStrength(votes[best] / total),
		reason: fmt.Sprintf("%d of your %d most similar bookmarks are in %s, such as %s",
			count[best], len(nearest), best, strconv.Quote(truncateUTF8(closest[best], 80))),
	}, true
}

// siteCollection reports the collection that already holds most of the bookmarks from a site.
func siteCollection(host string, examples []FiledExample, allowed map[string]bool) (collectionSuggestion, bool) {
	count := map[string]int{}
	total := 0
	for _, example := range examples {
		if example.Host == host {
			total++
			count[example.Collection]++
		}
	}
	best := ""
	for collection, n := range count {
		if allowed[collection] && (best == "" || n > count[best] || n == count[best] && collection < best) {
			best = collection
		}
	}
	if best == "" || count[best] < siteMinCount || float64(count[best]) < siteMinShare*float64(total) {
		return collectionSuggestion{}, false
	}
	return collectionSuggestion{
		collection: best,
		strength:   shareStrength(float64(count[best]) / float64(total)),
		reason:     fmt.Sprintf("%d of your %d bookmarks from %s are in %s", count[best], total, host, best),
	}, true
}

// filedExamples returns the evidence for suggestions: each filed bookmark's title, generated
// description, site, and collection.
func filedExamples(data Snapshot) []FiledExample {
	examples := []FiledExample{}
	for _, b := range data.Bookmarks {
		if b.Kind != "filed" || b.NeedsReview || !userCollection(data, b.Collection) {
			continue
		}
		examples = append(examples, FiledExample{
			Title:       b.Title,
			Description: truncateUTF8(b.Blurb, maxExampleDescription),
			Host:        b.Host,
			Collection:  b.Collection,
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

// boundaryRedirect matches "actor accounts (`people/film-stars`)" in a "Not:" clause.
var boundaryRedirect = regexp.MustCompile("([^,;:()`]+)\\(\\s*`([^`]+)`")

// roleCollection follows the redirects that collection boundaries give for a role. A role counts only
// near the start of a bio, where an account states what it is.
func roleCollection(bio string, collections []CollectionBoundary, allowed map[string]bool) (collectionSuggestion, bool) {
	words := tokenizeText(bio)
	words = words[:min(len(words), 4)]
	for _, role := range profileRoles {
		if !slices.Contains(words, role) {
			continue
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

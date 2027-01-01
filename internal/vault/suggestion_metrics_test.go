package vault

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// JSON keeps this replay runnable on the baseline commit, which has no example tags, kind,
// url_words, creator, or ranked tag_suggestions fields.
type replayExample struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Host        string   `json:"host"`
	Collection  string   `json:"collection"`
	Tags        []string `json:"tags"`
	Kind        string   `json:"kind"`
	URLWords    string   `json:"url_words"`
	Creator     string   `json:"creator"`
}

type replayResult struct {
	TagSuggestions []struct {
		Name string `json:"name"`
	} `json:"tag_suggestions"`
}

type replayRecord struct {
	id, category, url, title, description, collection, kind, creator string
	tags                                                             []string
}

type replayMetrics struct {
	observations, first, covered, top3               int
	tagHits, tagPredictions, tagExpected, tagCovered int
	defaultHits, defaults                            int
	strength                                         map[string][2]int
}

func (m *replayMetrics) add(got Classification, expected replayRecord) {
	m.observations++
	if got.Collection != "" {
		m.covered++
	}
	if got.Collection == expected.collection {
		m.first++
	}
	var ranked []string
	if got.Collection != "" {
		ranked = append(ranked, got.Collection)
	}
	for _, name := range got.Candidates {
		if !slices.Contains(ranked, name) {
			ranked = append(ranked, name)
		}
	}
	if len(ranked) > 3 {
		ranked = ranked[:3]
	}
	if slices.Contains(ranked, expected.collection) {
		m.top3++
	}
	if got.Collection != "" {
		s := got.Strength
		if s == "" {
			s = "unspecified"
		}
		counts := m.strength[s]
		counts[1]++
		if got.Collection == expected.collection {
			counts[0]++
		}
		m.strength[s] = counts
	}
	data, err := json.Marshal(got)
	if err != nil {
		panic(err)
	}
	var result replayResult
	if err := json.Unmarshal(data, &result); err != nil {
		panic(err)
	}
	if len(result.TagSuggestions) > 5 {
		result.TagSuggestions = result.TagSuggestions[:5]
	}
	if len(result.TagSuggestions) > 0 {
		m.tagCovered++
	}
	m.tagExpected += len(expected.tags)
	for _, suggestion := range result.TagSuggestions {
		m.tagPredictions++
		if slices.Contains(expected.tags, suggestion.Name) {
			m.tagHits++
		}
	}
	for _, tag := range got.Tags {
		m.defaults++
		if slices.Contains(expected.tags, tag) {
			m.defaultHits++
		}
	}
}

func (m replayMetrics) log(t *testing.T, label string) {
	t.Helper()
	t.Logf("%s n=%d first=%d/%d top3=%d/%d collection_coverage=%d/%d tag_precision=%d/%d tag_recall=%d/%d tag_coverage=%d/%d defaults_correct=%d/%d strength_strong=%d/%d strength_fair=%d/%d strength_weak=%d/%d strength_unspecified=%d/%d",
		label, m.observations, m.first, m.observations, m.top3, m.observations, m.covered, m.observations,
		m.tagHits, m.tagPredictions, m.tagHits, m.tagExpected, m.tagCovered, m.observations, m.defaultHits, m.defaults,
		m.strength["strong"][0], m.strength["strong"][1], m.strength["fair"][0], m.strength["fair"][1],
		m.strength["weak"][0], m.strength["weak"][1], m.strength["unspecified"][0], m.strength["unspecified"][1])
}

func TestSyntheticSuggestionMetrics(t *testing.T) {
	topics := []struct {
		subject, description, collection, slug string
		tags                                   []string
	}{
		{"Ceramic glazing", "Pottery glaze techniques and kiln stoneware", "craft/pottery", "ceramic-glaze-kiln", []string{"pottery", "ceramics"}},
		{"Sourdough baking", "Bread fermentation starter and crust recipes", "food/bread", "sourdough-bread-starter", []string{"bread", "sourdough"}},
		{"Portrait photographer", "35mm film analog camera studio work", "art/photography", "portrait-film-camera", []string{"photography", "film-photography"}},
		{"Linux systemd", "Kernel modules and service daemon tooling", "tech/linux", "linux-systemd-modules", []string{"linux", "systemd"}},
		{"Drywall repairs", "Patching drywall plaster and baseboard trim", "home/repairs", "drywall-plaster-patch", []string{"repairs", "drywall"}},
		{"Gridfinity storage", "Modular printable bin organizers and drawers", "making/prints", "gridfinity-modular-bin", []string{"3d-printing", "storage"}},
		{"Fingerstyle guitar", "Acoustic guitar tuning and chord voicings", "music/guitar", "fingerstyle-guitar-chords", []string{"guitar", "music"}},
		{"Heirloom tomato", "Raised beds compost soil and seedlings", "garden/plants", "heirloom-tomato-soil", []string{"gardening", "plants"}},
		{"Gravel cycling", "Bikepacking routes and tubeless tire pressure", "sports/cycling", "gravel-bike-routes", []string{"cycling", "gravel"}},
		{"Deep sky telescope", "Nebula exposure planning and star charts", "science/astronomy", "telescope-nebula-charts", []string{"astronomy", "telescope"}},
	}
	categories := []struct {
		name, host, path, kind string
	}{
		{"profile", "instagram.com", "creator", "profile"},
		{"post-and-reel", "instagram.com", "p", "post"},
		{"non-social", "example.test", "guides", ""},
	}
	var records []replayRecord
	for topicIndex, topic := range topics {
		for _, category := range categories {
			for i := 0; i < 3; i++ {
				id := fmt.Sprintf("%d-%s-%d", topicIndex, category.name, i)
				host := category.host
				rawURL := fmt.Sprintf("https://%s/%s/%s", host, category.path, id)
				if category.name == "profile" {
					rawURL = fmt.Sprintf("https://%s/user%s/", host, strings.ReplaceAll(id, "-", ""))
				}
				if category.name == "non-social" {
					host = []string{"example.test", "notes.test", "guide.test"}[i]
					rawURL = fmt.Sprintf("https://%s/%s/%s-%d", host, category.path, topic.slug, i)
				}
				pathKind := category.kind
				title := fmt.Sprintf("%s %d", topic.subject, i)
				if category.name == "post-and-reel" {
					if i == 2 {
						pathKind = "reel"
						rawURL = fmt.Sprintf("https://instagram.com/reel/%s", id)
					}
					title = fmt.Sprintf("Post by @maker%d: %s %d", topicIndex, topic.subject, i)
				}
				creator := ""
				if pathKind == "post" || pathKind == "reel" {
					creator = fmt.Sprintf("maker%d", topicIndex)
				}
				records = append(records, replayRecord{
					id:          id,
					category:    category.name,
					url:         rawURL,
					title:       title,
					description: topic.description,
					collection:  topic.collection,
					kind:        pathKind,
					creator:     creator,
					tags:        topic.tags,
				})
			}
		}
	}
	// Background social profiles in a general bucket create strong host skew toward social/profiles.
	var background []replayExample
	for i := 0; i < 25; i++ {
		background = append(background, replayExample{
			Title:       fmt.Sprintf("Daily account %d", i),
			Description: "General social updates in town",
			Host:        "instagram.com",
			Collection:  "social/profiles",
			Tags:        []string{"instagram", "curated"},
			Kind:        "profile",
		})
	}
	// Duplicate-aware identity: matches the query record and any duplicate copy of it.
	baseVocab := func() ClassificationVocab {
		vocab := ClassificationVocab{
			Tags: []TagEntry{
				{Name: "instagram"},
				{Name: "curated"},
			},
			Collections: []CollectionBoundary{
				{Name: "social/profiles", Boundary: "General social profiles not matching a themed folder."},
			},
			SiteTags: map[string]string{"instagram": "instagram"},
		}
		for _, topic := range topics {
			for _, tag := range topic.tags {
				desc := ""
				if tag == "film-photography" {
					desc = "35mm film and analog camera"
				}
				vocab.Tags = append(vocab.Tags, TagEntry{Name: tag, Description: desc})
			}
			vocab.Collections = append(vocab.Collections, CollectionBoundary{Name: topic.collection, Boundary: topic.description})
		}
		return vocab
	}

	for _, enriched := range []bool{false, true} {
		for _, scenario := range []string{"normal", "sparse", "small-vault"} {
			groups := map[string]*replayMetrics{}
			for _, name := range []string{"all", "profile", "post-and-reel", "non-social"} {
				groups[name] = &replayMetrics{strength: map[string][2]int{}}
			}
			for _, query := range records {
				vocab := baseVocab()
				// Each record has a duplicate copy. Remove both copies before building examples.
				withheld := 0
				for _, example := range records {
					for copyIndex := 0; copyIndex < 2; copyIndex++ {
						if example.id == query.id {
							withheld++
							continue
						}
						// Small vault samples one copy of the first record per topic and category (<= 30 examples).
						if scenario == "small-vault" && (copyIndex > 0 || !strings.HasSuffix(example.id, "-0")) {
							continue
						}
						tags := append(slices.Clone(example.tags), "curated")
						host := "example.test"
						if example.kind != "" {
							host = "instagram.com"
						} else if strings.Contains(example.url, "notes.test") {
							host = "notes.test"
						} else if strings.Contains(example.url, "guide.test") {
							host = "guide.test"
						}
						urlWords := ""
						if example.kind == "" {
							for _, topic := range topics {
								if topic.collection == example.collection {
									urlWords = strings.ReplaceAll(topic.slug, "-", " ")
								}
							}
						}
						data, err := json.Marshal(replayExample{
							Title:       example.title,
							Description: example.description,
							Host:        host,
							Collection:  example.collection,
							Tags:        tags,
							Kind:        example.kind,
							URLWords:    urlWords,
							Creator:     example.creator,
						})
						if err != nil {
							t.Fatal(err)
						}
						var filed FiledExample
						if err := json.Unmarshal(data, &filed); err != nil {
							t.Fatal(err)
						}
						vocab.Examples = append(vocab.Examples, filed)
					}
				}
				if scenario != "small-vault" {
					for _, bg := range background {
						data, err := json.Marshal(bg)
						if err != nil {
							t.Fatal(err)
						}
						var filed FiledExample
						if err := json.Unmarshal(data, &filed); err != nil {
							t.Fatal(err)
						}
						vocab.Examples = append(vocab.Examples, filed)
					}
				}
				if withheld != 2 {
					t.Fatalf("withheld %d copies for %s", withheld, query.id)
				}
				title := query.title
				if scenario == "sparse" {
					title = "Saved page"
					if query.kind == "profile" {
						title = "@sam"
					}
				}
				var meta PageMetadata
				if enriched {
					meta = PageMetadata{URL: query.url, Title: title, Outcome: "complete", Kind: query.kind, Author: query.creator}
					if scenario == "sparse" {
						meta.Outcome = "sparse"
					} else {
						meta.Description = query.description
					}
				} else {
					meta = ParsePageMetadata(query.url, "", "text/html", title, nil, false)
				}
				got := ClassifyCapture(ClassifyInput{Meta: meta}, vocab)
				groups["all"].add(got, query)
				groups[query.category].add(got, query)
			}
			workflow := "manual"
			if enriched {
				workflow = "enrichment"
			}
			for _, group := range []string{"all", "profile", "post-and-reel", "non-social"} {
				groups[group].log(t, workflow+"/"+scenario+"/"+group)
			}
		}
	}
	// Also measure a content-free Instagram profile under heavy site skew.
	skewVocab := baseVocab()
	for _, bg := range background {
		data, err := json.Marshal(bg)
		if err != nil {
			t.Fatal(err)
		}
		var filed FiledExample
		if err := json.Unmarshal(data, &filed); err != nil {
			t.Fatal(err)
		}
		skewVocab.Examples = append(skewVocab.Examples, filed)
	}
	sparseIG := ClassifyCapture(ClassifyInput{Meta: PageMetadata{
		URL: "https://www.instagram.com/newaccount/", Title: "@newaccount", Outcome: "sparse",
	}}, skewVocab)
	t.Logf("sparse_instagram_skew collection=%q candidates=%v tags=%v", sparseIG.Collection, sparseIG.Candidates, sparseIG.Tags)
}

func TestEnrichQueueSizeWithinDesktopLimit(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"AGENTS.md":         testMarker + "\n",
		"_inbox/CONTEXT.md": "# Inbox\n",
		"guides/README.md":  "# Guides\nGuides and references.\n",
		"tags.yaml":         "tags:\n  - name: reference\n  - name: photography\n  - name: film-photography\n",
		"_inbox/item.md":    "---\nurl: https://example.test/next\ntitle: Next\n---\n",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	desc := strings.Repeat("Portrait photography and 35mm film camera workflow. ", 6)
	for i := range 2000 {
		record := fmt.Sprintf("---\nurl: https://example.test/guides/bookmark-topic-slug-%d\ntitle: Synthetic Bookmark Title %d\nauthor: maker-%d\ntags: [reference, photography, film-photography]\n---\n%s\n", i, i, i%50, desc)
		if err := os.WriteFile(filepath.Join(dir, "guides", fmt.Sprintf("b-%04d.md", i)), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := OpenTest(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	queue, err := v.EnrichQueue(false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(queue)
	if err != nil {
		t.Fatal(err)
	}
	const desktopLimit = 8 << 20
	t.Logf("enrich_queue_bytes=%d examples=%d limit=%d", len(raw), len(queue.Vocab.Examples), desktopLimit)
	if len(raw) >= desktopLimit {
		t.Fatalf("enrich queue (%d bytes) exceeds 8 MiB desktop limit", len(raw))
	}
}

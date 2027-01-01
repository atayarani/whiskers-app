package vault

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	failedRootDir       = "_failed"
	failedFetchDir      = "_failed/fetch"
	searchAllowlistPath = "web_search_allowlist.yaml"
)

var (
	ErrEnrichInput     = errors.New("provide valid enrichment fields")
	ErrSearchAllowlist = errors.New("web_search_allowlist.yaml must be a regular YAML file with a valid hostname list")
)

type SearchConsent struct {
	Allowed  bool   `json:"allowed"`
	Source   string `json:"source"` // "frontmatter", "allowlist", "default"
	Override *bool  `json:"override,omitempty"`
}

type EnrichQueueItem struct {
	Path               string        `json:"path"`
	SourceQueue        string        `json:"source_queue"` // "inbox" or "failed"
	Revision           string        `json:"revision"`
	URL                string        `json:"url"`
	Title              string        `json:"title,omitempty"`
	Captured           string        `json:"captured,omitempty"`
	Source             string        `json:"source,omitempty"`
	ImportedCollection string        `json:"imported_collection,omitempty"`
	ImportedTags       []string      `json:"imported_tags,omitempty"`
	SearchConsent      SearchConsent `json:"search_consent"`
	ExistingFiledPath  string        `json:"existing_filed_path,omitempty"`
	HasPrivateNotes    bool          `json:"has_private_notes,omitempty"`
	FailureCount       int           `json:"failure_count,omitempty"`
	LastFailure        string        `json:"last_failure,omitempty"`
	FailureKind        string        `json:"failure_kind,omitempty"`
}

type EnrichQueue struct {
	Vault            string              `json:"vault"`
	Items            []EnrichQueueItem   `json:"items"`
	SkippedPaths     []string            `json:"skipped_paths"`
	Vocab            ClassificationVocab `json:"vocab"`
	RegistryRevision string              `json:"registry_revision"`
}

type EnrichPlanItem struct {
	Item           EnrichQueueItem `json:"item"`
	Meta           PageMetadata    `json:"meta"`
	Classification Classification  `json:"classification"`
	Action         string          `json:"action"` // "file", "defer", "fail", "duplicate"
	ResultPath     string          `json:"result_path,omitempty"`
	ApplyError     string          `json:"apply_error,omitempty"`
}

type EnrichApply struct {
	Path             string   `json:"path"`
	Revision         string   `json:"revision"`
	RegistryRevision string   `json:"registry_revision,omitempty"`
	Action           string   `json:"action"` // "file", "fail", "duplicate", "trash"
	Collection       string   `json:"collection,omitempty"`
	Title            string   `json:"title,omitempty"`
	Description      string   `json:"description,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	OGImage          string   `json:"og_image,omitempty"`
	Author           string   `json:"author,omitempty"`
	Published        string   `json:"published,omitempty"`
	NeedsReview      bool     `json:"needs_review,omitempty"`
	Confidence       *float64 `json:"confidence,omitempty"`
	FailureReason    string   `json:"failure_reason,omitempty"`
	URL              string   `json:"url,omitempty"`       // set only when the user chooses to save another address
	Confirmed        bool     `json:"confirmed,omitempty"` // the user checked the placement and tags
}

type EnrichApplyResult struct {
	Status       string `json:"status"`
	Path         string `json:"path,omitempty"`
	ExistingPath string `json:"existing_path,omitempty"`
	NeedsReview  bool   `json:"needs_review,omitempty"`
}

type EnrichOptions struct {
	IncludeFailed bool
	DryRun        bool
	Limit         int
}

type EnrichReport struct {
	DryRun       bool             `json:"dry_run"`
	Items        []EnrichPlanItem `json:"items"`
	SkippedPaths []string         `json:"skipped_paths"`
	Totals       map[string]int   `json:"totals"`
}

type captureFrontmatter struct {
	URL                string   `yaml:"url"`
	Title              string   `yaml:"title"`
	Captured           string   `yaml:"captured"`
	Source             string   `yaml:"source"`
	ImportedCollection string   `yaml:"imported_collection"`
	ImportedTags       []string `yaml:"imported_tags"`
	Tags               []string `yaml:"tags"`
	WebSearch          *bool    `yaml:"web_search"`
	TrashedFrom        string   `yaml:"trashed_from"`
	TrashedAt          string   `yaml:"trashed_at"`
}

func (v *Vault) readSearchAllowlist() (map[string]bool, error) {
	info, err := v.Lstat(searchAllowlistPath)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrSearchAllowlist
	}
	raw, err := v.ReadFile(searchAllowlistPath)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]bool{}, nil
	}
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&doc) != nil || decoder.Decode(new(yaml.Node)) != io.EOF || len(doc.Content) != 1 || reviewUnsupportedYAML(&doc) {
		return nil, ErrSearchAllowlist
	}
	if doc.Content[0].Kind == yaml.ScalarNode && doc.Content[0].Tag == "!!null" {
		return map[string]bool{}, nil
	}
	if doc.Content[0].Kind != yaml.SequenceNode {
		return nil, ErrSearchAllowlist
	}
	var hosts []string
	if err := doc.Decode(&hosts); err != nil {
		return nil, ErrSearchAllowlist
	}
	allow := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		host := normalizeBareHost(h)
		if host == "" {
			return nil, ErrSearchAllowlist
		}
		allow[host] = true
	}
	return allow, nil
}

func evaluateSearchConsent(rawURL string, override *bool, allowlist map[string]bool) SearchConsent {
	if override != nil {
		value := *override
		return SearchConsent{Allowed: value, Source: "frontmatter", Override: &value}
	}
	if parsed, err := url.Parse(rawURL); err == nil {
		if host := normalizeBareHost(parsed.Hostname()); host != "" && allowlist[host] {
			return SearchConsent{Allowed: true, Source: "allowlist"}
		}
	}
	return SearchConsent{Allowed: false, Source: "default"}
}

func parseCaptureRecord(raw []byte) (*yaml.Node, captureFrontmatter, string, error) {
	_, header, _, body, _, ok := splitEditRecord(raw)
	if !ok {
		return nil, captureFrontmatter{}, "", ErrMoveConflict
	}
	var doc yaml.Node
	var fm captureFrontmatter
	if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || reviewUnsupportedYAML(&doc) || doc.Decode(&fm) != nil {
		return nil, captureFrontmatter{}, "", ErrMoveConflict
	}
	fm.URL = strings.TrimSpace(fm.URL)
	if !validCaptureURL(fm.URL) {
		return nil, captureFrontmatter{}, "", ErrInvalidCaptureURL
	}
	if fm.TrashedFrom != "" || fm.TrashedAt != "" {
		return nil, captureFrontmatter{}, "", ErrMoveConflict
	}
	return &doc, fm, body, nil
}

// EnrichQueue reads pending inbox captures (and optionally _failed/fetch/ retries),
// collection boundaries, tag registry, domain rules, and search consent without writing files
// or exposing private notes.
func (v *Vault) EnrichQueue(includeFailed bool) (EnrichQueue, error) {
	data, err := v.List()
	if err != nil {
		return EnrichQueue{}, err
	}
	registryRaw, _, _, tags, err := v.readTagRegistry()
	if err != nil {
		return EnrichQueue{}, err
	}
	domainRules, err := v.readDomainRules()
	if err != nil {
		return EnrichQueue{}, err
	}
	allowlist, err := v.readSearchAllowlist()
	if err != nil {
		return EnrichQueue{}, err
	}

	boundaries := make([]CollectionBoundary, 0, len(data.Collections))
	for _, c := range data.Collections {
		if c.Kind != "user" {
			continue
		}
		raw, err := v.collectionReadme(data, c.Name)
		if err != nil {
			continue
		}
		_, _, boundary := filingBoundary(string(raw))
		boundaries = append(boundaries, CollectionBoundary{Name: c.Name, Heading: collectionHeading(string(raw)), Boundary: boundary})
	}

	filedByURL := map[string]string{}
	for _, b := range data.Bookmarks {
		if b.Kind == "filed" && userCollection(data, b.Collection) {
			if _, exists := filedByURL[pageKey(b.URL)]; !exists {
				filedByURL[pageKey(b.URL)] = b.Path
			}
		}
	}

	queue := EnrichQueue{
		Vault:            v.Name(),
		Items:            []EnrichQueueItem{},
		SkippedPaths:     []string{},
		Vocab:            ClassificationVocab{Tags: tags, Collections: boundaries, DomainRules: domainRules, Examples: filedExamples(data, tags), SiteTags: siteTags(data)},
		RegistryRevision: Revision(registryRaw),
	}

	scanDir := func(dir, sourceQueue string, optional bool) error {
		info, err := v.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && optional {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return ErrMoveConflict
		}
		entries, err := fs.ReadDir(v.FS(), dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if path.Ext(name) != ".md" || name == "README.md" || name == "CONTEXT.md" {
				continue
			}
			rel := path.Join(dir, name)
			if !entry.Type().IsRegular() {
				queue.SkippedPaths = append(queue.SkippedPaths, rel)
				continue
			}
			raw, err := v.ReadFile(rel)
			if err != nil {
				return err
			}
			_, fm, body, err := parseCaptureRecord(raw)
			if err != nil {
				queue.SkippedPaths = append(queue.SkippedPaths, rel)
				continue
			}
			managed, private, marked := strings.Cut(body, notesMarker)
			hasNotes := marked && strings.TrimSpace(private) != ""
			if !marked {
				hasNotes = strings.TrimSpace(stripFailureStamps(body)) != ""
			}
			importedTags := slices.Clone(fm.ImportedTags)
			if importedTags == nil {
				importedTags = []string{}
			}
			reason, kind := lastFailure(managed), ""
			if reason != "" {
				kind = FailureKind(reason)
			}
			queue.Items = append(queue.Items, EnrichQueueItem{
				Path:               rel,
				SourceQueue:        sourceQueue,
				Revision:           Revision(raw),
				URL:                fm.URL,
				Title:              fm.Title,
				Captured:           fm.Captured,
				Source:             fm.Source,
				ImportedCollection: fm.ImportedCollection,
				ImportedTags:       importedTags,
				SearchConsent:      evaluateSearchConsent(fm.URL, fm.WebSearch, allowlist),
				ExistingFiledPath:  filedByURL[pageKey(fm.URL)],
				HasPrivateNotes:    hasNotes,
				FailureCount:       strings.Count(managed, "## Fetch failed ("),
				LastFailure:        reason,
				FailureKind:        kind,
			})
		}
		return nil
	}

	if err := scanDir("_inbox", "inbox", false); err != nil {
		return EnrichQueue{}, err
	}
	if includeFailed {
		if info, err := v.Lstat(failedRootDir); err == nil {
			if !info.IsDir() {
				return EnrichQueue{}, ErrMoveConflict
			}
			if err := scanDir(failedFetchDir, "failed", true); err != nil {
				return EnrichQueue{}, err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return EnrichQueue{}, err
		}
	}
	slices.Sort(queue.SkippedPaths)
	return queue, nil
}

// PreviewEnrichment fetches and classifies queued items without touching vault files.
func PreviewEnrichment(ctx context.Context, queue EnrichQueue) ([]EnrichPlanItem, error) {
	client := linkClient()
	defer client.CloseIdleConnections()
	return previewEnrichment(ctx, client, queue)
}

func previewEnrichment(ctx context.Context, client *http.Client, queue EnrichQueue) ([]EnrichPlanItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return planCaptures(queue, func(targets []ExtractTarget, _ []int) ([]PageMetadata, error) {
		return fetchPageMetadataBatch(ctx, client, targets)
	})
}

// PlanFailed lists the failure records of a queue without any request. Each plan keeps the last
// recorded reason, and suggests a placement from the address and the import hints.
func PlanFailed(queue EnrichQueue) ([]EnrichPlanItem, error) {
	queue.Items = slices.DeleteFunc(slices.Clone(queue.Items), func(item EnrichQueueItem) bool { return item.SourceQueue != "failed" })
	return planCaptures(queue, func(targets []ExtractTarget, items []int) ([]PageMetadata, error) {
		metas := make([]PageMetadata, len(targets))
		for i, target := range targets {
			metas[i] = unfetchedPage(target.URL, target.CaptureTitle)
			metas[i].Outcome, metas[i].Error = "failed", queue.Items[items[i]].LastFailure
			cleanMetadata(&metas[i])
		}
		return metas, nil
	})
}

// planCaptures classifies each queued page once. The load function gets the pages that need metadata
// and their positions in the queue.
func planCaptures(queue EnrichQueue, load func([]ExtractTarget, []int) ([]PageMetadata, error)) ([]EnrichPlanItem, error) {
	plans := make([]EnrichPlanItem, len(queue.Items))
	var fetchIndices []int
	var targets []ExtractTarget
	seenURL, seenPage := map[string]string{}, map[string]string{}
	for i, item := range queue.Items {
		plans[i].Item = item
		if item.ExistingFiledPath != "" {
			plans[i].Action = "duplicate"
			plans[i].Meta = PageMetadata{URL: item.URL, Title: item.Title, Outcome: "duplicate"}
			plans[i].Classification = Classification{
				Action:  "duplicate",
				Tags:    []string{},
				Reasons: []string{"already filed at " + item.ExistingFiledPath},
			}
			continue
		}
		// One address of a page can fail while the other works, so a retry of a failed capture ignores
		// only the same address.
		failed := item.SourceQueue == "failed"
		earlier, exists := seenURL[item.URL]
		if !exists && !failed {
			earlier, exists = seenPage[pageKey(item.URL)]
		}
		if exists {
			plans[i].Action = "defer"
			plans[i].Meta = PageMetadata{URL: item.URL, Title: item.Title, Outcome: "duplicate"}
			plans[i].Classification = Classification{
				Action:      "defer",
				Tags:        []string{},
				NeedsReview: true,
				Reasons:     []string{"duplicate of earlier queued capture " + earlier},
			}
			continue
		}
		seenURL[item.URL] = item.Path
		if !failed {
			seenPage[pageKey(item.URL)] = item.Path
		}
		fetchIndices = append(fetchIndices, i)
		targets = append(targets, ExtractTarget{URL: item.URL, CaptureTitle: item.Title})
	}
	extracted, err := load(targets, fetchIndices)
	if err != nil {
		return nil, err
	}
	for k, idx := range fetchIndices {
		item := queue.Items[idx]
		meta := extracted[k]
		cls := ClassifyCapture(ClassifyInput{
			Meta:               meta,
			ImportedCollection: item.ImportedCollection,
			ImportedTags:       item.ImportedTags,
		}, queue.Vocab)
		plans[idx].Meta = meta
		plans[idx].Classification = cls
		plans[idx].Action = cls.Action
	}
	return plans, nil
}

// PlanToApply converts a previewed plan item into an apply request.
func PlanToApply(plan EnrichPlanItem, registryRevision string) (EnrichApply, bool) {
	switch plan.Action {
	case "file":
		conf := plan.Classification.Confidence
		return EnrichApply{
			Path:             plan.Item.Path,
			Revision:         plan.Item.Revision,
			RegistryRevision: registryRevision,
			Action:           "file",
			Collection:       plan.Classification.Collection,
			Title:            plan.Meta.Title,
			Description:      plan.Meta.Description,
			Tags:             plan.Classification.Tags,
			OGImage:          plan.Meta.OG.Image,
			Author:           plan.Meta.Author,
			Published:        plan.Meta.Published,
			NeedsReview:      plan.Classification.NeedsReview,
			Confidence:       &conf,
		}, true
	case "fail":
		reason := plan.Meta.Error
		if reason == "" && len(plan.Classification.Reasons) > 0 {
			reason = plan.Classification.Reasons[0]
		}
		if reason == "" {
			reason = "fetch failed"
		}
		return EnrichApply{
			Path:          plan.Item.Path,
			Revision:      plan.Item.Revision,
			Action:        "fail",
			FailureReason: reason,
		}, true
	case "duplicate":
		return EnrichApply{
			Path:     plan.Item.Path,
			Revision: plan.Item.Revision,
			Action:   "duplicate",
		}, true
	default:
		return EnrichApply{}, false
	}
}

// PlanDraft is PlanToApply for a review screen. A deferred capture also gets a filing draft, without a
// collection, so that the user can place it. A second capture of a queued URL gets none.
func PlanDraft(plan EnrichPlanItem, registryRevision string) (EnrichApply, bool) {
	if plan.Action == "defer" && plan.Meta.Outcome != "duplicate" {
		plan.Action = "file"
		plan.Classification.Collection = ""
	}
	return PlanToApply(plan, registryRevision)
}

// ManualDraft is a filing draft for a capture whose page could not be read. The user corrects it.
func ManualDraft(plan EnrichPlanItem, registryRevision string) EnrichApply {
	plan.Action = "file"
	draft, _ := PlanToApply(plan, registryRevision)
	return draft
}

// Enrich reads queued captures, extracts metadata, classifies deterministically,
// and optionally applies the results when DryRun is false.
// The caller must serialize vault writes when DryRun is false.
func (v *Vault) Enrich(ctx context.Context, opts EnrichOptions) (EnrichReport, error) {
	client := linkClient()
	defer client.CloseIdleConnections()
	return v.enrichWithClient(ctx, client, opts)
}

func (v *Vault) enrichWithClient(ctx context.Context, client *http.Client, opts EnrichOptions) (EnrichReport, error) {
	if opts.Limit < 0 {
		return EnrichReport{}, ErrEnrichInput
	}
	queue, err := v.EnrichQueue(opts.IncludeFailed)
	if err != nil {
		return EnrichReport{}, err
	}
	if opts.Limit > 0 && len(queue.Items) > opts.Limit {
		queue.Items = queue.Items[:opts.Limit]
	}
	plans, err := previewEnrichment(ctx, client, queue)
	if err != nil {
		return EnrichReport{}, err
	}
	totals := map[string]int{
		"queued": len(plans), "filed": 0, "needs_review": 0, "deferred": 0, "failed": 0, "duplicates": 0, "errors": 0,
	}
	for i := range plans {
		if opts.DryRun {
			switch plans[i].Action {
			case "file":
				totals["filed"]++
				if plans[i].Classification.NeedsReview {
					totals["needs_review"]++
				}
			case "defer":
				totals["deferred"]++
			case "fail":
				totals["failed"]++
			case "duplicate":
				totals["duplicates"]++
			}
			continue
		}
		req, ok := PlanToApply(plans[i], queue.RegistryRevision)
		if !ok {
			totals["deferred"]++
			continue
		}
		res, applyErr := v.ApplyEnrichment(req)
		if applyErr != nil {
			plans[i].ApplyError = applyErr.Error()
			totals["errors"]++
			continue
		}
		plans[i].ResultPath = res.Path
		switch res.Status {
		case "filed":
			totals["filed"]++
			if res.NeedsReview {
				totals["needs_review"]++
			}
		case "failed":
			totals["failed"]++
		case "duplicate":
			totals["duplicates"]++
		default:
			totals["deferred"]++
		}
	}
	return EnrichReport{
		DryRun:       opts.DryRun,
		Items:        plans,
		SkippedPaths: queue.SkippedPaths,
		Totals:       totals,
	}, nil
}

// ApplyEnrichment writes one validated enrichment outcome under the caller's vault writer lock.
// It never replaces the original saved URL, never creates vocabulary, never overwrites existing files,
// and preserves unknown frontmatter and private notes below <!-- /llm-managed -->.
func (v *Vault) ApplyEnrichment(req EnrichApply) (EnrichApplyResult, error) {
	if !validCapturePath(req.Path) || len(req.Revision) != 64 {
		return EnrichApplyResult{}, ErrMoveConflict
	}
	info, err := v.Lstat(req.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return EnrichApplyResult{}, ErrMoveConflict
		}
		return EnrichApplyResult{}, err
	}
	if !info.Mode().IsRegular() {
		return EnrichApplyResult{}, ErrMoveConflict
	}
	raw, err := v.ReadFile(req.Path)
	if err != nil {
		return EnrichApplyResult{}, err
	}
	if Revision(raw) != req.Revision {
		return EnrichApplyResult{}, ErrMoveConflict
	}
	_, fm, _, err := parseCaptureRecord(raw)
	if err != nil {
		return EnrichApplyResult{}, err
	}
	data, err := v.List()
	if err != nil {
		return EnrichApplyResult{}, err
	}

	switch req.Action {
	case "duplicate":
		existing := v.findVerifiedFiledURL(data, fm.URL)
		if existing == "" {
			return EnrichApplyResult{}, ErrMoveConflict
		}
		destination, err := v.trashCapture(req.Path, req.Revision)
		if err != nil {
			return EnrichApplyResult{}, err
		}
		return EnrichApplyResult{Status: "duplicate", Path: destination, ExistingPath: existing}, nil

	case "trash":
		destination, err := v.trashCapture(req.Path, req.Revision)
		if err != nil {
			return EnrichApplyResult{}, err
		}
		return EnrichApplyResult{Status: "trashed", Path: destination}, nil

	case "fail":
		reason := cleanSingleLine(req.FailureReason, 400)
		if reason == "" {
			return EnrichApplyResult{}, ErrEnrichInput
		}
		return v.recordFetchFailure(req.Path, req.Revision, reason, time.Now())

	case "file":
		return v.fileEnrichedCapture(data, req, fm)

	default:
		return EnrichApplyResult{}, ErrEnrichInput
	}
}

func validCapturePath(p string) bool {
	if !fs.ValidPath(p) || path.Ext(p) != ".md" {
		return false
	}
	base := path.Base(p)
	if base == "README.md" || base == "CONTEXT.md" {
		return false
	}
	dir := path.Dir(p)
	return dir == "_inbox" || dir == failedFetchDir
}

func (v *Vault) findVerifiedFiledURL(data Snapshot, rawURL string) string {
	key := pageKey(rawURL)
	for _, b := range data.Bookmarks {
		if b.Kind != "filed" || !userCollection(data, b.Collection) || pageKey(b.URL) != key {
			continue
		}
		raw, err := v.ReadFile(b.Path)
		if err != nil {
			continue
		}
		if _, fm, _, err := parseCaptureRecord(raw); err == nil && pageKey(fm.URL) == key {
			return b.Path
		}
	}
	return ""
}

// trashCapture moves an inbox capture or a failure record to Trash. It records _inbox as the origin of
// both, because Restore accepts only _inbox and collections.
func (v *Vault) trashCapture(srcPath, revision string) (string, error) {
	if err := v.Mkdir("_trash", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if info, err := v.Lstat("_trash"); err != nil || !info.IsDir() {
		return "", ErrMoveConflict
	}
	destination, err := v.freePath("_trash", path.Base(srcPath))
	if err != nil {
		return "", err
	}
	return destination, v.moveFile(Bookmark{Path: srcPath, Revision: revision}, destination, func(raw []byte) ([]byte, error) {
		return updateTrashFields(raw, "_inbox", false)
	})
}

// freePath adds a numeric suffix when the filename is taken.
func (v *Vault) freePath(dir, base string) (string, error) {
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i <= 100; i++ {
		candidate := path.Join(dir, base)
		if i > 1 {
			candidate = path.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
		}
		if _, err := v.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", ErrMoveConflict
}

func (v *Vault) recordFetchFailure(srcPath, revision, reason string, when time.Time) (res EnrichApplyResult, err error) {
	createdRoot := false
	createdFetch := false
	if err = v.Mkdir(failedRootDir, 0700); err == nil {
		createdRoot = true
	} else if !errors.Is(err, fs.ErrExist) {
		return EnrichApplyResult{}, err
	}
	if info, statErr := v.Lstat(failedRootDir); statErr != nil || !info.IsDir() {
		return EnrichApplyResult{}, ErrMoveConflict
	}
	if err = v.Mkdir(failedFetchDir, 0700); err == nil {
		createdFetch = true
	} else if !errors.Is(err, fs.ErrExist) {
		if createdRoot {
			_ = v.Remove(failedRootDir)
		}
		return EnrichApplyResult{}, err
	}
	if info, statErr := v.Lstat(failedFetchDir); statErr != nil || !info.IsDir() {
		return EnrichApplyResult{}, ErrMoveConflict
	}
	defer func() {
		if err != nil {
			if createdFetch {
				_ = v.Remove(failedFetchDir)
			}
			if createdRoot {
				_ = v.Remove(failedRootDir)
			}
		}
	}()

	destination := srcPath
	fromFailed := path.Dir(srcPath) == failedFetchDir
	if !fromFailed {
		if destination, err = v.freePath(failedFetchDir, path.Base(srcPath)); err != nil {
			return EnrichApplyResult{}, err
		}
	}
	err = v.moveFile(Bookmark{Path: srcPath, Revision: revision}, destination, func(current []byte) ([]byte, error) {
		return appendFetchFailure(current, reason, when, fromFailed)
	})
	if err != nil {
		return EnrichApplyResult{}, err
	}
	return EnrichApplyResult{Status: "failed", Path: destination}, nil
}

func appendFetchFailure(raw []byte, reason string, when time.Time, fromFailed bool) ([]byte, error) {
	opening, header, closing, body, eol, ok := splitEditRecord(raw)
	if !ok {
		return nil, ErrMoveConflict
	}
	stamp := fmt.Sprintf("## Fetch failed (%s)%s%s%s%s", when.Format(time.RFC3339), eol, eol, reason, eol)
	if !strings.HasSuffix(closing, "\n") {
		closing = "---" + eol
	}
	if idx := strings.Index(body, notesMarker); idx >= 0 {
		managed := strings.TrimRight(body[:idx], "\r\n")
		tail := body[idx:]
		var out strings.Builder
		if managed == "" {
			out.WriteString(eol)
			out.WriteString(stamp)
			out.WriteString(eol)
		} else {
			out.WriteString(managed)
			out.WriteString(eol)
			out.WriteString(eol)
			out.WriteString(stamp)
			out.WriteString(eol)
		}
		out.WriteString(tail)
		return []byte(opening + header + closing + out.String()), nil
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return []byte(opening + header + closing + eol + stamp), nil
	}
	// A record that is already in _failed keeps its whole history above any new marker.
	if fromFailed {
		existing := strings.TrimRight(body, "\r\n")
		return []byte(opening + header + closing + existing + eol + eol + stamp), nil
	}
	// Preserve unmarked capture body verbatim below the notes marker.
	return []byte(opening + header + closing + eol + stamp + eol + notesMarker + eol + body), nil
}

func (v *Vault) fileEnrichedCapture(data Snapshot, req EnrichApply, fm captureFrontmatter) (EnrichApplyResult, error) {
	readme, err := v.collectionReadme(data, req.Collection)
	if err != nil {
		return EnrichApplyResult{}, ErrFilingOptions
	}
	savedURL := fm.URL
	if req.URL != "" {
		if !validCaptureURL(req.URL) {
			return EnrichApplyResult{}, ErrInvalidCaptureURL
		}
		savedURL = req.URL
	}
	if v.findVerifiedFiledURL(data, savedURL) != "" {
		return EnrichApplyResult{}, ErrDuplicateURL
	}
	registryRaw, _, _, registry, err := v.readTagRegistry()
	if err != nil {
		return EnrichApplyResult{}, err
	}
	if req.RegistryRevision != Revision(registryRaw) {
		return EnrichApplyResult{}, ErrTagStale
	}
	tags := []string{}
	for _, tag := range req.Tags {
		if tagIndex(registry, tag) < 0 {
			return EnrichApplyResult{}, ErrFilingOptions
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	slices.Sort(tags)

	title := cleanSingleLine(req.Title, 300)
	if title == "" {
		return EnrichApplyResult{}, ErrEnrichInput
	}
	if strings.Contains(req.Description, notesMarker) {
		return EnrichApplyResult{}, ErrDescriptionMarker
	}
	desc := cleanSingleLine(req.Description, 500)
	ogImage := strings.TrimSpace(req.OGImage)
	if ogImage != "" && !validCaptureURL(ogImage) {
		return EnrichApplyResult{}, ErrEnrichInput
	}
	author := cleanSingleLine(req.Author, 200)
	published := cleanSingleLine(req.Published, 80)
	if req.Confidence != nil && (*req.Confidence < 0 || *req.Confidence > 1) {
		return EnrichApplyResult{}, ErrEnrichInput
	}

	destination, err := v.chooseFiledPath(req.Collection, title, savedURL)
	if err != nil {
		return EnrichApplyResult{}, err
	}

	// Keep every import hint that this filing does not use, and send the bookmark to review.
	lookup, _ := buildTagMatcher(registry)
	proposed := []string{}
	for _, hint := range fm.ImportedTags {
		if hint = strings.TrimSpace(hint); hint != "" && !slices.Contains(tags, lookup[strings.ToLower(hint)]) && !slices.Contains(proposed, hint) {
			proposed = append(proposed, hint)
		}
	}
	chosen := []CollectionBoundary{{Name: req.Collection, Heading: collectionHeading(string(readme))}}
	hint, _ := matchExistingCollection(fm.ImportedCollection, chosen)
	if hint == "" {
		hint, _ = matchCollectionHeading(fm.ImportedCollection, chosen)
	}
	keepCollection := fm.ImportedCollection != "" && hint == "" && !isUnsortedHint(fm.ImportedCollection)
	keepTags := false
	if req.Confirmed {
		// The user decided about these hints. Keep the unused ones as history, not as open questions.
		req.NeedsReview = false
		keepTags, proposed = len(proposed) > 0, nil
	} else if len(proposed) > 0 || keepCollection {
		req.NeedsReview = true
	}
	// Tags that the user already wrote stay first.
	existing := slices.DeleteFunc(slices.Clone(fm.Tags), func(tag string) bool { return tag == "" })
	for _, tag := range tags {
		if !slices.Contains(existing, tag) {
			existing = append(existing, tag)
		}
	}
	tags = existing

	now := time.Now().Format(time.RFC3339)
	fields := enrichedFields{title: title, desc: desc, tags: tags, proposedTags: proposed, keepImportedCollection: keepCollection, keepImportedTags: keepTags,
		ogImage: ogImage, author: author, published: published, enrichedAt: now, needsReview: req.NeedsReview, confidence: req.Confidence}
	if savedURL != fm.URL {
		fields.url, fields.capturedURL = savedURL, fm.URL
	}
	err = v.moveFile(Bookmark{Path: req.Path, Revision: req.Revision}, destination, func(current []byte) ([]byte, error) {
		if _, err := v.collectionReadme(data, req.Collection); err != nil {
			return nil, ErrFilingOptions
		}
		curRegRaw, _, _, _, err := v.readTagRegistry()
		if err != nil {
			return nil, err
		}
		if req.RegistryRevision != Revision(curRegRaw) {
			return nil, ErrTagStale
		}
		return buildEnrichedRecord(current, fields)
	})
	if err != nil {
		return EnrichApplyResult{}, err
	}
	return EnrichApplyResult{Status: "filed", Path: destination, NeedsReview: req.NeedsReview}, nil
}

func (v *Vault) chooseFiledPath(collection, title, rawURL string) (string, error) {
	slug := slugifyTitle(title)
	digest := sha1.Sum([]byte(rawURL))
	if slug == "" {
		slug = fmt.Sprintf("%x", digest[:6])
	}
	candidates := []string{
		path.Join(collection, slug+".md"),
		path.Join(collection, fmt.Sprintf("%s-%x.md", slug, digest[:3])),
	}
	for i := 2; i <= 100; i++ {
		candidates = append(candidates, path.Join(collection, fmt.Sprintf("%s-%x-%d.md", slug, digest[:3], i)))
	}
	for _, candidate := range candidates {
		if _, err := v.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", ErrMoveConflict
}

func slugifyTitle(title string) string {
	slug := strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
	if len(slug) > 80 {
		slug = slug[:80]
	}
	return strings.Trim(slug, "-")
}

type enrichedFields struct {
	title, desc                            string
	tags, proposedTags                     []string
	keepImportedCollection                 bool
	keepImportedTags                       bool
	ogImage, author, published, enrichedAt string
	needsReview                            bool
	confidence                             *float64
	url, capturedURL                       string // both empty unless the user replaced the saved URL
}

func buildEnrichedRecord(raw []byte, f enrichedFields) ([]byte, error) {
	opening, header, closing, body, eol, ok := splitEditRecord(raw)
	if !ok {
		return nil, ErrMoveConflict
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(header), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || reviewUnsupportedYAML(&doc) {
		return nil, ErrMoveConflict
	}
	mapping := doc.Content[0]
	set := func(key string, value any) error {
		var n yaml.Node
		if err := n.Encode(value); err != nil {
			return err
		}
		if key == "tags" || key == "proposed_tags" {
			n.Style = yaml.FlowStyle
		}
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				old := mapping.Content[i+1]
				n.HeadComment, n.LineComment, n.FootComment = old.HeadComment, old.LineComment, old.FootComment
				mapping.Content[i+1] = &n
				return nil
			}
		}
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &n)
		return nil
	}
	hasKey := func(key string) bool {
		return yamlField(mapping, key) != nil
	}
	remove := func(key string) {
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
				return
			}
		}
	}

	// Keep the saved url unless the user chose another one. Preserve unknown metadata, comments, and
	// web_search.
	if f.url != "" {
		if err := set("url", f.url); err != nil {
			return nil, err
		}
		if err := set("captured_url", f.capturedURL); err != nil {
			return nil, err
		}
	}
	if err := set("title", f.title); err != nil {
		return nil, err
	}
	if err := set("tags", f.tags); err != nil {
		return nil, err
	}
	if !hasKey("captured") {
		if err := set("captured", f.enrichedAt); err != nil {
			return nil, err
		}
	}
	if err := set("enriched", f.enrichedAt); err != nil {
		return nil, err
	}
	if !hasKey("status") {
		if err := set("status", "active"); err != nil {
			return nil, err
		}
	}
	if !hasKey("source") {
		if err := set("source", "cli"); err != nil {
			return nil, err
		}
	}
	if f.ogImage != "" {
		if err := set("og_image", f.ogImage); err != nil {
			return nil, err
		}
	}
	if f.author != "" {
		if err := set("author", f.author); err != nil {
			return nil, err
		}
	}
	if f.published != "" {
		if err := set("published", f.published); err != nil {
			return nil, err
		}
	}
	if f.needsReview {
		if err := set("needs_review", true); err != nil {
			return nil, err
		}
		if f.confidence != nil {
			if err := set("confidence", *f.confidence); err != nil {
				return nil, err
			}
		}
	} else {
		remove("needs_review")
		remove("confidence")
	}
	if len(f.proposedTags) > 0 {
		proposed := f.proposedTags
		if node := yamlField(mapping, "proposed_tags"); node != nil {
			var earlier []string
			if node.Decode(&earlier) != nil {
				return nil, ErrMoveConflict
			}
			for _, tag := range proposed {
				if !slices.Contains(earlier, tag) {
					earlier = append(earlier, tag)
				}
			}
			proposed = earlier
		}
		if err := set("proposed_tags", proposed); err != nil {
			return nil, err
		}
	}
	if !f.keepImportedTags {
		remove("imported_tags")
	}
	if !f.keepImportedCollection {
		remove("imported_collection")
	}

	// Keep other text that is already above the marker. A user can add it to a failure record.
	managed, _, marked := strings.Cut(body, notesMarker)
	desc := inertMarkdown(f.desc)
	if earlier := strings.TrimSpace(stripFailureStamps(managed)); marked && earlier != "" {
		if desc != "" {
			desc += eol + eol
		}
		desc += earlier
	}
	if desc != "" {
		remove("blurb")
	}

	encoded, err := marshalHeader(&doc)
	if err != nil {
		return nil, err
	}
	newHeader := strings.ReplaceAll(string(encoded), "\n", eol)
	if !strings.HasSuffix(closing, "\n") {
		closing = "---" + eol
	}

	managedPrefix := ""
	if desc != "" {
		managedPrefix = eol + desc + eol + eol
	}
	if marked {
		return []byte(opening + newHeader + closing + managedPrefix + body[len(managed):]), nil
	}
	if strings.TrimSpace(stripFailureStamps(body)) == "" {
		return []byte(opening + newHeader + closing + managedPrefix + notesMarker + eol), nil
	}
	// Keep an unmarked body verbatim below the marker, including text added to a failure record.
	return []byte(opening + newHeader + closing + managedPrefix + notesMarker + eol + body), nil
}

var htmlTagStart = regexp.MustCompile(`<([A-Za-z/!])`)

// inertMarkdown stops a page description from loading remote images or HTML in a Markdown editor.
func inertMarkdown(desc string) string {
	desc = htmlTagStart.ReplaceAllString(strings.ReplaceAll(desc, "![", "! ["), "‹$1")
	return strings.TrimLeft(desc, "# ")
}

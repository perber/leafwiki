package pages

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/perber/wiki/internal/core/revision"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	httpmetrics "github.com/perber/wiki/internal/http/metrics"
	"github.com/perber/wiki/internal/links"
	"github.com/perber/wiki/internal/wiki/pagesave"
)

const (
	RefactorKindRename = "rename"
	RefactorKindMove   = "move"
)

// RefactorPreviewInput is the input for PreviewPageRefactorUseCase.
type RefactorPreviewInput struct {
	PageID      string
	Kind        string
	Title       string
	Slug        string
	Content     *string
	NewParentID *string
}

// RefactorPreview is the result of a refactor preview operation.
type RefactorPreview struct {
	Kind          string                 `json:"kind"`
	PageID        string                 `json:"pageId"`
	OldPath       string                 `json:"oldPath"`
	NewPath       string                 `json:"newPath"`
	AffectedPages []RefactorAffectedPage `json:"affectedPages"`
	Counts        RefactorPreviewCounts  `json:"counts"`
	Warnings      []string               `json:"warnings"`
}

// RefactorPreviewCounts holds aggregated counts for the preview.
type RefactorPreviewCounts struct {
	AffectedPages int `json:"affectedPages"`
	MatchedLinks  int `json:"matchedLinks"`
}

// RefactorAffectedPage describes a page that has links affected by the refactor.
type RefactorAffectedPage struct {
	FromPageID   string   `json:"fromPageId"`
	FromTitle    string   `json:"fromTitle"`
	FromPath     string   `json:"fromPath"`
	MatchedPaths []string `json:"matchedPaths"`
	Warnings     []string `json:"warnings"`
}

// RefactorApplyInput extends the preview with apply options.
type RefactorApplyInput struct {
	UserID  string
	Version string
	RefactorPreviewInput
	RewriteLinks bool
	// Position is the target sibling index for RefactorKindMove; nil appends at the end.
	Position *int
}

// PreviewPageRefactorUseCase computes what would change if a refactor is applied.
type PreviewPageRefactorUseCase struct {
	tree  *tree.TreeService
	slug  *tree.SlugService
	links *links.LinkService
	log   *slog.Logger
}

// NewPreviewPageRefactorUseCase constructs a PreviewPageRefactorUseCase.
func NewPreviewPageRefactorUseCase(
	t *tree.TreeService,
	s *tree.SlugService,
	l *links.LinkService,
	log *slog.Logger,
) *PreviewPageRefactorUseCase {
	return &PreviewPageRefactorUseCase{tree: t, slug: s, links: l, log: log}
}

// Execute computes the refactor preview without making changes.
func (uc *PreviewPageRefactorUseCase) Execute(_ context.Context, in RefactorPreviewInput) (*RefactorPreview, error) {
	page, err := uc.tree.GetPage(in.PageID)
	if err != nil {
		return nil, err
	}

	oldPath := page.CalculatePath()
	newPath, err := uc.computeTargetPath(page, in)
	if err != nil {
		return nil, err
	}

	excludeIDs := subtreeIDSet(page.PageNode)
	// For renames that change the title, also surface pages that reference the
	// old title via [[OldTitle]] wiki-link sentinels.
	affectedPages, matchedLinks, err := uc.getAffectedPages(oldPath, page.Title, excludeIDs, sentinelTitleForRefactor(page, in))
	if err != nil {
		return nil, err
	}

	return &RefactorPreview{
		Kind:          in.Kind,
		PageID:        in.PageID,
		OldPath:       oldPath,
		NewPath:       newPath,
		AffectedPages: affectedPages,
		Counts: RefactorPreviewCounts{
			AffectedPages: len(affectedPages),
			MatchedLinks:  matchedLinks,
		},
		Warnings: collectPreviewWarnings(affectedPages),
	}, nil
}

func (uc *PreviewPageRefactorUseCase) computeTargetPath(page *tree.Page, in RefactorPreviewInput) (string, error) {
	switch in.Kind {
	case RefactorKindRename:
		ve := sharederrors.NewValidationErrors()
		if in.Title == "" {
			ve.Add("title", "Title must not be empty")
		}
		if err := uc.slug.IsValidSlug(in.Slug); err != nil {
			ve.Add("slug", err.Error())
		}
		if ve.HasErrors() {
			return "", ve
		}
		if err := checkSlugChange(uc.slug, "slug", page.Parent, page.PageNode, in.Slug); err != nil {
			return "", err
		}
		parentPath := ""
		if page.Parent != nil {
			parentPath = page.Parent.CalculatePath()
		}
		if parentPath == "" {
			return "/" + in.Slug, nil
		}
		return parentPath + "/" + in.Slug, nil

	case RefactorKindMove:
		parentID := ""
		if in.NewParentID != nil {
			parentID = *in.NewParentID
		}
		if err := checkSlugChange(uc.slug, "", parentNode(uc.tree, in.NewParentID), page.PageNode, page.Slug); err != nil {
			return "", err
		}
		parentPath, err := uc.resolveParentPath(parentID)
		if err != nil {
			return "", err
		}
		if parentPath == "" {
			return "/" + page.Slug, nil
		}
		return parentPath + "/" + page.Slug, nil

	default:
		return "", fmt.Errorf("unsupported refactor kind: %s", in.Kind)
	}
}

func (uc *PreviewPageRefactorUseCase) resolveParentPath(parentID string) (string, error) {
	if parentID == "" || parentID == "root" {
		return "", nil
	}
	parent, err := uc.tree.GetPage(parentID)
	if err != nil {
		return "", err
	}
	return parent.CalculatePath(), nil
}

func (uc *PreviewPageRefactorUseCase) getAffectedPages(oldPath string, pageTitle string, excludeIDs map[string]struct{}, sentinelTitle string) ([]RefactorAffectedPage, int, error) {
	if uc.links == nil {
		return nil, 0, nil
	}
	matches, err := uc.links.GetRefactorMatchesForPrefix(oldPath)
	if err != nil {
		return nil, 0, err
	}

	grouped := make(map[string]*RefactorAffectedPage)
	totalMatches := 0
	for _, match := range matches {
		if _, excluded := excludeIDs[match.FromPageID]; excluded {
			continue
		}
		fromPath := ""
		if page, err := uc.tree.GetPage(match.FromPageID); err == nil && page != nil {
			fromPath = page.CalculatePath()
		}
		item, ok := grouped[match.FromPageID]
		if !ok {
			item = &RefactorAffectedPage{
				FromPageID: match.FromPageID,
				FromTitle:  match.FromTitle,
				FromPath:   fromPath,
			}
			grouped[match.FromPageID] = item
		}
		if !containsString(item.MatchedPaths, match.ToPath) {
			item.MatchedPaths = append(item.MatchedPaths, match.ToPath)
		}
		totalMatches++
	}

	// For title-changing renames, also include pages that reference the old
	// title via [[OldTitle]] wiki-link sentinels (not matched by path prefix).
	if sentinelTitle != "" {
		// If multiple pages share the old title the [[OldTitle]] sentinel is
		// ambiguous. After the rename the title will belong to fewer pages and
		// ReconcileTitle will resolve the sentinel
		// automatically. Showing these links in the refactor preview would be
		// misleading — skip them.
		if len(uc.tree.FindPagesByTitle(sentinelTitle)) <= 1 {
			sentinelIDs, err := uc.links.GetRefactorSourcePageIDsForWikiLinkTitle(sentinelTitle)
			if err != nil {
				return nil, 0, err
			}
			wikiLinkSyntax := "[[" + sentinelTitle + "]]"
			for _, id := range sentinelIDs {
				if _, excluded := excludeIDs[id]; excluded {
					continue
				}
				if _, already := grouped[id]; already {
					// Already found via path-prefix query; wiki-link annotation
					// is handled in the items loop below.
					continue
				}
				fromPath := ""
				fromTitle := ""
				if p, err := uc.tree.GetPage(id); err == nil && p != nil {
					fromPath = p.CalculatePath()
					fromTitle = p.Title
				}
				grouped[id] = &RefactorAffectedPage{
					FromPageID:   id,
					FromTitle:    fromTitle,
					FromPath:     fromPath,
					MatchedPaths: []string{wikiLinkSyntax},
				}
				totalMatches++
			}
		}
	}

	engine := links.NewMarkdownRefactorEngine()
	finder := links.CompileWikiLinkFinder(oldPath, pageTitle)
	items := make([]RefactorAffectedPage, 0, len(grouped))
	for _, item := range grouped {
		sourcePage, err := uc.tree.GetPage(item.FromPageID)
		if err != nil {
			return nil, 0, err
		}

		// Replace raw route paths in matchedPaths with their wiki-link syntax
		// when the page content uses [[Title]] or [[path/hint]] instead of
		// a standard markdown link.
		wikiLinks := engine.FindWikiLinksPrecompiled(sourcePage.Content, finder)
		for _, wl := range wikiLinks {
			if !containsString(item.MatchedPaths, wl) {
				item.MatchedPaths = append(item.MatchedPaths, wl)
			}
			// Remove the raw route path entry that the wiki-link replaces.
			item.MatchedPaths = removeString(item.MatchedPaths, oldPath)
		}

		rules := []links.RewriteRule{{OldPath: oldPath, NewPath: oldPath}}
		result := engine.Rewrite(sourcePage.Content, sourcePage.CalculatePath(), rules)
		for _, w := range result.Warnings {
			if !containsString(item.Warnings, w.Message) {
				item.Warnings = append(item.Warnings, w.Message)
			}
		}
		sort.Strings(item.MatchedPaths)
		sort.Strings(item.Warnings)
		item.MatchedPaths = ensureStrings(item.MatchedPaths)
		item.Warnings = ensureStrings(item.Warnings)
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].FromTitle == items[j].FromTitle {
			return items[i].FromPath < items[j].FromPath
		}
		return items[i].FromTitle < items[j].FromTitle
	})
	return items, totalMatches, nil
}

// ─── ApplyPageRefactorUseCase ────────────────────────────────────────────────

// ApplyPageRefactorUseCase applies a rename or move with optional link rewriting.
type ApplyPageRefactorUseCase struct {
	tree     *tree.TreeService
	slug     *tree.SlugService
	revision *revision.Service
	links    *links.LinkService
	log      *slog.Logger
	preview  *PreviewPageRefactorUseCase
	metrics  *httpmetrics.HTTPMetrics
}

// NewApplyPageRefactorUseCase constructs an ApplyPageRefactorUseCase.
func NewApplyPageRefactorUseCase(
	t *tree.TreeService,
	s *tree.SlugService,
	r *revision.Service,
	l *links.LinkService,
	log *slog.Logger,
	metrics *httpmetrics.HTTPMetrics,
) *ApplyPageRefactorUseCase {
	return &ApplyPageRefactorUseCase{
		tree:     t,
		slug:     s,
		revision: r,
		links:    l,
		log:      log,
		preview:  NewPreviewPageRefactorUseCase(t, s, l, log),
		metrics:  metrics,
	}
}

// Execute applies the refactor operation to the page tree.
func (uc *ApplyPageRefactorUseCase) Execute(ctx context.Context, in RefactorApplyInput) (*tree.Page, error) {
	started := time.Now()
	plan, err := uc.buildApplyPlan(in)
	if err != nil {
		return nil, err
	}

	snapshots, err := uc.captureSnapshots(plan.page, in)
	if err != nil {
		return nil, err
	}

	// The rule is built before the target changes, but applied only after the
	// update or move has passed its version check: a rejected refactor must not
	// leave other pages linking to a path the target never moved to.
	incomingRule := links.RewriteRule{OldPath: plan.oldPath, NewPath: plan.newPath}
	if in.Kind == RefactorKindRename && in.Title != plan.page.Title {
		incomingRule.OldTitle = plan.page.Title
		incomingRule.NewTitle = in.Title
	}

	o := pagesave.NewPageSaveOrchestrator(
		uc.metrics,
		pagesave.NewLinkIndexSideEffect(uc.links, uc.log, uc.metrics),
		pagesave.NewRevisionSideEffect(uc.revision, uc.log, uc.metrics),
	)

	switch in.Kind {
	case RefactorKindRename:
		updateStepStarted := time.Now()
		updateUC := NewUpdatePageUseCase(uc.tree, uc.slug, o, uc.log, uc.metrics)
		updated, err := updateUC.Execute(ctx, UpdatePageInput{
			UserID:  in.UserID,
			ID:      in.PageID,
			Version: in.Version,
			Title:   in.Title,
			Slug:    in.Slug,
			Content: in.Content,
			Kind:    kindPage(),
		})
		uc.metrics.ObserveRefactorStep(in.Kind, "update_target_page", updateStepStarted)
		if err != nil {
			return nil, err
		}
		return uc.finishPathChange(in, plan, snapshots, incomingRule, updated.Page.ID, started)

	case RefactorKindMove:
		parentID := ""
		if in.NewParentID != nil {
			parentID = *in.NewParentID
		}
		moveStepStarted := time.Now()
		moveUC := NewMovePageUseCase(uc.tree, o, uc.log, uc.metrics)
		err := moveUC.Execute(ctx, MovePageInput{UserID: in.UserID, ID: in.PageID, Version: in.Version, ParentID: parentID, Position: in.Position})
		uc.metrics.ObserveRefactorStep(in.Kind, "move_target_page", moveStepStarted)
		if err != nil {
			return nil, err
		}
		return uc.finishPathChange(in, plan, snapshots, incomingRule, in.PageID, started)

	default:
		return nil, fmt.Errorf("unsupported refactor kind: %s", in.Kind)
	}
}

// finishPathChange runs the steps rename and move share once the target page
// itself has been updated: rewrite incoming links, fix links inside the
// subtree whose path changed, refresh the link state of pages whose incoming
// links were rewritten, and reload the target page.
func (uc *ApplyPageRefactorUseCase) finishPathChange(in RefactorApplyInput, plan *applyRefactorPlan, snapshots []pathChangeSnapshot, incomingRule links.RewriteRule, pageID string, started time.Time) (*tree.Page, error) {
	if in.RewriteLinks {
		stepStarted := time.Now()
		err := uc.rewriteAffectedPages(in.UserID, plan.affectedPageIDs, []links.RewriteRule{incomingRule})
		uc.metrics.ObserveRefactorStep(in.Kind, "rewrite_affected_pages", stepStarted)
		if err != nil {
			return nil, err
		}
	}
	subtreeStepStarted := time.Now()
	err := uc.rewritePathChangedSubtree(in.UserID, snapshots, plan.oldPath, plan.newPath)
	uc.metrics.ObserveRefactorStep(in.Kind, "rewrite_path_changed_subtree", subtreeStepStarted)
	if err != nil {
		return nil, err
	}
	if in.RewriteLinks {
		refreshStepStarted := time.Now()
		err := uc.refreshAffectedPageLinks(plan.affectedPageIDs)
		uc.metrics.ObserveRefactorStep(in.Kind, "refresh_affected_links", refreshStepStarted)
		if err != nil {
			return nil, err
		}
	}
	page, err := uc.tree.GetPage(pageID)
	if err == nil {
		uc.metrics.ObserveRefactor(in.Kind, in.RewriteLinks, plan.affectedPages, plan.matchedLinks, started)
	}
	return page, err
}

type applyRefactorPlan struct {
	page            *tree.Page
	oldPath         string
	newPath         string
	affectedPageIDs []string
	affectedPages   int
	matchedLinks    int
}

func (uc *ApplyPageRefactorUseCase) buildApplyPlan(in RefactorApplyInput) (*applyRefactorPlan, error) {
	page, err := uc.tree.GetPage(in.PageID)
	if err != nil {
		return nil, err
	}

	oldPath := page.CalculatePath()
	newPath, err := uc.preview.computeTargetPath(page, in.RefactorPreviewInput)
	if err != nil {
		return nil, err
	}

	plan := &applyRefactorPlan{
		page:    page,
		oldPath: oldPath,
		newPath: newPath,
	}

	if !in.RewriteLinks || uc.links == nil {
		return plan, nil
	}

	affectedPages, matchedLinks, err := uc.preview.getAffectedPages(oldPath, page.Title, subtreeIDSet(page.PageNode), sentinelTitleForRefactor(page, in.RefactorPreviewInput))
	if err != nil {
		return nil, err
	}
	plan.affectedPages = len(affectedPages)
	plan.matchedLinks = matchedLinks

	pageIDs, err := uc.links.GetRefactorSourcePageIDsForPrefix(oldPath)
	if err != nil {
		return nil, err
	}

	excludeIDs := subtreeIDSet(page.PageNode)
	plan.affectedPageIDs = make([]string, 0, len(pageIDs))
	for _, pageID := range pageIDs {
		if _, excluded := excludeIDs[pageID]; excluded {
			continue
		}
		plan.affectedPageIDs = append(plan.affectedPageIDs, pageID)
	}

	// For renames that change the title, also find pages that reference the old
	// title via a sentinel (wikilink:OldTitle). These are stored as sentinels and
	// are not found by the prefix-based lookup above.
	if in.Kind == RefactorKindRename && in.Title != plan.page.Title {
		// If multiple pages share the old title the sentinel is ambiguous.
		// ReconcileTitle resolves it automatically after the
		// rename — including them here would silently rewrite links the user
		// never approved (preview showed 0 affected pages for this case).
		if len(uc.tree.FindPagesByTitle(plan.page.Title)) <= 1 {
			sentinelIDs, err := uc.links.GetRefactorSourcePageIDsForWikiLinkTitle(plan.page.Title)
			if err != nil {
				return nil, err
			}
			for _, id := range sentinelIDs {
				if _, excluded := excludeIDs[id]; excluded {
					continue
				}
				if !containsString(plan.affectedPageIDs, id) {
					plan.affectedPageIDs = append(plan.affectedPageIDs, id)
				}
			}
		}
	}

	return plan, nil
}

// sentinelTitleForRefactor returns the old title whose [[OldTitle]] sentinels a
// title-changing rename affects, or "" when the refactor keeps the title.
func sentinelTitleForRefactor(page *tree.Page, in RefactorPreviewInput) string {
	if in.Kind == RefactorKindRename && in.Title != page.Title {
		return page.Title
	}
	return ""
}

type pathChangeSnapshot struct {
	PageID   string
	OldPath  string
	Content  string
	RootPage bool
}

func (uc *ApplyPageRefactorUseCase) captureSnapshots(page *tree.Page, in RefactorApplyInput) ([]pathChangeSnapshot, error) {
	ids := collectSubtreeIDs(page.PageNode)
	if len(ids) == 0 {
		ids = []string{in.PageID}
	}
	pages, errs := uc.tree.GetPages(ids)
	snapshots := make([]pathChangeSnapshot, 0, len(ids))
	for i, p := range pages {
		if errs[i] != nil {
			return nil, errs[i]
		}
		content := p.Content
		if ids[i] == in.PageID && in.Content != nil {
			content = *in.Content
		}
		snapshots = append(snapshots, pathChangeSnapshot{
			PageID: p.ID, OldPath: p.CalculatePath(), Content: content, RootPage: ids[i] == in.PageID,
		})
	}
	return snapshots, nil
}

func (uc *ApplyPageRefactorUseCase) rewriteAffectedPages(userID string, affectedPageIDs []string, rules []links.RewriteRule) error {
	engine := links.NewMarkdownRefactorEngine()
	compiledWikiRewrites := links.CompileWikiLinkRewrites(rules)

	uc.log.Debug("rewriting wiki-links in affected pages", "pages", len(affectedPageIDs), "rules", len(rules))

	var rewrites []contentRewrite
	pagesByID := uc.loadPagesByID(affectedPageIDs, "failed to get page for link rewrite, skipping")

	for _, pageID := range affectedPageIDs {
		page, ok := pagesByID[pageID]
		if !ok {
			continue
		}
		mdResult := engine.Rewrite(page.Content, page.CalculatePath(), rules)
		wikiResult := engine.RewriteWikiLinksPrecompiled(mdResult.Content, compiledWikiRewrites)
		newContent := wikiResult.Content
		if mdResult.Count() == 0 && wikiResult.Count() == 0 || newContent == page.Content {
			continue
		}
		rewrites = append(rewrites, contentRewrite{page: page, content: newContent})
	}

	if len(rewrites) == 0 {
		return nil
	}

	updatedPages := uc.persistContentRewrites(userID, rewrites, "failed to rewrite links in page")

	if uc.links != nil && len(updatedPages) > 0 {
		if err := uc.links.UpdateRewrittenLinksAndHealForPages(updatedPages, rules); err != nil {
			uc.log.Warn(
				"failed to update link index after rewrite",
				"pageCount", len(updatedPages),
				"pageIDSample", samplePageIDs(updatedPages, 5),
				"error", err,
			)
		}
	}
	return nil
}

// contentRewrite is a page whose content a refactor step replaces.
type contentRewrite struct {
	page    *tree.Page
	content string
}

// persistContentRewrites writes all rewrites in one bulk update and records a
// content revision for each page that was written. A page whose write fails is
// logged with writeFailedMsg and left out of the returned pages; callers then
// update the link index for the returned pages in their own way.
func (uc *ApplyPageRefactorUseCase) persistContentRewrites(userID string, rewrites []contentRewrite, writeFailedMsg string) []*tree.Page {
	bulk := make([]tree.BulkContentUpdate, 0, len(rewrites))
	for _, r := range rewrites {
		bulk = append(bulk, tree.BulkContentUpdate{ID: r.page.ID, Content: r.content})
	}

	errs := uc.tree.BulkUpdateContent(userID, bulk)
	updatedPages := make([]*tree.Page, 0, len(rewrites))
	for i, r := range rewrites {
		if errs[i] != nil {
			uc.log.Warn(writeFailedMsg, "pageID", r.page.ID, "error", errs[i])
			continue
		}
		updatedPages = append(updatedPages, &tree.Page{
			PageNode: r.page.PageNode,
			Content:  r.content,
		})
	}

	if uc.revision != nil {
		revErrs := uc.revision.RecordContentUpdates(updatedPages, userID, "")
		for i, err := range revErrs {
			if err != nil {
				uc.log.Warn("failed to record content revision", "pageID", updatedPages[i].ID, "error", err)
			}
		}
	}
	return updatedPages
}

func (uc *ApplyPageRefactorUseCase) refreshAffectedPageLinks(pageIDs []string) error {
	if uc.links == nil || len(pageIDs) == 0 {
		return nil
	}

	pagesByID := uc.loadPagesByID(pageIDs, "failed to get page for link refresh, skipping")
	currentPages := make([]*tree.Page, 0, len(pageIDs))
	for _, pageID := range pageIDs {
		page, ok := pagesByID[pageID]
		if !ok {
			continue
		}
		currentPages = append(currentPages, page)
	}

	if len(currentPages) == 0 {
		return nil
	}

	return uc.links.UpdateLinksAndHealForPages(currentPages)
}

func (uc *ApplyPageRefactorUseCase) rewritePathChangedSubtree(userID string, snapshots []pathChangeSnapshot, oldPath, newPath string) error {
	engine := links.NewMarkdownRefactorEngine()
	rules := []links.RewriteRule{{OldPath: oldPath, NewPath: newPath}}

	var rewrites []contentRewrite

	pageIDs := make([]string, 0, len(snapshots))
	for _, snap := range snapshots {
		pageIDs = append(pageIDs, snap.PageID)
	}
	pagesByID := uc.loadPagesByID(pageIDs, "failed to get subtree page for link rewrite, skipping")

	for _, snap := range snapshots {
		current, ok := pagesByID[snap.PageID]
		if !ok {
			continue
		}
		currentPath := current.CalculatePath()
		// First, fix relative links whose base path changed because the page moved.
		relResult := engine.RewriteRelativeLinksForPathChange(snap.Content, snap.OldPath, currentPath, rules)
		// Then, fix absolute links within the moved subtree (e.g. /old/sub → /new/sub).
		// RewriteRelativeLinksForPathChange skips absolute links, so they need a
		// second pass. Using the new current path is safe here: relative links were
		// already corrected in the first pass and will not match the old-path rules.
		// Skip pass 2 when the content cannot contain any matching absolute links.
		finalContent := relResult.Content
		if strings.Contains(relResult.Content, oldPath) {
			finalContent = engine.Rewrite(relResult.Content, currentPath, rules).Content
		}
		if finalContent == current.Content {
			continue
		}
		rewrites = append(rewrites, contentRewrite{page: current, content: finalContent})
	}

	if len(rewrites) == 0 {
		return nil
	}

	updatedPages := uc.persistContentRewrites(userID, rewrites, "failed to rewrite relative links in subtree page")

	if uc.links != nil && len(updatedPages) > 0 {
		if err := uc.links.UpdateLinksAndHealForPages(updatedPages); err != nil {
			uc.log.Warn(
				"failed to update link index after subtree rewrite",
				"pageCount", len(updatedPages),
				"pageIDSample", samplePageIDs(updatedPages, 5),
				"error", err,
			)
		}
	}
	return nil
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func subtreeIDSet(node *tree.PageNode) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, id := range collectSubtreeIDs(node) {
		ids[id] = struct{}{}
	}
	return ids
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func removeString(values []string, target string) []string {
	out := values[:0]
	for _, v := range values {
		if v != target {
			out = append(out, v)
		}
	}
	return out
}

func ensureStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func samplePageIDs(pages []*tree.Page, limit int) []string {
	if limit <= 0 || len(pages) == 0 {
		return []string{}
	}
	if len(pages) < limit {
		limit = len(pages)
	}

	ids := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		if pages[i] == nil {
			continue
		}
		ids = append(ids, pages[i].ID)
	}
	return ids
}

func (uc *ApplyPageRefactorUseCase) loadPagesByID(ids []string, warningMessage string) map[string]*tree.Page {
	if len(ids) == 0 {
		return map[string]*tree.Page{}
	}

	pages, errs := uc.tree.GetPages(ids)
	loaded := make(map[string]*tree.Page, len(ids))
	for i, id := range ids {
		if errs[i] != nil {
			uc.log.Warn(warningMessage, "pageID", id, "error", errs[i])
			continue
		}
		if pages[i] == nil {
			continue
		}
		loaded[id] = pages[i]
	}

	return loaded
}

func collectPreviewWarnings(pages []RefactorAffectedPage) []string {
	var warnings []string
	for _, p := range pages {
		for _, w := range p.Warnings {
			if !containsString(warnings, w) {
				warnings = append(warnings, w)
			}
		}
	}
	sort.Strings(warnings)
	return ensureStrings(warnings)
}

func kindPage() *tree.NodeKind {
	k := tree.NodeKindPage
	return &k
}

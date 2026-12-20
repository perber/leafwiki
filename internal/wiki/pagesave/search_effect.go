package pagesave

import (
	"context"
	"log/slog"
	"strings"

	"github.com/perber/wiki/internal/core/tree"
	httpmetrics "github.com/perber/wiki/internal/http/metrics"
	"github.com/perber/wiki/internal/search"
)

// SearchIndexSideEffect updates the search index after every page mutation.
type SearchIndexSideEffect struct {
	index   *search.SQLiteIndex
	tree    *tree.TreeService // only used to read every page (collectInputs)
	log     *slog.Logger
	metrics *httpmetrics.HTTPMetrics
}

func NewSearchIndexSideEffect(index *search.SQLiteIndex, treeService *tree.TreeService, log *slog.Logger, metrics *httpmetrics.HTTPMetrics) *SearchIndexSideEffect {
	if log == nil {
		log = slog.Default()
	}
	return &SearchIndexSideEffect{index: index, tree: treeService, log: log, metrics: metrics}
}

func (e *SearchIndexSideEffect) Name() string {
	return "search"
}

func (e *SearchIndexSideEffect) Apply(event PageSaveEvent) {
	if e.index == nil {
		return
	}

	switch event.Operation {
	case PageOperationCreate, PageOperationUpdate, PageOperationRestore:
		if event.SlugChanged && len(event.AffectedPages) > 0 {
			// The whole subtree has a new path, the page itself included.
			e.indexSubtree(event)
		} else if event.After != nil {
			e.indexPage(event.After, event.Operation)
		}

	case PageOperationMove:
		e.indexSubtree(event)

	case PageOperationDelete:
		ids := make([]string, 0, len(event.AffectedPages))
		for _, page := range event.AffectedPages {
			ids = append(ids, page.ID)
		}
		if err := e.index.RemovePages(ids); err != nil {
			e.log.Warn("failed to batch-remove deleted subtree from search index", "pageCount", len(ids), "error", err)
			e.metrics.IncPageSaveSideEffectFailure(string(event.Operation), e.Name())
		}
	}
}

// indexSubtree writes every affected page of a move or rename in one batch.
func (e *SearchIndexSideEffect) indexSubtree(event PageSaveEvent) {
	inputs := make([]search.IndexPageInput, 0, len(event.AffectedPages))
	for _, page := range event.AffectedPages {
		inputs = append(inputs, buildIndexInput(page))
	}
	failures, err := e.index.IndexPages(inputs)
	if err != nil {
		e.log.Warn("failed to batch-update search index for subtree", "operation", event.Operation, "pageCount", len(inputs), "error", err)
		e.metrics.IncPageSaveSideEffectFailure(string(event.Operation), e.Name())
	}
	for _, f := range failures {
		e.log.Warn("failed to update search index for page", "pageID", f.PageID, "error", f.Err)
		e.metrics.IncPageSaveSideEffectFailure(string(event.Operation), e.Name())
	}
}

// buildIndexInput computes the (path, filePath) pair IndexPage/IndexPages
// need for page.
func buildIndexInput(page *tree.Page) search.IndexPageInput {
	path := strings.TrimPrefix(page.CalculatePath(), "/")
	filePath := path
	if filePath != "" {
		filePath += ".md"
	}
	return search.IndexPageInput{
		Path: path, FilePath: filePath, PageID: page.ID, Title: page.Title, Kind: page.Kind, Raw: page.RawContent,
	}
}

// IndexAllPages clears the search index and rebuilds it from the current tree
// state. Resync uses it; boot uses SyncAllPagesContext, and runtime updates are
// handled via Apply.
func (e *SearchIndexSideEffect) IndexAllPages() error {
	return e.IndexAllPagesContext(context.Background())
}

func (e *SearchIndexSideEffect) IndexAllPagesContext(ctx context.Context) error {
	if e.index == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.index.Clear(); err != nil {
		return err
	}
	inputs, err := e.collectInputs(ctx)
	if err != nil {
		return err
	}
	for _, input := range inputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.writeToIndex(input, "")
	}
	return nil
}

// SyncAllPagesContext brings the persisted search index up to date with the
// current tree state, writing only pages that changed since it was written
// (search.SQLiteIndex.SyncPages). A damaged index is rebuilt in full.
func (e *SearchIndexSideEffect) SyncAllPagesContext(ctx context.Context) error {
	if e.index == nil {
		return nil
	}
	result, err := e.index.SyncPages(ctx, e.collectInputs)
	if search.IsDamaged(err) {
		e.log.Warn("search index is damaged, rebuilding it", "error", err)
		if err := e.index.Clear(); err != nil {
			return err
		}
		// A sync of an empty index is a full reindex that, unlike
		// IndexAllPagesContext, never overwrites a page saved meanwhile.
		result, err = e.index.SyncPages(ctx, e.collectInputs)
	}
	if err != nil {
		return err
	}
	for _, f := range result.Failures {
		e.log.Warn("failed to update search index for page", "pageID", f.PageID, "error", f.Err)
	}
	e.log.Info("search index synced with the pages on disk",
		"indexed", result.Indexed, "removed", result.Removed, "unchanged", result.Unchanged)
	return nil
}

// collectInputs reads every page of the tree. A page that can't be read is
// skipped and logged.
func (e *SearchIndexSideEffect) collectInputs(ctx context.Context) ([]search.IndexPageInput, error) {
	var ids []string
	if err := e.tree.WalkNodes(func(id string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	}); err != nil {
		return nil, err
	}
	pages, errs := e.tree.GetPages(ids)
	inputs := make([]search.IndexPageInput, 0, len(pages))
	for i, page := range pages {
		if errs[i] != nil {
			e.log.Warn("skipping page during search bootstrap", "pageID", ids[i], "error", errs[i])
			continue
		}
		inputs = append(inputs, buildIndexInput(page))
	}
	return inputs, nil
}

func (e *SearchIndexSideEffect) indexPage(page *tree.Page, operation PageOperationType) {
	if page == nil {
		return
	}
	e.writeToIndex(buildIndexInput(page), operation)
}

func (e *SearchIndexSideEffect) writeToIndex(in search.IndexPageInput, operation PageOperationType) {
	if err := e.index.IndexPage(in.Path, in.FilePath, in.PageID, in.Title, in.Kind, in.Raw); err != nil {
		e.log.Warn("failed to update search index for page", "pageID", in.PageID, "error", err)
		if operation != "" {
			e.metrics.IncPageSaveSideEffectFailure(string(operation), e.Name())
		}
	}
}

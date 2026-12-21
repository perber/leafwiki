package importer

import (
	"time"

	"github.com/perber/wiki/internal/http/dto"
	coreimporter "github.com/perber/wiki/internal/importer"
)

// ─── DTO types ───────────────────────────────────────────────────────────────
//
// The names do not repeat the core type names (CurrentPlanState, PlanItem,
// ExecutionResult, …): swag names a definition after its package and type
// name, and internal/importer is a package of the same name, so a clash would
// give the definition a long import-path name.

// ImportPlanResponse is the current import plan with the state of its run.
//
// The progress fields follow execution_error, in the order the core state
// sends them (it embeds them at its end).
type ImportPlanResponse struct {
	// ID identifies the plan.
	ID string `json:"id"`
	// TreeHash is the hash of the wiki tree the plan was made against. A run
	// fails when the tree has changed since.
	TreeHash string `json:"tree_hash"`
	// Items are the planned pages and sections, in the order the run applies them.
	Items []ImportPlanItemResponse `json:"items"`
	// Errors are the archive entries that could not be planned, one message each.
	Errors []string `json:"errors"`
	// ExecutionStatus is the state of the run: planned before the first
	// execute, then running and one of completed, failed or canceled.
	ExecutionStatus string `json:"execution_status" enums:"planned,running,completed,failed,canceled"`
	// CancelRequested is true while a cancel of the running import is pending.
	CancelRequested bool `json:"cancel_requested"`
	// ExecutionResult is the outcome so far. It is missing in the answer that
	// starts a run and for a run that fails before its first item, such as a
	// stale plan; a run that reaches its first item sends it from then on.
	ExecutionResult *ImportResultResponse `json:"execution_result,omitempty"`
	// ExecutionError is why the run failed; sent only for a failed run.
	ExecutionError *string `json:"execution_error,omitempty"`
	// ProcessedItems is the number of items the run has finished.
	ProcessedItems int `json:"processed_items"`
	// TotalItems is the number of items the run applies; 0 before the first run.
	TotalItems int `json:"total_items"`
	// CurrentItemSourcePath is the archive path of the item being applied;
	// sent only while the run is at an item.
	CurrentItemSourcePath *string `json:"current_item_source_path,omitempty"`
	// StartedAt is when the run started; sent once it has.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// FinishedAt is when the run ended; sent once it has.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// ImportPlanItemResponse is one page or section of an import plan.
type ImportPlanItemResponse struct {
	// SourcePath is the path of the Markdown file in the archive.
	SourcePath string `json:"source_path"`
	// TargetPath is the wiki path the item is imported to.
	TargetPath string `json:"target_path"`
	// Title is the page title, from the file's front matter or first heading.
	Title string `json:"title"`
	// DesiredSlug is the slug of the page, the last segment of target_path.
	DesiredSlug string `json:"desired_slug"`
	// Kind is section for an index.md, page otherwise.
	Kind string `json:"kind" enums:"page,section"`
	// Exists is true when a page is already at target_path.
	Exists bool `json:"exists"`
	// ExistingID is the ID of the page at target_path, or null when none
	// exists yet.
	ExistingID *string `json:"existing_id" extensions:"x-nullable"`
	// Action is what the run does with the item.
	Action string `json:"action" enums:"create,update,skip"`
	// Conflicts lists why the item cannot be imported as planned.
	Conflicts []string `json:"conflicts"`
	// Notes are remarks from planning, such as a title that could not be read.
	Notes []string `json:"notes"`
}

// ImportResultResponse is the outcome of an import run.
type ImportResultResponse struct {
	// ImportedCount is the number of pages created.
	ImportedCount int `json:"imported_count"`
	// UpdatedCount is the number of pages updated.
	UpdatedCount int `json:"updated_count"`
	// SkippedCount is the number of items skipped, failed ones included.
	SkippedCount int `json:"skipped_count"`
	// Items are the applied items, in the order the run applied them.
	Items []ImportResultItemResponse `json:"items"`
	// TreeHash is the hash of the wiki tree after the run.
	TreeHash string `json:"tree_hash"`
	// TreeHashBefore is the hash of the wiki tree before the run.
	TreeHashBefore string `json:"tree_hash_before"`
}

// ImportResultItemResponse is the outcome of one applied item.
type ImportResultItemResponse struct {
	// SourcePath is the path of the Markdown file in the archive.
	SourcePath string `json:"source_path"`
	// TargetPath is the wiki path the item was imported to.
	TargetPath string `json:"target_path"`
	// Action is what the run did with the item; a failed item is skipped.
	Action string `json:"action" enums:"created,updated,skipped"`
	// Error is why the item failed; sent only for a failed item.
	Error *string `json:"error,omitempty"`
	// Notes are the planning notes of the item.
	Notes []string `json:"notes"`
}

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// newImportPlanResponse maps the core plan state to its public JSON shape.
// A nil state maps to nil, which is sent as null like the state itself. Every
// list is sent, [] when empty, never null or omitted; existing_id stays null
// when no page exists.
func newImportPlanResponse(s *coreimporter.CurrentPlanState) *ImportPlanResponse {
	if s == nil {
		return nil
	}
	items := make([]ImportPlanItemResponse, 0, len(s.Items))
	for _, it := range s.Items {
		items = append(items, ImportPlanItemResponse{
			SourcePath:  it.SourcePath,
			TargetPath:  it.TargetPath,
			Title:       it.Title,
			DesiredSlug: it.DesiredSlug,
			Kind:        string(it.Kind),
			Exists:      it.Exists,
			ExistingID:  it.ExistingID,
			Action:      string(it.Action),
			Conflicts:   dto.NonNil(it.Conflicts),
			Notes:       dto.NonNil(it.Notes),
		})
	}
	return &ImportPlanResponse{
		ID:                    s.ID,
		TreeHash:              s.TreeHash,
		Items:                 items,
		Errors:                dto.NonNil(s.Errors),
		ExecutionStatus:       string(s.ExecutionStatus),
		CancelRequested:       s.CancelRequested,
		ExecutionResult:       newImportResultResponse(s.ExecutionResult),
		ExecutionError:        s.ExecutionError,
		ProcessedItems:        s.ProcessedItems,
		TotalItems:            s.TotalItems,
		CurrentItemSourcePath: s.CurrentItemSourcePath,
		StartedAt:             s.StartedAt,
		FinishedAt:            s.FinishedAt,
	}
}

func newImportResultResponse(r *coreimporter.ExecutionResult) *ImportResultResponse {
	if r == nil {
		return nil
	}
	items := make([]ImportResultItemResponse, 0, len(r.Items))
	for _, it := range r.Items {
		items = append(items, ImportResultItemResponse{
			SourcePath: it.SourcePath,
			TargetPath: it.TargetPath,
			Action:     string(it.Action),
			Error:      it.Error,
			Notes:      dto.NonNil(it.Notes),
		})
	}
	return &ImportResultResponse{
		ImportedCount:  r.ImportedCount,
		UpdatedCount:   r.UpdatedCount,
		SkippedCount:   r.SkippedCount,
		Items:          items,
		TreeHash:       r.TreeHash,
		TreeHashBefore: r.TreeHashBefore,
	}
}

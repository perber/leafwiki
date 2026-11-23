package importer

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/perber/wiki/internal/core/assets"
	"github.com/perber/wiki/internal/core/shared"
)

// ErrImporterClosed is returned when an import is started after the importer
// was closed (the wiki is shutting down).
var ErrImporterClosed = errors.New("importer is closed")

type ImporterService struct {
	planner                 *Planner
	planStore               *PlanStore
	extractor               *ZipExtractor
	logger                  *slog.Logger
	assetMaxUploadSizeBytes int64
	workspaceBaseDir        string
	zipExtractionLimits     shared.ExtractionLimits

	// runMu guards closed and the Add on runs, so Close cannot miss an
	// execution that starts while it is waiting.
	runMu   sync.Mutex
	closed  bool
	closing atomic.Bool
	runs    sync.WaitGroup
}

type CurrentPlanState struct {
	ID              string           `json:"id"`
	TreeHash        string           `json:"tree_hash"`
	Items           []PlanItem       `json:"items"`
	Errors          []string         `json:"errors"`
	ExecutionStatus ExecutionStatus  `json:"execution_status"`
	CancelRequested bool             `json:"cancel_requested"`
	ExecutionResult *ExecutionResult `json:"execution_result,omitempty"`
	ExecutionError  *string          `json:"execution_error,omitempty"`
	ExecutionProgress
}

// SetAssetMaxUploadSizeBytes overrides the asset upload size limit after
// construction. Values <= 0 are ignored. The zip-extraction per-file cap is
// raised to match whenever it's configured larger than
// shared.DefaultZipExtractionLimits.MaxEntryBytes: an admin who's opted into
// bigger single-asset uploads has already accepted files that size onto
// disk one at a time, so an import zip containing one of those same
// legitimately-sized assets shouldn't be rejected by a zip-specific cap that
// assumed the old, smaller default.
func (is *ImporterService) SetAssetMaxUploadSizeBytes(n int64) {
	if n > 0 {
		is.assetMaxUploadSizeBytes = n
		if n > is.zipExtractionLimits.MaxEntryBytes {
			is.zipExtractionLimits.MaxEntryBytes = n
		}
	}
}

// SetZipExtractionLimits overrides the per-file/cumulative/decompression-ratio
// caps enforced while extracting an uploaded zip (see shared.ExtractionLimits).
// Production always uses shared.DefaultZipExtractionLimits; this exists so
// tests can exercise the same real-filesystem extraction path with small,
// fast-to-construct fixtures instead of multi-hundred-MiB ones.
func (is *ImporterService) SetZipExtractionLimits(limits shared.ExtractionLimits) {
	is.zipExtractionLimits = limits
}

func NewImporterService(planner *Planner, planStore *PlanStore, workspaceBaseDir string, assetMaxUploadSizeBytes int64) *ImporterService {
	if assetMaxUploadSizeBytes <= 0 {
		assetMaxUploadSizeBytes = assets.DefaultMaxUploadSizeBytes
	}
	if workspaceBaseDir == "" {
		workspaceBaseDir = filepath.Join(os.TempDir(), "wiki-imports")
	}
	zipExtractionLimits := shared.DefaultZipExtractionLimits
	if assetMaxUploadSizeBytes > zipExtractionLimits.MaxEntryBytes {
		zipExtractionLimits.MaxEntryBytes = assetMaxUploadSizeBytes
	}
	service := &ImporterService{
		planner:                 planner,
		planStore:               planStore,
		extractor:               NewZipExtractor(),
		logger:                  slog.Default().With("component", "ImporterService"),
		assetMaxUploadSizeBytes: assetMaxUploadSizeBytes,
		workspaceBaseDir:        workspaceBaseDir,
		zipExtractionLimits:     zipExtractionLimits,
	}
	service.resumeInterruptedExecution()
	return service
}

// CreateImportPlanFromFolder creates an import plan from a folder path
func (is *ImporterService) CreateImportPlanFromFolder(folderPath string, targetBasePath string) (*PlanResult, error) {
	// single-plan semantics: cleanup old plan workspace if present
	if old, err := is.planStore.Get(); err == nil && old != nil {
		if old.ExecutionStatus == ExecutionStatusRunning {
			return nil, ErrImportExecutionRunning
		}
		err = os.RemoveAll(old.WorkspaceRoot)
		if err != nil {
			return nil, fmt.Errorf("cleanup old import workspace: %w", err)
		}
		if _, err := is.planStore.Clear(); err != nil {
			return nil, err
		}
		is.logger.Info("Old import workspace cleaned up")
	}

	entries, err := FindMarkdownEntries(folderPath)
	if err != nil {
		return nil, err
	}

	opts := PlanOptions{
		SourceBasePath: folderPath,
		TargetBasePath: targetBasePath,
	}

	plan, err := is.planner.CreatePlan(entries, opts)
	if err != nil {
		return nil, err
	}

	if err := is.planStore.Set(&StoredPlan{
		Plan:            plan,
		PlanOptions:     opts,
		WorkspaceRoot:   folderPath,
		CreatedAt:       time.Now(),
		ExecutionStatus: ExecutionStatusPlanned,
	}); err != nil {
		return nil, err
	}
	is.logger.Info("Import plan created", "entries", len(entries), "workspace", folderPath)
	return plan, nil
}

// GetCurrentPlan retrieves the currently stored import plan
func (is *ImporterService) GetCurrentPlan() (*CurrentPlanState, error) {
	sp, err := is.planStore.Get()
	if err != nil {
		return nil, err
	}
	return currentPlanStateFromStored(sp), nil
}

// ClearCurrentPlan clears the currently stored import plan
func (is *ImporterService) ClearCurrentPlan() error {
	if sp, err := is.planStore.Get(); err == nil && sp != nil {
		if sp.ExecutionStatus == ExecutionStatusRunning {
			return ErrImportExecutionRunning
		}
		if err := os.RemoveAll(sp.WorkspaceRoot); err != nil {
			is.logger.Error("remove workspace failed", "error", err)
		}
	}
	_, err := is.planStore.Clear()
	return err
}

func (is *ImporterService) CancelCurrentPlan() (*CurrentPlanState, bool, error) {
	sp, requested, err := is.planStore.RequestCancel()
	if err != nil {
		return nil, false, err
	}
	return currentPlanStateFromStored(sp), requested, nil
}

// ExecuteCurrentPlan executes the currently stored import plan
func (is *ImporterService) ExecuteCurrentPlan(userID string) (*ExecutionResult, error) {
	if !is.beginRun() {
		return nil, ErrImporterClosed
	}
	defer is.runs.Done()

	sp, started, err := is.planStore.TryStartExecution(userID)
	if err != nil {
		return nil, err
	}
	if !started {
		switch sp.ExecutionStatus {
		case ExecutionStatusRunning:
			return nil, ErrImportExecutionRunning
		case ExecutionStatusCompleted:
			if sp.ExecutionResult == nil {
				return nil, errors.New("import completed without result")
			}
			return sp.ExecutionResult, nil
		case ExecutionStatusFailed:
			if sp.ExecutionError != nil {
				return nil, errors.New(*sp.ExecutionError)
			}
			return nil, errors.New("import execution failed")
		}
	}

	res, err := is.executeStoredPlan(sp)
	if errors.Is(err, errImportInterrupted) {
		return nil, ErrImporterClosed
	}
	if finishErr := is.planStore.FinishExecution(sp.Plan.ID, res, err); finishErr != nil {
		return nil, finishErr
	}
	is.cleanupWorkspace(sp.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (is *ImporterService) StartCurrentPlanExecution(userID string) (*CurrentPlanState, bool, error) {
	if !is.beginRun() {
		return nil, false, ErrImporterClosed
	}

	sp, started, err := is.planStore.TryStartExecution(userID)
	if err != nil {
		is.runs.Done()
		return nil, false, err
	}

	if started {
		go is.runInBackground(sp)
	} else {
		is.runs.Done()
	}

	return currentPlanStateFromStored(sp), started, nil
}

// Close stops a running import before its next item and waits for the item
// in progress, so nothing writes into the wiki's stores after they are
// closed. The interrupted import stays running in the persisted state, so
// the next start picks it up again (resumeInterruptedExecution). Further
// executions are refused.
func (is *ImporterService) Close() {
	is.runMu.Lock()
	is.closed = true
	is.closing.Store(true)
	is.runMu.Unlock()
	is.runs.Wait()
}

// beginRun registers an execution with Close's wait group; false means the
// importer is closed. The caller must call runs.Done when the run ends.
func (is *ImporterService) beginRun() bool {
	is.runMu.Lock()
	defer is.runMu.Unlock()
	if is.closed {
		return false
	}
	is.runs.Add(1)
	return true
}

// runInBackground executes a started plan; the caller has already called
// beginRun for it.
func (is *ImporterService) runInBackground(snapshot *StoredPlan) {
	defer is.runs.Done()

	res, execErr := is.executeStoredPlan(snapshot)
	if errors.Is(execErr, errImportInterrupted) {
		is.logger.Info("import interrupted by shutdown, the next start picks it up again", "plan_id", snapshot.Plan.ID)
		return
	}
	if finishErr := is.planStore.FinishExecution(snapshot.Plan.ID, res, execErr); finishErr != nil {
		is.logger.Error("failed to persist finished import state", "error", finishErr)
		return
	}
	is.cleanupWorkspace(snapshot.WorkspaceRoot)
}

// FindMarkdownEntries finds markdown files in the given source base path
func FindMarkdownEntries(sourceBasePath string) ([]ImportMDFile, error) {
	out := []ImportMDFile{}

	err := filepath.WalkDir(sourceBasePath, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}

		if strings.ToLower(filepath.Ext(d.Name())) != ".md" {
			return nil
		}

		rel, err := filepath.Rel(sourceBasePath, p)
		if err != nil {
			return fmt.Errorf("rel: %w", err)
		}

		out = append(out, ImportMDFile{
			SourcePath: filepath.ToSlash(rel),
		})
		return nil
	})

	// Order entries by depth (shallow first)
	if err == nil {
		sort.SliceStable(out, func(i, j int) bool {
			depthI := strings.Count(out[i].SourcePath, "/")
			depthJ := strings.Count(out[j].SourcePath, "/")
			if depthI == depthJ {
				return out[i].SourcePath < out[j].SourcePath
			}
			return depthI < depthJ
		})
	}

	// index.md should always come first if present
	if err == nil {
		sort.SliceStable(out, func(i, j int) bool {
			nameI := strings.ToLower(filepath.Base(out[i].SourcePath))
			nameJ := strings.ToLower(filepath.Base(out[j].SourcePath))
			if nameI == indexFilename && nameJ != indexFilename {
				return true
			}
			if nameJ == indexFilename && nameI != indexFilename {
				return false
			}
			return false
		})
	}

	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateImportPlanFromZipUpload creates an import plan from an uploaded zip file
func (is *ImporterService) CreateImportPlanFromZipUpload(
	r io.Reader,
	targetBasePath string,
) (*PlanResult, error) {
	ws, err := is.extractZipReaderToTemp(r)
	if err != nil {
		return nil, fmt.Errorf("extract zip to temp: %w", err)
	}

	plan, err := is.CreateImportPlanFromFolder(ws.Root, targetBasePath)
	if err != nil {
		if err := ws.Cleanup(); err != nil {
			is.logger.Error("cleanup failed", "error", err)
		}
		return nil, fmt.Errorf("create import plan from folder: %w", err)
	}
	return plan, nil
}

func (is *ImporterService) extractZipReaderToTemp(r io.Reader) (*ZipWorkspace, error) {
	if err := os.MkdirAll(is.workspaceBaseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create import temp dir: %w", err)
	}

	tmp, err := os.CreateTemp(is.workspaceBaseDir, "upload-*.zip")
	if err != nil {
		return nil, fmt.Errorf("create temp zip: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if err := os.Remove(tmpPath); err != nil {
			is.logger.Error("remove temp zip failed", "error", err)
		}
	}()

	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("store uploaded zip: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp zip: %w", err)
	}

	ws, err := is.extractor.extractToDirWithLimits(tmpPath, is.workspaceBaseDir, is.zipExtractionLimits)
	if err != nil {
		return nil, fmt.Errorf("extract zip: %w", err)
	}
	return ws, nil
}

func (is *ImporterService) executeStoredPlan(sp *StoredPlan) (*ExecutionResult, error) {
	exec := NewExecutor(sp.Plan, &sp.PlanOptions, is.assetMaxUploadSizeBytes, is.planner.wiki, is.planner.slugger, is.planner.log).
		WithProgressCallback(func(progress ExecutionProgress, result *ExecutionResult) {
			if err := is.planStore.UpdateExecutionProgress(sp.Plan.ID, progress, result); err != nil {
				is.logger.Error("failed to persist import progress", "error", err)
			}
		}).
		WithCancelCheck(func() bool {
			return is.planStore.IsCancelRequested(sp.Plan.ID)
		}).
		WithInterruptCheck(is.closing.Load).
		WithResumeState(sp.ProcessedItems, sp.ExecutionResult)
	return exec.Execute(sp.ExecutionUserID)
}

func (is *ImporterService) cleanupWorkspace(workspaceRoot string) {
	if workspaceRoot == "" {
		return
	}
	if err := os.RemoveAll(workspaceRoot); err != nil {
		is.logger.Error("remove workspace failed", "error", err)
	}
}

func currentPlanStateFromStored(sp *StoredPlan) *CurrentPlanState {
	if sp == nil || sp.Plan == nil {
		return nil
	}

	return &CurrentPlanState{
		ID:              sp.Plan.ID,
		TreeHash:        sp.Plan.TreeHash,
		Items:           sp.Plan.Items,
		Errors:          sp.Plan.Errors,
		ExecutionStatus: sp.ExecutionStatus,
		CancelRequested: sp.CancelRequested,
		ExecutionResult: sp.ExecutionResult,
		ExecutionError:  sp.ExecutionError,
		ExecutionProgress: ExecutionProgress{
			ProcessedItems:        sp.ProcessedItems,
			TotalItems:            sp.TotalItems,
			CurrentItemSourcePath: sp.CurrentItemSourcePath,
			StartedAt:             sp.StartedAt,
			FinishedAt:            sp.FinishedAt,
		},
	}
}

func (is *ImporterService) resumeInterruptedExecution() {
	sp, err := is.planStore.Get()
	if err != nil || sp == nil {
		if err != nil && !errors.Is(err, ErrNoPlan) {
			is.logger.Error("failed to load persisted importer state", "error", err)
		}
		return
	}
	if sp.ExecutionStatus != ExecutionStatusRunning {
		return
	}
	if sp.ExecutionUserID == "" {
		sp.ExecutionUserID = "system"
	}

	if !is.beginRun() {
		return
	}
	go is.runInBackground(sp)
}

package importer

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
	coreimporter "github.com/perber/wiki/internal/importer"
)

const (
	importMaxUploadSize = 500 << 20 // 500 MiB
	importPlanRoutePath = "/import/plan"
)

// Routes is the RouteRegistrar for the importer domain.
type Routes struct {
	createPlan  *CreateImportPlanUseCase
	getPlan     *GetImportPlanUseCase
	execute     *ExecuteImportUseCase
	clearPlan   *ClearImportPlanUseCase
	authService *coreauth.AuthService
	svc         *coreimporter.ImporterService
	log         *slog.Logger
	// maxUploadSize caps the plan upload body; NewRoutes sets it to
	// importMaxUploadSize. A field rather than the constant so tests can
	// exercise the limit without streaming 500 MiB.
	maxUploadSize int64
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	CreatePlan  *CreateImportPlanUseCase
	GetPlan     *GetImportPlanUseCase
	Execute     *ExecuteImportUseCase
	ClearPlan   *ClearImportPlanUseCase
	AuthService *coreauth.AuthService
	Svc         *coreimporter.ImporterService
	Log         *slog.Logger
}

// NewRoutes constructs the importer RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		createPlan:    cfg.CreatePlan,
		getPlan:       cfg.GetPlan,
		execute:       cfg.Execute,
		clearPlan:     cfg.ClearPlan,
		authService:   cfg.AuthService,
		svc:           cfg.Svc,
		log:           cfg.Log,
		maxUploadSize: importMaxUploadSize,
	}
}

// RegisterRoutes implements RouteRegistrar.
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	opts := ctx.Opts

	// Let the router's configured limit override the wiki-init default.
	if r.svc != nil && opts.MaxAssetUploadSizeBytes > 0 {
		r.svc.SetAssetMaxUploadSizeBytes(opts.MaxAssetUploadSizeBytes)
	}

	authGroup := ctx.APIAuthGroup(r.authService)

	authGroup.POST(importPlanRoutePath, authmw.RequireEditorOrAdmin(), r.handleCreatePlan)
	authGroup.GET(importPlanRoutePath, authmw.RequireEditorOrAdmin(), r.handleGetPlan)
	authGroup.POST("/import/execute", authmw.RequireEditorOrAdmin(), r.handleExecute)
	authGroup.DELETE(importPlanRoutePath, authmw.RequireEditorOrAdmin(), r.handleClearPlan)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

func (r *Routes) handleCreatePlan(c *gin.Context) {
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}

	file, _, err := httpinternal.ParseUploadedFile(c, r.maxUploadSize, "file")
	if errors.Is(err, httpinternal.ErrUploadTooLarge) {
		respondWithImporterStatusError(c, http.StatusRequestEntityTooLarge, ErrCodeImporterUploadTooLarge, "Upload exceeds maximum size limit of 500 MiB", "upload exceeds maximum size limit")
		return
	}
	if errors.Is(err, httpinternal.ErrUploadMissingFile) {
		respondWithImporterStatusError(c, http.StatusBadRequest, ErrCodeImporterMissingFile, "Missing file", "missing file")
		return
	}
	// Any other error is one ParseUploadedFile does not document yet; it
	// must not pass for a client mistake.
	if err != nil {
		respondWithImporterError(c, err)
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			r.log.Error("could not close uploaded import file", "error", err)
		}
	}()

	targetBasePath := c.PostForm("targetBasePath")
	out, err := r.createPlan.Execute(c.Request.Context(), CreateImportPlanInput{
		File: file, TargetBasePath: targetBasePath,
	})
	if err != nil {
		logRejectedZipExtraction(r.log, err)
		respondWithImporterError(c, err)
		return
	}
	c.JSON(http.StatusOK, newImportPlanResponse(out.Plan))
}

// logRejectedZipExtraction logs the full detail behind a zip-extraction-cap
// rejection (exact byte counts, the internal call-path context) server-side
// — the user-facing response deliberately only ever gets the static,
// curated message these codes carry (see CreateImportPlanUseCase.Execute),
// so this is the one place that detail would otherwise be lost entirely.
func logRejectedZipExtraction(log *slog.Logger, err error) {
	loc, ok := sharederrors.AsLocalizedError(err)
	if !ok {
		return
	}
	switch loc.Code {
	case ErrCodeImporterZipEntryTooLarge, ErrCodeImporterZipExtractedTooLarge, ErrCodeImporterZipRatioTooHigh, ErrCodeImporterZipTooManyEntries:
		log.Warn("rejected import upload: zip extraction limit exceeded", "code", loc.Code, "error", loc.Cause)
	}
}

func (r *Routes) handleGetPlan(c *gin.Context) {
	out, err := r.getPlan.Execute(c.Request.Context())
	if err != nil {
		respondWithImporterError(c, err)
		return
	}
	c.JSON(http.StatusOK, newImportPlanResponse(out.Plan))
}

func (r *Routes) handleExecute(c *gin.Context) {
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}

	out, err := r.execute.Execute(c.Request.Context(), ExecuteImportInput{UserID: user.ID})
	if err != nil {
		respondWithImporterError(c, err)
		return
	}

	statusCode := http.StatusOK
	if out.Started || out.State.ExecutionStatus == coreimporter.ExecutionStatusRunning {
		statusCode = http.StatusAccepted
	}
	c.JSON(statusCode, newImportPlanResponse(out.State))
}

func (r *Routes) handleClearPlan(c *gin.Context) {
	state, err := r.clearPlan.Execute(c.Request.Context())
	if err != nil {
		respondWithImporterError(c, err)
		return
	}
	if state != nil {
		// Cancel was requested but execution is still running.
		c.JSON(http.StatusAccepted, newImportPlanResponse(state))
		return
	}
	c.JSON(http.StatusOK, nil)
}

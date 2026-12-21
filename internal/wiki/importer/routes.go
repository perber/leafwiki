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

// handleCreatePlan handles POST /api/import/plan
//
//	@Summary		Plan the import of a zip archive
//	@Description	Uploads a zip archive, sent as the multipart form field "file", and plans its import without writing to the wiki: each Markdown file becomes a page (an index.md becomes a section) under targetBasePath, the wiki root when empty. Answers 200 with the plan, which replaces the current one; POST /import/execute runs it. The size limit is 500 MiB for the whole request body; a larger body answers 413 importer_upload_too_large, and so does a body that is not valid multipart (JSON, empty, a multipart type without boundary); a valid multipart body without a "file" part answers 400 importer_missing_file. The archive is extracted with limits per entry, in total, on the compression ratio and on the number of entries; exceeding one answers 413 importer_zip_entry_too_large, importer_zip_extracted_too_large, importer_zip_ratio_too_high or importer_zip_too_many_entries. A targetBasePath the wiki cannot create (a reserved name such as settings or api) answers 400 importer_invalid_target_base_path with the refused segment in args. A new plan while an import runs answers 500.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it: anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. With authentication disabled (--disable-auth) every caller acts as an editor.
//	@Tags			importer
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			file			formData	file	true	"The zip archive to import"
//	@Param			targetBasePath	formData	string	false	"Wiki path to import under; empty or omitted means the wiki root"
//	@Success		200				{object}	importer.ImportPlanResponse	"The new plan"
//	@Failure		400				{object}	dto.ErrorResponse	"Valid multipart body without a file part (code importer_missing_file), or a target base path the wiki cannot create (code importer_invalid_target_base_path)"
//	@Failure		401				{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403				{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		413				{object}	dto.ErrorResponse	"The body exceeds 500 MiB or is not valid multipart (code importer_upload_too_large), or the archive exceeds an extraction limit (codes importer_zip_entry_too_large, importer_zip_extracted_too_large, importer_zip_ratio_too_high, importer_zip_too_many_entries)"
//	@Failure		429				{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500				{object}	object	"Planning failed, including a new plan while an import runs (code importer_internal_error): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503				{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/import/plan [post]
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

// handleGetPlan handles GET /api/import/plan
//
//	@Summary		Get the current import plan
//	@Description	Returns the current import plan with the state of its run (execution_status) and its progress; poll it while an import runs. Answers 404 importer_no_plan when there is no plan.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it: anonymous callers get 401 also when public access is on, and a viewer gets 403. With authentication disabled (--disable-auth) every caller acts as an editor.
//	@Tags			importer
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	importer.ImportPlanResponse	"The current plan"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required)"
//	@Failure		404	{object}	dto.ErrorResponse	"There is no plan (code importer_no_plan)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"Reading the plan failed (code importer_internal_error): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	dto.LegacyError	"API-key store unavailable during a live restore (when API-key management is enabled)"
//	@Router			/import/plan [get]
func (r *Routes) handleGetPlan(c *gin.Context) {
	out, err := r.getPlan.Execute(c.Request.Context())
	if err != nil {
		respondWithImporterError(c, err)
		return
	}
	c.JSON(http.StatusOK, newImportPlanResponse(out.Plan))
}

// handleExecute handles POST /api/import/execute
//
//	@Summary		Run the current import plan
//	@Description	Starts the import of the current plan in the background and answers 202 with the plan in the running state; poll GET /import/plan for its progress. While the import is already running it answers 202 with the current state, and once it has completed it answers 200 with the stored plan and result without importing again. A failed or canceled import runs again from the first item against the same plan; once the earlier run has changed the wiki, it fails at once as stale, so upload a new plan instead. The run fails as a whole (execution_status failed, execution_error set) when the wiki has changed since the plan was made (tree_hash); an item that fails on its own is skipped and carries an error in execution_result.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it: anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. With authentication disabled (--disable-auth) every caller acts as an editor.
//	@Tags			importer
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	importer.ImportPlanResponse	"The plan was already imported; the stored plan and its result"
//	@Success		202	{object}	importer.ImportPlanResponse	"The import started or is running; the plan in its current state"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		404	{object}	dto.ErrorResponse	"There is no plan (code importer_no_plan)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"The import state could not be read or saved, or the server is shutting down (code importer_state_unavailable), or starting failed otherwise (code importer_internal_error): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/import/execute [post]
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

// handleClearPlan handles DELETE /api/import/plan
//
//	@Summary		Discard the current import plan
//	@Description	Discards the current plan and its extracted files and answers 200 with the JSON value null, also when there is no plan. While an import runs it requests a cancel instead and answers 202 with the plan (cancel_requested true): the run stops before its next item and ends as canceled, and a further DELETE discards it. Pages already imported stay.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it: anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. With authentication disabled (--disable-auth) every caller acts as an editor.
//	@Tags			importer
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	"The plan was discarded, or there was none; the body is the JSON value null"
//	@Success		202	{object}	importer.ImportPlanResponse	"A cancel of the running import was requested; the plan in its current state"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"The import state could not be read or saved (code importer_state_unavailable), or discarding failed (code importer_internal_error): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/import/plan [delete]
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

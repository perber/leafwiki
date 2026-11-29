package assets

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

// Routes is the RouteRegistrar for the assets domain.
type Routes struct {
	upload      *UploadAssetUseCase
	list        *ListAssetsUseCase
	rename      *RenameAssetUseCase
	delete      *DeleteAssetUseCase
	authService *coreauth.AuthService
	assetsDir   string
	log         *slog.Logger
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	Upload      *UploadAssetUseCase
	List        *ListAssetsUseCase
	Rename      *RenameAssetUseCase
	Delete      *DeleteAssetUseCase
	AuthService *coreauth.AuthService
	AssetsDir   string
	Log         *slog.Logger
}

// NewRoutes constructs the assets RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		upload:      cfg.Upload,
		list:        cfg.List,
		rename:      cfg.Rename,
		delete:      cfg.Delete,
		authService: cfg.AuthService,
		assetsDir:   cfg.AssetsDir,
		log:         cfg.Log,
	}
}

// RegisterRoutes implements RouteRegistrar.
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	opts := ctx.Opts

	// Static /assets files share the read gate (public mode / --disable-auth /
	// session), but on their own path and without CSRF (GET-only static FS),
	// so this one group is wired inline rather than via APIReadGroup.
	if r.assetsDir != "" {
		assetsFS := gin.Dir(r.assetsDir, false)
		assetsGroup := ctx.Base.Group("/assets")
		assetsGroup.Use(
			assetServeHeaders(),
			authmw.InjectPublicEditor(opts.AuthDisabled),
			authmw.RequireAuthOrPublicRead(r.authService, ctx.AuthCookies, opts.AuthDisabled, opts.PublicAccess),
		)
		assetsGroup.StaticFS("/", assetsFS)
	}

	// Listing a page's assets is a read: registered once, gated per request.
	readGroup := ctx.APIReadGroup(r.authService)
	readGroup.GET("/pages/:id/assets", r.handleList)

	// Mutations always need a real authenticated editor/admin.
	authGroup := ctx.APIAuthGroup(r.authService)
	authGroup.POST("/pages/:id/assets", authmw.RequireEditorOrAdmin(), r.handleUpload(opts.MaxAssetUploadSizeBytes))
	authGroup.PUT("/pages/:id/assets/rename", authmw.RequireEditorOrAdmin(), r.handleRename)
	authGroup.DELETE("/pages/:id/assets/:name", authmw.RequireEditorOrAdmin(), r.handleDelete)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleUpload handles POST /api/pages/{id}/assets
//
//	@Summary		Upload an asset to a page
//	@Description	Stores one file, sent as the multipart form field "file", in the page's asset folder and answers 201 with its URL. The stored name may differ from the uploaded one (a duplicate gets a numeric suffix, spaces and other unsafe characters are normalized, a directory part is dropped), so use the returned URL. The size limit is --max-asset-upload-size (default 50MiB); an upload over it answers 413 asset_file_too_large. A body that is not valid multipart (JSON, empty, a multipart type without boundary) answers 413 asset_file_too_large as well; a valid multipart body without a "file" part answers 400.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it, anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header (or csrf_token form field); API keys skip CSRF.
//	@Tags			assets
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id		path		string	true	"Page ID"
//	@Param			file	formData	file	true	"The file to store"
//	@Success		201		{object}	assets.UploadAssetResponse	"The URL of the stored asset"
//	@Failure		400		{object}	dto.ErrorResponse	"Valid multipart body without a file part (code asset_missing_file)"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		404		{object}	dto.ErrorResponse	"No page with this ID (code asset_page_not_found)"
//	@Failure		413		{object}	dto.ErrorResponse	"The upload exceeds --max-asset-upload-size, or the body is not valid multipart (code asset_file_too_large)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Storing failed, including a page excluded by .leafwikiignore: the body is an ErrorResponse (code asset_internal_error or asset_upload_failed). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/pages/{id}/assets [post]
func (r *Routes) handleUpload(maxUploadSize int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadSize)

		if err := c.Request.ParseMultipartForm(httpinternal.MultipartMaxMemory); err != nil {
			respondWithAssetStatusError(c, http.StatusRequestEntityTooLarge, ErrCodeAssetFileTooLarge, "File too large", "file too large")
			return
		}

		pageID := c.Param("id")
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			respondWithAssetStatusError(c, http.StatusBadRequest, ErrCodeAssetMissingFile, "Missing file", "missing file")
			return
		}
		defer func() {
			if err := file.Close(); err != nil {
				r.log.Error("could not close uploaded file", "error", err)
			}
		}()

		user := authmw.MustGetUser(c)
		if user == nil {
			return
		}

		out, err := r.upload.Execute(c.Request.Context(), UploadAssetInput{
			UserID: user.ID, PageID: pageID, File: file, Filename: header.Filename, MaxBytes: maxUploadSize,
		})
		if err != nil {
			respondWithAssetError(c, err)
			return
		}
		c.JSON(http.StatusCreated, UploadAssetResponse{File: out.URL})
	}
}

// handleList handles GET /api/pages/{id}/assets
//
//	@Summary		List the assets of a page
//	@Description	Returns the URLs of the files uploaded to the page. A page without any asset answers 200 with an empty list.
//	@Description	Access: a signed-in user of any role (session cookie, API key or reverse-proxy identity); anonymous only when public access is on, otherwise the answer is 401. With authentication disabled (--disable-auth) anyone can read it.
//	@Tags			assets
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Page ID"
//	@Success		200	{object}	assets.AssetListResponse	"The asset URLs; an empty list when there are none"
//	@Failure		401	{object}	dto.LegacyError	"No valid session while public access is off, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		404	{object}	dto.ErrorResponse	"No page with this ID (code asset_page_not_found)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"Listing failed: the body is an ErrorResponse (code asset_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	dto.LegacyError	"API-key store unavailable during a live restore (when API-key management is enabled)"
//	@Router			/pages/{id}/assets [get]
func (r *Routes) handleList(c *gin.Context) {
	pageID := c.Param("id")
	out, err := r.list.Execute(c.Request.Context(), ListAssetsInput{PageID: pageID})
	if err != nil {
		respondWithAssetError(c, err)
		return
	}
	c.JSON(http.StatusOK, AssetListResponse{Files: out.Files})
}

// handleRename handles PUT /api/pages/{id}/assets/rename
//
//	@Summary		Rename an asset of a page
//	@Description	Renames one file in the page's asset folder and answers with its new URL. The extension cannot change, the old name must be a plain file name without a path, and the new name without its extension must be a valid slug (letters, digits, hyphens and underscores, not starting or ending with a hyphen, no consecutive hyphens, not a reserved word); it is not normalized. The response carries the URL of the renamed file.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it, anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header (or csrf_token form field); API keys skip CSRF.
//	@Tags			assets
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id		path		string						true	"Page ID"
//	@Param			request	body		assets.RenameAssetRequest	true	"Old and new file name"
//	@Success		200		{object}	assets.RenameAssetResponse	"The URL of the renamed asset"
//	@Failure		400		{object}	dto.ErrorResponse	"Body missing, malformed or lacking old_filename or new_filename (code asset_invalid_payload), an old name that is not a plain file name or a new name that is not a valid slug, for example with a space, consecutive hyphens or a reserved word (code asset_invalid_name), or a different extension (code asset_invalid_extension)"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		404		{object}	dto.ErrorResponse	"No page with this ID (code asset_page_not_found) or no such asset (code asset_not_found)"
//	@Failure		409		{object}	dto.ErrorResponse	"An asset with the new name already exists (code asset_already_exists)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Renaming failed, including a page excluded by .leafwikiignore: the body is an ErrorResponse (code asset_internal_error or asset_rename_failed). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/pages/{id}/assets/rename [put]
func (r *Routes) handleRename(c *gin.Context) {
	pageID := c.Param("id")
	var req RenameAssetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondWithAssetStatusError(c, http.StatusBadRequest, ErrCodeAssetInvalidPayload, "Invalid payload", "invalid payload")
		return
	}
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}
	out, err := r.rename.Execute(c.Request.Context(), RenameAssetInput{
		UserID: user.ID, PageID: pageID, OldFilename: req.OldFilename, NewFilename: req.NewFilename,
	})
	if err != nil {
		respondWithAssetError(c, err)
		return
	}
	c.JSON(http.StatusOK, RenameAssetResponse{URL: out.URL})
}

// handleDelete handles DELETE /api/pages/{id}/assets/{name}
//
//	@Summary		Delete an asset of a page
//	@Description	Deletes one file from the page's asset folder. A page without an asset folder answers 404 asset_not_found. An empty name or one containing an encoded slash never reaches the handler: the router answers a plain-text 404.
//	@Description	Access: editor or admin (session cookie, API key or reverse-proxy identity); public access does not open it, anonymous callers get 401 also when public access is on, and a viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header (or csrf_token form field); API keys skip CSRF.
//	@Tags			assets
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id		path		string	true	"Page ID"
//	@Param			name	path		string	true	"File name of the asset"
//	@Success		200		{object}	assets.DeleteAssetResponse	"The asset was deleted"
//	@Failure		400		{object}	dto.ErrorResponse	"The name is not a plain file name, for example %2E%2E or a%5Cb.txt (code asset_invalid_name)"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is a viewer (editor or admin role required), or a cookie session without a matching CSRF token"
//	@Failure		404		{object}	dto.ErrorResponse	"No page with this ID (code asset_page_not_found) or no such asset (code asset_not_found)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Deleting failed, including a page excluded by .leafwikiignore: the body is an ErrorResponse (code asset_internal_error or asset_delete_failed). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/pages/{id}/assets/{name} [delete]
func (r *Routes) handleDelete(c *gin.Context) {
	pageID := c.Param("id")
	filename := c.Param("name")
	if filename == "" {
		respondWithAssetStatusError(c, http.StatusBadRequest, ErrCodeAssetMissingName, "Missing filename", "missing filename")
		return
	}
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}
	if err := r.delete.Execute(c.Request.Context(), DeleteAssetInput{
		UserID: user.ID, PageID: pageID, Filename: filename,
	}); err != nil {
		respondWithAssetError(c, err)
		return
	}
	c.JSON(http.StatusOK, DeleteAssetResponse{Message: assetDeletedMessage})
}

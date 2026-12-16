package branding

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corebanding "github.com/perber/wiki/internal/branding"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

// Routes is the RouteRegistrar for the branding domain.
type Routes struct {
	getBranding     *GetBrandingUseCase
	updateBranding  *UpdateBrandingUseCase
	uploadLogo      *UploadLogoUseCase
	deleteLogo      *DeleteLogoUseCase
	uploadFavicon   *UploadFaviconUseCase
	deleteFavicon   *DeleteFaviconUseCase
	brandingService *corebanding.BrandingService
	authService     *coreauth.AuthService
	log             *slog.Logger
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	GetBranding     *GetBrandingUseCase
	UpdateBranding  *UpdateBrandingUseCase
	UploadLogo      *UploadLogoUseCase
	DeleteLogo      *DeleteLogoUseCase
	UploadFavicon   *UploadFaviconUseCase
	DeleteFavicon   *DeleteFaviconUseCase
	BrandingService *corebanding.BrandingService
	AuthService     *coreauth.AuthService
	Log             *slog.Logger
}

// NewRoutes constructs the branding RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		getBranding:     cfg.GetBranding,
		updateBranding:  cfg.UpdateBranding,
		uploadLogo:      cfg.UploadLogo,
		deleteLogo:      cfg.DeleteLogo,
		uploadFavicon:   cfg.UploadFavicon,
		deleteFavicon:   cfg.DeleteFavicon,
		brandingService: cfg.BrandingService,
		authService:     cfg.AuthService,
		log:             cfg.Log,
	}
}

// RegisterRoutes implements RouteRegistrar.
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	opts := ctx.Opts
	base := ctx.Base

	// Public branding API (always accessible).
	nonAuth := base.Group("/api")
	nonAuth.GET("/branding", r.handleGetBranding)

	// Branding static file server (logos, favicons) — path traversal protected.
	base.GET("/branding/:filename", r.handleServeBrandingAsset)
	base.Match(httpinternal.GetAndHead, "/favicon.ico", r.handleServeCurrentFavicon)

	// Auth-gated branding mutations (admin only).
	authGroup := ctx.APIAuthGroup(r.authService)
	authGroup.PUT("/branding", authmw.RequireAdmin(opts.AuthDisabled), r.handleUpdateBranding)
	authGroup.POST("/branding/logo", authmw.RequireAdmin(opts.AuthDisabled), r.handleUploadLogo)
	authGroup.POST("/branding/favicon", authmw.RequireAdmin(opts.AuthDisabled), r.handleUploadFavicon)
	authGroup.DELETE("/branding/logo", authmw.RequireAdmin(opts.AuthDisabled), r.handleDeleteLogo)
	authGroup.DELETE("/branding/favicon", authmw.RequireAdmin(opts.AuthDisabled), r.handleDeleteFavicon)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleGetBranding handles GET /api/branding
//
//	@Summary		Get the branding
//	@Description	Returns the site name, the logo and favicon file names (empty when not set), the contact line of the not-found page and the limits the server enforces (brandingConstraints). No authentication needed; the login page reads it. The response includes notFoundContact because the not-found page shows it to everyone. Global middleware can still reject a request before the handler runs: 401 for an invalid, revoked or expired API key (only when API-key management is enabled) or for an identity asserted by a trusted reverse proxy that LeafWiki rejects (only when reverse-proxy authentication is enabled), and 429 when API-key attempts are throttled.
//	@Tags			branding
//	@Produce		json
//	@Success		200	{object}	branding.BrandingResponse	"The current branding"
//	@Failure		401	{object}	dto.LegacyError	"Invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	dto.ErrorResponse	"Reading the branding failed (code branding_config_unavailable)"
//	@Failure		503	{object}	dto.LegacyError	"The API-key store is unavailable during a live restore (when API-key management is enabled)"
//	@Router			/branding [get]
func (r *Routes) handleGetBranding(c *gin.Context) {
	out, err := r.getBranding.Execute(c.Request.Context())
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, newBrandingResponse(out.Config))
}

// handleUpdateBranding handles PUT /api/branding
//
//	@Summary		Update the branding
//	@Description	A full replace of the editable fields: both fields are trimmed of surrounding whitespace before they are checked and stored. siteName is required and must not be blank (after trimming) or longer than brandingConstraints.maxSiteNameLength (default 100); control characters other than tab, newline and carriage return are rejected. notFoundContact is optional; omitting it (or sending null or "") clears the contact line shown on the not-found page. It must be a single line (no newline or carriage return), at most brandingConstraints.maxNotFoundContactLength (default 200), and free of control characters other than tab. Both limits count bytes, not characters. Answers 200 with the updated branding.
//	@Description	Access: admin only (session cookie, API key or reverse-proxy identity; an API key acts with the lesser of its own and its owner's role); public access does not open it: anonymous callers get 401 also when public access is on, and an editor or viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. When authentication is disabled (--disable-auth), every branding write answers 403.
//	@Tags			branding
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			request	body		branding.UpdateBrandingRequest	true	"The site name and the optional contact line"
//	@Success		200		{object}	branding.BrandingResponse	"The updated branding"
//	@Failure		400		{object}	object	"The body is missing or not valid JSON, or a field has the wrong type (code branding_invalid_payload): an ErrorResponse. A siteName that is blank after trimming, too long or has control characters, or a notFoundContact that is too long, spans several lines or has control characters, answers the validation shape instead (dto.ValidationErrorResponse): error is the string validation_error and fields lists one object with field and message per invalid field. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is not an admin, or sent a cookie session without a matching CSRF token, or authentication is disabled"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Saving failed (code branding_update_failed) or reading the saved branding back failed (code branding_config_unavailable): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/branding [put]
func (r *Routes) handleUpdateBranding(c *gin.Context) {
	var req UpdateBrandingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondWithBrandingStatusError(c, http.StatusBadRequest, ErrCodeBrandingInvalidPayload, "Invalid payload", "invalid payload")
		return
	}
	out, err := r.updateBranding.Execute(c.Request.Context(), UpdateBrandingInput{ //nolint:staticcheck // S1016: map field by field so a field added to the use-case input never becomes settable from the request body
		SiteName:        req.SiteName,
		NotFoundContact: req.NotFoundContact,
	})
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, newBrandingResponse(out.Config))
}

// handleUploadLogo handles POST /api/branding/logo
//
//	@Summary		Upload the logo
//	@Description	Stores one file, sent as the multipart form field "file", as logo.EXT (EXT is the lower-case extension of the uploaded name), replacing the previous logo, and answers 200 (not 201) with the updated branding and the stored file name in path; the file is served under /branding/{path}. The allowed extensions and the size limit are in brandingConstraints of the branding (logoExts and maxLogoSize; by default png, jpg, jpeg and webp, 1 MiB); a file with another extension answers 400 branding_logo_invalid_type. The limit counts the whole request body, multipart framing included, so the file itself must be slightly smaller; a body over it answers 413 branding_logo_too_large. A body that is not valid multipart (JSON, empty, a multipart type without boundary) answers 413 branding_logo_too_large as well; a valid multipart body without a "file" part answers 400 branding_logo_missing.
//	@Description	Access: admin only (session cookie, API key or reverse-proxy identity; an API key acts with the lesser of its own and its owner's role); public access does not open it: anonymous callers get 401 also when public access is on, and an editor or viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. When authentication is disabled (--disable-auth), every branding write answers 403.
//	@Tags			branding
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			file	formData	file	true	"The logo image"
//	@Success		200		{object}	branding.UploadBrandingFileResponse	"The updated branding and the stored file name"
//	@Failure		400		{object}	dto.ErrorResponse	"The extension is not allowed (code branding_logo_invalid_type), or a valid multipart body has no file part (code branding_logo_missing)"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is not an admin, or sent a cookie session without a matching CSRF token, or authentication is disabled"
//	@Failure		413		{object}	dto.ErrorResponse	"The body exceeds the limit, or is not valid multipart (code branding_logo_too_large)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Reading the limits failed (code branding_internal_error), storing failed (code branding_logo_upload_failed), or reading the stored branding back failed (code branding_config_unavailable): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/branding/logo [post]
func (r *Routes) handleUploadLogo(c *gin.Context) {
	constraints, err := r.brandingService.GetBranding()
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	maxSize := constraints.BrandingConstraints.MaxLogoSize
	file, header, err := httpinternal.ParseUploadedFile(c, maxSize, "file")
	if err != nil {
		if errors.Is(err, httpinternal.ErrUploadTooLarge) {
			respondWithBrandingStatusError(c, http.StatusRequestEntityTooLarge, ErrCodeBrandingLogoTooLarge, "File too large", "file too large")
		} else {
			respondWithBrandingStatusError(c, http.StatusBadRequest, ErrCodeBrandingLogoMissing, "Missing file", "missing file")
		}
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			r.log.Error("could not close logo file", "error", err)
		}
	}()
	out, err := r.uploadLogo.Execute(c.Request.Context(), UploadLogoInput{File: file, Filename: header.Filename})
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, UploadBrandingFileResponse{Branding: newBrandingResponse(out.Config), Path: out.Path})
}

// handleDeleteLogo handles DELETE /api/branding/logo
//
//	@Summary		Remove the logo
//	@Description	Deletes the stored logo file and clears it in the branding, then answers 200 with the updated branding. It answers 200 also when nothing is set.
//	@Description	Access: admin only (session cookie, API key or reverse-proxy identity; an API key acts with the lesser of its own and its owner's role); public access does not open it: anonymous callers get 401 also when public access is on, and an editor or viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. When authentication is disabled (--disable-auth), every branding write answers 403.
//	@Tags			branding
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200		{object}	branding.DeleteBrandingFileResponse	"The updated branding"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is not an admin, or sent a cookie session without a matching CSRF token, or authentication is disabled"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Deleting failed (code branding_logo_delete_failed) or reading the branding back failed (code branding_config_unavailable): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/branding/logo [delete]
func (r *Routes) handleDeleteLogo(c *gin.Context) {
	out, err := r.deleteLogo.Execute(c.Request.Context())
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, DeleteBrandingFileResponse{Branding: newBrandingResponse(out.Config)})
}

// handleUploadFavicon handles POST /api/branding/favicon
//
//	@Summary		Upload the favicon
//	@Description	Stores one file, sent as the multipart form field "file", as favicon.EXT (EXT is the lower-case extension of the uploaded name), replacing the previous favicon, and answers 200 (not 201) with the updated branding and the stored file name in path; the file is served under /branding/{path}. The allowed extensions and the size limit are in brandingConstraints of the branding (faviconExts and maxFaviconSize; by default png, gif, ico and webp, 1 MiB); a file with another extension answers 400 branding_favicon_invalid_type. The limit counts the whole request body, multipart framing included, so the file itself must be slightly smaller; a body over it answers 413 branding_favicon_too_large. A body that is not valid multipart (JSON, empty, a multipart type without boundary) answers 413 branding_favicon_too_large as well; a valid multipart body without a "file" part answers 400 branding_favicon_missing.
//	@Description	Access: admin only (session cookie, API key or reverse-proxy identity; an API key acts with the lesser of its own and its owner's role); public access does not open it: anonymous callers get 401 also when public access is on, and an editor or viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. When authentication is disabled (--disable-auth), every branding write answers 403.
//	@Tags			branding
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			file	formData	file	true	"The favicon image"
//	@Success		200		{object}	branding.UploadBrandingFileResponse	"The updated branding and the stored file name"
//	@Failure		400		{object}	dto.ErrorResponse	"The extension is not allowed (code branding_favicon_invalid_type), or a valid multipart body has no file part (code branding_favicon_missing)"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is not an admin, or sent a cookie session without a matching CSRF token, or authentication is disabled"
//	@Failure		413		{object}	dto.ErrorResponse	"The body exceeds the limit, or is not valid multipart (code branding_favicon_too_large)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Reading the limits failed (code branding_internal_error), storing failed (code branding_favicon_upload_failed), or reading the stored branding back failed (code branding_config_unavailable): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/branding/favicon [post]
func (r *Routes) handleUploadFavicon(c *gin.Context) {
	constraints, err := r.brandingService.GetBranding()
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	maxSize := constraints.BrandingConstraints.MaxFaviconSize
	file, header, err := httpinternal.ParseUploadedFile(c, maxSize, "file")
	if err != nil {
		if errors.Is(err, httpinternal.ErrUploadTooLarge) {
			respondWithBrandingStatusError(c, http.StatusRequestEntityTooLarge, ErrCodeBrandingFaviconTooLarge, "File too large", "file too large")
		} else {
			respondWithBrandingStatusError(c, http.StatusBadRequest, ErrCodeBrandingFaviconMissing, "Missing file", "missing file")
		}
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			r.log.Error("could not close favicon file", "error", err)
		}
	}()
	out, err := r.uploadFavicon.Execute(c.Request.Context(), UploadFaviconInput{File: file, Filename: header.Filename})
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, UploadBrandingFileResponse{Branding: newBrandingResponse(out.Config), Path: out.Path})
}

// handleDeleteFavicon handles DELETE /api/branding/favicon
//
//	@Summary		Remove the favicon
//	@Description	Deletes the stored favicon file and clears it in the branding, then answers 200 with the updated branding. It answers 200 also when nothing is set.
//	@Description	Access: admin only (session cookie, API key or reverse-proxy identity; an API key acts with the lesser of its own and its owner's role); public access does not open it: anonymous callers get 401 also when public access is on, and an editor or viewer gets 403. Cookie sessions need the CSRF cookie and a matching X-CSRF-Token header; API keys skip CSRF. When authentication is disabled (--disable-auth), every branding write answers 403.
//	@Tags			branding
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200		{object}	branding.DeleteBrandingFileResponse	"The updated branding"
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError	"The caller is not an admin, or sent a cookie session without a matching CSRF token, or authentication is disabled"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Deleting failed (code branding_favicon_delete_failed) or reading the branding back failed (code branding_config_unavailable): the body is an ErrorResponse. Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs (an ErrorResponse), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/branding/favicon [delete]
func (r *Routes) handleDeleteFavicon(c *gin.Context) {
	out, err := r.deleteFavicon.Execute(c.Request.Context())
	if err != nil {
		respondWithBrandingError(c, err)
		return
	}
	c.JSON(http.StatusOK, DeleteBrandingFileResponse{Branding: newBrandingResponse(out.Config)})
}

func (r *Routes) handleServeBrandingAsset(c *gin.Context) {
	cfg, err := r.brandingService.GetBranding()
	if err != nil {
		r.log.Error("failed to get branding constraints", "error", err)
		c.Status(http.StatusInternalServerError)
		return
	}

	cleanPath, status := r.resolveBrandingAssetPath(c.Param("filename"), cfg)
	if status != http.StatusOK {
		c.Status(status)
		return
	}

	disableClientCache(c)
	c.File(cleanPath)
}

func (r *Routes) handleServeCurrentFavicon(c *gin.Context) {
	cfg, err := r.brandingService.GetBranding()
	if err != nil {
		r.log.Error("failed to get branding config", "error", err)
		c.Status(http.StatusInternalServerError)
		return
	}

	if cfg.FaviconFile != "" {
		cleanPath, status := r.resolveBrandingAssetPath(cfg.FaviconFile, cfg)
		if status == http.StatusOK {
			disableClientCache(c)
			c.File(cleanPath)
			return
		}
		if status == http.StatusInternalServerError {
			c.Status(status)
			return
		}
	}

	disableClientCache(c)
	c.Data(http.StatusOK, "image/svg+xml", []byte(httpinternal.DefaultFaviconSVG))
}

func (r *Routes) resolveBrandingAssetPath(filename string, cfg *corebanding.BrandingConfigResponse) (string, int) {
	// Prevent path traversal or poisoned config values.
	if corebanding.ContainsUnsafePath(filename) {
		return "", http.StatusForbidden
	}

	allowedExts := make(map[string]bool)
	for _, ext := range cfg.BrandingConstraints.LogoExts {
		allowedExts[ext] = true
	}
	for _, ext := range cfg.BrandingConstraints.FaviconExts {
		allowedExts[ext] = true
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if !allowedExts[ext] {
		return "", http.StatusForbidden
	}

	brandingDir := r.brandingService.GetBrandingAssetsDir()
	filePath := filepath.Join(brandingDir, filename)
	cleanPath := filepath.Clean(filePath)
	cleanBrandingDir := filepath.Clean(brandingDir)

	rel, err := filepath.Rel(cleanBrandingDir, cleanPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", http.StatusForbidden
	}

	if _, err := os.Stat(cleanPath); os.IsNotExist(err) {
		return "", http.StatusNotFound
	} else if err != nil {
		r.log.Error("error checking branding file", "error", err, "path", cleanPath)
		return "", http.StatusInternalServerError
	}

	return cleanPath, http.StatusOK
}

func disableClientCache(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", time.Unix(0, 0).UTC().Format(http.TimeFormat))
}

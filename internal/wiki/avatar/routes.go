package avatar

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	coreavatar "github.com/perber/wiki/internal/avatar"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

// Routes is the RouteRegistrar for the avatar domain.
type Routes struct {
	uploadAvatar  *UploadAvatarUseCase
	deleteAvatar  *DeleteAvatarUseCase
	avatarService *coreavatar.AvatarService
	authService   *coreauth.AuthService
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	UploadAvatar  *UploadAvatarUseCase
	DeleteAvatar  *DeleteAvatarUseCase
	AvatarService *coreavatar.AvatarService
	AuthService   *coreauth.AuthService
}

// NewRoutes constructs the avatar RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		uploadAvatar:  cfg.UploadAvatar,
		deleteAvatar:  cfg.DeleteAvatar,
		avatarService: cfg.AvatarService,
		authService:   cfg.AuthService,
	}
}

// RegisterRoutes implements RouteRegistrar. Any authenticated user manages
// only their own avatar — there is no admin override (self-service only).
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	base := ctx.Base

	// Public avatar static file server — unauthenticated, path-traversal
	// protected. A missing avatar returns a bare 404 so the frontend's
	// AvatarImage -> AvatarFallback degrades to initials automatically.
	base.Match(httpinternal.GetAndHead, "/avatars/:userId", r.handleServeAvatar)

	authGroup := ctx.APIAuthGroup(r.authService)
	authGroup.POST("/user/avatar", r.handleUploadAvatar)
	authGroup.DELETE("/user/avatar", r.handleDeleteAvatar)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleUploadAvatar handles POST /api/user/avatar
//
//	@Summary		Upload the caller's avatar
//	@Description	Stores the image sent as the multipart form field "file" as the caller's avatar, replacing any previous one, and answers 200 without a body. Accepted are .gif, .jpeg, .jpg, .png and .webp, decided by the extension of the uploaded file name in any case, not by the content. The image is decoded, center-cropped to a square, resized to 256 x 256 pixels and stored as PNG; it is then served at /avatars/{userId}, outside /api. The request body may be at most 5 MiB, multipart framing included; a larger one answers 413 avatar_upload_failed. A body that is not valid multipart (JSON, empty, a multipart type without boundary) or a malformed query string answers 413 avatar_upload_failed as well; a valid multipart body without a "file" part answers 400 avatar_upload_failed. An image of more than 16777216 pixels (4096 x 4096), wider or taller than 16384 pixels, or with a zero width or height answers 400 avatar_invalid_dimensions.
//	@Description	Access: any signed-in user, viewer, editor or admin (session cookie, API key or reverse-proxy identity), and only for their own avatar. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) every caller is the shared public editor (user ID public-editor). Every caller needs the CSRF cookie and a matching X-CSRF-Token header: a cookie session, a reverse-proxy identity, and also with --disable-auth; only a resolved API key skips CSRF. Send the CSRF token in the X-CSRF-Token header.
//	@Tags			avatar
//	@Accept			mpfd
//	@Produce		json
//	@Security		BearerAuth
//	@Param			file	formData	file	true	"The image (.gif, .jpeg, .jpg, .png or .webp)"
//	@Success		200		"The avatar is stored; no body"
//	@Failure		400		{object}	dto.ErrorResponse	"Valid multipart body without a file part (code avatar_upload_failed), a file name without an accepted extension (code avatar_invalid_type, args: the extension and the accepted ones), content that is not a decodable image, an empty file included (code avatar_decode_failed), or an image too large in pixels or with a zero width or height (code avatar_invalid_dimensions, args: width, height and the pixel limit)"
//	@Failure		401		{object}	dto.LegacyError		"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError		"No CSRF cookie with a matching X-CSRF-Token header (every caller but a resolved API key needs it, also with --disable-auth)"
//	@Failure		413		{object}	dto.ErrorResponse	"The body exceeds 5 MiB or is not valid multipart, or the query string is malformed (code avatar_upload_failed)"
//	@Failure		429		{object}	dto.LegacyError		"API-key attempts throttled"
//	@Failure		500		{object}	object				"Storing failed: the body is an ErrorResponse (code avatar_upload_failed or avatar_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object				"Writes are blocked while a live restore runs (an ErrorResponse, code restore_writes_disabled), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/user/avatar [post]
func (r *Routes) handleUploadAvatar(c *gin.Context) {
	user := authmw.MustGetUser(c)

	file, header, err := httpinternal.ParseUploadedFile(c, coreavatar.MaxUploadSize, "file")
	if err != nil {
		if errors.Is(err, httpinternal.ErrUploadTooLarge) {
			respondWithAvatarStatusError(c, http.StatusRequestEntityTooLarge, ErrCodeAvatarUploadFailed, "File too large", "file too large")
		} else {
			respondWithAvatarStatusError(c, http.StatusBadRequest, ErrCodeAvatarUploadFailed, "Missing file", "missing file")
		}
		return
	}
	defer func() { _ = file.Close() }()

	if err := r.uploadAvatar.Execute(c.Request.Context(), UploadAvatarInput{
		UserID:   user.ID,
		File:     file,
		Filename: header.Filename,
	}); err != nil {
		respondWithAvatarError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

// handleDeleteAvatar handles DELETE /api/user/avatar
//
//	@Summary		Delete the caller's avatar
//	@Description	Removes the caller's avatar and answers 200 without a body, also when there is none; the UI then shows the user's initials.
//	@Description	Access: any signed-in user, viewer, editor or admin (session cookie, API key or reverse-proxy identity), and only for their own avatar. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) every caller is the shared public editor (user ID public-editor). Every caller needs the CSRF cookie and a matching X-CSRF-Token header: a cookie session, a reverse-proxy identity, and also with --disable-auth; only a resolved API key skips CSRF. Send the CSRF token in the X-CSRF-Token header.
//	@Tags			avatar
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	"The avatar is removed, or there was none; no body"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError	"No CSRF cookie with a matching X-CSRF-Token header (every caller but a resolved API key needs it, also with --disable-auth)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object			"Deleting failed: the body is an ErrorResponse (code avatar_delete_failed or avatar_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object			"Writes are blocked while a live restore runs (an ErrorResponse, code restore_writes_disabled), or the API-key store is unavailable during one (a LegacyError, when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/user/avatar [delete]
func (r *Routes) handleDeleteAvatar(c *gin.Context) {
	user := authmw.MustGetUser(c)

	if err := r.deleteAvatar.Execute(c.Request.Context(), DeleteAvatarInput{UserID: user.ID}); err != nil {
		respondWithAvatarError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

func (r *Routes) handleServeAvatar(c *gin.Context) {
	userID := c.Param("userId")

	// Defense in depth against path traversal — AvatarService.AvatarPath
	// already rejects unsafe ids internally, but reject obviously unsafe
	// values before even asking.
	if strings.ContainsAny(userID, "/\\") || strings.Contains(userID, "..") {
		c.Status(http.StatusNotFound)
		return
	}

	path, found := r.avatarService.AvatarPath(userID)
	if !found {
		c.Status(http.StatusNotFound)
		return
	}

	disableClientCache(c)
	c.File(path)
}

func disableClientCache(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", time.Unix(0, 0).UTC().Format(http.TimeFormat))
}

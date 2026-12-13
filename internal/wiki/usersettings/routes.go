package usersettings

import (
	"net/http"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

// Routes is the RouteRegistrar for the user-settings domain.
type Routes struct {
	getUserSettings    *GetUserSettingsUseCase
	updateUserSettings *UpdateUserSettingsUseCase
	authService        *coreauth.AuthService
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	GetUserSettings    *GetUserSettingsUseCase
	UpdateUserSettings *UpdateUserSettingsUseCase
	AuthService        *coreauth.AuthService
}

// NewRoutes constructs the user-settings RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		getUserSettings:    cfg.GetUserSettings,
		updateUserSettings: cfg.UpdateUserSettings,
		authService:        cfg.AuthService,
	}
}

// RegisterRoutes implements RouteRegistrar. Any authenticated user manages
// only their own settings — there is no admin override.
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	authGroup := ctx.APIAuthGroup(r.authService)
	authGroup.GET("/user-settings", r.handleGetUserSettings)
	authGroup.PUT("/user-settings", r.handleUpdateUserSettings)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleGetUserSettings handles GET /api/user-settings
//
//	@Summary		Get the caller's settings
//	@Description	Returns the caller's preferences. A user who never saved any gets the defaults (language en, autoSave true, dateFormat and timeFormat locale) with updatedAt 0001-01-01T00:00:00Z; reading saves nothing.
//	@Description	Access: any signed-in user, viewer, editor or admin (session cookie, API key or reverse-proxy identity), and only their own settings. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) every caller is the shared public editor (user ID public-editor) and shares its settings.
//	@Tags			usersettings
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	usersettings.UserSettingsResponse	"The caller's settings, or the defaults"
//	@Failure		401	{object}	dto.LegacyError						"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		429	{object}	dto.LegacyError						"API-key attempts throttled"
//	@Failure		500	{object}	object								"Loading failed: the body is an ErrorResponse (code usersettings_load_failed or usersettings_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object								"The settings store is suspended for a live restore: an ErrorResponse (code usersettings_store_unavailable). The API-key middleware answers a LegacyError when its store is unavailable. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/user-settings [get]
func (r *Routes) handleGetUserSettings(c *gin.Context) {
	user := authmw.MustGetUser(c)
	settings, err := r.getUserSettings.Execute(c.Request.Context(), user.ID)
	if err != nil {
		respondWithUserSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, userSettingsResponse(settings))
}

// handleUpdateUserSettings handles PUT /api/user-settings
//
//	@Summary		Update the caller's settings
//	@Description	Changes the fields given in the body and keeps the others; an omitted or null field stays as it is, unknown fields are ignored and field names match case-insensitively. Only the first JSON value of the body is read; data after it is ignored. Answers 200 with all of the caller's settings and updatedAt set to now, also when nothing changed ({} or a JSON null body). The values are checked before anything is saved: a value the server does not accept answers 400 and saves nothing.
//	@Description	Access: any signed-in user, viewer, editor or admin (session cookie, API key or reverse-proxy identity), and only their own settings. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) every caller is the shared public editor (user ID public-editor) and shares its settings. Every caller needs the CSRF cookie and a matching X-CSRF-Token header: a cookie session, a reverse-proxy identity, and also with --disable-auth; only a resolved API key skips CSRF. Send the CSRF token in the X-CSRF-Token header.
//	@Tags			usersettings
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			request	body		usersettings.UpdateUserSettingsRequest	true	"The settings to change"
//	@Success		200		{object}	usersettings.UserSettingsResponse		"All of the caller's settings after the change"
//	@Failure		400		{object}	object									"The body is missing or its first JSON value does not decode as a JSON object (a JSON null counts as an empty object and answers 200), or a field has the wrong type (code usersettings_invalid_payload): an ErrorResponse. A language, dateFormat or timeFormat the server does not accept answers the validation shape instead: error is the string validation_error and fields lists one object with field and message per rejected field. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		401		{object}	dto.LegacyError							"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError							"No CSRF cookie with a matching X-CSRF-Token header (every caller but a resolved API key needs it, also with --disable-auth)"
//	@Failure		429		{object}	dto.LegacyError							"API-key attempts throttled"
//	@Failure		500		{object}	object									"Saving failed: the body is an ErrorResponse (code usersettings_update_failed or usersettings_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object									"Writes are blocked while a live restore runs (code restore_writes_disabled), or the settings store is suspended for one (code usersettings_store_unavailable): an ErrorResponse. The API-key middleware answers a LegacyError when its store is unavailable. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/user-settings [put]
func (r *Routes) handleUpdateUserSettings(c *gin.Context) {
	var req UpdateUserSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondWithUserSettingsStatusError(c, http.StatusBadRequest, ErrCodeUserSettingsInvalidPayload, "Invalid payload", "invalid payload")
		return
	}

	user := authmw.MustGetUser(c)
	settings, err := r.updateUserSettings.Execute(c.Request.Context(), UpdateUserSettingsInput{
		UserID:     user.ID,
		Language:   req.Language,
		AutoSave:   req.AutoSave,
		DateFormat: req.DateFormat,
		TimeFormat: req.TimeFormat,
	})
	if err != nil {
		respondWithUserSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, userSettingsResponse(settings))
}

package apikeys

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

// Routes is the RouteRegistrar for API key management.
type Routes struct {
	createAPIKey *CreateAPIKeyUseCase
	listAPIKeys  *ListAPIKeysUseCase
	revokeAPIKey *RevokeAPIKeyUseCase
	authService  *coreauth.AuthService
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	CreateAPIKey *CreateAPIKeyUseCase
	ListAPIKeys  *ListAPIKeysUseCase
	RevokeAPIKey *RevokeAPIKeyUseCase
	AuthService  *coreauth.AuthService
}

// NewRoutes constructs the api-keys RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	return &Routes{
		createAPIKey: cfg.CreateAPIKey,
		listAPIKeys:  cfg.ListAPIKeys,
		revokeAPIKey: cfg.RevokeAPIKey,
		authService:  cfg.AuthService,
	}
}

// RegisterRoutes implements RouteRegistrar. All three routes are admin-only
// and require the normal cookie-authenticated session — RequireCookieSession
// enforces that API keys manage themselves through the UI, not through
// another API key (an admin-scoped key must not be able to enumerate or
// manage every key in the system).
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	opts := ctx.Opts
	authGroup := ctx.APIAuthGroup(r.authService)

	authGroup.POST("/api-keys", authmw.RequireCookieSession(), authmw.RequireAdmin(opts.AuthDisabled), r.handleCreateAPIKey)
	authGroup.GET("/api-keys", authmw.RequireCookieSession(), authmw.RequireAdmin(opts.AuthDisabled), r.handleListAPIKeys)
	authGroup.DELETE("/api-keys/:id", authmw.RequireCookieSession(), authmw.RequireAdmin(opts.AuthDisabled), r.handleRevokeAPIKey)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleCreateAPIKey handles POST /api/api-keys
//
//	@Summary		Create an API key
//	@Description	Creates a key that acts as the user userId, with the lesser of that user's role and the key's role (default viewer), and answers 201 with the stored key and its plaintext secret. The secret is shown only in this response: the server stores just a hash, so it can never be retrieved again; a lost secret means revoking the key and creating a new one. expiresAt is an RFC 3339 date-time in the future (any offset, answered in UTC); empty or omitted means the key never expires. The handler checks the body before it checks for API-key management, so an unusable body answers 400 also when API-key management is off.
//	@Description	Access: admin only, browser-session only (a cookie session or a reverse-proxy identity). An API key is rejected with 403, also an admin-scoped one, so keys cannot manage keys. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) the answer is 403, and without --enable-api-key-management an admin gets 403 api_keys_disabled. Every caller needs the CSRF cookie and a matching X-CSRF-Token header: a cookie session, a reverse-proxy identity, and also with --disable-auth; only a resolved API key skips CSRF, and this route rejects keys anyway. The csrf_token form field is no alternative here: a form body passes CSRF but is not JSON, so it answers 400 api_key_invalid_request.
//	@Tags			apikeys
//	@Accept			json
//	@Produce		json
//	@Param			request	body		apikeys.CreateAPIKeyRequest	true	"Name, owner, and optionally role and expiry of the key"
//	@Success		201		{object}	apikeys.CreateAPIKeyResponse	"The stored key and its plaintext secret, shown only this once"
//	@Failure		400		{object}	object	"Body missing or malformed, or name or userId missing, null or empty (code api_key_invalid_request), expiresAt not an RFC 3339 date-time (code api_key_invalid_expiry), or no user with this userId (code api_key_user_not_found): an ErrorResponse. A name or userId of only whitespace, an unknown role or an expiry that is not in the future answer the validation shape instead: error is the string validation_error and fields lists one object with field and message per broken rule. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		401		{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	object	"The caller is not an admin, used an API key, or sent no CSRF cookie with a matching X-CSRF-Token header (every caller but a resolved API key needs it, also with --disable-auth), or authentication is disabled: a LegacyError. API-key management is not enabled: an ErrorResponse (code api_keys_disabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		409		{object}	dto.ErrorResponse	"No unique key prefix could be generated; retry (code api_key_prefix_collision)"
//	@Failure		429		{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500		{object}	object	"Creating failed: the body is an ErrorResponse (code api_key_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object	"Writes are blocked while a live restore runs, or the key or user store is suspended for one (code apikey_store_unavailable or auth_user_store_unavailable): an ErrorResponse. The API-key middleware answers a LegacyError when its store is unavailable. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/api-keys [post]
func (r *Routes) handleCreateAPIKey(c *gin.Context) {
	admin := authmw.MustGetUser(c)
	if admin == nil {
		return
	}

	var req CreateAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondWithAPIKeyStatusError(c, http.StatusBadRequest, ErrCodeAPIKeyInvalidRequest, "Invalid request", "invalid request")
		return
	}

	var expiresAt *time.Time
	if strings.TrimSpace(req.ExpiresAt) != "" {
		parsed, err := time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			respondWithAPIKeyStatusError(c, http.StatusBadRequest, ErrCodeAPIKeyInvalidExpiry, "Invalid expiry date", "invalid expiry date")
			return
		}
		expiresAt = &parsed
	}

	out, err := r.createAPIKey.Execute(c.Request.Context(), CreateAPIKeyInput{
		Name: req.Name, UserID: req.UserID, Role: req.Role, ExpiresAt: expiresAt, CreatedBy: admin.ID,
	})
	if err != nil {
		respondWithAPIKeyError(c, err)
		return
	}

	c.JSON(http.StatusCreated, CreateAPIKeyResponse{
		Key:    apiKeyResponse(out.Key),
		Secret: out.Secret,
	})
}

// handleListAPIKeys handles GET /api/api-keys
//
//	@Summary		List the API keys
//	@Description	Returns every key of every user, newest first, revoked and expired ones included; [] when there are none. A key never carries its secret or hash. lastUsedAt is updated at most every five minutes.
//	@Description	Access: admin only, browser-session only (a cookie session or a reverse-proxy identity). An API key is rejected with 403, also an admin-scoped one, so keys cannot manage keys. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) the answer is 403, and without --enable-api-key-management an admin gets 403 api_keys_disabled.
//	@Tags			apikeys
//	@Produce		json
//	@Success		200	{array}		apikeys.APIKeyResponse	"The keys; an empty list when there are none"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	object	"The caller is not an admin, used an API key, or authentication is disabled: a LegacyError. API-key management is not enabled: an ErrorResponse (code api_keys_disabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"Listing failed: the body is an ErrorResponse (code api_key_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object	"The key store is suspended for a live restore: an ErrorResponse (code apikey_store_unavailable). The API-key middleware answers a LegacyError when its store is unavailable. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/api-keys [get]
func (r *Routes) handleListAPIKeys(c *gin.Context) {
	out, err := r.listAPIKeys.Execute(c.Request.Context())
	if err != nil {
		respondWithAPIKeyError(c, err)
		return
	}
	c.JSON(http.StatusOK, apiKeyListResponse(out.Keys))
}

// handleRevokeAPIKey handles DELETE /api/api-keys/{id}
//
//	@Summary		Revoke an API key
//	@Description	Revokes the key with this ID, effective with the next request that uses it, and answers 204 without a body. The key stays in the list with revokedAt set; revoking it again answers 204 and keeps the first revocation time. An empty ID never reaches the handler: the router answers a plain-text 404.
//	@Description	Access: admin only, browser-session only (a cookie session or a reverse-proxy identity). An API key is rejected with 403, also an admin-scoped one, so keys cannot manage keys. Public access does not open it: anonymous callers get 401 also when public access is on. With authentication disabled (--disable-auth) the answer is 403, and without --enable-api-key-management an admin gets 403 api_keys_disabled. Every caller needs the CSRF cookie and a matching X-CSRF-Token header: a cookie session, a reverse-proxy identity, and also with --disable-auth; only a resolved API key skips CSRF, and this route rejects keys anyway. The csrf_token form field is no alternative here: it is not read from a DELETE body.
//	@Tags			apikeys
//	@Produce		json
//	@Param			id	path	string	true	"API key ID"
//	@Success		204	"The key is revoked"
//	@Failure		401	{object}	dto.LegacyError	"No valid session (also when public access is on), an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	object	"The caller is not an admin, used an API key, or sent no CSRF cookie with a matching X-CSRF-Token header (every caller but a resolved API key needs it, also with --disable-auth), or authentication is disabled: a LegacyError. API-key management is not enabled: an ErrorResponse (code api_keys_disabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		404	{object}	dto.ErrorResponse	"No key with this ID (code api_key_not_found)"
//	@Failure		429	{object}	dto.LegacyError	"API-key attempts throttled"
//	@Failure		500	{object}	object	"Revoking failed: the body is an ErrorResponse (code api_key_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object	"Writes are blocked while a live restore runs, or the key store is suspended for one (code apikey_store_unavailable): an ErrorResponse. The API-key middleware answers a LegacyError when its store is unavailable. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/api-keys/{id} [delete]
func (r *Routes) handleRevokeAPIKey(c *gin.Context) {
	id := c.Param("id")
	if err := r.revokeAPIKey.Execute(c.Request.Context(), RevokeAPIKeyInput{ID: id}); err != nil {
		respondWithAPIKeyError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

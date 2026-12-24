// Package sharelinks is the API for managing share links (#1252): editors and
// admins create, list and revoke the links of a page, and admins list all
// links, in a browser session only. Reading through a link, with no identity,
// is internal/wiki/shares.
package sharelinks

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
)

type shareLinkCreateExecutor interface {
	Execute(ctx context.Context, in CreateShareLinkInput) (*CreateShareLinkOutput, error)
}

type pageShareLinksListExecutor interface {
	Execute(ctx context.Context, in ListPageShareLinksInput) (*ListPageShareLinksOutput, error)
}

type shareLinkRevokeExecutor interface {
	Execute(ctx context.Context, in RevokeShareLinkInput) error
}

type shareLinksListExecutor interface {
	Execute(ctx context.Context, in ListShareLinksInput) (*ListShareLinksOutput, error)
}

type shareLinksSettingsGetter interface {
	Execute(ctx context.Context, in GetShareLinksSettingsInput) (*GetShareLinksSettingsOutput, error)
}

type shareLinksEnabledSetter interface {
	Execute(ctx context.Context, in SetShareLinksEnabledInput) (*SetShareLinksEnabledOutput, error)
}

// Routes is the RouteRegistrar for managing share links.
type Routes struct {
	create       shareLinkCreateExecutor
	listPage     pageShareLinksListExecutor
	revoke       shareLinkRevokeExecutor
	listAll      shareLinksListExecutor
	getSettings  shareLinksSettingsGetter
	setEnabled   shareLinksEnabledSetter
	userResolver userLabelResolver
	authService  *coreauth.AuthService
	log          *slog.Logger
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	Create             *CreateShareLinkUseCase
	ListPageShareLinks *ListPageShareLinksUseCase
	Revoke             *RevokeShareLinkUseCase
	ListShareLinks     *ListShareLinksUseCase
	GetSettings        *GetShareLinksSettingsUseCase
	SetEnabled         *SetShareLinksEnabledUseCase
	UserResolver       *coreauth.UserResolver
	AuthService        *coreauth.AuthService
	Log                *slog.Logger
}

// NewRoutes constructs the share link management RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	r := &Routes{
		create:      cfg.Create,
		listPage:    cfg.ListPageShareLinks,
		revoke:      cfg.Revoke,
		listAll:     cfg.ListShareLinks,
		getSettings: cfg.GetSettings,
		setEnabled:  cfg.SetEnabled,
		authService: cfg.AuthService,
		log:         log.With("component", "sharelinks"),
	}
	if cfg.UserResolver != nil { // a nil *UserResolver in the interface would not compare nil
		r.userResolver = cfg.UserResolver
	}
	return r
}

// RegisterRoutes implements RouteRegistrar. Every route is for editors and
// admins in a browser session: RequireCookieSession keeps API keys from
// minting links that open pages to anyone.
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	g := ctx.APIAuthGroup(r.authService)
	g.POST("/pages/:id/share-links", authmw.RequireCookieSession(), authmw.RequireEditorOrAdmin(), r.handleCreateShareLink)
	g.GET("/pages/:id/share-links", authmw.RequireCookieSession(), authmw.RequireEditorOrAdmin(), r.handleListPageShareLinks)
	g.DELETE("/share-links/:id", authmw.RequireCookieSession(), authmw.RequireEditorOrAdmin(), r.handleRevokeShareLink)
	g.GET("/share-links", authmw.RequireCookieSession(), authmw.RequireAdmin(ctx.Opts.AuthDisabled), r.handleListShareLinks)
	// Editors read the settings too: the share dialog shows whether links can
	// be created. Gin prefers this static segment to /share-links/:id.
	g.GET("/share-links/settings", authmw.RequireCookieSession(), authmw.RequireEditorOrAdmin(), r.handleGetShareLinksSettings)
	// /admin/settings is shared with internal/wiki/instancesettings; each
	// slice registers its own setting there.
	g.PUT("/admin/settings/share-links", authmw.RequireCookieSession(), authmw.RequireAdmin(ctx.Opts.AuthDisabled), r.handleSetShareLinksEnabled)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleCreateShareLink handles POST /api/pages/:id/share-links
//
//	@Summary		Create a share link
//	@Description	Creates a link that lets anyone holding it read the page without an account, through the reads under /api/shared/{token}. With includeChildren the link also opens every page below it, including pages added later; that needs confirmSubtree as well. The answer carries the token, the only time it is returned, and is never cached (Cache-Control: no-store). While an admin has switched share links off, no link can be created (403 share_link_disabled). Pinned off by --enable-share-links=false, the route does not exist (404).
//	@Description	Access: editors and admins, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. Writes need the CSRF cookie and a matching X-CSRF-Token header. With authentication disabled (--disable-auth) the public editor may use it.
//	@Tags			share-links
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string						true	"Page ID"
//	@Param			body	body		CreateShareLinkRequest		true	"Scope and expiry of the link; {} creates a single-page link that never expires"
//	@Success		201		{object}	CreatedShareLinkResponse	"The link and its token"
//	@Failure		400		{object}	dto.ErrorResponse			"Malformed body (code share_link_invalid_request), an expiry that is not an RFC 3339 timestamp in the future (code share_link_invalid_expiry), includeChildren without confirmSubtree (code share_link_missing_subtree_confirmation), or an unknown page or the tree root (code share_link_invalid_page)"
//	@Failure		401		{object}	dto.LegacyError				"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	object						"Share links switched off: an ErrorResponse (code share_link_disabled). Missing or mismatching CSRF token, an API key instead of a browser session, or a viewer: a LegacyError from the middleware. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		429		{object}	dto.LegacyError				"API-key attempts throttled"
//	@Failure		500		{object}	object						"Creating the link failed: the body is an ErrorResponse (code share_link_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object						"A live restore is running: an ErrorResponse (code share_link_store_unavailable, or restore_writes_disabled from the write gate), or a LegacyError when the API-key store is unavailable (when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/pages/{id}/share-links [post]
func (r *Routes) handleCreateShareLink(c *gin.Context) {
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}
	var req CreateShareLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		r.respondWithError(c, errInvalidRequest())
		return
	}
	var expiresAt *time.Time
	if strings.TrimSpace(req.ExpiresAt) != "" {
		parsed, err := time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			r.respondWithError(c, errInvalidExpiryFormat())
			return
		}
		expiresAt = &parsed
	}

	out, err := r.create.Execute(c.Request.Context(), CreateShareLinkInput{
		PageID:          c.Param("id"),
		IncludeChildren: req.IncludeChildren,
		ConfirmSubtree:  req.ConfirmSubtree,
		ExpiresAt:       expiresAt,
		CreatedBy:       user.ID,
	})
	if err != nil {
		r.respondWithError(c, err)
		return
	}
	// The token is shown once; no browser or proxy cache may keep it.
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusCreated, CreatedShareLinkResponse{
		Link:  toShareLinkResponse(out.Link, r.userResolver),
		Token: out.Token,
	})
}

// handleListPageShareLinks handles GET /api/pages/:id/share-links
//
//	@Summary		List a page's share links
//	@Description	Lists the links to the page, newest first, expired ones included. Tokens are never listed. A page without links, and an unknown page ID, answer an empty list. Keeps working while an admin has switched share links off. Pinned off by --enable-share-links=false, the route does not exist (404).
//	@Description	Access: editors and admins, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. Public access does not open it. With authentication disabled (--disable-auth) the public editor may use it.
//	@Tags			share-links
//	@Produce		json
//	@Param			id	path		string				true	"Page ID"
//	@Success		200	{array}		ShareLinkResponse	"The page's links; an empty list when there are none"
//	@Failure		401	{object}	dto.LegacyError		"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError		"An API key instead of a browser session, or a viewer"
//	@Failure		429	{object}	dto.LegacyError		"API-key attempts throttled"
//	@Failure		500	{object}	object				"Listing the links failed: the body is an ErrorResponse (code share_link_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object				"A live restore is running: an ErrorResponse (code share_link_store_unavailable), or a LegacyError when the API-key store is unavailable (when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/pages/{id}/share-links [get]
func (r *Routes) handleListPageShareLinks(c *gin.Context) {
	out, err := r.listPage.Execute(c.Request.Context(), ListPageShareLinksInput{PageID: c.Param("id")})
	if err != nil {
		r.respondWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, toShareLinkResponses(out.Links, r.userResolver))
}

// handleRevokeShareLink handles DELETE /api/share-links/:id
//
//	@Summary		Revoke a share link
//	@Description	Deletes the link; its token stops working on the next request. Any editor or admin may revoke any link, not only their own. Keeps working while an admin has switched share links off. Pinned off by --enable-share-links=false, the route does not exist (404).
//	@Description	Access: editors and admins, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. Writes need the CSRF cookie and a matching X-CSRF-Token header. With authentication disabled (--disable-auth) the public editor may use it.
//	@Tags			share-links
//	@Param			id	path	string	true	"Share link ID"
//	@Success		204	"Revoked"
//	@Failure		401	{object}	dto.LegacyError		"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError		"Missing or mismatching CSRF token, an API key instead of a browser session, or a viewer"
//	@Failure		404	{object}	dto.ErrorResponse	"No such link (code share_link_not_found)"
//	@Failure		429	{object}	dto.LegacyError		"API-key attempts throttled"
//	@Failure		500	{object}	object				"Revoking the link failed: the body is an ErrorResponse (code share_link_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object				"A live restore is running: an ErrorResponse (code share_link_store_unavailable, or restore_writes_disabled from the write gate), or a LegacyError when the API-key store is unavailable (when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/share-links/{id} [delete]
func (r *Routes) handleRevokeShareLink(c *gin.Context) {
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}
	if err := r.revoke.Execute(c.Request.Context(), RevokeShareLinkInput{ID: c.Param("id"), RevokedBy: user.ID}); err != nil {
		r.respondWithError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// handleListShareLinks handles GET /api/share-links
//
//	@Summary		List all share links
//	@Description	Lists every link, newest first, with the title and path of the page it opens. A link whose page was deleted stays listed as dangling, without a page, until it is revoked. creatorKind marks links of the public editor of --disable-auth, which keep working after authentication is enabled, and of deleted users. views counts the page reads through each link (not tree or asset reads) and lastAccessedAt is the last one in UTC, null when never opened; views are stored about once a minute. Nothing about the visitors is kept. Tokens are never listed. Keeps working while an admin has switched share links off. Pinned off by --enable-share-links=false, the route does not exist (404).
//	@Description	Access: admins only, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. With authentication disabled (--disable-auth) it is refused with 403, like every admin route.
//	@Tags			share-links
//	@Produce		json
//	@Success		200	{array}		AdminShareLinkResponse	"Every link; an empty list when there are none"
//	@Failure		401	{object}	dto.LegacyError			"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError			"An API key instead of a browser session, an editor or viewer, or authentication disabled"
//	@Failure		429	{object}	dto.LegacyError			"API-key attempts throttled"
//	@Failure		500	{object}	object					"Listing the links failed: the body is an ErrorResponse (code share_link_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503	{object}	object					"A live restore is running: an ErrorResponse (code share_link_store_unavailable), or a LegacyError when the API-key store is unavailable (when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/share-links [get]
func (r *Routes) handleListShareLinks(c *gin.Context) {
	out, err := r.listAll.Execute(c.Request.Context(), ListShareLinksInput{})
	if err != nil {
		r.respondWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, toAdminShareLinkResponses(out.Links, r.userResolver))
}

// handleGetShareLinksSettings handles GET /api/share-links/settings
//
//	@Summary		Read the share link settings
//	@Description	Says whether share links are on (enabled: links open and can be created) and whether --enable-share-links / LEAFWIKI_ENABLE_SHARE_LINKS pins that (envManaged: admins can't switch it through PUT /api/admin/settings/share-links). Pinned off by --enable-share-links=false, the route does not exist (404), which tells the UI that share links are unavailable.
//	@Description	Access: editors and admins, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. With authentication disabled (--disable-auth) the public editor may use it.
//	@Tags			share-links
//	@Produce		json
//	@Success		200	{object}	ShareLinksSettingsResponse	"The current settings"
//	@Failure		401	{object}	dto.LegacyError				"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403	{object}	dto.LegacyError				"An API key instead of a browser session, or a viewer"
//	@Failure		429	{object}	dto.LegacyError				"API-key attempts throttled"
//	@Failure		500	{object}	dto.LegacyError				"The authentication middleware failed"
//	@Failure		503	{object}	dto.LegacyError				"The API-key store is unavailable (when API-key management is enabled)"
//	@Router			/share-links/settings [get]
func (r *Routes) handleGetShareLinksSettings(c *gin.Context) {
	out, err := r.getSettings.Execute(c.Request.Context(), GetShareLinksSettingsInput{})
	if err != nil {
		r.respondWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, ShareLinksSettingsResponse{Enabled: out.Enabled, EnvManaged: out.EnvManaged})
}

// handleSetShareLinksEnabled handles PUT /api/admin/settings/share-links
//
//	@Summary		Switch share links on or off
//	@Description	Allows or stops share links for the whole instance, effective with the next request. Off, every read under /api/shared/{token} answers like an unknown link and no link can be created (403 share_link_disabled); existing links stay stored, listed and revocable, and work again once switched back on. When --enable-share-links / LEAFWIKI_ENABLE_SHARE_LINKS pins the setting it cannot be changed here (409); pinned off, the route does not exist (404).
//	@Description	Access: admins only, browser-session only (session cookie or reverse-proxy identity); API keys are refused with 403. Writes need the CSRF cookie and a matching X-CSRF-Token header. With authentication disabled (--disable-auth) it is refused with 403, like every admin route.
//	@Tags			share-links
//	@Accept			json
//	@Produce		json
//	@Param			body	body		ShareLinksSwitchRequest		true	"The new setting"
//	@Success		200		{object}	ShareLinksSwitchResponse	"The setting after the change"
//	@Failure		400		{object}	dto.ErrorResponse			"A body without a boolean enabled (code share_link_invalid_request)"
//	@Failure		401		{object}	dto.LegacyError				"No valid session, an invalid, revoked or expired API key (when API-key management is enabled), or a rejected trusted-proxy identity (when reverse-proxy authentication is enabled)"
//	@Failure		403		{object}	dto.LegacyError				"Missing or mismatching CSRF token, an API key instead of a browser session, an editor or viewer, or authentication disabled"
//	@Failure		409		{object}	dto.ErrorResponse			"Pinned by --enable-share-links (code share_link_env_managed)"
//	@Failure		429		{object}	dto.LegacyError				"API-key attempts throttled"
//	@Failure		500		{object}	object						"Saving the setting failed: the body is an ErrorResponse (code share_link_internal_error). Authentication middleware failures return a LegacyError instead. Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Failure		503		{object}	object						"A live restore is running: an ErrorResponse (code restore_writes_disabled from the write gate), or a LegacyError when the API-key store is unavailable (when API-key management is enabled). Swagger 2.0 cannot express this alternative, so the schema is a broad object."
//	@Router			/admin/settings/share-links [put]
func (r *Routes) handleSetShareLinksEnabled(c *gin.Context) {
	user := authmw.MustGetUser(c)
	if user == nil {
		return
	}
	var req ShareLinksSwitchRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		r.respondWithError(c, errInvalidRequest())
		return
	}
	out, err := r.setEnabled.Execute(c.Request.Context(), SetShareLinksEnabledInput{Enabled: *req.Enabled, ActorID: user.ID})
	if err != nil {
		r.respondWithError(c, err)
		return
	}
	c.JSON(http.StatusOK, ShareLinksSwitchResponse{Enabled: out.Enabled})
}

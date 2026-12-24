package shares

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/http/middleware/security"
)

// Failed share-link lookups per client in a window, like API keys. Tokens are
// 256-bit, so this is about signalling a misbehaving client, not guessing odds.
// It does not save server work: the link is resolved before the limit is
// checked, so a valid link behind a shared proxy IP is never throttled.
const (
	failedTokenLimit  = 20
	failedTokenWindow = 5 * time.Minute
)

type sharedPageGetter interface {
	Execute(ctx context.Context, in GetSharedPageInput) (*GetSharedPageOutput, error)
}

type sharedTreeGetter interface {
	Execute(ctx context.Context, in GetSharedTreeInput) (*GetSharedTreeOutput, error)
}

type sharedAssetGetter interface {
	Execute(ctx context.Context, in GetSharedAssetInput) (*GetSharedAssetOutput, error)
}

// Routes is the RouteRegistrar for reading through share links. All its
// routes share one failed-lookup limiter.
type Routes struct {
	getPage  sharedPageGetter
	getTree  sharedTreeGetter
	getAsset sharedAssetGetter
	limiter  *security.KeyedLimiter
	log      *slog.Logger
}

// RoutesConfig holds the dependencies required to build a Routes instance.
type RoutesConfig struct {
	GetPage  *GetSharedPageUseCase
	GetTree  *GetSharedTreeUseCase
	GetAsset *GetSharedAssetUseCase
	Log      *slog.Logger
}

// NewRoutes constructs the shares RouteRegistrar.
func NewRoutes(cfg RoutesConfig) *Routes {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	return &Routes{
		getPage:  cfg.GetPage,
		getTree:  cfg.GetTree,
		getAsset: cfg.GetAsset,
		limiter:  newFailedTokenLimiter(),
		log:      log.With("component", "shares"),
	}
}

func newFailedTokenLimiter() *security.KeyedLimiter {
	return security.NewKeyedLimiter(failedTokenLimit, failedTokenWindow, true)
}

// RegisterRoutes implements RouteRegistrar. Share links are capability URLs:
// no identity, hardened responses, the token never in the access log
// (ADR-0019).
func (r *Routes) RegisterRoutes(ctx httpinternal.RouterContext) {
	g := ctx.CapabilityGroup("/shared")
	g.GET("/:token/page", r.handleGetSharedRootPage)
	g.GET("/:token/pages/:id", r.handleGetSharedPage)
	g.GET("/:token/tree", r.handleGetSharedTree)
	g.GET("/:token/assets/:pageId/:name", r.handleGetSharedAsset)
}

// viewerPath is the SPA route of the share link viewer, "/s/<token>/<pageId>".
const viewerPath = "/s"

// ViewerRoutes is the RouteRegistrar for the share link viewer's SPA path. It
// registers no route, only the capability shell path, so the shell served
// there is hardened and the token never logged (ADR-0029). It is separate
// from Routes because the composition root registers it even when share links
// are pinned off: an old link opened then must not land in the access log.
type ViewerRoutes struct{}

// RegisterRoutes implements RouteRegistrar.
func (ViewerRoutes) RegisterRoutes(ctx httpinternal.RouterContext) {
	ctx.CapabilityShellPath(viewerPath)
}

// ─── Handlers ───────────────────────────────────────────────────────────────

// handleGetSharedRootPage handles GET /api/shared/:token/page
//
//	@Summary		Read the shared page
//	@Description	Returns the page a share link points to. The token in the path is the only authorization: no session, reverse-proxy identity or API key is used, and none is needed. Unknown, expired and revoked links get the same 404 as a page outside the link. While an admin has switched share links off, a valid link gets this same 404 too; pinned off by --enable-share-links=false, the route does not exist.
//	@Description	Responses carry Referrer-Policy: no-referrer, X-Robots-Tag: noindex, nofollow and Cache-Control: no-store.
//	@Tags			shared
//	@Produce		json
//	@Param			token	path		string					true	"Share link token"
//	@Success		200		{object}	scopedread.PageView		"The shared page"
//	@Failure		404		{object}	dto.ErrorResponse		"Unknown, malformed, expired or revoked link, the page no longer exists, or share links switched off (code share_link_not_found)"
//	@Failure		429		{object}	dto.ErrorResponse		"Too many failed link lookups from this client (code share_link_too_many_attempts)"
//	@Failure		500		{object}	dto.ErrorResponse		"Reading the page failed (code share_link_internal_error)"
//	@Failure		503		{object}	dto.ErrorResponse		"Share link store unavailable during a live restore (code share_link_store_unavailable)"
//	@Router			/shared/{token}/page [get]
func (r *Routes) handleGetSharedRootPage(c *gin.Context) {
	r.serveSharedPage(c, "")
}

// handleGetSharedPage handles GET /api/shared/:token/pages/:id
//
//	@Summary		Read a page inside a share link
//	@Description	Returns a page inside the share link's scope: the shared page itself, or, for a link that includes subpages, any page below it as the tree is now. The token in the path is the only authorization. A page outside the scope gets the same 404 as an unknown link. While an admin has switched share links off, a valid link gets this same 404 too; pinned off by --enable-share-links=false, the route does not exist.
//	@Description	Responses carry Referrer-Policy: no-referrer, X-Robots-Tag: noindex, nofollow and Cache-Control: no-store.
//	@Tags			shared
//	@Produce		json
//	@Param			token	path		string					true	"Share link token"
//	@Param			id		path		string					true	"Page ID"
//	@Success		200		{object}	scopedread.PageView		"The page"
//	@Failure		404		{object}	dto.ErrorResponse		"Unknown, malformed, expired or revoked link, a page outside the link, unknown or deleted, or share links switched off (code share_link_not_found)"
//	@Failure		429		{object}	dto.ErrorResponse		"Too many failed link lookups from this client (code share_link_too_many_attempts)"
//	@Failure		500		{object}	dto.ErrorResponse		"Reading the page failed (code share_link_internal_error)"
//	@Failure		503		{object}	dto.ErrorResponse		"Share link store unavailable during a live restore (code share_link_store_unavailable)"
//	@Router			/shared/{token}/pages/{id} [get]
func (r *Routes) handleGetSharedPage(c *gin.Context) {
	r.serveSharedPage(c, c.Param("id"))
}

// serveSharedPage serves pageID, or the shared page itself for "", through
// serveShared.
func (r *Routes) serveSharedPage(c *gin.Context, pageID string) {
	r.serveShared(c, func(ctx context.Context, token string) (any, error) {
		out, err := r.getPage.Execute(ctx, GetSharedPageInput{Token: token, PageID: pageID})
		if err != nil {
			return nil, err
		}
		return out.Page, nil
	})
}

// handleGetSharedTree handles GET /api/shared/:token/tree
//
//	@Summary		Read the navigation of a share link
//	@Description	Returns the shared page as the top of a tree. For a link that includes subpages, the tree holds every page below it as the tree is now, in navigation order; for a single-page link, the page alone with no children. Nothing above or beside the shared page is included. The token in the path is the only authorization. Unknown, expired and revoked links get the same 404 as the page routes. While an admin has switched share links off, a valid link gets this same 404 too; pinned off by --enable-share-links=false, the route does not exist.
//	@Description	Responses carry Referrer-Policy: no-referrer, X-Robots-Tag: noindex, nofollow and Cache-Control: no-store.
//	@Tags			shared
//	@Produce		json
//	@Param			token	path		string					true	"Share link token"
//	@Success		200		{object}	scopedread.TreeNodeView	"The shared page and the pages below it"
//	@Failure		404		{object}	dto.ErrorResponse		"Unknown, malformed, expired or revoked link, the shared page no longer exists, or share links switched off (code share_link_not_found)"
//	@Failure		429		{object}	dto.ErrorResponse		"Too many failed link lookups from this client (code share_link_too_many_attempts)"
//	@Failure		500		{object}	dto.ErrorResponse		"Reading the tree failed (code share_link_internal_error)"
//	@Failure		503		{object}	dto.ErrorResponse		"Share link store unavailable during a live restore (code share_link_store_unavailable)"
//	@Router			/shared/{token}/tree [get]
func (r *Routes) handleGetSharedTree(c *gin.Context) {
	r.serveShared(c, func(ctx context.Context, token string) (any, error) {
		out, err := r.getTree.Execute(ctx, GetSharedTreeInput{Token: token})
		if err != nil {
			return nil, err
		}
		return out.Tree, nil
	})
}

// handleGetSharedAsset handles GET /api/shared/:token/assets/:pageId/:name
//
//	@Summary		Read an asset through a share link
//	@Description	Returns an asset of the shared page or, for a link that includes subpages, of a page below it. The link's scope is checked before the file is opened, so the assets of a page outside the link are unreachable even when a shared page embeds them. The token in the path is the only authorization. A page outside the link, an unknown link and a missing file get the same 404. While an admin has switched share links off, a valid link gets this same 404 too; pinned off by --enable-share-links=false, the route does not exist.
//	@Description	Responses carry the headers of /assets (X-Content-Type-Options: nosniff, Content-Security-Policy: sandbox except for PDFs, Content-Disposition inline for raster images, audio, video and PDFs, attachment otherwise, SVG included) plus Referrer-Policy: no-referrer, X-Robots-Tag: noindex, nofollow and Cache-Control: no-store. Range requests are supported.
//	@Tags			shared
//	@Produce		octet-stream
//	@Param			token	path		string				true	"Share link token"
//	@Param			pageId	path		string				true	"ID of the page the asset belongs to"
//	@Param			name	path		string				true	"File name"
//	@Success		200		{file}		binary				"The asset"
//	@Failure		404		{object}	dto.ErrorResponse	"Unknown, malformed, expired or revoked link, a page outside the link, no such file, or share links switched off (code share_link_not_found)"
//	@Failure		429		{object}	dto.ErrorResponse	"Too many failed link lookups from this client (code share_link_too_many_attempts)"
//	@Failure		500		{object}	dto.ErrorResponse	"Reading the asset failed (code share_link_internal_error)"
//	@Failure		503		{object}	dto.ErrorResponse	"Share link store unavailable during a live restore (code share_link_store_unavailable)"
//	@Router			/shared/{token}/assets/{pageId}/{name} [get]
func (r *Routes) handleGetSharedAsset(c *gin.Context) {
	key := security.ClientBucket(c)
	out, err := r.getAsset.Execute(c.Request.Context(), GetSharedAssetInput{
		Token: c.Param("token"), PageID: c.Param("pageId"), Filename: c.Param("name"),
	})
	if err != nil {
		r.respondFailure(c, key, err)
		return
	}
	r.limiter.NotifyResult(key, true)
	defer func() { _ = out.Asset.Content.Close() }()
	security.SetUntrustedFileHeaders(c.Writer.Header(), out.Asset.Name)
	http.ServeContent(c.Writer, c.Request, out.Asset.Name, out.Asset.ModTime, out.Asset.Content)
}

// serveShared runs read, which resolves the link first, so a valid link is
// never throttled, and answers its result as JSON.
func (r *Routes) serveShared(c *gin.Context, read func(ctx context.Context, token string) (any, error)) {
	key := security.ClientBucket(c)
	body, err := read(c.Request.Context(), c.Param("token"))
	if err != nil {
		r.respondFailure(c, key, err)
		return
	}
	r.limiter.NotifyResult(key, true)
	c.JSON(http.StatusOK, body)
}

// respondFailure answers a failed shared read. Only failed lookups count
// towards the per-client limit, and once it is reached they get 429 instead
// of 404. All failure causes look the same, so the limit reveals nothing
// about which links exist.
func (r *Routes) respondFailure(c *gin.Context, key string, err error) {
	switch {
	case isNotFound(err) && !r.limiter.Allow(key):
		respondTooManyAttempts(c)
	case isNotFound(err):
		respondWithShareError(c, err)
	default:
		r.log.Error("shared read failed", "error", err)
		respondWithShareError(c, err)
	}
}

package http

import (
	"context"
	"html"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// The SPA shell is the HTML document served for every GET or HEAD that no
// route matched (deep links into the SPA). Features shape it through two seams
// registered on FrontendConfig, see ADR-0017:
//
//   - ShellResponder answers the request itself (e.g. a redirect or another
//     representation) instead of the shell.
//   - ShellContributor adds a title, <head> markup and markup inside #root.
//
// Contract for both:
//   - Requests are always anonymous. The fallback route runs outside the base
//     route group, so remote-user and API-key authentication are never
//     resolved. Expose only publicly readable content and decline cheaply when
//     public access is off. Read pages through the same read use cases as the
//     API, never from core/tree directly.
//   - They run on every SPA GET and HEAD, so keep them cheap. HEAD is GET
//     without a body: the router discards what they write and keeps status
//     and headers, so they never check the method.
//   - Never panic. Handle and log your own errors; on error return empty
//     parts (contributor) or false (responder).
//   - A responder whose decision depends on a request header adds the matching
//     Vary header itself (AddVary), also when it declines. A contributor has no
//     writer; one whose parts depend on a header names it in ShellParts.Vary,
//     also when it contributes nothing else for this request.
//   - A contributor that adds page-specific content sets ShellParts.NoCache,
//     so caches revalidate the shell instead of serving a stale page title.
//   - Registration order is the composition root's responsibility. The custom
//     stylesheet and the admin's InjectCodeInHeader are built-in contributors
//     that always come last, so admin code can override everything else.
//   - Status codes other than 200 for the shell (404/410) belong in ShellParts
//     once needed, not in a responder that re-renders the shell.
//   - Below a capability prefix (RouterContext.CapabilityShellPath, ADR-0029)
//     the URL carries a secret: no responder or registered contributor runs
//     and InjectCodeInHeader is left out; only the custom stylesheet stays.

// DefaultSiteName is the shell's site name when branding has none configured.
const DefaultSiteName = "LeafWiki"

// ShellRequest describes the request the shell is rendered for.
type ShellRequest struct {
	Request *http.Request
	// RoutePath is the request path with BasePath stripped; it always starts
	// with "/". It is decoded but not cleaned ("..", "//" and a decoded %2F pass
	// through), so resolve it through the route lookup, never as a file path.
	RoutePath string
	BasePath  string
}

// ShellParts is what a contributor adds to the shell.
type ShellParts struct {
	// Title is plain text; the router escapes it. The first non-empty title in
	// registration order wins, otherwise the site name is used.
	Title string
	// Head is trusted markup appended to <head>; the contributor escapes it
	// (see MetaTag, MetaProperty, LinkTag).
	Head template.HTML
	// Body is trusted markup placed inside #root; the contributor escapes it.
	Body template.HTML
	// NoCache makes the shell response carry "Cache-Control: no-cache" when
	// any contributor sets it. Set it whenever the parts depend on the page
	// content, so a cache never serves an outdated title or description.
	NoCache bool
	// Vary names the request headers the parts depend on (e.g. "User-Agent").
	// The router adds each to the shell's Vary header once, keeping what
	// responders set (see AddVary).
	Vary []string
}

// ShellResponder may answer a shell request itself. It returns true when it
// wrote the response; then no later responder runs and no shell is rendered.
// When it returns false it may set headers only, never the status or a body,
// because the shell or the 404 is written after it.
type ShellResponder interface {
	RespondShell(w http.ResponseWriter, req ShellRequest) (handled bool)
}

// ShellResponderFunc adapts a function to ShellResponder.
type ShellResponderFunc func(w http.ResponseWriter, req ShellRequest) bool

func (f ShellResponderFunc) RespondShell(w http.ResponseWriter, req ShellRequest) bool {
	return f(w, req)
}

// ShellContributor adds parts to the rendered shell.
type ShellContributor interface {
	ContributeShell(ctx context.Context, req ShellRequest) ShellParts
}

// ShellContributorFunc adapts a function to ShellContributor.
type ShellContributorFunc func(ctx context.Context, req ShellRequest) ShellParts

func (f ShellContributorFunc) ContributeShell(ctx context.Context, req ShellRequest) ShellParts {
	return f(ctx, req)
}

// MetaTag returns <meta name=… content=…> with both attributes escaped.
func MetaTag(name, content string) template.HTML {
	return template.HTML(`<meta name="` + html.EscapeString(name) + `" content="` + html.EscapeString(content) + `">`)
}

// MetaProperty returns <meta property=… content=…> (Open Graph) with both attributes escaped.
func MetaProperty(property, content string) template.HTML {
	return template.HTML(`<meta property="` + html.EscapeString(property) + `" content="` + html.EscapeString(content) + `">`)
}

// LinkTag returns <link rel=… href=…> with both attributes escaped. Escaping
// only prevents breaking out of the attribute; the caller builds href.
func LinkTag(rel, href string) template.HTML {
	return template.HTML(`<link rel="` + html.EscapeString(rel) + `" href="` + html.EscapeString(href) + `">`)
}

// shellHandler serves the SPA fallback route.
type shellHandler struct {
	basePath       string
	getSiteName    func() string
	getFaviconFile func() string
	responders     []ShellResponder
	contributors   []ShellContributor // registered ones, then the built-ins
	// capabilityContributors and capabilityCSP render the shell below a
	// capability prefix: the custom stylesheet only, and the policy without
	// header code (ADR-0029).
	capabilityContributors []ShellContributor
	capabilityCSP          string
	capabilities           *capabilityPrefixes
	csp                    string // document policy, see shellCSP; "" sends none
	embedded               bool   // index.html is served; without it gin's default 404 stays
	index                  string
	indexErr               error
}

// newShellHandler builds the fallback handler. capabilities are the router's
// capability prefixes; nil means there are none.
func newShellHandler(cfg FrontendConfig, opts RouterOptions, customStylesheetPath string, capabilities *capabilityPrefixes) *shellHandler {
	csp := shellCSP(opts)
	if csp != "" && !strings.Contains(csp, "script-src") {
		slog.Default().Warn("inject-code-in-header contains script; the page policy does not restrict scripts to the wiki's origin",
			"component", "http")
	}
	stylesheet := headContributor(template.HTML(buildCustomStylesheetTag(opts.BasePath, customStylesheetPath)))
	// No header code is served below a capability prefix, so its policy is
	// the one without it; every other option still applies.
	withoutHeaderCode := opts
	withoutHeaderCode.InjectCodeInHeader = ""
	contributors := append([]ShellContributor{}, cfg.ShellContributors...)
	contributors = append(contributors,
		stylesheet,
		headContributor(template.HTML(opts.InjectCodeInHeader)), // admin-provided header code is trusted by design
	)
	return &shellHandler{
		basePath:               opts.BasePath,
		getSiteName:            cfg.GetSiteName,
		getFaviconFile:         cfg.GetFaviconFile,
		responders:             cfg.ShellResponders,
		contributors:           contributors,
		capabilityContributors: []ShellContributor{stylesheet},
		capabilityCSP:          shellCSP(withoutHeaderCode),
		capabilities:           capabilities,
		csp:                    csp,
	}
}

// shellFor returns the responders, contributors and page policy for the
// answer to urlPath. Below a capability prefix the URL carries a secret
// (ADR-0029): no responder or registered contributor sees it and no admin
// header code runs next to it, so only the custom stylesheet is left and the
// policy restricts scripts to the wiki's origin.
func (h *shellHandler) shellFor(urlPath string) ([]ShellResponder, []ShellContributor, string) {
	if h.capabilities.match(urlPath) != "" {
		return nil, h.capabilityContributors, h.capabilityCSP
	}
	return h.responders, h.contributors, h.csp
}

func headContributor(head template.HTML) ShellContributor {
	return ShellContributorFunc(func(context.Context, ShellRequest) ShellParts { return ShellParts{Head: head} })
}

// setIndex enables serving the shell from the embedded index.html.
func (h *shellHandler) setIndex(index []byte, err error) {
	h.embedded = true
	h.index = string(index)
	h.indexErr = err
}

// writeNotFound writes the 404 of a request that no route, responder or
// shell takes: "Page not found" with the embedded frontend, gin's default
// 404 without it.
func (h *shellHandler) writeNotFound(w http.ResponseWriter) {
	contentType, body := gin.MIMEPlain, "404 page not found"
	if h.embedded {
		contentType, body = "text/plain; charset=utf-8", "Page not found"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, body)
}

func (h *shellHandler) serve(c *gin.Context) {
	routePath, ok := shellRoutePath(c.Request.URL.Path, h.basePath)
	if !ok || !isShellRequest(c.Request.Method, routePath) {
		if h.embedded {
			h.writeNotFound(c.Writer)
		}
		return
	}
	req := ShellRequest{Request: c.Request, RoutePath: routePath, BasePath: h.basePath}
	responders, contributors, csp := h.shellFor(c.Request.URL.Path)
	if csp != "" {
		// Before the responders, so a redirect or the not-embedded 404 for a
		// shell route carries the same policy as the document.
		c.Writer.Header().Set("Content-Security-Policy", csp)
	}
	if c.Request.Method == http.MethodHead {
		// Responders and the shell write as for GET; only the body is dropped.
		// gin's writer stays underneath, so logging and metrics see the status.
		w := c.Writer
		c.Writer = headWriter{w}
		defer func() { c.Writer = w }()
	}

	// gin presets 404 on the fallback route; give responders stdlib semantics
	// (Write without WriteHeader means 200) and restore it when all decline.
	c.Status(http.StatusOK)
	for _, r := range responders {
		if r.RespondShell(c.Writer, req) {
			return
		}
	}
	c.Status(http.StatusNotFound)

	if !h.embedded {
		return
	}
	c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	if h.indexErr != nil {
		return
	}
	doc, noCache, vary := h.render(req, contributors)
	if noCache {
		c.Writer.Header().Set("Cache-Control", "no-cache")
	}
	for _, field := range vary {
		AddVary(c.Writer.Header(), field)
	}
	// Set explicitly so HEAD reports the length GET sends; net/http computes
	// it only for small bodies and never for HEAD. Correct only while nothing
	// in the process compresses the response; a Go gzip middleware must drop it.
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(doc)))
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(doc))
}

// render returns the shell document built from contributors, whether one
// asked for Cache-Control: no-cache and the Vary fields they named.
func (h *shellHandler) render(req ShellRequest, contributors []ShellContributor) (doc string, noCache bool, vary []string) {
	ctx := req.Request.Context()
	var title string
	var body strings.Builder
	var heads []template.HTML
	for _, contributor := range contributors {
		parts := contributor.ContributeShell(ctx, req)
		noCache = noCache || parts.NoCache
		vary = append(vary, parts.Vary...)
		if title == "" {
			title = parts.Title
		}
		body.WriteString(string(parts.Body))
		if parts.Head != "" {
			heads = append(heads, parts.Head)
		}
	}

	siteName := DefaultSiteName
	if h.getSiteName != nil {
		if name := h.getSiteName(); name != "" {
			siteName = name
		}
	}
	if title == "" {
		title = siteName
	}
	faviconFile := ""
	if h.getFaviconFile != nil {
		faviconFile = h.getFaviconFile()
	}

	// One pass, so contributed text is never scanned for placeholders.
	escapedBasePath := html.EscapeString(h.basePath)
	doc = strings.NewReplacer(
		"{{__PAGE_TITLE__}}", html.EscapeString(title),
		"{{__SITE_NAME__}}", html.EscapeString(siteName),
		"{{__BASE_PATH__}}", escapedBasePath,
		"{{__FAVICON_HREF__}}", html.EscapeString(BuildFrontendFaviconHref(h.basePath, faviconFile)),
		"{{__BODY__}}", body.String(),
		// Rewrite Vite's relative "./static/" asset references to absolute paths
		// so they resolve correctly when index.html is served for deep SPA routes.
		// Lazy chunks still use import.meta.url for their own path resolution.
		`"./static/`, `"`+escapedBasePath+`/static/`,
	).Replace(h.index)

	// One injection for all head parts: a literal </head> inside an earlier
	// part must not become the target for later ones. The separator keeps the
	// indentation that injecting part by part produced.
	parts := make([]string, 0, len(heads))
	for _, head := range heads {
		if strings.TrimSpace(string(head)) != "" {
			parts = append(parts, string(head))
		}
	}
	return injectIntoHead(doc, strings.Join(parts, "\n    ")), noCache, vary
}

// AddVary adds field to the Vary header unless a Vary line already lists it
// (case-insensitive, also inside a comma list) or lists "*". A blank field is
// ignored.
func AddVary(h http.Header, field string) {
	field = strings.TrimSpace(field)
	if field == "" {
		return
	}
	for _, line := range h.Values("Vary") {
		for listed := range strings.SplitSeq(line, ",") {
			listed = strings.TrimSpace(listed)
			if listed == "*" || strings.EqualFold(listed, field) {
				return
			}
		}
	}
	h.Add("Vary", field)
}

// shellRoutePath strips basePath from urlPath; ok is false outside basePath.
func shellRoutePath(urlPath, basePath string) (routePath string, ok bool) {
	if basePath == "" {
		return urlPath, true
	}
	if urlPath != basePath && !strings.HasPrefix(urlPath, basePath+"/") {
		return "", false
	}
	routePath = strings.TrimPrefix(urlPath, basePath)
	if routePath == "" {
		routePath = "/"
	}
	return routePath, true
}

// headWriter answers HEAD like GET: headers and status go to the wrapped
// writer, the body is counted as written and dropped.
type headWriter struct {
	gin.ResponseWriter
}

func (w headWriter) Write(b []byte) (int, error) {
	w.WriteHeaderNow()
	return len(b), nil
}

func (w headWriter) WriteString(s string) (int, error) {
	w.WriteHeaderNow()
	return len(s), nil
}

// shellReservedPrefixes are the path segments the shell never answers: the
// server segments (reserved_top_level.go). They are matched as whole segments:
// page slugs may start with them (api-guide, static-ip), and a reload on such
// a page must still get the shell.
var shellReservedPrefixes = slashPrefixed(serverTopLevelSegments)

func slashPrefixed(segments []string) []string {
	prefixes := make([]string, 0, len(segments))
	for _, segment := range segments {
		prefixes = append(prefixes, "/"+segment)
	}
	return prefixes
}

func isShellRequest(method, routePath string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	for _, prefix := range shellReservedPrefixes {
		if routePath == prefix || strings.HasPrefix(routePath, prefix+"/") {
			return false
		}
	}
	return true
}

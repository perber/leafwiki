package http

import (
	"net/http"
	"net/http/httptest"

	"github.com/gin-gonic/gin"
)

// Re-export unexported helpers for use in external test package (package http_test).

var BuildCustomStylesheetTag = buildCustomStylesheetTag
var InjectIntoHead = injectIntoHead

// RenderShell renders indexTemplate for a GET request to path, the way the SPA
// fallback route does once the index has been read from the embedded dist.
func RenderShell(indexTemplate string, cfg FrontendConfig, opts RouterOptions, customStylesheetPath, path string) string {
	h := newShellHandler(cfg, opts, customStylesheetPath, nil)
	h.setIndex([]byte(indexTemplate), nil)
	routePath, _ := shellRoutePath(path, opts.BasePath)
	doc, _, _ := h.render(ShellRequest{Request: httptest.NewRequest(http.MethodGet, path, nil), RoutePath: routePath, BasePath: opts.BasePath}, h.contributors)
	return doc
}

// ShellEngine returns an engine whose only route is the SPA fallback with
// indexTemplate as the embedded index, so tests see status, headers and
// middleware without a built dist/.
func ShellEngine(indexTemplate string, cfg FrontendConfig, opts RouterOptions) *gin.Engine {
	h := newShellHandler(cfg, opts, "", nil)
	h.setIndex([]byte(indexTemplate), nil)
	engine := gin.New()
	engine.NoRoute(h.serve)
	return engine
}

// ServeShell serves a GET request to path through ShellEngine.
func ServeShell(indexTemplate string, cfg FrontendConfig, opts RouterOptions, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	ShellEngine(indexTemplate, cfg, opts).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// SetShellIndex makes r's SPA fallback serve indexTemplate, as NewRouter does
// with the embedded index.html, so tests see the whole router without a
// built dist/.
func SetShellIndex(r *Router, indexTemplate string) {
	r.shell.setIndex([]byte(indexTemplate), nil)
}

var ConfigureClientAddress = configureClientAddress
var WarnOnUntrustedForwarding = warnOnUntrustedForwarding
var ShellCSP = shellCSP
var ContainsActiveScript = containsActiveScript

var LegacyReservedTopLevel = legacyReservedTopLevel
var ServerTopLevelSegments = serverTopLevelSegments
var SPATopLevelSegments = spaTopLevelSegments

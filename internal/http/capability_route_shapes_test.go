package http_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
)

// routeShapeProbe registers one shape of capability routes, plus a second
// group, to check that the redirect guard never breaks startup, never shadows
// a real route and leaves no redirect below a capability prefix.
type routeShapeProbe struct{ paths []string }

func (p routeShapeProbe) RegisterRoutes(ctx httpinternal.RouterContext) {
	g := ctx.CapabilityGroup("/shape")
	other := ctx.CapabilityGroup("/shape2")
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok "+c.FullPath()) }
	for _, path := range p.paths {
		g.GET(path, ok)
		other.GET(path, ok)
	}
}

// fillTemplate replaces every parameter with "s3cret" and a catch-all with
// "a/b".
func fillTemplate(template string) string {
	segments := strings.Split(template, "/")
	for i, seg := range segments {
		switch {
		case strings.HasPrefix(seg, ":"):
			segments[i] = "s3cret"
		case strings.HasPrefix(seg, "*"):
			segments[i] = "a/b"
		}
	}
	return strings.Join(segments, "/")
}

// probeBelow sends GET, HEAD and POST to every truncation of every route
// with extra trailing slashes and segments: none may redirect, leak the
// secret into Location or lack the hardening headers.
func probeBelow(t *testing.T, router http.Handler, routes []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, route := range routes {
		segments := strings.Split(route, "/")
		for n := 2; n <= len(segments); n++ {
			base := strings.Join(segments[:n], "/")
			if !strings.Contains(base, "/api/shape") && !strings.Contains(base, "/api/shared") {
				continue // outside the capability prefix
			}
			for _, suffix := range []string{"", "/", "//", "///", "/x", "/x/", "/x//", "/./", "/%2F"} {
				url := base + suffix
				if seen[url] {
					continue
				}
				seen[url] = true
				for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
					rec := serveCapability(router, method, url, nil)
					if rec.Code >= 300 && rec.Code < 400 {
						t.Errorf("%s %s = %d, Location %q", method, url, rec.Code, rec.Header().Get("Location"))
					}
					if loc := rec.Header().Get("Location"); strings.Contains(loc, "s3cret") {
						t.Errorf("%s %s: Location %q holds the secret", method, url, loc)
					}
					if rec.Header().Get("Referrer-Policy") != "no-referrer" {
						t.Errorf("%s %s = %d without hardening headers", method, url, rec.Code)
					}
				}
			}
		}
	}
}

// Route shapes a capability group may plausibly hold: startup never panics,
// every real route still answers with its own handler on GET (and gets the
// hardened 404 on HEAD), under a base path too, and no URL below the prefix
// redirects.
func TestCapabilityGroup_RouteShapes_NeverRedirect(t *testing.T) {
	shapes := map[string][]string{
		"param with static sibling":      {"/:secret", "/:secret/page", "/static/page"},
		"param below param":              {"/:secret", "/:secret/:id", "/:secret/:id/raw"},
		"group root with children":       {"", "/:secret", "/:secret/x"},
		"deep route below a route":       {"/:secret/a", "/:secret/a/b/c"},
		"prefix-sharing static siblings": {"/:secret/page", "/:secret/pages/:id", "/:secret/pages"},
		"trailing slash only":            {"/:secret/dir/"},
		"catch-all and route above it":   {"/:secret/files", "/:secret/files/*path"},
		"share shapes":                   {"/:token/page", "/:token/pages/:id", "/:token/tree", "/:token/assets/:pageId/:name"},
	}
	for name, paths := range shapes {
		for _, basePath := range []string{"", "/wiki"} {
			t.Run(fmt.Sprintf("%s base=%q", name, basePath), func(t *testing.T) {
				w := newCapabilityWiki(t)
				opts := testRouterOptions()
				opts.BasePath = basePath
				opts.DisableRequestLog = true
				var router *httpinternal.Router
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Fatalf("NewRouter panicked: %v", r)
						}
					}()
					router = httpinternal.NewRouter(append(w.Registrars(), routeShapeProbe{paths: paths}), w.FrontendConfig(), opts)
				}()

				var routes []string
				for _, group := range []string{"/api/shape", "/api/shape2"} {
					for _, p := range paths {
						full := basePath + group + p
						routes = append(routes, full)
					}
				}
				for _, route := range routes {
					url := fillTemplate(route)
					rec := serveCapability(router, http.MethodGet, url, nil)
					if rec.Code != http.StatusOK || rec.Body.String() != "ok "+route {
						t.Errorf("GET %s = %d %q, want 200 from %s", url, rec.Code, rec.Body.String(), route)
					}
					if rec := serveCapability(router, http.MethodHead, url, nil); rec.Code != http.StatusNotFound || rec.Header().Get("Referrer-Policy") != "no-referrer" {
						t.Errorf("HEAD %s = %d, want hardened 404", url, rec.Code)
					}
				}
				filled := make([]string, len(routes))
				for i, r := range routes {
					filled[i] = fillTemplate(r)
				}
				probeBelow(t, router, filled)
			})
		}
	}
}

// The real share routes leave no redirect anywhere below /api/shared, also
// under a base path.
func TestShares_NoRedirectBelowSharePrefix(t *testing.T) {
	f := newIsolationFixture(t, false)
	opts := testRouterOptions()
	opts.BasePath = "/wiki"
	opts.DisableRequestLog = true
	based := httpinternal.NewRouter(f.w.Registrars(), f.w.FrontendConfig(), opts)
	for _, tc := range []struct {
		name   string
		router http.Handler
		base   string
	}{{"no base path", f.router, ""}, {"base path", based, "/wiki"}} {
		t.Run(tc.name, func(t *testing.T) {
			var urls []string
			for _, template := range shareTemplates {
				url := tc.base + f.url(template)
				if rec := serveCapability(tc.router, http.MethodGet, url, nil); rec.Code != http.StatusOK {
					t.Errorf("GET %s = %d, want 200", template, rec.Code)
				}
				urls = append(urls, strings.ReplaceAll(url, f.token, "s3cret"), url)
			}
			probeBelow(t, tc.router, urls)
		})
	}
}

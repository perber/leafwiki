package http_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/settings"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/wiki"
)

const shellToken = "lws_s3cretTOKEN"

// shellPathProbe registers a capability shell path other than the share
// viewer's, so the tests prove the shell decides from the registered
// prefixes, not from a literal "/s".
type shellPathProbe struct{}

func (shellPathProbe) RegisterRoutes(ctx httpinternal.RouterContext) {
	ctx.CapabilityShellPath("/view")
}

// newPinnedShareLinksWiki returns a wiki with share links pinned on or off by
// --enable-share-links.
func newPinnedShareLinksWiki(t *testing.T, shareLinksOn bool) *wiki.Wiki {
	t.Helper()
	w, err := wiki.NewWiki(&wiki.WikiOptions{
		StorageDir:          t.TempDir(),
		AdminPassword:       "adminpassword",
		JWTSecret:           "secretkey",
		AccessTokenTimeout:  15 * time.Minute,
		RefreshTokenTimeout: 7 * 24 * time.Hour,
		ShareLinks:          settings.NewFixedToggle(shareLinksOn),
	})
	if err != nil {
		t.Fatalf("NewWiki: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// newCapabilityShellRouter builds w's registrars, the probe, a registered
// responder and contributor that mark their output, InjectCodeInHeader and a
// custom stylesheet, and serves the shell from seamTestTemplate.
func newCapabilityShellRouter(t *testing.T, w *wiki.Wiki, basePath string) *httpinternal.Router {
	t.Helper()
	css := filepath.Join(t.TempDir(), "custom.css")
	if err := os.WriteFile(css, []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	frontend := w.FrontendConfig()
	frontend.CustomStylesheetPath = css
	frontend.ShellResponders = append(frontend.ShellResponders, httpinternal.ShellResponderFunc(func(w http.ResponseWriter, _ httpinternal.ShellRequest) bool {
		w.Header().Set("X-Responder", "ran")
		return false
	}))
	frontend.ShellContributors = append(frontend.ShellContributors, httpinternal.ShellContributorFunc(func(context.Context, httpinternal.ShellRequest) httpinternal.ShellParts {
		return httpinternal.ShellParts{Title: "Contributed", Head: `<meta name="contributed">`, Body: `<p>contributed</p>`, NoCache: true, Vary: []string{"User-Agent"}}
	}))
	opts := testRouterOptions()
	opts.BasePath = basePath
	opts.InjectCodeInHeader = `<meta name="injected">`
	router := httpinternal.NewRouter(append(w.Registrars(), shellPathProbe{}), frontend, opts)
	httpinternal.SetShellIndex(router, seamTestTemplate)
	return router
}

// The SPA shell of a capability path (the share viewer's /s/<token>) carries
// the secret in its URL (ADR-0029): it gets no-referrer, noindex and
// no-store, the access log shows only the prefix, nothing redirects, and no
// registered responder or contributor and no InjectCodeInHeader runs, while
// the custom stylesheet stays. Share links pinned off change nothing, so an
// old link is never logged either.
func TestShell_CapabilityPath_IsHardened(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		method   string
		path     string
		wantLog  string
	}{
		{name: "viewer root", method: http.MethodGet, path: "/s/" + shellToken, wantLog: "/s/…"},
		{name: "viewer page", method: http.MethodGet, path: "/s/" + shellToken + "/page-id", wantLog: "/s/…"},
		{name: "HEAD", method: http.MethodHead, path: "/s/" + shellToken, wantLog: "/s/…"},
		{name: "upper case prefix", method: http.MethodGet, path: "/S/" + shellToken, wantLog: "/s/…"},
		{name: "double slash", method: http.MethodGet, path: "//s/" + shellToken, wantLog: "/s/…"},
		{name: "dot segments", method: http.MethodGet, path: "/x/../s/" + shellToken, wantLog: "/s/…"},
		{name: "trailing slash", method: http.MethodGet, path: "/s/" + shellToken + "/", wantLog: "/s/…"},
		{name: "query", method: http.MethodGet, path: "/s/" + shellToken + "?t=" + shellToken, wantLog: "/s/…"},
		{name: "base path", basePath: "/wiki", method: http.MethodGet, path: "/wiki/s/" + shellToken, wantLog: "/wiki/s/…"},
		{name: "HEAD with base path", basePath: "/wiki", method: http.MethodHead, path: "/wiki/s/" + shellToken, wantLog: "/wiki/s/…"},
		{name: "another registered path", method: http.MethodGet, path: "/view/" + shellToken, wantLog: "/view/…"},
	}
	for _, shareLinksOn := range []bool{true, false} {
		w := newPinnedShareLinksWiki(t, shareLinksOn)
		for _, tc := range tests {
			t.Run(map[bool]string{true: "pinned on/", false: "pinned off/"}[shareLinksOn]+tc.name, func(t *testing.T) {
				logs := captureLogs(t)
				router := newCapabilityShellRouter(t, w, tc.basePath)

				rec := serveCapability(router, tc.method, tc.path, nil)

				if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
					t.Fatalf("got %d %q, want the 200 shell", rec.Code, rec.Header().Get("Content-Type"))
				}
				assertCapabilityHeaders(t, rec)
				for name, values := range rec.Header() {
					for _, v := range values {
						if strings.Contains(v, shellToken) {
							t.Errorf("header %s = %q echoes the token", name, v)
						}
					}
				}
				for _, header := range []string{"Location", "X-Responder"} {
					if got := rec.Header().Get(header); got != "" {
						t.Errorf("%s = %q, want none", header, got)
					}
				}
				if slices.Contains(rec.Header().Values("Vary"), "User-Agent") {
					t.Errorf("Vary = %q, want no contributor field", rec.Header().Values("Vary"))
				}
				body := rec.Body.String()
				if tc.method == http.MethodGet {
					for _, leak := range []string{shellToken, "contributed", "Contributed", "injected"} {
						if strings.Contains(body, leak) {
							t.Errorf("body holds %q:\n%s", leak, body)
						}
					}
					if want := `<link rel="stylesheet" href="` + tc.basePath + `/custom.css">`; !strings.Contains(body, want) {
						t.Errorf("body lacks the custom stylesheet %q:\n%s", want, body)
					}
				}
				if strings.Contains(logs.String(), shellToken) {
					t.Errorf("log holds the token:\n%s", logs.String())
				}
				got := recordsNamed(t, logs, "http request")
				if len(got) != 1 || got[0].Path != tc.wantLog {
					t.Errorf("access log = %+v, want one record with path %q", got, tc.wantLog)
				}
			})
		}
	}
}

// Paths outside a capability prefix, page slugs that merely start with its
// letters included, keep the normal shell: responders and contributors run,
// InjectCodeInHeader is injected and the access log shows the URL.
func TestShell_OutsideCapabilityPath_IsUnchanged(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		path     string
	}{
		{name: "page", path: "/docs/page"},
		{name: "slug starting with s", path: "/s-guide/page"},
		{name: "slug starting with the probe path", path: "/viewer/page"},
		{name: "page with base path", basePath: "/wiki", path: "/wiki/docs/page"},
		{name: "s below the top level", basePath: "/wiki", path: "/wiki/docs/s/page"},
	}
	w := newPinnedShareLinksWiki(t, true)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			router := newCapabilityShellRouter(t, w, tc.basePath)

			rec := serveCapability(router, http.MethodGet, tc.path, nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			for header, want := range map[string]string{
				"Referrer-Policy": "strict-origin-when-cross-origin",
				"Cache-Control":   "no-cache",
				"X-Responder":     "ran",
				"X-Robots-Tag":    "",
			} {
				if got := rec.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			body := rec.Body.String()
			for _, want := range []string{"<title>Contributed</title>", "<p>contributed</p>", `<meta name="injected">`, "/custom.css"} {
				if !strings.Contains(body, want) {
					t.Errorf("body lacks %q:\n%s", want, body)
				}
			}
			got := recordsNamed(t, logs, "http request")
			if len(got) != 1 || got[0].Path != tc.path {
				t.Errorf("access log = %+v, want one record with path %q", got, tc.path)
			}
		})
	}
}

// The page policy of a capability path is the strict one even when admin
// header code with script is configured: that code is not served there, so
// nothing needs scripts from elsewhere. Other pages keep the relaxed policy
// the header code needs.
func TestShell_CapabilityPath_KeepsStrictScriptPolicy(t *testing.T) {
	w := newPinnedShareLinksWiki(t, false)
	opts := testRouterOptions()
	opts.InjectCodeInHeader = `<script>console.log(1)</script>`
	router := httpinternal.NewRouter(w.Registrars(), w.FrontendConfig(), opts)
	httpinternal.SetShellIndex(router, seamTestTemplate)
	strict := httpinternal.ShellCSP(httpinternal.RouterOptions{})
	relaxed := httpinternal.ShellCSP(opts)
	tests := []struct {
		name    string
		path    string
		wantCSP string
	}{
		{name: "capability path", path: "/s/" + shellToken, wantCSP: strict},
		{name: "capability path in another case", path: "/S/" + shellToken, wantCSP: strict},
		{name: "page", path: "/docs/page", wantCSP: relaxed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveCapability(router, http.MethodGet, tc.path, nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != tc.wantCSP {
				t.Errorf("Content-Security-Policy = %q, want %q", got, tc.wantCSP)
			}
		})
	}
}

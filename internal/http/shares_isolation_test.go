package http_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/wiki"
)

// isolationFixture is the fully wired router (every optional route group, as
// in newAPIDocsRouter) with one shared page that has one asset, and a
// subtree share link to it.
type isolationFixture struct {
	w      *wiki.Wiki
	router *httpinternal.Router
	token  string
	pageID string
	asset  string
	client atomic.Uint32
}

func newIsolationFixture(t *testing.T, public bool) *isolationFixture {
	t.Helper()
	return newIsolationFixtureWith(t, func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.PublicAccess = publicaccess.Fixed(public)
	})
}

// newIsolationFixtureWith is newIsolationFixture with other router options,
// for the auth modes.
func newIsolationFixtureWith(t *testing.T, override func(*httpinternal.RouterOptions, *wiki.Wiki)) *isolationFixture {
	t.Helper()
	w, router := newAPIDocsRouterWith(t, func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
		o.DisableRequestLog = true
		override(o, w)
	})
	page := createPageViaAPI(t, router, "Shared", "shared", nil, nil)
	uploadAssetViaAPI(t, router, page.ID, "logo.png", "shared logo")
	_, token, err := w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{
		PageID: page.ID, IncludeDescendants: true, CreatedBy: "editor-1",
	})
	if err != nil {
		t.Fatalf("Create share link: %v", err)
	}
	return &isolationFixture{w: w, router: router, token: token, pageID: page.ID, asset: "logo.png"}
}

// url fills the parameters of a route template: the share token, the shared
// page and its asset, and the shared page for every other parameter.
func (f *isolationFixture) url(template string) string {
	segments := strings.Split(template, "/")
	for i, seg := range segments {
		if seg == "" || (seg[0] != ':' && seg[0] != '*') {
			continue
		}
		switch seg[1:] {
		case "token":
			segments[i] = f.token
		case "name", "filename":
			segments[i] = f.asset
		case "filepath":
			// /assets/*filepath serves <page id>/<file name>
			segments[i] = f.pageID + "/" + f.asset
		default:
			segments[i] = f.pageID
		}
	}
	return strings.Join(segments, "/")
}

// serve sends one request from its own client address, so no per-client
// limiter carries state from one request to the next.
func (f *isolationFixture) serve(method, url string, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, nil)
	n := f.client.Add(1)
	req.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1000", byte(n>>16), byte(n>>8), byte(n))
	if edit != nil {
		edit(req)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// tokenVariants are the ways a share token could be offered as a credential.
func tokenVariants(token string) []struct {
	name  string
	apply func(*http.Request)
} {
	cookie := func(name string) func(*http.Request) {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: token}) }
	}
	query := func(name string) func(*http.Request) {
		return func(r *http.Request) {
			q := r.URL.Query()
			q.Set(name, token)
			r.URL.RawQuery = q.Encode()
		}
	}
	return []struct {
		name  string
		apply func(*http.Request)
	}{
		{name: "bearer header", apply: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }},
		{name: "access cookie", apply: cookie("leafwiki_at")},
		{name: "refresh cookie", apply: cookie("leafwiki_rt")},
		{name: "share cookie", apply: cookie("share")},
		{name: "token cookie", apply: cookie("token")},
		{name: "token query", apply: query("token")},
		{name: "share query", apply: query("share")},
	}
}

// A share token is never a credential: offered on any route in any way, it
// never turns a refusal into a success or changes a successful answer. Routes
// are enumerated from the router, so a new route is covered automatically.
func TestShares_Token_NeverChangesAnyRoute(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%v", public), func(t *testing.T) {
			f := newIsolationFixture(t, public)
			for _, route := range f.router.Routes() {
				url := f.url(route.Path)
				baseline := f.serve(route.Method, url, nil)
				for _, v := range tokenVariants(f.token) {
					t.Run(route.Method+" "+route.Path+" "+v.name, func(t *testing.T) {
						got := f.serve(route.Method, url, v.apply)
						assertSameAnswer(t, baseline, got)
					})
				}
			}
		})
	}
}

// assertSameAnswer fails when got answers differently from the anonymous
// baseline: an authentication or authorization refusal must stay exactly
// that, another refusal may only become another refusal, any other status
// must stay the same, and a success must be byte-equal. Requests carry no
// body, so a route that took the token as a credential would get past 401 to
// a validation error; the first rule catches that.
func assertSameAnswer(t *testing.T, baseline, got *httptest.ResponseRecorder) {
	t.Helper()
	isSuccess := func(code int) bool { return code >= 200 && code < 400 }
	isClientError := func(code int) bool { return code >= 400 && code < 500 }
	switch {
	case (baseline.Code == http.StatusUnauthorized || baseline.Code == http.StatusForbidden) && got.Code != baseline.Code:
		t.Fatalf("status = %d, want the anonymous %d", got.Code, baseline.Code)
	case !isSuccess(baseline.Code) && isSuccess(got.Code):
		t.Fatalf("status = %d, want a refusal like the anonymous %d", got.Code, baseline.Code)
	case got.Code != baseline.Code && (!isClientError(got.Code) || !isClientError(baseline.Code)):
		t.Fatalf("status = %d, want the anonymous %d", got.Code, baseline.Code)
	case baseline.Code >= 200 && baseline.Code < 300 && !bytes.Equal(got.Body.Bytes(), baseline.Body.Bytes()):
		t.Fatalf("body = %q, want the anonymous %q", got.Body.String(), baseline.Body.String())
	}
}

// With public mode off, the reads that public mode would open stay closed to
// a share token in every form.
func TestShares_Token_DoesNotOpenPublicReads(t *testing.T) {
	f := newIsolationFixture(t, false)
	registered := map[string]bool{}
	for _, route := range f.router.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	templates := []string{
		"/api/search",
		"/api/search/status",
		"/api/tags",
		"/api/tags/pages",
		"/api/properties",
		"/api/properties/pages",
		"/api/tree",
		"/api/pages/:id",
		"/api/pages/:id/links",
		"/api/pages/by-path",
		"/api/pages/by-title",
		"/api/pages/lookup",
		"/api/pages/permalink/:id",
		"/api/pages/:id/assets",
		"/assets/*filepath",
	}
	for _, template := range templates {
		if !registered[http.MethodGet+" "+template] {
			t.Errorf("GET %s is not registered; update the list", template)
			continue
		}
		for _, v := range tokenVariants(f.token) {
			t.Run(template+" "+v.name, func(t *testing.T) {
				if rec := f.serve(http.MethodGet, f.url(template), v.apply); rec.Code != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
				}
			})
		}
	}
}

// The share routes are exactly the four reads, and each answers with the
// token in its path.
func TestShares_Routes_AreTheFourReads(t *testing.T) {
	f := newIsolationFixture(t, false)
	var want []string
	for _, template := range shareTemplates {
		want = append(want, http.MethodGet+" "+template)
	}
	var got []string
	for _, route := range f.router.Routes() {
		if strings.HasPrefix(route.Path, "/api/shared/") {
			got = append(got, route.Method+" "+route.Path)
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("share routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, template := range shareTemplates {
		if rec := f.serve(http.MethodGet, f.url(template), nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200: %s", template, rec.Code, rec.Body.String())
		}
	}
}

// No other method succeeds on a share route, not even with the token in every
// credential slot and a body, and the refusal is hardened like the reads.
func TestShares_Routes_RefuseOtherMethods(t *testing.T) {
	f := newIsolationFixture(t, false)
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions}
	for _, template := range shareTemplates {
		for _, method := range methods {
			t.Run(method+" "+template, func(t *testing.T) {
				rec := f.serve(method, f.url(template), func(r *http.Request) {
					body := `{"title":"x","content":"x"}`
					r.Body = io.NopCloser(strings.NewReader(body))
					r.ContentLength = int64(len(body))
					r.Header.Set("Content-Type", "application/json")
					for _, v := range tokenVariants(f.token) {
						v.apply(r)
					}
				})
				if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
					t.Fatalf("status = %d, want 404 or 405: %s", rec.Code, rec.Body.String())
				}
				assertCapabilityHeaders(t, rec)
			})
		}
	}
}

// A share URL with extra trailing slashes or segments is never redirected:
// gin's redirect would copy the token into Location, unhardened.
func TestShares_Routes_DoNotRedirectTrailingSlashes(t *testing.T) {
	f := newIsolationFixture(t, false)
	for _, template := range shareTemplates {
		for _, suffix := range []string{"/", "//", "///", "/x/"} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				t.Run(method+" "+template+suffix, func(t *testing.T) {
					rec := f.serve(method, f.url(template)+suffix, nil)
					if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
						t.Errorf("status = %d, want 404 or 405 (Location %q)", rec.Code, rec.Header().Get("Location"))
					}
					assertCapabilityHeaders(t, rec)
				})
			}
		}
	}
}

// shareTemplates are the share routes, as registered.
var shareTemplates = []string{
	"/api/shared/:token/assets/:pageId/:name",
	"/api/shared/:token/page",
	"/api/shared/:token/pages/:id",
	"/api/shared/:token/tree",
}

// Whatever identity a request carries, in whatever auth mode, a share route
// answers it exactly like an anonymous request in the same mode, and an
// asserted identity is never provisioned as an account.
func TestShares_Routes_IgnoreEveryAuthMode(t *testing.T) {
	proxy := func(autoCreate bool) func(*httpinternal.RouterOptions, *wiki.Wiki) {
		return func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
			trusted, err := authmw.ParseTrustedProxies("10.0.0.0/8")
			if err != nil {
				t.Fatalf("ParseTrustedProxies: %v", err)
			}
			o.HTTPRemoteUser = httpinternal.HTTPRemoteUserConfig{
				Enabled:        true,
				HeaderName:     "Remote-User",
				AutoCreate:     autoCreate,
				DefaultRole:    coreauth.RoleViewer,
				TrustedProxies: trusted,
				UserService:    w.UserService,
			}
		}
	}
	modes := []struct {
		name     string
		override func(*httpinternal.RouterOptions, *wiki.Wiki)
	}{
		{name: "default", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) { o.APIKeyService = nil }},
		{name: "proxy auth", override: proxy(false)},
		{name: "proxy auth with auto-create", override: proxy(true)},
		{name: "API keys", override: func(*httpinternal.RouterOptions, *wiki.Wiki) {}},
		{name: "public mode", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) { o.PublicAccess = publicaccess.Fixed(true) }},
		{name: "auth disabled", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) { o.AuthDisabled = true }},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			f := newIsolationFixtureWith(t, mode.override)
			admin, err := f.w.UserService().GetUserByIdentifier("admin")
			if err != nil {
				t.Fatalf("admin: %v", err)
			}
			_, apiKey, err := f.w.APIKeyService().CreateAPIKey(coreauth.CreateAPIKeyParams{Name: "k", UserID: admin.ID, CreatedBy: admin.ID})
			if err != nil {
				t.Fatalf("CreateAPIKey: %v", err)
			}
			session := loginSession(t, f.router, "admin", "adminpassword")
			header := func(name, value string) func(*http.Request) {
				return func(r *http.Request) { r.Header.Set(name, value) }
			}
			credentials := []struct {
				name  string
				apply func(*http.Request)
			}{
				{name: "unknown proxy user", apply: header("Remote-User", "nobody")},
				{name: "known proxy user", apply: header("Remote-User", "admin")},
				{name: "proxy user to auto-create", apply: header("Remote-User", "new-person")},
				{name: "valid API key", apply: header("Authorization", "Bearer "+apiKey)},
				{name: "invalid API key", apply: header("Authorization", "Bearer lw_bogus_secret")},
				{name: "session cookie", apply: func(r *http.Request) {
					for _, c := range session.cookies {
						r.AddCookie(c)
					}
				}},
			}
			for _, template := range shareTemplates {
				url := f.url(template)
				anonymous := f.serve(http.MethodGet, url, nil)
				if anonymous.Code != http.StatusOK {
					t.Fatalf("anonymous GET %s = %d, want 200: %s", template, anonymous.Code, anonymous.Body.String())
				}
				assertCapabilityHeaders(t, anonymous)
				for _, cred := range credentials {
					t.Run(template+" "+cred.name, func(t *testing.T) {
						got := f.serve(http.MethodGet, url, cred.apply)
						if got.Code != anonymous.Code || !bytes.Equal(got.Body.Bytes(), anonymous.Body.Bytes()) {
							t.Fatalf("got %d %q, want the anonymous %d %q", got.Code, got.Body.String(), anonymous.Code, anonymous.Body.String())
						}
						assertCapabilityHeaders(t, got)
					})
				}
			}
			for _, identifier := range []string{"nobody", "new-person"} {
				if _, err := f.w.UserService().GetUserByIdentifier(identifier); err == nil {
					t.Errorf("a share request provisioned the account %q", identifier)
				}
			}
		})
	}
}

// assertCapabilityHeaders checks the hardening headers of a capability
// response (ADR-0019).
func assertCapabilityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for header, want := range map[string]string{
		"Referrer-Policy": "no-referrer",
		"X-Robots-Tag":    "noindex, nofollow",
		"Cache-Control":   "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

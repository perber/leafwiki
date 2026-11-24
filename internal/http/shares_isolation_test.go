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

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/wiki"
)

// isolationFixture is the fully wired router (every optional route group, as
// in newAPIDocsRouter) with one shared page that has one asset, and a
// subtree share link to it.
type isolationFixture struct {
	router *gin.Engine
	token  string
	pageID string
	asset  string
	client atomic.Uint32
}

func newIsolationFixture(t *testing.T, public bool) *isolationFixture {
	t.Helper()
	w, router := newAPIDocsRouterWith(t, func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.PublicAccess = publicaccess.Fixed(public)
		o.DisableRequestLog = true
	})
	page := createPageViaAPI(t, router, "Shared", "shared", nil, nil)
	uploadAssetViaAPI(t, router, page.ID, "logo.png", "shared logo")
	_, token, err := w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{
		PageID: page.ID, IncludeDescendants: true, CreatedBy: "editor-1",
	})
	if err != nil {
		t.Fatalf("Create share link: %v", err)
	}
	return &isolationFixture{router: router, token: token, pageID: page.ID, asset: "logo.png"}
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
	want := []string{
		"GET /api/shared/:token/assets/:pageId/:name",
		"GET /api/shared/:token/page",
		"GET /api/shared/:token/pages/:id",
		"GET /api/shared/:token/tree",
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
	for _, route := range want {
		template := strings.TrimPrefix(route, "GET ")
		if rec := f.serve(http.MethodGet, f.url(template), nil); rec.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200: %s", route, rec.Code, rec.Body.String())
		}
	}
}

// No other method succeeds on a share route, not even with the token in every
// credential slot and a body.
func TestShares_Routes_RefuseOtherMethods(t *testing.T) {
	f := newIsolationFixture(t, false)
	templates := []string{
		"/api/shared/:token/assets/:pageId/:name",
		"/api/shared/:token/page",
		"/api/shared/:token/pages/:id",
		"/api/shared/:token/tree",
	}
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions}
	for _, template := range templates {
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
			})
		}
	}
}

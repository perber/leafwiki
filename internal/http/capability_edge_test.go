package http_test

import (
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
)

// edgePanicProbe registers panicking routes for the recovery edge cases.
type edgePanicProbe struct{}

func (edgePanicProbe) RegisterRoutes(ctx httpinternal.RouterContext) {
	ctx.CapabilityGroup("/panic-edge").GET("/:secret", func(*gin.Context) { panic("boom") })
	g := ctx.Base.Group("/api/panic-edge2")
	g.GET("/after-write", func(c *gin.Context) {
		c.String(http.StatusOK, "partial")
		c.Writer.Flush()
		panic("boom")
	})
	g.GET("/nested", func(*gin.Context) {
		defer func() {
			_ = recover()
			panic("second")
		}()
		panic("first")
	})
	g.GET("/nil", func(*gin.Context) { panic(nil) })
	g.GET("/reset", func(*gin.Context) {
		panic(&net.OpError{Op: "write", Err: os.NewSyscallError("write", syscall.ECONNRESET)})
	})
	g.GET("/wrapped-abort", func(*gin.Context) { panic(errors.Join(errors.New("x"), http.ErrAbortHandler)) })
}

// Recovery edge cases: base path, panic after the response started, nested
// and nil panics, a reset connection wrapped the way net/http reports it,
// and a panic in the NoRoute (shell) chain.
func TestRouter_PanicEdgeCase_IsLoggedWithoutTheRequest(t *testing.T) {
	tests := []struct {
		name       string
		basePath   string
		url        string
		wantCode   int
		wantMsg    string
		wantPath   string
		wantPanic  string
		forbidText string
	}{
		{name: "capability route under a base path", basePath: "/wiki", url: "/wiki/api/panic-edge/s3cret?q=s3cret", wantCode: 500, wantMsg: "panic recovered", wantPath: "/wiki/api/panic-edge/:secret", wantPanic: "boom", forbidText: "s3cret"},
		{name: "capability prefix in another case", url: "/api/Panic-Edge/s3cret", wantCode: 404, forbidText: "s3cret"},
		{name: "panic after the response started", url: "/api/panic-edge2/after-write", wantCode: 200, wantMsg: "panic recovered", wantPath: "/api/panic-edge2/after-write", wantPanic: "boom"},
		{name: "nested panic", url: "/api/panic-edge2/nested", wantCode: 500, wantMsg: "panic recovered", wantPath: "/api/panic-edge2/nested", wantPanic: "second"},
		{name: "nil panic", url: "/api/panic-edge2/nil", wantCode: 500, wantMsg: "panic recovered", wantPath: "/api/panic-edge2/nil"},
		{name: "connection reset as net.OpError", url: "/api/panic-edge2/reset", wantCode: 200, wantMsg: "connection broken", wantPath: "/api/panic-edge2/reset"},
		{name: "joined ErrAbortHandler", url: "/api/panic-edge2/wrapped-abort", wantCode: 200, wantMsg: "connection broken", wantPath: "/api/panic-edge2/wrapped-abort"},
		{name: "panic in the shell (NoRoute) chain", url: "/boom-shell?token=s3cret", wantCode: 500, wantMsg: "panic recovered", wantPath: "/boom-shell?token=REDACTED", wantPanic: "shell boom", forbidText: "s3cret"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			w := newCapabilityWiki(t)
			frontend := w.FrontendConfig()
			frontend.ShellResponders = append([]httpinternal.ShellResponder{httpinternal.ShellResponderFunc(func(_ http.ResponseWriter, req httpinternal.ShellRequest) bool {
				if req.RoutePath == "/boom-shell" {
					panic("shell boom")
				}
				return false
			})}, frontend.ShellResponders...)
			opts := testRouterOptions()
			opts.BasePath = tc.basePath
			router := httpinternal.NewRouter(append(w.Registrars(), edgePanicProbe{}), frontend, opts)

			rec := serveCapability(router, http.MethodGet, tc.url, map[string]string{"Cookie": "leafwiki_at=s3cret"})

			if rec.Code != tc.wantCode {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tc.wantCode, rec.Body.String())
			}
			if tc.forbidText != "" && strings.Contains(logs.String(), tc.forbidText) {
				t.Errorf("log holds %q:\n%s", tc.forbidText, logs.String())
			}
			if tc.wantMsg == "" {
				return
			}
			got := recordsNamed(t, logs, tc.wantMsg)
			if len(got) != 1 {
				t.Fatalf("got %d %q records, want 1:\n%s", len(got), tc.wantMsg, logs.String())
			}
			if got[0].Path != tc.wantPath {
				t.Errorf("path = %q, want %q", got[0].Path, tc.wantPath)
			}
			if tc.wantPanic != "" && got[0].Panic != tc.wantPanic {
				t.Errorf("panic = %q, want %q", got[0].Panic, tc.wantPanic)
			}
		})
	}
}

// Every URL below the share prefix, matched or not, in any spelling, answers
// without a redirect, carries the hardening headers, and never echoes the
// token in a response header.
func TestShares_UnmatchedSpellings_AreHardened(t *testing.T) {
	for _, basePath := range []string{"", "/wiki"} {
		t.Run("base="+basePath, func(t *testing.T) {
			w := newCapabilityWiki(t)
			router := newCapabilityRouter(t, w, false, func(o *httpinternal.RouterOptions) { o.BasePath = basePath })
			_ = w
			tok := "s3cretTOKEN"
			paths := []string{
				"/api/probe/" + tok + "/",
				"/api/probe/" + tok + "//",
				"/api/probe/" + tok + "/x/",
				"/api/probe/" + tok + "%2F",
				"/api/probe/" + tok + "%2Fx",
				"/api/probe/" + tok + "/./",
				"/api/probe/" + tok + "/../" + tok + "/",
				"/api/probe/x/../" + tok,
				"/api/probe//" + tok,
				"/api/probe//" + tok + "/",
				"/api/%70robe/" + tok + "/",
				"/api/%50robe/" + tok + "/",
				"/API/PROBE/" + tok + "/",
				"/api/probe/",
				"/api/probe",
				"/api/probe/" + tok + `\`,
				"/api/./probe/" + tok + "/",
				"/api/x/../probe/" + tok + "/",
			}
			for _, p := range paths {
				for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodOptions} {
					url := basePath + p
					if basePath != "" && strings.HasPrefix(p, "/API/") {
						url = strings.ToUpper(basePath) + p
					}
					t.Run(method+" "+url, func(t *testing.T) {
						rec := serveCapability(router, method, url, nil)
						if rec.Code >= 300 && rec.Code < 400 {
							t.Errorf("status = %d, want no redirect (Location %q)", rec.Code, rec.Header().Get("Location"))
						}
						for name, values := range rec.Header() {
							for _, v := range values {
								if strings.Contains(v, tok) {
									t.Errorf("header %s = %q echoes the token", name, v)
								}
							}
						}
						assertCapabilityHeaders(t, rec)
					})
				}
			}
		})
	}
}

// The real share routes with a toggled trailing slash, on GET and HEAD,
// never redirect and are hardened.
func TestShares_TrailingSlash_OnRealRoutes(t *testing.T) {
	f := newIsolationFixture(t, false)
	for _, template := range shareTemplates {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			url := f.url(template) + "/"
			t.Run(method+" "+template+"/", func(t *testing.T) {
				rec := f.serve(method, url, nil)
				if rec.Code != http.StatusNotFound {
					t.Errorf("status = %d, want 404 (Location %q)", rec.Code, rec.Header().Get("Location"))
				}
				assertCapabilityHeaders(t, rec)
			})
		}
	}
}

// slashVariantProbe registers capability routes that already exist in both
// slash forms, end in a parameter, sit at the group root, or use a
// catch-all next to a parameter route.
type slashVariantProbe struct{ catchAll bool }

func (p slashVariantProbe) RegisterRoutes(ctx httpinternal.RouterContext) {
	g := ctx.CapabilityGroup("/variants")
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	g.GET("/:secret/both", ok)
	g.GET("/:secret/both/", ok)
	g.GET("/:secret/end/:id", ok)
	g.GET("", ok)
	if p.catchAll {
		g.GET("/:secret", ok)
		g.GET("/:secret/files/*path", ok)
		g.GET("/:secret/dir/*path", ok)
		g.GET("/:secret/dir", ok)
	}
}

func TestCapabilityGroup_TrailingSlash_Variants(t *testing.T) {
	for _, catchAll := range []bool{false, true} {
		t.Run("catchAll="+map[bool]string{false: "no", true: "yes"}[catchAll], func(t *testing.T) {
			w := newCapabilityWiki(t)
			var router *httpinternal.Router
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("NewRouter panicked: %v", r)
					}
				}()
				router = httpinternal.NewRouter(append(w.Registrars(), slashVariantProbe{catchAll: catchAll}), w.FrontendConfig(), testRouterOptions())
			}()
			cases := []struct {
				url  string
				want int
			}{
				{"/api/variants/s3cret/both", 200},
				{"/api/variants/s3cret/both/", 200},
				{"/api/variants/s3cret/end/7", 200},
				{"/api/variants/s3cret/end/7/", 404},
				{"/api/variants", 200},
				{"/api/variants/", 404},
			}
			if catchAll {
				cases = append(cases,
					struct {
						url  string
						want int
					}{"/api/variants/s3cret/files/a/b/", 200},
					struct {
						url  string
						want int
					}{"/api/variants/s3cret/", 404},
				)
			}
			for _, c := range cases {
				rec := serveCapability(router, http.MethodGet, c.url, nil)
				if rec.Code != c.want {
					t.Errorf("GET %s = %d, want %d (Location %q)", c.url, rec.Code, c.want, rec.Header().Get("Location"))
				}
				assertCapabilityHeaders(t, rec)
			}
		})
	}
}

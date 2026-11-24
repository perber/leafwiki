package http

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// serveRefused serves handler behind redirectRefuser and returns the result.
func serveRefused(handler http.HandlerFunc) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	notFound := (&shellHandler{}).writeNotFound
	handler(&redirectRefuser{ResponseWriter: finalStatusRecorder{rec}, notFound: notFound}, httptest.NewRequest(http.MethodGet, "/api/x/s3cret/", nil))
	return rec
}

// finalStatusRecorder drops informational statuses, as the server sends them
// ahead of the final one; httptest.ResponseRecorder would record a 103 as
// the response's status.
type finalStatusRecorder struct{ *httptest.ResponseRecorder }

func (r finalStatusRecorder) WriteHeader(code int) {
	if code >= http.StatusOK {
		r.ResponseRecorder.WriteHeader(code)
	}
}

// Every redirect status becomes the hardened 404 without Location and
// without the redirect's body, which holds the URL.
func TestRedirectRefuser_Redirect_BecomesHardened404(t *testing.T) {
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			rec := serveRefused(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/api/x/s3cret", code)
			})

			if rec.Code != http.StatusNotFound || rec.Body.String() != "404 page not found" {
				t.Errorf("got %d %q, want 404 %q", rec.Code, rec.Body.String(), "404 page not found")
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("Location = %q, want none", loc)
			}
			if got := rec.Header().Get("Content-Type"); got != gin.MIMEPlain {
				t.Errorf("Content-Type = %q, want %q", got, gin.MIMEPlain)
			}
			for header, want := range map[string]string{"Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex, nofollow", "Cache-Control": "no-store"} {
				if got := rec.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

// Other statuses pass through untouched: 304 is a 3xx but no redirect, and
// a redirect status after the response started can't be rewritten. An
// informational status doesn't start it: a redirect after 103 is refused.
func TestRedirectRefuser_OtherResponse_PassesThrough(t *testing.T) {
	tests := []struct {
		name     string
		handler  http.HandlerFunc
		wantCode int
		wantBody string
	}{
		{name: "not modified", handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) }, wantCode: http.StatusNotModified},
		{name: "partial content", handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("234"))
		}, wantCode: http.StatusPartialContent, wantBody: "234"},
		{name: "implicit 200", handler: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }, wantCode: http.StatusOK, wantBody: "ok"},
		{name: "redirect after early hints", handler: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			http.Redirect(w, r, "/api/x/s3cret", http.StatusFound)
		}, wantCode: http.StatusNotFound, wantBody: "404 page not found"},
		{name: "redirect status after the body started", handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ok"))
			w.WriteHeader(http.StatusFound)
		}, wantCode: http.StatusOK, wantBody: "ok"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveRefused(tc.handler)
			if rec.Code != tc.wantCode || rec.Body.String() != tc.wantBody {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		})
	}
}

// hijackingRecorder is a recorder that also supports Hijack and
// CloseNotify, like the server's own writer.
type hijackingRecorder struct {
	*httptest.ResponseRecorder
	closed chan bool
}

func (hijackingRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errHijacked
}

func (r hijackingRecorder) CloseNotify() <-chan bool { return r.closed }

var errHijacked = errors.New("hijacked")

// Streaming, http.ResponseController, websockets and gin's c.Stream reach
// the underlying writer; without support there, Hijack reports it and the
// close channel never fires instead of panicking.
func TestRedirectRefuser_WriterInterfaces_ReachUnderlyingWriter(t *testing.T) {
	closed := make(chan bool)
	tests := []struct {
		name  string
		inner http.ResponseWriter
		check func(t *testing.T, w *redirectRefuser)
	}{
		{name: "flush", inner: httptest.NewRecorder(), check: func(t *testing.T, w *redirectRefuser) {
			if err := http.NewResponseController(w).Flush(); err != nil || !w.ResponseWriter.(*httptest.ResponseRecorder).Flushed {
				t.Errorf("Flush: err=%v, want it to reach the recorder", err)
			}
		}},
		{name: "unwrap", inner: httptest.NewRecorder(), check: func(t *testing.T, w *redirectRefuser) {
			if w.Unwrap() != w.ResponseWriter {
				t.Error("Unwrap does not return the underlying writer")
			}
		}},
		{name: "hijack supported", inner: hijackingRecorder{httptest.NewRecorder(), closed}, check: func(t *testing.T, w *redirectRefuser) {
			if _, _, err := w.Hijack(); !errors.Is(err, errHijacked) {
				t.Errorf("Hijack err = %v, want the underlying writer's", err)
			}
		}},
		{name: "hijack unsupported", inner: httptest.NewRecorder(), check: func(t *testing.T, w *redirectRefuser) {
			if _, _, err := w.Hijack(); !errors.Is(err, http.ErrNotSupported) {
				t.Errorf("Hijack err = %v, want http.ErrNotSupported", err)
			}
		}},
		{name: "close notify supported", inner: hijackingRecorder{httptest.NewRecorder(), closed}, check: func(t *testing.T, w *redirectRefuser) {
			if w.CloseNotify() != closed {
				t.Error("CloseNotify does not return the underlying channel")
			}
		}},
		{name: "close notify unsupported", inner: httptest.NewRecorder(), check: func(t *testing.T, w *redirectRefuser) {
			select {
			case <-w.CloseNotify():
				t.Error("the close channel fired without a connection to close")
			default:
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, &redirectRefuser{ResponseWriter: tc.inner})
		})
	}
}

type redirectProbe struct{}

func (redirectProbe) RegisterRoutes(ctx RouterContext) {
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	ctx.CapabilityGroup("/probe").GET("/:secret", ok)
	ctx.Base.GET("/api/plain", ok)
}

// With the embedded frontend, a refused redirect answers the shell's
// "Page not found" like any other unmatched /api path, through ServeHTTP and
// through Handler (the server's path).
func TestRouter_RefusedRedirect_MatchesUnmatchedAPIPath(t *testing.T) {
	old := EmbedFrontend
	EmbedFrontend = "true"
	t.Cleanup(func() { EmbedFrontend = old })
	router := NewRouter([]RouteRegistrar{redirectProbe{}}, FrontendConfig{}, RouterOptions{DisableRequestLog: true})
	serve := func(h http.Handler, url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		return rec
	}
	unmatched := serve(router, "/api/no-such-route")

	for name, h := range map[string]http.Handler{"ServeHTTP": router, "Handler": Handler(router)} {
		t.Run(name, func(t *testing.T) {
			rec := serve(h, "/api/probe/s3cret/")
			if rec.Code != http.StatusNotFound || rec.Body.String() != unmatched.Body.String() || rec.Header().Get("Content-Type") != unmatched.Header().Get("Content-Type") {
				t.Errorf("got %d %q (%s), want %d %q (%s)", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"),
					unmatched.Code, unmatched.Body.String(), unmatched.Header().Get("Content-Type"))
			}
			if rec.Header().Get("Location") != "" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Errorf("Location = %q, Referrer-Policy = %q, want none and no-referrer", rec.Header().Get("Location"), rec.Header().Get("Referrer-Policy"))
			}
		})
	}
	if rec := serve(Handler(router), "/api/plain/"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/api/plain" {
		t.Errorf("GET /api/plain/ through Handler = %d, want gin's 301 outside capability prefixes", rec.Code)
	}
}

package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// A handler below a capability group can't drop the hardening headers:
// http.ServeContent deletes Cache-Control before its error answers (Go 1.23+),
// and a handler may clear headers itself before it writes.
func TestCapabilityGuard_ErrorResponse_KeepsHardeningHeaders(t *testing.T) {
	modified := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	serveContent := func(c *gin.Context) {
		http.ServeContent(c.Writer, c.Request, "clip.txt", modified, strings.NewReader("0123456789"))
	}
	clearHeaders := func(c *gin.Context) {
		for _, h := range []string{"Referrer-Policy", "X-Robots-Tag", "Cache-Control"} {
			c.Writer.Header().Del(h)
		}
	}
	tests := []struct {
		name     string
		handler  gin.HandlerFunc
		headers  map[string]string
		method   string // GET when empty
		wantCode int
	}{
		{name: "unsatisfiable range", handler: serveContent, headers: map[string]string{"Range": "bytes=50-60"}, wantCode: http.StatusRequestedRangeNotSatisfiable},
		{name: "failed precondition", handler: serveContent, headers: map[string]string{"If-Unmodified-Since": modified.Add(-time.Hour).Format(http.TimeFormat)}, wantCode: http.StatusPreconditionFailed},
		{name: "not modified", handler: serveContent, headers: map[string]string{"If-Modified-Since": modified.Format(http.TimeFormat)}, wantCode: http.StatusNotModified},
		{name: "cleared, then http.Error", handler: func(c *gin.Context) {
			clearHeaders(c)
			http.Error(c.Writer, "boom", http.StatusInternalServerError)
		}, wantCode: http.StatusInternalServerError},
		{name: "cleared, then an implicit 200", handler: func(c *gin.Context) {
			clearHeaders(c)
			_, _ = c.Writer.Write([]byte("ok"))
		}, wantCode: http.StatusOK},
		{name: "cleared, then a string", handler: func(c *gin.Context) {
			clearHeaders(c)
			_, _ = c.Writer.WriteString("ok")
		}, wantCode: http.StatusOK},
		{name: "cleared, then a status only", handler: func(c *gin.Context) {
			clearHeaders(c)
			c.Status(http.StatusNoContent)
			c.Writer.WriteHeaderNow()
		}, wantCode: http.StatusNoContent},
		{name: "satisfiable range", handler: serveContent, headers: map[string]string{"Range": "bytes=2-4"}, wantCode: http.StatusPartialContent},
		{name: "multi-range", handler: serveContent, headers: map[string]string{"Range": "bytes=0-1,5-6"}, wantCode: http.StatusPartialContent},
		{name: "HEAD, unsatisfiable range", handler: serveContent, method: http.MethodHead, headers: map[string]string{"Range": "bytes=50-60"}, wantCode: http.StatusRequestedRangeNotSatisfiable},
		{name: "HEAD, full", handler: serveContent, method: http.MethodHead, wantCode: http.StatusOK},
		{name: "cleared, then c.JSON", handler: func(c *gin.Context) {
			clearHeaders(c)
			c.JSON(http.StatusNotFound, gin.H{"code": "x"})
		}, wantCode: http.StatusNotFound},
		{name: "cleared, then c.Data", handler: func(c *gin.Context) {
			clearHeaders(c)
			c.Data(http.StatusOK, "text/plain", []byte("ok"))
		}, wantCode: http.StatusOK},
		{name: "cleared, then aborted", handler: func(c *gin.Context) {
			clearHeaders(c)
			c.AbortWithStatus(http.StatusServiceUnavailable)
		}, wantCode: http.StatusServiceUnavailable},
		{name: "cleared, then a panic", handler: func(c *gin.Context) {
			clearHeaders(c)
			panic("boom")
		}, wantCode: http.StatusInternalServerError},
		{name: "cleared, then a bare flush", handler: func(c *gin.Context) {
			clearHeaders(c)
			c.Writer.Flush()
		}, wantCode: http.StatusOK},
		{name: "cleared, then flushed via ResponseController", handler: func(c *gin.Context) {
			clearHeaders(c)
			_ = http.NewResponseController(c.Writer).Flush()
		}, wantCode: http.StatusOK},
		{name: "cleared, then nothing written", handler: clearHeaders, wantCode: http.StatusOK},
		{name: "status 204, cleared, nothing written", handler: func(c *gin.Context) {
			c.Status(http.StatusNoContent)
			clearHeaders(c)
		}, wantCode: http.StatusNoContent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			// As in NewRouter: recoverPanics runs before the guard.
			engine.Use(recoverPanics(&capabilityPrefixes{}))
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			engine.Group("/api/x", capabilityGuard).Handle(method, "/:secret", tc.handler)
			req := httptest.NewRequest(method, "/api/x/s3cret", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()

			engine.ServeHTTP(rec, req)

			res := rec.Result()
			if res.StatusCode != tc.wantCode {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.wantCode)
			}
			// Result's header is the snapshot taken when the status went out.
			for header, want := range map[string]string{"Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex, nofollow", "Cache-Control": "no-store"} {
				if got := res.Header.Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

// The wrapper keeps gin's bookkeeping, which the access log and the metrics
// read after the handler: status, size and Written.
func TestCapabilityGuard_WriterBookkeeping_ReachesOuterMiddleware(t *testing.T) {
	var status, size int
	var written bool
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Next()
		status, size, written = c.Writer.Status(), c.Writer.Size(), c.Writer.Written()
	})
	engine.Group("/api/x", capabilityGuard).GET("/:secret", func(c *gin.Context) {
		c.String(http.StatusTeapot, "hello")
	})
	rec := httptest.NewRecorder()

	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/x/s3cret", nil))

	if status != http.StatusTeapot || size != 5 || !written {
		t.Errorf("status, size, written = %d, %d, %v; want 418, 5, true", status, size, written)
	}
}

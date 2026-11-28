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
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			engine.Group("/api/x", capabilityGuard).GET("/:secret", tc.handler)
			req := httptest.NewRequest(http.MethodGet, "/api/x/s3cret", nil)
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

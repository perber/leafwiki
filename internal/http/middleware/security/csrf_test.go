package security

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestCSRFMiddleware_AllowsSafeMethodsWithoutToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.GET("/safe", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("GET", "/safe", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 for GET without CSRF, got %d", w.Code)
	}
}

func TestCSRFMiddleware_BlocksPostWithoutCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/protected", nil)
	req.TLS = &tls.ConnectionState{} // ensure requireSecure in Read treats the request as "secure"
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 for POST without CSRF cookie, got %d", w.Code)
	}

	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"] != "CSRF token missing" {
		t.Fatalf("expected error 'CSRF token missing', got '%s'", body["error"])
	}
}

func TestCSRFMiddleware_BlocksPostWithCookieButNoHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/protected", nil)
	req.TLS = &tls.ConnectionState{}
	// Cookie vorhanden, aber kein Header/Form-Token
	req.AddCookie(&http.Cookie{
		Name:  "__Host-leafwiki_csrf",
		Value: "test-token",
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 for POST with cookie but no header, got %d", w.Code)
	}

	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"] != "Invalid CSRF token" {
		t.Fatalf("expected error 'Invalid CSRF token', got '%s'", body["error"])
	}
}

func TestCSRFMiddleware_BlocksPostWithMismatchingTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	body := strings.NewReader("")
	req := httptest.NewRequest("POST", "/protected", body)
	req.TLS = &tls.ConnectionState{}
	req.AddCookie(&http.Cookie{
		Name:  "__Host-leafwiki_csrf",
		Value: "cookie-token",
	})
	req.Header.Set("X-CSRF-Token", "different-header-token")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 for POST with mismatching tokens, got %d", w.Code)
	}

	var resp map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["error"] != "Invalid CSRF token" {
		t.Fatalf("expected error 'Invalid CSRF token', got '%s'", resp["error"])
	}
}

func TestCSRFMiddleware_AllowsPostWithMatchingTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	const token = "same-token"
	body := strings.NewReader("")
	req := httptest.NewRequest("POST", "/protected", body)
	req.TLS = &tls.ConnectionState{}
	req.AddCookie(&http.Cookie{
		Name:  "__Host-leafwiki_csrf",
		Value: token,
	})
	req.Header.Set("X-CSRF-Token", token)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 for POST with valid CSRF, got %d", w.Code)
	}
}

func TestCSRFMiddleware_SkipsPostWhenAPIKeyResolved(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(APIKeyAuthContextKey, true)
		c.Next()
	})
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/protected", nil)
	req.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 for POST with a resolved API key and no CSRF token, got %d", w.Code)
	}
}

func TestCSRFMiddleware_DoesNotSkipForBearerHeaderAlone(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/protected", nil)
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Authorization", "Bearer lw_abcdefgh_secret")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403: a Bearer header that was not resolved to a key must not skip CSRF, got %d", w.Code)
	}
}

func TestCSRFMiddleware_DoesNotSkipWhenAPIKeyFlagIsFalse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	csrf := NewCSRFCookie(false, time.Hour)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(APIKeyAuthContextKey, false)
		c.Next()
	})
	router.Use(CSRFMiddleware(csrf))
	router.POST("/protected", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/protected", nil)
	req.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 when the API key flag is false, got %d", w.Code)
	}
}

// readCountingBody records whether anything read the request body.
type readCountingBody struct {
	r    io.Reader
	read int
}

func (b *readCountingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read += n
	return n, err
}

func (b *readCountingBody) Close() error { return nil }

// TestCSRFMiddleware_FormToken_RejectedWithoutReadingBody pins that the token is read only from
// the X-CSRF-Token header: a matching csrf_token form field is rejected, and
// the middleware leaves the body unread, so the route's own parsing and size
// limits still apply.
func TestCSRFMiddleware_FormToken_RejectedWithoutReadingBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const token = "same-token"

	multipartForm := func(t *testing.T) (string, string) {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if err := mw.WriteField("csrf_token", token); err != nil {
			t.Fatalf("WriteField: %v", err)
		}
		part, err := mw.CreateFormFile("file", "big.bin")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := part.Write(bytes.Repeat([]byte("x"), 4<<20)); err != nil {
			t.Fatalf("part.Write: %v", err)
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("multipart Close: %v", err)
		}
		return buf.String(), mw.FormDataContentType()
	}

	tests := []struct {
		name string
		body func(t *testing.T) (body, contentType string)
	}{
		{"multipart form with a file part", multipartForm},
		{"url-encoded form", func(*testing.T) (string, string) {
			return "csrf_token=" + token, "application/x-www-form-urlencoded"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A form parse would spill file parts above this to temp files.
			tmp := t.TempDir()
			for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(env, tmp)
			}

			router := gin.New()
			router.MaxMultipartMemory = 1 << 10
			router.Use(CSRFMiddleware(NewCSRFCookie(false, time.Hour)))
			reached := false
			router.POST("/protected", func(c *gin.Context) {
				reached = true
				c.Status(http.StatusOK)
			})

			raw, contentType := tt.body(t)
			body := &readCountingBody{r: strings.NewReader(raw)}
			req := httptest.NewRequest(http.MethodPost, "/protected", body)
			req.Header.Set("Content-Type", contentType)
			req.TLS = &tls.ConnectionState{}
			req.AddCookie(&http.Cookie{Name: "__Host-leafwiki_csrf", Value: token})

			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", w.Code)
			}
			var resp map[string]string
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			if resp["error"] != "Invalid CSRF token" {
				t.Errorf("error = %q, want 'Invalid CSRF token'", resp["error"])
			}
			if reached {
				t.Error("handler was reached")
			}
			if body.read != 0 {
				t.Errorf("middleware read %d bytes of the body, want 0", body.read)
			}
			if req.MultipartForm != nil || req.PostForm != nil {
				t.Error("middleware parsed the request form")
			}
			if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
				t.Errorf("temp dir after request: %d entries (err %v), want none", len(entries), err)
			}
		})
	}
}

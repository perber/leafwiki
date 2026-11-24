package http_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpinternal "github.com/perber/wiki/internal/http"
)

// Over a real connection, through the server's handler: no spelling or
// method below the share prefix redirects or echoes the token, also with a
// client-sent X-Forwarded-Prefix, conditional and range requests on a shared
// asset keep their status and hardening headers, and a path outside the
// prefix still gets gin's redirect.
func TestShares_ServerHandler_NeverRedirectsBelowSharePrefix(t *testing.T) {
	f := newIsolationFixture(t, false)
	srv := httptest.NewServer(httpinternal.Handler(f.router))
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	asset := f.url("/api/shared/:token/assets/:pageId/:name")

	do := func(t *testing.T, method, path string, headers map[string]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}

	tests := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		want    int
	}{
		{name: "token with trailing slash", method: http.MethodGet, path: "/api/shared/" + f.token + "/", want: 404},
		{name: "forwarded prefix", method: http.MethodGet, path: "/api/shared/" + f.token + "/", headers: map[string]string{"X-Forwarded-Prefix": "//evil.example"}, want: 404},
		{name: "HEAD", method: http.MethodHead, path: "/api/shared/" + f.token + "/", want: 404},
		{name: "OPTIONS", method: http.MethodOptions, path: "/api/shared/" + f.token + "/", want: 404},
		{name: "POST", method: http.MethodPost, path: "/api/shared/" + f.token + "/", want: 404},
		{name: "upper-case prefix", method: http.MethodGet, path: "/API/SHARED/" + f.token + "/", want: 404},
		{name: "asset page dir", method: http.MethodGet, path: strings.TrimSuffix(asset, "/logo.png") + "/", want: 404},
		{name: "asset not modified", method: http.MethodGet, path: asset, headers: map[string]string{"If-Modified-Since": time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)}, want: 304},
		{name: "asset range", method: http.MethodGet, path: asset, headers: map[string]string{"Range": "bytes=0-3"}, want: 206},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, body := do(t, tc.method, tc.path, tc.headers)
			if res.StatusCode != tc.want {
				t.Errorf("status = %d, want %d (Location %q)", res.StatusCode, tc.want, res.Header.Get("Location"))
			}
			if loc := res.Header.Get("Location"); loc != "" {
				t.Errorf("Location = %q, want none", loc)
			}
			if strings.Contains(body, f.token) {
				t.Errorf("body echoes the token: %q", body)
			}
			for name, want := range map[string]string{"Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex, nofollow", "Cache-Control": "no-store"} {
				if got := res.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}

	t.Run("outside the prefix", func(t *testing.T) {
		res, _ := do(t, http.MethodGet, "/api/config/", map[string]string{"X-Forwarded-Prefix": "/evil"})
		if res.StatusCode != http.StatusMovedPermanently || res.Header.Get("Location") != "/api/config" {
			t.Errorf("got %d Location %q, want gin's 301 to /api/config", res.StatusCode, res.Header.Get("Location"))
		}
	})
}

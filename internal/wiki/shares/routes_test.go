package shares

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/http/dto"
	"github.com/perber/wiki/internal/scopedread"
	"github.com/perber/wiki/internal/sharing"
)

type fakeGetter struct {
	out *GetSharedPageOutput
	err error
}

func (f fakeGetter) Execute(context.Context, GetSharedPageInput) (*GetSharedPageOutput, error) {
	return f.out, f.err
}

func serveShared(t *testing.T, getter sharedPageGetter) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Routes{getPage: getter, limiter: newFailedTokenLimiter(), log: slog.Default()}
	engine.GET("/api/shared/:token/page", r.handleGetSharedRootPage)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/shared/lws_token/page", nil))
	return rec
}

// Status and body per error class. A non-localized error is answered with a
// generic 500 that never carries the cause, because the caller is anonymous
// and causes can contain file system paths.
func TestRoutes_HandleGetSharedPage_MapsErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{name: "not found", err: sharederrors.NewLocalizedError(sharing.ErrCodeShareLinkNotFound, "x", "x", nil), wantCode: http.StatusNotFound, wantBody: sharing.ErrCodeShareLinkNotFound},
		{name: "store unavailable", err: sharederrors.NewLocalizedError(sharing.ErrCodeShareLinkStoreUnavailable, "x", "x", nil), wantCode: http.StatusServiceUnavailable, wantBody: sharing.ErrCodeShareLinkStoreUnavailable},
		{name: "operational error", err: errors.New("read /data/root/secret.md: permission denied"), wantCode: http.StatusInternalServerError, wantBody: sharing.ErrCodeShareLinkInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveShared(t, fakeGetter{err: tc.err})

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
			}
			var body dto.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
			if body.Error.Code != tc.wantBody {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.wantBody)
			}
			if strings.Contains(rec.Body.String(), "/data/") || strings.Contains(rec.Body.String(), "secret.md") {
				t.Errorf("response leaks the cause: %s", rec.Body.String())
			}
		})
	}
}

func TestRoutes_HandleGetSharedPage_ReturnsThePageView(t *testing.T) {
	rec := serveShared(t, fakeGetter{out: &GetSharedPageOutput{Page: &scopedread.PageView{ID: "customer", Title: "Customer", Kind: "section"}}})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["id"] != "customer" || got["title"] != "Customer" {
		t.Errorf("body = %v", got)
	}
}

type fakeTreeGetter struct {
	out *GetSharedTreeOutput
	err error
}

func (f fakeTreeGetter) Execute(context.Context, GetSharedTreeInput) (*GetSharedTreeOutput, error) {
	return f.out, f.err
}

func serveSharedTree(t *testing.T, getter sharedTreeGetter) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Routes{getTree: getter, limiter: newFailedTokenLimiter(), log: slog.Default()}
	engine.GET("/api/shared/:token/tree", r.handleGetSharedTree)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/shared/lws_token/tree", nil))
	return rec
}

func TestRoutes_HandleGetSharedTree_ReturnsTheTreeView(t *testing.T) {
	view := &scopedread.TreeNodeView{ID: "customer", Title: "Customer", Kind: "section", Children: []*scopedread.TreeNodeView{
		{ID: "contract", Title: "Contract", Kind: "page", Children: []*scopedread.TreeNodeView{}},
	}}
	rec := serveSharedTree(t, fakeTreeGetter{out: &GetSharedTreeOutput{Tree: view}})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := `{"id":"customer","title":"Customer","kind":"section","children":[{"id":"contract","title":"Contract","kind":"page","children":[]}]}`
	if rec.Body.String() != want {
		t.Errorf("body = %s, want %s", rec.Body.String(), want)
	}
}

func TestRoutes_HandleGetSharedTree_AnswersErrorsGenerically(t *testing.T) {
	rec := serveSharedTree(t, fakeTreeGetter{err: errors.New("read /data/root: permission denied")})

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), sharing.ErrCodeShareLinkInternal) {
		t.Fatalf("got %d %s, want 500 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkInternal)
	}
	if strings.Contains(rec.Body.String(), "/data/") {
		t.Errorf("response leaks the cause: %s", rec.Body.String())
	}
}

// A failed lookup is counted per client bucket, not per raw address: an IPv6
// client that changes its low 64 bits keeps one budget, and a client in
// another /64 gets its own.
func TestRoutes_HandleGetSharedPage_CountsFailuresPerClientBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	notFound := fakeGetter{err: sharederrors.NewLocalizedError(sharing.ErrCodeShareLinkNotFound, "x", "x", nil)}
	engine := gin.New()
	r := &Routes{getPage: notFound, limiter: newFailedTokenLimiter(), log: slog.Default()}
	engine.GET("/api/shared/:token/page", r.handleGetSharedRootPage)
	get := func(remoteAddr string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/shared/lws_token/page", nil)
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}

	exhausted := false
	for i := 0; i <= failedTokenLimit+1 && !exhausted; i++ {
		exhausted = get("[2001:db8:1:2::1]:4000") == http.StatusTooManyRequests
	}
	if !exhausted {
		t.Fatal("the budget of the first client never ran out")
	}
	if got := get("[2001:db8:1:2:ffff::7]:4001"); got != http.StatusTooManyRequests {
		t.Errorf("same /64, other address: status = %d, want 429 (one shared budget)", got)
	}
	if got := get("[2001:db8:1:3::1]:4002"); got != http.StatusNotFound {
		t.Errorf("other /64: status = %d, want 404 (own budget)", got)
	}
}

type fakeAssetGetter struct {
	out *GetSharedAssetOutput
	err error
}

func (f fakeAssetGetter) Execute(context.Context, GetSharedAssetInput) (*GetSharedAssetOutput, error) {
	return f.out, f.err
}

func serveSharedAsset(t *testing.T, getter sharedAssetGetter, name string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Routes{getAsset: getter, limiter: newFailedTokenLimiter(), log: slog.Default()}
	engine.GET("/api/shared/:token/assets/:pageId/:name", r.handleGetSharedAsset)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/shared/lws_token/assets/customer/"+name, nil))
	return rec
}

// The asset is served with the untrusted-file headers of /assets: an SVG in
// a sandbox, a non-image file as a download.
func TestRoutes_HandleGetSharedAsset_ServesTheFileHardened(t *testing.T) {
	tests := []struct {
		name            string
		wantType        string
		wantDisposition string
		wantCSP         string
	}{
		{name: "pic.svg", wantType: "image/svg+xml", wantDisposition: "attachment", wantCSP: "sandbox"},
		{name: "pic.png", wantType: "image/png", wantDisposition: "inline", wantCSP: "sandbox"},
		{name: "page.html", wantType: "text/html; charset=utf-8", wantDisposition: "attachment", wantCSP: "sandbox"},
		{name: "doc.pdf", wantType: "application/pdf", wantDisposition: "inline", wantCSP: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			closed := &closeRecorder{Reader: strings.NewReader("<svg onload=alert(1)>")}
			out := &GetSharedAssetOutput{Asset: &scopedread.AssetFile{Name: tc.name, Content: closed}}
			rec := serveSharedAsset(t, fakeAssetGetter{out: out}, tc.name)

			if rec.Code != http.StatusOK || rec.Body.String() != "<svg onload=alert(1)>" {
				t.Fatalf("got %d %q", rec.Code, rec.Body.String())
			}
			h := rec.Header()
			if h.Get("Content-Type") != tc.wantType || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != tc.wantCSP {
				t.Errorf("headers = %v", h)
			}
			if !strings.HasPrefix(h.Get("Content-Disposition"), tc.wantDisposition) {
				t.Errorf("Content-Disposition = %q, want %s", h.Get("Content-Disposition"), tc.wantDisposition)
			}
			if !closed.closed {
				t.Error("the asset was not closed")
			}
		})
	}
}

func TestRoutes_HandleGetSharedAsset_AnswersErrorsGenerically(t *testing.T) {
	rec := serveSharedAsset(t, fakeAssetGetter{err: errors.New("open /data/assets/x: permission denied")}, "x.png")

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), sharing.ErrCodeShareLinkInternal) {
		t.Fatalf("got %d %s, want 500 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkInternal)
	}
	if strings.Contains(rec.Body.String(), "/data/") {
		t.Errorf("response leaks the cause: %s", rec.Body.String())
	}
}

type closeRecorder struct {
	*strings.Reader
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

package sharelinks

import (
	"bytes"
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
	"github.com/perber/wiki/internal/sharing"
)

// Status and body per error class. Known codes keep their localized body; any
// other failure is a generic 500 that never carries the cause, which is
// logged instead.
func TestRoutes_RespondWithError_MapsCodesToStatus(t *testing.T) {
	localized := func(code string) error { return sharederrors.NewLocalizedError(code, "msg "+code, "tpl "+code, nil) }
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
		wantLog  bool
	}{
		{name: "invalid request", err: errInvalidRequest(), wantCode: http.StatusBadRequest, wantBody: ErrCodeShareLinkInvalidRequest},
		{name: "malformed expiry", err: errInvalidExpiryFormat(), wantCode: http.StatusBadRequest, wantBody: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "not found", err: localized(sharing.ErrCodeShareLinkNotFound), wantCode: http.StatusNotFound, wantBody: sharing.ErrCodeShareLinkNotFound},
		{name: "switched off", err: localized(sharing.ErrCodeShareLinkDisabled), wantCode: http.StatusForbidden, wantBody: sharing.ErrCodeShareLinkDisabled},
		{name: "invalid page", err: localized(sharing.ErrCodeShareLinkInvalidPage), wantCode: http.StatusBadRequest, wantBody: sharing.ErrCodeShareLinkInvalidPage},
		{name: "invalid expiry", err: localized(sharing.ErrCodeShareLinkInvalidExpiry), wantCode: http.StatusBadRequest, wantBody: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "missing subtree confirmation", err: errMissingSubtreeConfirmation(), wantCode: http.StatusBadRequest, wantBody: ErrCodeShareLinkMissingSubtreeConfirmation},
		{name: "store unavailable", err: localized(sharing.ErrCodeShareLinkStoreUnavailable), wantCode: http.StatusServiceUnavailable, wantBody: sharing.ErrCodeShareLinkStoreUnavailable},
		{name: "unknown localized error", err: localized("page_not_found"), wantCode: http.StatusInternalServerError, wantBody: sharing.ErrCodeShareLinkInternal, wantLog: true},
		{name: "operational error", err: errors.New("insert /data/share_links.db: disk full"), wantCode: http.StatusInternalServerError, wantBody: sharing.ErrCodeShareLinkInternal, wantLog: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			var logs bytes.Buffer
			r := &Routes{log: slog.New(slog.NewTextHandler(&logs, nil))}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/pages/page-1/share-links", nil)

			r.respondWithError(c, tc.err)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
			}
			var body dto.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
			if body.Error.Code != tc.wantBody || body.Error.Template == "" || body.Error.Message == "" {
				t.Errorf("body = %+v, want code %q with message and template", body, tc.wantBody)
			}
			if strings.Contains(rec.Body.String(), "/data/") || strings.Contains(rec.Body.String(), "page_not_found") {
				t.Errorf("response leaks the cause: %s", rec.Body.String())
			}
			if logged := strings.Contains(logs.String(), "level=ERROR"); logged != tc.wantLog {
				t.Errorf("logged = %v, want %v: %s", logged, tc.wantLog, logs.String())
			}
		})
	}
}

// A tree failure other than a missing page fails the admin list with the
// generic 500, never a partial list or the cause.
func TestRoutes_ListShareLinks_TreeFailureIsAGeneric500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	d := newTestDeps(t)
	d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	d.routes.failing = errors.New(`read C:\data\tree.json: access denied`)
	var logs bytes.Buffer
	r := &Routes{listAll: d.all, log: slog.New(slog.NewTextHandler(&logs, nil))}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/share-links", nil)

	r.handleListShareLinks(c)

	var body dto.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusInternalServerError || body.Error.Code != sharing.ErrCodeShareLinkInternal {
		t.Fatalf("list all = %d %s, want 500 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkInternal)
	}
	if strings.Contains(rec.Body.String(), "tree.json") || strings.Contains(rec.Body.String(), "page-1") {
		t.Errorf("response leaks the cause or a link: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "tree.json") {
		t.Errorf("cause not logged: %s", logs.String())
	}
}

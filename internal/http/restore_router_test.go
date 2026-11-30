package http_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreauth "github.com/perber/wiki/internal/core/auth"
)

// TestRestoreUpload_RejectedCaller_DoesNotReadTheBody pins that the admin and
// browser-session guards in front of the restore upload, and the
// 503 of a disabled restore, answer before any of the upload is read.
func TestRestoreUpload_RejectedCaller_DoesNotReadTheBody(t *testing.T) {
	w, router := newAPIKeyRouterTest(t)
	if _, err := w.UserService().CreateUser("restoreeditor", "restoreeditor@example.com", "password123", coreauth.RoleEditor); err != nil {
		t.Fatalf("CreateUser(restoreeditor): %v", err)
	}
	admin := loginSession(t, router, "admin", "adminpassword")
	editor := loginSession(t, router, "restoreeditor", "password123")
	adminKey := createAPIKeyFor(t, w, router, "restore-agent", coreauth.RoleAdmin, coreauth.RoleAdmin)

	tests := []struct {
		name     string
		sess     testSession
		bearer   string
		wantCode int
		wantBody string
	}{
		{"editor", editor, "", http.StatusForbidden, ""},
		{"anonymous", testSession{csrf: admin.csrf}, "", http.StatusUnauthorized, ""},
		{"admin API key", testSession{}, adminKey, http.StatusForbidden, "requires a browser session"},
		{"admin, restore disabled", admin, "", http.StatusServiceUnavailable, `{"error":{"code":"restore_not_enabled","message":"Restore is not enabled","template":"restore not enabled"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var payload bytes.Buffer
			mw := multipart.NewWriter(&payload)
			fw, err := mw.CreateFormFile("file", "backup.zip")
			if err != nil {
				t.Fatalf("CreateFormFile: %v", err)
			}
			if _, err := fw.Write(bytes.Repeat([]byte("z"), 1<<20)); err != nil {
				t.Fatalf("write part: %v", err)
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}
			body := &countingReader{r: &payload}
			req := httptest.NewRequest(http.MethodPost, "/api/admin/restore/upload", body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			if tt.sess.csrf != "" {
				req.Header.Set("X-CSRF-Token", tt.sess.csrf)
			}
			for _, c := range tt.sess.cookies {
				req.AddCookie(c)
			}
			if tt.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tt.bearer)
			}
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantCode || !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("response = %d %s, want %d containing %q", rec.Code, rec.Body.String(), tt.wantCode, tt.wantBody)
			}
			if body.n != 0 {
				t.Errorf("%d bytes of the upload read before the %s was rejected, want 0", body.n, tt.name)
			}
		})
	}
}

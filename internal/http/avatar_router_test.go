package http_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreavatar "github.com/perber/wiki/internal/avatar"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/test_utils"
	"github.com/perber/wiki/internal/wiki"
)

// newAvatarRouterTest builds a fresh Wiki + router and returns the admin user's ID,
// which is whose avatar the admin session uploads and deletes.
func newAvatarRouterTest(t *testing.T) (*wiki.Wiki, http.Handler, string) {
	t.Helper()
	w := createWikiTestInstance(t)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	admin, err := w.UserService().GetUserByUsername("admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(admin): %v", err)
	}
	return w, createRouterTestInstance(w, t), admin.ID
}

func avatarTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			img.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// multipartBody builds a multipart form with one file part (field/filename/content);
// an empty field produces a form that carries only a non-file field.
func multipartBody(t *testing.T, field, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	if field == "" {
		if err := mw.WriteField("note", "no file here"); err != nil {
			t.Fatalf("WriteField: %v", err)
		}
	} else {
		part, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatalf("part.Write: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart Close: %v", err)
	}
	return body, mw.FormDataContentType()
}

// sendAvatarRequest issues method on path; with withSession it logs in as admin and
// attaches the session cookies and CSRF token.
func sendAvatarRequest(t *testing.T, router http.Handler, withSession bool, method, path string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	if body == nil {
		body = &bytes.Buffer{}
	}
	req := httptest.NewRequest(method, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if withSession {
		sess := loginSession(t, router, "admin", "adminpassword")
		for _, c := range sess.cookies {
			req.AddCookie(c)
		}
		req.Header.Set("X-CSRF-Token", sess.csrf)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestAvatarRoutes_UploadRejections_ReturnStatusAndBody(t *testing.T) {
	tooLarge := make([]byte, coreavatar.MaxUploadSize+1024)
	const (
		missingFileBody = `{"error":{"code":"avatar_upload_failed","message":"Missing file","template":"missing file"}}`
		tooLargeBody    = `{"error":{"code":"avatar_upload_failed","message":"File too large","template":"file too large"}}`
		invalidTypeBody = `{"error":{"code":"avatar_invalid_type","message":"Invalid avatar file type","template":"invalid avatar file type %s (allowed: %s)","args":[".bmp",".gif, .jpeg, .jpg, .png, .webp"]}}`
		decodeBody      = `{"error":{"code":"avatar_decode_failed","message":"Failed to decode avatar image","template":"failed to decode avatar image"}}`
	)

	tests := []struct {
		name     string
		field    string
		filename string
		content  []byte
		// rawContentType, when set, replaces the multipart form with
		// rawBody sent under this Content-Type.
		rawContentType string
		rawBody        string
		want           int
		wantBody       string
	}{
		{name: "urlencoded body", rawContentType: "application/x-www-form-urlencoded", rawBody: "file=x", want: http.StatusRequestEntityTooLarge, wantBody: tooLargeBody},
		{name: "multipart/mixed body", rawContentType: "multipart/mixed; boundary=x", rawBody: "--x--\r\n", want: http.StatusRequestEntityTooLarge, wantBody: tooLargeBody},
		{name: "multipart without boundary", rawContentType: "multipart/form-data", rawBody: "--x--\r\n", want: http.StatusRequestEntityTooLarge, wantBody: tooLargeBody},
		{name: "empty multipart body", rawContentType: "multipart/form-data; boundary=x", rawBody: "", want: http.StatusRequestEntityTooLarge, wantBody: tooLargeBody},
		{name: "form without a file part", field: "", want: http.StatusBadRequest, wantBody: missingFileBody},
		{name: "file under the wrong field name", field: "avatar", filename: "a.png", content: []byte("x"), want: http.StatusBadRequest, wantBody: missingFileBody},
		{name: "upload larger than MaxUploadSize", field: "file", filename: "a.png", content: tooLarge, want: http.StatusRequestEntityTooLarge, wantBody: tooLargeBody},
		{name: "disallowed extension", field: "file", filename: "a.bmp", content: nil, want: http.StatusBadRequest, wantBody: invalidTypeBody},
		{name: "png extension with undecodable bytes", field: "file", filename: "a.png", content: []byte("not an image"), want: http.StatusBadRequest, wantBody: decodeBody},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, router, adminID := newAvatarRouterTest(t)
			content := tc.content
			if content == nil {
				content = avatarTestPNG(t)
			}
			body, ct := multipartBody(t, tc.field, tc.filename, content)
			if tc.rawContentType != "" {
				body, ct = bytes.NewBufferString(tc.rawBody), tc.rawContentType
			}

			rec := sendAvatarRequest(t, router, true, http.MethodPost, "/api/user/avatar", body, ct)

			test_utils.AssertResponse(t, rec, tc.want, tc.wantBody)
			if get := sendAvatarRequest(t, router, false, http.MethodGet, "/avatars/"+adminID, nil, ""); get.Code != http.StatusNotFound {
				t.Errorf("GET avatar after rejected upload: got %d, want 404", get.Code)
			}
		})
	}
}

func TestAvatarRoutes_Unauthenticated_WritesRejected(t *testing.T) {
	tests := []struct {
		name   string
		method string
	}{
		{name: "upload", method: http.MethodPost},
		{name: "delete", method: http.MethodDelete},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, router, _ := newAvatarRouterTest(t)
			body, ct := multipartBody(t, "file", "a.png", avatarTestPNG(t))

			rec := sendAvatarRequest(t, router, false, tc.method, "/api/user/avatar", body, ct)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s /api/user/avatar without session: got %d, want 401", tc.method, rec.Code)
			}
		})
	}
}

func TestAvatarRoutes_UploadServeDelete_RoundTrip(t *testing.T) {
	_, router, adminID := newAvatarRouterTest(t)
	avatarURL := "/avatars/" + adminID

	body, ct := multipartBody(t, "file", "me.png", avatarTestPNG(t))
	if rec := sendAvatarRequest(t, router, true, http.MethodPost, "/api/user/avatar", body, ct); rec.Code != http.StatusOK {
		t.Fatalf("upload: got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	served := sendAvatarRequest(t, router, false, http.MethodGet, avatarURL, nil, "")
	if served.Code != http.StatusOK {
		t.Fatalf("serve after upload: got %d, want 200", served.Code)
	}
	if got := served.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type: got %q, want image/png", got)
	}
	if got := served.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control: got %q, want no-store", got)
	}
	if _, err := png.Decode(bytes.NewReader(served.Body.Bytes())); err != nil {
		t.Errorf("served avatar is not a PNG: %v", err)
	}

	if rec := sendAvatarRequest(t, router, true, http.MethodDelete, "/api/user/avatar", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if rec := sendAvatarRequest(t, router, false, http.MethodGet, avatarURL, nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("serve after delete: got %d, want 404", rec.Code)
	}
	if rec := sendAvatarRequest(t, router, true, http.MethodDelete, "/api/user/avatar", nil, ""); rec.Code != http.StatusOK {
		t.Errorf("second delete (nothing left): got %d, want 200", rec.Code)
	}
}

func TestAvatarRoutes_Serve_UnknownOrUnsafeID_Returns404(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{name: "unknown user", path: "/avatars/no-such-user"},
		{name: "dot-dot", path: "/avatars/.."},
		{name: "encoded slash traversal", path: "/avatars/..%2F..%2Fusers.db"},
		{name: "encoded backslash", path: "/avatars/a%5Cb"},
		{name: "unicode id", path: "/avatars/" + strings.Repeat("ü", 3)},
	}
	_, router, _ := newAvatarRouterTest(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := sendAvatarRequest(t, router, false, http.MethodGet, tc.path, nil, "")
			if rec.Code != http.StatusNotFound {
				t.Errorf("GET %s: got %d, want 404", tc.path, rec.Code)
			}
		})
	}
}

// The avatar route answers under a base path for GET and HEAD, and reserving
// the avatars segment does not hand any of its paths to the SPA shell: the
// route's own 404 stays a bare 404, and paths outside the route shape 404 too.
func TestAvatarRoutes_Serve_UnderBasePath_GetAndHead(t *testing.T) {
	w, root, adminID := newAvatarRouterTest(t)
	body, ct := multipartBody(t, "file", "me.png", avatarTestPNG(t))
	if rec := sendAvatarRequest(t, root, true, http.MethodPost, "/api/user/avatar", body, ct); rec.Code != http.StatusOK {
		t.Fatalf("upload: got %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}

	for _, basePath := range []string{"", "/wiki", "/a/b"} {
		router := newTestRouter(w, func(o *httpinternal.RouterOptions) { o.BasePath = basePath })
		tests := []struct {
			method string
			path   string
			want   int
		}{
			{http.MethodGet, basePath + "/avatars/" + adminID, http.StatusOK},
			{http.MethodHead, basePath + "/avatars/" + adminID, http.StatusOK},
			{http.MethodGet, basePath + "/avatars/no-such-user", http.StatusNotFound},
			{http.MethodHead, basePath + "/avatars/no-such-user", http.StatusNotFound},
			{http.MethodGet, basePath + "/avatars", http.StatusNotFound},
			{http.MethodGet, basePath + "/avatars/", http.StatusNotFound},
			{http.MethodGet, basePath + "/avatars/" + adminID + "/x", http.StatusNotFound},
			{http.MethodHead, basePath + "/avatars/" + adminID + "/x", http.StatusNotFound},
		}
		for _, tc := range tests {
			t.Run("base="+basePath+" "+tc.method+" "+tc.path, func(t *testing.T) {
				rec := sendAvatarRequest(t, router, false, tc.method, tc.path, nil, "")
				if rec.Code != tc.want {
					t.Fatalf("got %d, want %d", rec.Code, tc.want)
				}
				if tc.want == http.StatusOK {
					if got := rec.Header().Get("Content-Type"); got != "image/png" {
						t.Errorf("Content-Type = %q, want image/png", got)
					}
					return
				}
				if strings.Contains(strings.ToLower(rec.Body.String()), "<!doctype html") {
					t.Errorf("404 body is the SPA shell: %.120q", rec.Body.String())
				}
			})
		}
	}
}

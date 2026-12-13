package avatar

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreavatar "github.com/perber/wiki/internal/avatar"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/restore"
	"github.com/perber/wiki/internal/test_utils"
)

// Router options for the access modes the route tests use.
var (
	// authDisabled injects the public editor, as with --disable-auth.
	authDisabled = httpinternal.RouterOptions{AuthDisabled: true}
	// noSession has no session and public access off.
	noSession = httpinternal.RouterOptions{}
	// publicRead has no session and public access on.
	publicRead = httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(true)}
)

const csrfToken = "route-test-csrf-token"

// The handler's own rejections of an upload body.
const (
	fileTooLargeBody = `{"error":{"code":"avatar_upload_failed","message":"File too large","template":"file too large"}}`
	missingFileBody  = `{"error":{"code":"avatar_upload_failed","message":"Missing file","template":"missing file"}}`
)

// avatarRoutesFixture is the real router over the avatar routes with real
// sessions of a viewer and an editor; every role manages its own avatar.
type avatarRoutesFixture struct {
	router      http.Handler
	dir         string
	keys        *coreauth.APIKeyService
	gate        *restore.WriteGate
	viewerID    string
	editorID    string
	viewerToken string
	editorToken string
}

// newAvatarRouter builds the fixture. keyManagement mirrors
// --enable-api-key-management: the router gets the Bearer middleware, as in
// wiki_boot.go. The write gate is always installed, disengaged.
func newAvatarRouter(t *testing.T, opts httpinternal.RouterOptions, keyManagement bool) *avatarRoutesFixture {
	t.Helper()
	dir := t.TempDir()

	userStore, err := coreauth.NewUserStore(dir)
	if err != nil {
		t.Fatalf("NewUserStore: %v", err)
	}
	sessionStore, err := coreauth.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sessions := coreauth.NewSessionManager(sessionStore, "test-secret-key-for-unit-tests-1", time.Hour, 24*time.Hour)
	userService := coreauth.NewUserService(userStore)
	authService := coreauth.NewAuthService(userService, sessions, nil)
	t.Cleanup(func() { _ = authService.Close() })

	f := &avatarRoutesFixture{dir: dir, gate: restore.NewWriteGate()}
	f.viewerID, f.viewerToken = createUserAndLogin(t, userService, authService, "viewer", coreauth.RoleViewer, "route-test-password-1")
	f.editorID, f.editorToken = createUserAndLogin(t, userService, authService, "editor", coreauth.RoleEditor, "route-test-password-2")

	if keyManagement {
		keyStore, err := coreauth.NewAPIKeyStore(dir)
		if err != nil {
			t.Fatalf("NewAPIKeyStore: %v", err)
		}
		t.Cleanup(func() { _ = keyStore.Close() })
		f.keys = coreauth.NewAPIKeyService(keyStore, authService)
		opts.APIKeyService = f.keys
	}

	svc, err := coreavatar.NewAvatarService(dir)
	if err != nil {
		t.Fatalf("NewAvatarService: %v", err)
	}
	routes := NewRoutes(RoutesConfig{
		UploadAvatar:  NewUploadAvatarUseCase(svc),
		DeleteAvatar:  NewDeleteAvatarUseCase(svc),
		AvatarService: svc,
		AuthService:   authService,
	})
	opts.WriteGate = f.gate
	opts.DisableRequestLog = true
	// httptest requests are plain HTTP; without this the cookies are never
	// read and every 401 below would mean "HTTPS required", not "no session".
	opts.AllowInsecure = true
	f.router = httpinternal.NewRouter([]httpinternal.RouteRegistrar{routes}, httpinternal.FrontendConfig{}, opts)
	return f
}

func createUserAndLogin(t *testing.T, users *coreauth.UserService, auth *coreauth.AuthService, name, role, password string) (id, token string) {
	t.Helper()
	user, err := users.CreateUser(name, name+"@example.com", password, role)
	if err != nil {
		t.Fatalf("CreateUser %q: %v", name, err)
	}
	session, err := auth.Login(name, password, "")
	if err != nil {
		t.Fatalf("Login %q: %v", name, err)
	}
	return user.ID, session.Token
}

// csrfMode is how a request carries the CSRF token.
type csrfMode int

const (
	// csrfHeader sends the token as cookie and matching header, as the UI does.
	csrfHeader csrfMode = iota
	// csrfNone sends neither cookie nor header.
	csrfNone
	// csrfMismatch sends the cookie and a header with another value.
	csrfMismatch
)

// request sends a request with the access token as session cookie unless it
// is empty, and the CSRF token as mode says.
func (f *avatarRoutesFixture) request(method, url, token string, body io.Reader, contentType string, mode csrfMode) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "leafwiki_at", Value: token})
	}
	switch mode {
	case csrfHeader:
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", csrfToken)
	case csrfMismatch:
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", "another-token")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// send sends a request as the holder of token (none if empty) with the CSRF
// token as cookie and header, as the UI does.
func (f *avatarRoutesFixture) send(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, csrfHeader)
}

// sendBearer sends a request with an Authorization: Bearer header and nothing
// else, as a script does.
func (f *avatarRoutesFixture) sendBearer(method, url, secret string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// createKey creates an API key acting as userID with role and returns its secret.
func (f *avatarRoutesFixture) createKey(t *testing.T, userID, role string) string {
	t.Helper()
	_, secret, err := f.keys.CreateAPIKey(coreauth.CreateAPIKeyParams{Name: "route-test", UserID: userID, Role: role, CreatedBy: userID})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	return secret
}

// stored is the path of userID's stored avatar.
func (f *avatarRoutesFixture) stored(userID string) string {
	return filepath.Join(f.dir, "avatars", userID+".png")
}

// multipartBody builds a multipart body with one file part and returns it with
// its Content-Type.
func multipartBody(t *testing.T, field, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return &buf, w.FormDataContentType()
}

// testImage is a 300 x 200 image, wider than tall, so the stored avatar shows
// the center crop.
func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := range 200 {
		for x := range 300 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	return img
}

func encodePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, testImage(), nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	return buf.Bytes()
}

// tinyWebP is a 1 x 1 lossless WebP; the standard library has no WebP encoder.
func tinyWebP(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatalf("decode WebP: %v", err)
	}
	return data
}

// upload uploads content as filename in the "file" field as the holder of token.
func (f *avatarRoutesFixture) upload(t *testing.T, token, filename string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := multipartBody(t, "file", filename, content)
	return f.send(http.MethodPost, "/api/user/avatar", token, body, contentType)
}

// assertStoredAvatar fails unless userID's avatar is a 256 x 256 PNG.
func assertStoredAvatar(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stored avatar: %v", err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" || cfg.Width != coreavatar.TargetSize || cfg.Height != coreavatar.TargetSize {
		t.Errorf("stored avatar = %s %dx%d (err %v), want png %dx%d", format, cfg.Width, cfg.Height, err, coreavatar.TargetSize, coreavatar.TargetSize)
	}
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if got := err == nil; got != want {
		t.Errorf("%s exists = %v, want %v", path, got, want)
	}
}

// TestAvatarRoutes_Upload_StoresSquarePNGAndAnswersEmptyOK pins POST
// /api/user/avatar for every accepted extension: 200 without a body and the
// image stored as a 256 x 256 PNG under the caller's ID. The extension decides,
// in any case, not the bytes: PNG bytes named .jpg are accepted.
func TestAvatarRoutes_Upload_StoresSquarePNGAndAnswersEmptyOK(t *testing.T) {
	f := newAvatarRouter(t, noSession, false)

	tests := []struct {
		name, filename string
		content        []byte
	}{
		{"png", "me.png", encodePNG(t)},
		{"jpg", "me.jpg", encodeJPEG(t)},
		{"jpeg", "me.jpeg", encodeJPEG(t)},
		{"gif", "me.gif", encodeGIF(t)},
		{"webp", "me.webp", tinyWebP(t)},
		{"upper-case extension", "ME.PNG", encodePNG(t)},
		{"PNG bytes named .jpg", "me.jpg", encodePNG(t)},
		{"path in the file name", "../../etc/me.png", encodePNG(t)},
		{"backslash path in the file name", `..\..\etc\me.png`, encodePNG(t)},
		{"unicode file name", "Bild-ü-日本.PNG", encodePNG(t)},
		{"only the extension as file name", ".png", encodePNG(t)},
		{"double extension, the last decides", "me.txt.png", encodePNG(t)},
		{"GIF bytes named .png", "me.png", encodeGIF(t)},
		{"very long file name", strings.Repeat("a", 4096) + ".png", encodePNG(t)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.upload(t, f.viewerToken, tt.filename, tt.content)

			test_utils.AssertResponse(t, rec, http.StatusOK, "")
			if ct := rec.Header().Get("Content-Type"); ct != "" {
				t.Errorf("Content-Type = %q, want none", ct)
			}
			assertStoredAvatar(t, f.stored(f.viewerID))
		})
	}
	assertExists(t, f.stored(f.editorID), false)
}

// TestAvatarRoutes_Upload_Rejections pins every 400 and 413 of POST
// /api/user/avatar with its exact body. A rejected upload leaves the stored
// avatar as it was.
func TestAvatarRoutes_Upload_Rejections(t *testing.T) {
	f := newAvatarRouter(t, noSession, false)
	test_utils.AssertResponse(t, f.upload(t, f.viewerToken, "before.png", encodePNG(t)), http.StatusOK, "")
	before, err := os.ReadFile(f.stored(f.viewerID))
	if err != nil {
		t.Fatalf("read stored avatar: %v", err)
	}

	invalidType := func(ext string) string {
		return `{"error":{"code":"avatar_invalid_type","message":"Invalid avatar file type","template":"invalid avatar file type %s (allowed: %s)","args":["` + ext + `",".gif, .jpeg, .jpg, .png, .webp"]}}`
	}
	const decodeFailed = `{"error":{"code":"avatar_decode_failed","message":"Failed to decode avatar image","template":"failed to decode avatar image"}}`
	// A JPEG header declaring 8000 x 5001 pixels, over MaxImagePixels.
	tooManyPixels := []byte{
		0xFF, 0xD8,
		0xFF, 0xC0, 0x00, 0x0B, 8, 0x13, 0x89, 0x1F, 0x40, 1, 1, 0x11, 0,
		0xFF, 0xDA, 0x00, 0x08, 1, 1, 0, 0, 0x3F, 0,
	}
	// The same header declaring a strip of 16385 x 1 pixels, under
	// MaxImagePixels but wider than MaxImageSide.
	tooWide := bytes.Clone(tooManyPixels)
	tooWide[7], tooWide[8], tooWide[9], tooWide[10] = 0x00, 0x01, 0x40, 0x01
	// The same header declaring exactly 4096 x 4096 pixels: within the limits,
	// so decoding the truncated data is what fails.
	atPixelLimit := bytes.Clone(tooManyPixels)
	atPixelLimit[7], atPixelLimit[8], atPixelLimit[9], atPixelLimit[10] = 0x10, 0x00, 0x10, 0x00
	// A GIF whose logical screen is 0 x 0 pixels.
	zeroSize := []byte("GIF89a\x00\x00\x00\x00\x00\x00\x00;")
	png := encodePNG(t)
	// twoFileParts builds a body with two "file" parts named first and second.
	twoFileParts := func(first, second string) (io.Reader, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		for _, name := range []string{first, second} {
			part, err := w.CreateFormFile("file", name)
			if err != nil {
				t.Fatalf("CreateFormFile: %v", err)
			}
			if _, err := part.Write(png); err != nil {
				t.Fatalf("Write: %v", err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		return &buf, w.FormDataContentType()
	}
	invalidDimensions := func(width, height string) string {
		return `{"error":{"code":"avatar_invalid_dimensions","message":"Avatar image dimensions too large","template":"avatar image is %sx%s pixels (allowed: up to %s pixels in total)","args":["` + width + `","` + height + `","16777216"]}}`
	}

	tests := []struct {
		name string
		// url is the request URL, /api/user/avatar if empty.
		url      string
		body     func() (io.Reader, string)
		wantCode int
		wantBody string
	}{
		{name: "text file", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.txt", png) },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".txt")},
		{name: "svg", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.svg", []byte("<svg/>")) },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".svg")},
		{name: "no extension", body: func() (io.Reader, string) { return multipartBody(t, "file", "me", png) },
			wantCode: http.StatusBadRequest, wantBody: invalidType("")},
		{name: "not an image", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.png", []byte("not an image")) },
			wantCode: http.StatusBadRequest, wantBody: decodeFailed},
		{name: "empty file", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.png", nil) },
			wantCode: http.StatusBadRequest, wantBody: decodeFailed},
		{name: "too many pixels", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.jpg", tooManyPixels) },
			wantCode: http.StatusBadRequest,
			wantBody: `{"error":{"code":"avatar_invalid_dimensions","message":"Avatar image dimensions too large","template":"avatar image is %sx%s pixels (allowed: up to %s pixels in total)","args":["8000","5001","16777216"]}}`},
		{name: "trailing dot", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.png.", png) },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".")},
		// The JSON encoder writes < and > as Unicode escapes; \x5c is their backslash.
		{name: "HTML in the extension", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.<b>", png) },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".\x5cu003cb\x5cu003e")},
		{name: "unicode extension", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.pngü", png) },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".pngü")},
		{name: "two file parts, the first decides", body: func() (io.Reader, string) { return twoFileParts("me.txt", "me.png") },
			wantCode: http.StatusBadRequest, wantBody: invalidType(".txt")},
		{name: "SVG named .png", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.png", []byte("<svg/>")) },
			wantCode: http.StatusBadRequest, wantBody: decodeFailed},
		{name: "wider than the side limit", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.jpg", tooWide) },
			wantCode: http.StatusBadRequest, wantBody: invalidDimensions("16385", "1")},
		{name: "exactly at the pixel limit, truncated", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.jpg", atPixelLimit) },
			wantCode: http.StatusBadRequest, wantBody: decodeFailed},
		{name: "zero-size image", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.gif", zeroSize) },
			wantCode: http.StatusBadRequest, wantBody: invalidDimensions("0", "0")},
		{name: "empty file name", body: func() (io.Reader, string) { return multipartBody(t, "file", "", png) },
			wantCode: http.StatusBadRequest, wantBody: missingFileBody},
		{name: "malformed query string", url: "/api/user/avatar?%zz", body: func() (io.Reader, string) { return multipartBody(t, "file", "me.png", png) },
			wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
		{name: "other field name", body: func() (io.Reader, string) { return multipartBody(t, "avatar", "me.png", png) },
			wantCode: http.StatusBadRequest, wantBody: missingFileBody},
		{name: "file over the size limit", body: func() (io.Reader, string) {
			return multipartBody(t, "file", "me.png", bytes.Repeat([]byte("a"), coreavatar.MaxUploadSize))
		}, wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
		{name: "JSON body", body: func() (io.Reader, string) { return strings.NewReader(`{"file":"x"}`), "application/json" },
			wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
		{name: "empty body", body: func() (io.Reader, string) { return strings.NewReader(""), "" },
			wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
		{name: "multipart without boundary", body: func() (io.Reader, string) { return strings.NewReader("x"), "multipart/form-data" },
			wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
		{name: "broken multipart body", body: func() (io.Reader, string) {
			return strings.NewReader("not multipart"), "multipart/form-data; boundary=x"
		},
			wantCode: http.StatusRequestEntityTooLarge, wantBody: fileTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := tt.url
			if url == "" {
				url = "/api/user/avatar"
			}
			body, contentType := tt.body()
			test_utils.AssertResponse(t, f.send(http.MethodPost, url, f.viewerToken, body, contentType), tt.wantCode, tt.wantBody)

			if after, err := os.ReadFile(f.stored(f.viewerID)); err != nil || !bytes.Equal(after, before) {
				t.Errorf("stored avatar changed (err %v)", err)
			}
		})
	}
}

// TestAvatarRoutes_Delete_AnswersEmptyOKAndIsIdempotent pins DELETE
// /api/user/avatar: 200 without a body, the caller's avatar removed and no
// one else's, and again 200 when there is none.
func TestAvatarRoutes_Delete_AnswersEmptyOKAndIsIdempotent(t *testing.T) {
	f := newAvatarRouter(t, noSession, false)
	test_utils.AssertResponse(t, f.upload(t, f.viewerToken, "me.png", encodePNG(t)), http.StatusOK, "")
	test_utils.AssertResponse(t, f.upload(t, f.editorToken, "me.png", encodePNG(t)), http.StatusOK, "")

	for _, name := range []string{"existing avatar", "no avatar"} {
		t.Run(name, func(t *testing.T) {
			rec := f.send(http.MethodDelete, "/api/user/avatar", f.viewerToken, nil, "")

			test_utils.AssertResponse(t, rec, http.StatusOK, "")
			if ct := rec.Header().Get("Content-Type"); ct != "" {
				t.Errorf("Content-Type = %q, want none", ct)
			}
			assertExists(t, f.stored(f.viewerID), false)
			assertExists(t, f.stored(f.editorID), true)
		})
	}
}

// TestAvatarRoutes_WriteGateEngaged_AnswersServiceUnavailable pins the 503 of
// both routes while a live restore blocks writes: the localized envelope of
// the write gate, before authentication.
func TestAvatarRoutes_WriteGateEngaged_AnswersServiceUnavailable(t *testing.T) {
	f := newAvatarRouter(t, noSession, false)
	f.gate.Engage()
	const writesDisabled = `{"error":{"code":"restore_writes_disabled","message":"A restore is in progress; writes are temporarily disabled","template":"a restore is in progress; writes are temporarily disabled"}}`

	for _, tt := range []struct{ name, method, token string }{
		{"upload", http.MethodPost, f.viewerToken},
		{"delete", http.MethodDelete, f.viewerToken},
		{"upload without a session", http.MethodPost, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body, contentType := multipartBody(t, "file", "me.png", encodePNG(t))
			test_utils.AssertResponse(t, f.send(tt.method, "/api/user/avatar", tt.token, body, contentType), http.StatusServiceUnavailable, writesDisabled)
		})
	}
	assertExists(t, f.stored(f.viewerID), false)
}

// TestAvatarRoutes_Access_EverySignedInCallerManagesOwnAvatar pins who reaches
// the handlers: every signed-in role, by cookie session with the CSRF token
// or by API key (no CSRF), and the public editor with authentication
// disabled. Public access does not open the routes. The guards answer with the
// flat {"error": string}, before the handler looks at the body. An allowed
// caller's upload lands under its own ID.
func TestAvatarRoutes_Access_EverySignedInCallerManagesOwnAvatar(t *testing.T) {
	const (
		missingToken  = `{"error":"Missing or invalid access token"}`
		invalidToken  = `{"error":"Invalid or expired token"}`
		missingCSRF   = `{"error":"CSRF token missing"}`
		invalidCSRF   = `{"error":"Invalid CSRF token"}`
		invalidKey    = `{"error":"Invalid or expired API key"}`
		unknownSecret = "lw_unknown_not-a-real-key"
	)
	type route struct {
		name, method string
		multipart    bool
		okCode       int
		okBody       string
		// stored is whether the caller has an avatar after the request, the
		// routes running in this order.
		stored bool
	}
	routes := []route{
		{"upload", http.MethodPost, true, http.StatusOK, "", true},
		// The gate answers first: a caller without the right never sees the 413.
		{"upload of a body that is not multipart", http.MethodPost, false, http.StatusRequestEntityTooLarge, fileTooLargeBody, true},
		{"delete", http.MethodDelete, false, http.StatusOK, "", false},
	}

	type caller struct {
		name          string
		opts          httpinternal.RouterOptions
		keyManagement bool
		// session is "viewer", "editor", "invalid" or "" (none).
		session string
		csrf    csrfMode
		// bearer is "viewer key", "unknown key" or "" (none).
		bearer string
		// userID is the ID the avatar is stored under, "" if not allowed.
		userID func(f *avatarRoutesFixture) string
		// wantCode and wantBody are the answer when the caller is not allowed.
		wantCode int
		wantBody string
	}
	viewer := func(f *avatarRoutesFixture) string { return f.viewerID }
	editor := func(f *avatarRoutesFixture) string { return f.editorID }
	// The ID InjectPublicEditor gives the caller with authentication disabled.
	publicEditor := func(*avatarRoutesFixture) string { return "public-editor" }
	callers := []caller{
		{name: "without a session", opts: noSession, wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "without a session and with public access", opts: publicRead, wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "with an invalid session", opts: noSession, session: "invalid", wantCode: http.StatusUnauthorized, wantBody: invalidToken},
		{name: "as viewer", opts: noSession, session: "viewer", userID: viewer},
		{name: "as editor", opts: noSession, session: "editor", userID: editor},
		{name: "as viewer without the CSRF token", opts: noSession, session: "viewer", csrf: csrfNone, wantCode: http.StatusForbidden, wantBody: missingCSRF},
		{name: "as viewer with a mismatching CSRF header", opts: noSession, session: "viewer", csrf: csrfMismatch, wantCode: http.StatusForbidden, wantBody: invalidCSRF},
		{name: "with a viewer API key", opts: noSession, keyManagement: true, bearer: "viewer key", userID: viewer},
		{name: "with an unknown API key", opts: noSession, keyManagement: true, bearer: "unknown key", wantCode: http.StatusUnauthorized, wantBody: invalidKey},
		{name: "with a key-shaped token and key management off", opts: noSession, bearer: "unknown key", wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "with authentication disabled", opts: authDisabled, userID: publicEditor},
		{name: "with authentication disabled, without the CSRF token", opts: authDisabled, csrf: csrfNone, wantCode: http.StatusForbidden, wantBody: missingCSRF},
	}
	for _, c := range callers {
		// One fixture per caller; its routes run in order, so the delete
		// removes the avatar the upload stored.
		f := newAvatarRouter(t, c.opts, c.keyManagement)
		token := map[string]string{"": "", "viewer": f.viewerToken, "editor": f.editorToken, "invalid": "not-a-token"}[c.session]
		secret := map[string]string{"": "", "unknown key": unknownSecret}[c.bearer]
		if c.bearer == "viewer key" {
			secret = f.createKey(t, f.viewerID, coreauth.RoleViewer)
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				var body io.Reader
				var contentType string
				switch {
				case r.multipart:
					body, contentType = multipartBody(t, "file", "me.png", encodePNG(t))
				case r.method == http.MethodPost:
					body, contentType = strings.NewReader(`{"file":"x"}`), "application/json"
				}

				var rec *httptest.ResponseRecorder
				if secret != "" {
					rec = f.sendBearer(r.method, "/api/user/avatar", secret, body, contentType)
				} else {
					rec = f.request(r.method, "/api/user/avatar", token, body, contentType, c.csrf)
				}

				if c.userID == nil {
					test_utils.AssertResponse(t, rec, c.wantCode, c.wantBody)
					if names := test_utils.DirEntryNames(t, filepath.Join(f.dir, "avatars")); len(names) != 0 {
						t.Errorf("avatars stored by a rejected caller: %v", names)
					}
					return
				}
				test_utils.AssertResponse(t, rec, r.okCode, r.okBody)
				assertExists(t, f.stored(c.userID(f)), r.stored)
			})
		}
	}
}

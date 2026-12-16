package branding

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	corebranding "github.com/perber/wiki/internal/branding"
	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/test_utils"
)

// Router options for the access modes the route tests use.
var (
	// authDisabled injects the public editor and switches the admin routes off.
	authDisabled = httpinternal.RouterOptions{AuthDisabled: true}
	// noSession has no session and public access off.
	noSession = httpinternal.RouterOptions{}
	// publicRead has no session and public access on.
	publicRead = httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(true)}
)

const csrfToken = "route-test-csrf-token"

// uploadLimit is the default maximum size of a logo and of a favicon.
const uploadLimit = 1 << 20

// brandingFixture is the real router over a fresh branding service and one
// session per role.
type brandingFixture struct {
	router      http.Handler
	assetsDir   string
	adminToken  string
	editorToken string
	viewerToken string
}

func newBrandingRouter(t *testing.T, opts httpinternal.RouterOptions) *brandingFixture {
	t.Helper()
	dir := t.TempDir()

	svc, err := corebranding.NewBrandingService(dir)
	if err != nil {
		t.Fatalf("NewBrandingService: %v", err)
	}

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

	f := &brandingFixture{assetsDir: svc.GetBrandingAssetsDir()}
	// Real sessions of the three roles: only the admin may write.
	f.adminToken = createUserAndLogin(t, userService, authService, "boss", coreauth.RoleAdmin, "route-test-password-1")
	f.editorToken = createUserAndLogin(t, userService, authService, "editor", coreauth.RoleEditor, "route-test-password-2")
	f.viewerToken = createUserAndLogin(t, userService, authService, "viewer", coreauth.RoleViewer, "route-test-password-3")

	log := slog.Default()
	routes := NewRoutes(RoutesConfig{
		GetBranding:     NewGetBrandingUseCase(svc),
		UpdateBranding:  NewUpdateBrandingUseCase(svc),
		UploadLogo:      NewUploadLogoUseCase(svc),
		DeleteLogo:      NewDeleteLogoUseCase(svc),
		UploadFavicon:   NewUploadFaviconUseCase(svc),
		DeleteFavicon:   NewDeleteFaviconUseCase(svc),
		BrandingService: svc,
		AuthService:     authService,
		Log:             log,
	})
	opts.DisableRequestLog = true
	// httptest requests are plain HTTP; without this the cookies are never
	// read and every 401 below would mean "HTTPS required", not "no session".
	opts.AllowInsecure = true
	f.router = httpinternal.NewRouter([]httpinternal.RouteRegistrar{routes}, httpinternal.FrontendConfig{}, opts)
	return f
}

func createUserAndLogin(t *testing.T, users *coreauth.UserService, auth *coreauth.AuthService, name, role, password string) string {
	t.Helper()
	if _, err := users.CreateUser(name, name+"@example.com", password, role); err != nil {
		t.Fatalf("CreateUser %q: %v", name, err)
	}
	token, err := auth.Login(name, password, "")
	if err != nil {
		t.Fatalf("Login %q: %v", name, err)
	}
	return token.Token
}

// request builds a request with the access token as session cookie unless it
// is empty, and the CSRF token as cookie and header when withCSRF is set.
func (f *brandingFixture) request(method, url, token string, body io.Reader, contentType string, withCSRF bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "leafwiki_at", Value: token})
	}
	if withCSRF {
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", csrfToken)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// send sends a request as the holder of token (none if empty). Writes carry
// the CSRF token as the browser does: the same value as cookie and header.
func (f *brandingFixture) send(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, method != http.MethodGet)
}

// sendWithoutCSRF is send without the CSRF cookie and header.
func (f *brandingFixture) sendWithoutCSRF(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, false)
}

// get sends GET /api/branding without a session.
func (f *brandingFixture) get() *httptest.ResponseRecorder {
	return f.send(http.MethodGet, "/api/branding", "", nil, "")
}

// update sends PUT /api/branding as the admin.
func (f *brandingFixture) update(body string) *httptest.ResponseRecorder {
	return f.send(http.MethodPut, "/api/branding", f.adminToken, strings.NewReader(body), "application/json")
}

// upload sends a multipart upload of one file as the admin.
func (f *brandingFixture) upload(url, field, filename, content string) *httptest.ResponseRecorder {
	body, contentType := multipartFile(field, filename, content)
	return f.send(http.MethodPost, url, f.adminToken, body, contentType)
}

// remove sends a DELETE as the admin.
func (f *brandingFixture) remove(url string) *httptest.ResponseRecorder {
	return f.send(http.MethodDelete, url, f.adminToken, nil, "")
}

// assertConfig fails unless GET /api/branding answers 200 with the config.
func (f *brandingFixture) assertConfig(t *testing.T, want string) {
	t.Helper()
	test_utils.AssertResponse(t, f.get(), http.StatusOK, want)
}

// assertAssetsDir fails unless the branding assets directory holds exactly the files.
func (f *brandingFixture) assertAssetsDir(t *testing.T, want ...string) {
	t.Helper()
	got := test_utils.DirEntryNames(t, f.assetsDir)
	if len(got) != len(want) {
		t.Errorf("assets dir holds %v, want %v", got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("assets dir holds %v, want %v", got, want)
			return
		}
	}
}

// multipartFile builds a multipart body with one file part and returns it with
// its Content-Type.
func multipartFile(field, filename, content string) (io.Reader, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		panic(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return &buf, w.FormDataContentType()
}

func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// defaultConstraints is the brandingConstraints object of every config body.
const defaultConstraints = `{"logoExts":[".jpeg",".jpg",".png",".webp"],"faviconExts":[".gif",".ico",".png",".webp"],"maxLogoSize":1048576,"maxFaviconSize":1048576,"maxSiteNameLength":100,"maxNotFoundContactLength":200}`

// configBody is the exact JSON of the branding config as every route sends it.
func configBody(siteName, notFoundContact, logoFile, faviconFile string) string {
	return fmt.Sprintf(`{"siteName":%s,"logoFile":%s,"faviconFile":%s,"notFoundContact":%s,"brandingConstraints":%s}`,
		jsonString(siteName), jsonString(logoFile), jsonString(faviconFile), jsonString(notFoundContact), defaultConstraints)
}

// defaultConfig is the config of a wiki that was never branded.
var defaultConfig = configBody("LeafWiki", "", "", "")

// uploadedBody is the 200 of an upload: the stored file name and the config.
func uploadedBody(path, config string) string {
	return `{"branding":` + config + `,"path":` + jsonString(path) + "}"
}

// deletedBody is the 200 of a delete: the config.
func deletedBody(config string) string { return `{"branding":` + config + "}" }

// payload is the PUT /api/branding body with both fields.
func payload(siteName, notFoundContact string) string {
	b, err := json.Marshal(map[string]string{"siteName": siteName, "notFoundContact": notFoundContact})
	if err != nil {
		panic(err)
	}
	return string(b)
}

const (
	invalidPayloadBody = `{"error":{"code":"branding_invalid_payload","message":"Invalid payload","template":"invalid payload"}}`
	adminOnly          = `{"error":"Admin privileges required"}`
	missingToken       = `{"error":"Missing or invalid access token"}`
	missingCSRF        = `{"error":"CSRF token missing"}`
	authDisabledBody   = `{"error":"Admin operations are not available when authentication is disabled"}`
)

// fieldError is one entry of the validation_error body.
type fieldError struct{ field, message string }

// validationBody is the 400 of a rejected PUT /api/branding.
func validationBody(errs ...fieldError) string {
	parts := make([]string, len(errs))
	for i, e := range errs {
		parts[i] = `{"field":` + jsonString(e.field) + `,"message":` + jsonString(e.message) + "}"
	}
	return `{"error":"validation_error","fields":[` + strings.Join(parts, ",") + "]}"
}

// brandingAsset describes the logo and the favicon routes, which differ only
// in names, so one table drives the tests of both.
type brandingAsset struct {
	name string
	url  string
	// filename is an allowed upload, other a second one of another type, upper
	// the first in upper case; stored and otherStored are the names they get.
	filename, stored, other, otherStored, upper string
	// invalidName is a file name of a type that is not allowed, invalidBody the 400 for it.
	invalidName, invalidBody  string
	missingBody, tooLargeBody string
	// config is the config with the asset set to file ("" for none).
	config func(file string) string
}

var brandingAssets = []brandingAsset{
	{
		name: "logo", url: "/api/branding/logo",
		filename: "logo.png", stored: "logo.png", other: "logo.webp", otherStored: "logo.webp", upper: "LOGO.PNG",
		invalidName:  "logo.gif",
		invalidBody:  `{"error":{"code":"branding_logo_invalid_type","message":"Invalid logo file type","template":"invalid logo file type %s (allowed: %s)","args":[".gif",".jpeg,.jpg,.png,.webp"]}}`,
		missingBody:  `{"error":{"code":"branding_logo_missing","message":"Missing file","template":"missing file"}}`,
		tooLargeBody: `{"error":{"code":"branding_logo_too_large","message":"File too large","template":"file too large"}}`,
		config:       func(file string) string { return configBody("LeafWiki", "", file, "") },
	},
	{
		name: "favicon", url: "/api/branding/favicon",
		filename: "favicon.ico", stored: "favicon.ico", other: "favicon.gif", otherStored: "favicon.gif", upper: "FAVICON.ICO",
		invalidName:  "favicon.svg",
		invalidBody:  `{"error":{"code":"branding_favicon_invalid_type","message":"Invalid favicon file type","template":"invalid favicon file type %s (allowed: %s)","args":[".svg",".gif,.ico,.png,.webp"]}}`,
		missingBody:  `{"error":{"code":"branding_favicon_missing","message":"Missing file","template":"missing file"}}`,
		tooLargeBody: `{"error":{"code":"branding_favicon_too_large","message":"File too large","template":"file too large"}}`,
		config:       func(file string) string { return configBody("LeafWiki", "", "", file) },
	},
}

// TestBrandingRoutes_Get pins GET /api/branding: the default config, readable
// without a session although public access is off.
func TestBrandingRoutes_Get(t *testing.T) {
	f := newBrandingRouter(t, noSession)

	test_utils.AssertResponse(t, f.get(), http.StatusOK, defaultConfig)
}

// TestBrandingRoutes_Update pins PUT /api/branding: both fields are trimmed and
// stored, and any other key of the body is ignored.
func TestBrandingRoutes_Update(t *testing.T) {
	f := newBrandingRouter(t, noSession)

	want := configBody("My Wiki", "ops@example.org", "", "")
	test_utils.AssertResponse(t, f.update(`{"siteName":"  My Wiki  ","notFoundContact":"  ops@example.org  "}`), http.StatusOK, want)
	f.assertConfig(t, want)

	t.Run("unknown keys", func(t *testing.T) {
		body := `{"siteName":"Other","notFoundContact":"c","logoFile":"evil.png","faviconFile":"evil.ico","brandingConstraints":{"maxLogoSize":1,"logoExts":[".exe"]}}`
		want := configBody("Other", "c", "", "")
		test_utils.AssertResponse(t, f.update(body), http.StatusOK, want)
		f.assertConfig(t, want)
	})
}

// TestBrandingRoutes_Update_ClearsOmittedContact pins that the contact is not
// kept when the body leaves it out, sets it to null or to blank: a PUT replaces
// both fields.
func TestBrandingRoutes_Update_ClearsOmittedContact(t *testing.T) {
	f := newBrandingRouter(t, noSession)

	tests := []struct{ name, body string }{
		{"omitted", `{"siteName":"x"}`},
		{"null", `{"siteName":"x","notFoundContact":null}`},
		{"empty", `{"siteName":"x","notFoundContact":""}`},
		{"blank", `{"siteName":"x","notFoundContact":"   "}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.update(payload("x", "ops@example.org")), http.StatusOK, configBody("x", "ops@example.org", "", ""))

			test_utils.AssertResponse(t, f.update(tt.body), http.StatusOK, configBody("x", "", "", ""))
			f.assertConfig(t, configBody("x", "", "", ""))
		})
	}
}

// TestBrandingRoutes_Update_InvalidPayload pins the 400 for a body that is not
// a JSON object.
func TestBrandingRoutes_Update_InvalidPayload(t *testing.T) {
	f := newBrandingRouter(t, noSession)

	for _, body := range []string{"not json", "", "[]"} {
		t.Run(body, func(t *testing.T) {
			test_utils.AssertResponse(t, f.update(body), http.StatusBadRequest, invalidPayloadBody)
		})
	}
	f.assertConfig(t, defaultConfig)
}

// TestBrandingRoutes_Update_Validation pins the 400 validation_error body of
// every rule of the use case, the limits that are counted in bytes, and the
// values just inside them. A rejected PUT changes nothing.
func TestBrandingRoutes_Update_Validation(t *testing.T) {
	const (
		siteEmpty   = "Site name must not be empty"
		siteLong    = "Site name must not exceed 100 characters"
		siteControl = "Site name contains invalid control characters"
		contactLong = "Contact must not exceed 200 characters"
		contactLine = "Contact must be a single line"
		contactCtrl = "Contact contains invalid control characters"
	)
	site := func(msg string) []fieldError { return []fieldError{{"siteName", msg}} }
	contact := func(msg string) []fieldError { return []fieldError{{"notFoundContact", msg}} }

	f := newBrandingRouter(t, noSession)

	rejected := []struct {
		name, body string
		want       []fieldError
	}{
		{"empty site name", payload("", ""), site(siteEmpty)},
		{"blank site name", payload("   ", ""), site(siteEmpty)},
		{"empty object", `{}`, site(siteEmpty)},
		// null decodes to the zero struct, so it is no invalid payload.
		{"null body", "null", site(siteEmpty)},
		{"site name of 101 bytes", payload(strings.Repeat("a", 101), ""), site(siteLong)},
		// The limit counts bytes: 51 two-byte characters are 102.
		{"site name of 51 two-byte characters", payload(strings.Repeat("ä", 51), ""), site(siteLong)},
		{"site name with a control character", payload("a\x07b", ""), site(siteControl)},
		{"contact of 201 bytes", payload("Wiki", strings.Repeat("a", 201)), contact(contactLong)},
		{"contact of 101 two-byte characters", payload("Wiki", strings.Repeat("ä", 101)), contact(contactLong)},
		{"contact with a newline", payload("Wiki", "a\nb"), contact(contactLine)},
		{"contact with a carriage return", payload("Wiki", "a\rb"), contact(contactLine)},
		{"contact with a control character", payload("Wiki", "a\x07b"), contact(contactCtrl)},
		{"both invalid", payload("", strings.Repeat("a", 201)), []fieldError{{"siteName", siteEmpty}, {"notFoundContact", contactLong}}},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.update(tt.body), http.StatusBadRequest, validationBody(tt.want...))
			f.assertConfig(t, defaultConfig)
		})
	}

	accepted := []struct{ name, siteName, contact string }{
		{"site name of 100 bytes", strings.Repeat("a", 100), ""},
		{"site name with a tab", "a\tb", ""},
		{"site name with a newline", "a\nb", ""},
		{"contact of 200 bytes", "Wiki", strings.Repeat("a", 200)},
		{"contact with a tab", "Wiki", "a\tb"},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			want := configBody(tt.siteName, tt.contact, "", "")
			test_utils.AssertResponse(t, f.update(payload(tt.siteName, tt.contact)), http.StatusOK, want)
			f.assertConfig(t, want)
		})
	}
}

// TestBrandingRoutes_Upload pins POST /api/branding/{logo,favicon}: the 200
// with the stored name and the config, and the file on disk.
func TestBrandingRoutes_Upload(t *testing.T) {
	for _, a := range brandingAssets {
		t.Run(a.name, func(t *testing.T) {
			f := newBrandingRouter(t, noSession)

			test_utils.AssertResponse(t, f.upload(a.url, "file", a.filename, "content"), http.StatusOK, uploadedBody(a.stored, a.config(a.stored)))

			f.assertConfig(t, a.config(a.stored))
			got, err := os.ReadFile(filepath.Join(f.assetsDir, a.stored))
			if err != nil || string(got) != "content" {
				t.Errorf("%s on disk = %q (err %v), want content", a.stored, got, err)
			}
		})
	}
}

// TestBrandingRoutes_Upload_Rejections pins the 4xx bodies of the upload
// handler and the use case. A rejected upload leaves no file behind.
func TestBrandingRoutes_Upload_Rejections(t *testing.T) {
	for _, a := range brandingAssets {
		t.Run(a.name, func(t *testing.T) {
			f := newBrandingRouter(t, noSession)

			tests := []struct {
				name, field, filename string
				size                  int
				wantCode              int
				wantBody              string
			}{
				{"type not allowed", "file", a.invalidName, 1, http.StatusBadRequest, a.invalidBody},
				{"other field name", "image", a.filename, 1, http.StatusBadRequest, a.missingBody},
				{"part of the limit plus a byte", "file", a.filename, uploadLimit + 1, http.StatusRequestEntityTooLarge, a.tooLargeBody},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					rec := f.upload(a.url, tt.field, tt.filename, strings.Repeat("a", tt.size))

					test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
					f.assertAssetsDir(t)
					f.assertConfig(t, defaultConfig)
				})
			}
		})
	}
}

// TestBrandingRoutes_Upload_NotMultipart pins that a body that is not valid
// multipart/form-data is answered like an oversize file: the handler maps
// every parse error, not only a body over the limit, to 413.
func TestBrandingRoutes_Upload_NotMultipart(t *testing.T) {
	tests := []struct {
		name, body, contentType string
	}{
		{"JSON body", `{"file":"x"}`, "application/json"},
		{"empty body", "", ""},
		{"multipart without boundary", "x", "multipart/form-data"},
		{"broken multipart body", "not multipart", "multipart/form-data; boundary=x"},
	}
	for _, a := range brandingAssets {
		f := newBrandingRouter(t, noSession)
		for _, tt := range tests {
			t.Run(a.name+" "+tt.name, func(t *testing.T) {
				rec := f.send(http.MethodPost, a.url, f.adminToken, strings.NewReader(tt.body), tt.contentType)

				test_utils.AssertResponse(t, rec, http.StatusRequestEntityTooLarge, a.tooLargeBody)
				f.assertAssetsDir(t)
				f.assertConfig(t, defaultConfig)
			})
		}
	}
}

// TestBrandingRoutes_Upload_BodyAtTheLimit pins that the limit counts the
// whole request body, multipart framing included: a body of exactly the limit
// is stored in full (so the core gets a size limit no smaller than the file),
// and one byte more is a 413.
func TestBrandingRoutes_Upload_BodyAtTheLimit(t *testing.T) {
	// framing is the body size of an upload of an empty file named filename.
	framing := func(filename string) int {
		body, _ := multipartFile("file", filename, "")
		return body.(*bytes.Buffer).Len()
	}

	for _, a := range brandingAssets {
		t.Run(a.name, func(t *testing.T) {
			f := newBrandingRouter(t, noSession)

			tests := []struct {
				name         string
				fileSize     int
				wantBodySize int
				wantCode     int
				wantBody     string
			}{
				{"body at the limit", uploadLimit - framing(a.filename), uploadLimit, http.StatusOK, uploadedBody(a.stored, a.config(a.stored))},
				{"body one byte over the limit", uploadLimit - framing(a.filename) + 1, uploadLimit + 1, http.StatusRequestEntityTooLarge, a.tooLargeBody},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					content := strings.Repeat("a", tt.fileSize)
					body, contentType := multipartFile("file", a.filename, content)
					if got := body.(*bytes.Buffer).Len(); got != tt.wantBodySize {
						t.Fatalf("body size = %d, want %d", got, tt.wantBodySize)
					}

					rec := f.send(http.MethodPost, a.url, f.adminToken, body, contentType)

					test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
					if tt.wantCode != http.StatusOK {
						return
					}
					if got, err := os.ReadFile(filepath.Join(f.assetsDir, a.stored)); err != nil || string(got) != content {
						t.Errorf("%s on disk: %d bytes (err %v), want the %d bytes sent", a.stored, len(got), err, len(content))
					}
				})
			}
		})
	}
}

// TestBrandingRoutes_Upload_Replaces pins that a second upload replaces the
// first, also when its type differs, and that the stored name is lower case.
func TestBrandingRoutes_Upload_Replaces(t *testing.T) {
	for _, a := range brandingAssets {
		t.Run(a.name, func(t *testing.T) {
			f := newBrandingRouter(t, noSession)

			test_utils.AssertResponse(t, f.upload(a.url, "file", a.filename, "first"), http.StatusOK, uploadedBody(a.stored, a.config(a.stored)))
			test_utils.AssertResponse(t, f.upload(a.url, "file", a.other, "second"), http.StatusOK, uploadedBody(a.otherStored, a.config(a.otherStored)))
			f.assertAssetsDir(t, a.otherStored)
			f.assertConfig(t, a.config(a.otherStored))

			test_utils.AssertResponse(t, f.upload(a.url, "file", a.upper, "third"), http.StatusOK, uploadedBody(a.stored, a.config(a.stored)))
			f.assertAssetsDir(t, a.stored)
		})
	}
}

// TestBrandingRoutes_Delete pins DELETE /api/branding/{logo,favicon}: the file
// and the config entry are gone, and deleting without a file is a 200 that
// changes nothing.
func TestBrandingRoutes_Delete(t *testing.T) {
	for _, a := range brandingAssets {
		t.Run(a.name, func(t *testing.T) {
			f := newBrandingRouter(t, noSession)

			test_utils.AssertResponse(t, f.remove(a.url), http.StatusOK, deletedBody(defaultConfig))

			test_utils.AssertResponse(t, f.upload(a.url, "file", a.filename, "content"), http.StatusOK, uploadedBody(a.stored, a.config(a.stored)))
			test_utils.AssertResponse(t, f.remove(a.url), http.StatusOK, deletedBody(a.config("")))
			f.assertAssetsDir(t)
			f.assertConfig(t, defaultConfig)
		})
	}
}

// TestBrandingRoutes_Access pins the gate of the six routes: the read is
// public, the five writes need an admin with a valid CSRF token, and with
// authentication disabled nobody is one. 401, 403 and CSRF bodies are the
// middleware's flat {"error": string}, not the localized envelope.
func TestBrandingRoutes_Access(t *testing.T) {
	// The routes run in this order on one fixture per caller, so the bodies
	// of an allowed caller follow the state the earlier ones left.
	const siteName = "Renamed"
	type route struct {
		name string
		// call sends the request of the route through send.
		call func(f *brandingFixture, token string, send func(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder) *httptest.ResponseRecorder
		// write is false for the public read.
		write bool
		// okCode and okBody are the answer of an allowed caller.
		okCode int
		okBody string
	}
	type sender = func(string, string, string, io.Reader, string) *httptest.ResponseRecorder
	upload := func(url, filename string) func(*brandingFixture, string, sender) *httptest.ResponseRecorder {
		return func(f *brandingFixture, token string, send sender) *httptest.ResponseRecorder {
			body, contentType := multipartFile("file", filename, "content")
			return send(http.MethodPost, url, token, body, contentType)
		}
	}
	del := func(url string) func(*brandingFixture, string, sender) *httptest.ResponseRecorder {
		return func(f *brandingFixture, token string, send sender) *httptest.ResponseRecorder {
			return send(http.MethodDelete, url, token, nil, "")
		}
	}
	logoSet := configBody(siteName, "", "logo.png", "")
	bothSet := configBody(siteName, "", "logo.png", "favicon.ico")
	routes := []route{
		{"get", func(f *brandingFixture, token string, send sender) *httptest.ResponseRecorder {
			return send(http.MethodGet, "/api/branding", token, nil, "")
		}, false, http.StatusOK, defaultConfig},
		{"update", func(f *brandingFixture, token string, send sender) *httptest.ResponseRecorder {
			return send(http.MethodPut, "/api/branding", token, strings.NewReader(payload(siteName, "")), "application/json")
		}, true, http.StatusOK, configBody(siteName, "", "", "")},
		{"upload logo", upload("/api/branding/logo", "logo.png"), true, http.StatusOK, uploadedBody("logo.png", logoSet)},
		{"upload favicon", upload("/api/branding/favicon", "favicon.ico"), true, http.StatusOK, uploadedBody("favicon.ico", bothSet)},
		// A body the upload handler rejects: the gate answers first, so a
		// caller without the right gets 401 or 403, never the handler's 413.
		{"upload of a body that is not multipart", func(f *brandingFixture, token string, send sender) *httptest.ResponseRecorder {
			return send(http.MethodPost, "/api/branding/logo", token, strings.NewReader(`{"file":"x"}`), "application/json")
		}, true, http.StatusRequestEntityTooLarge, brandingAssets[0].tooLargeBody},
		{"delete logo", del("/api/branding/logo"), true, http.StatusOK, deletedBody(configBody(siteName, "", "", "favicon.ico"))},
		{"delete favicon", del("/api/branding/favicon"), true, http.StatusOK, deletedBody(configBody(siteName, "", "", ""))},
	}

	type caller struct {
		name    string
		opts    httpinternal.RouterOptions
		session string // "", "admin", "editor" or "viewer"
		noCSRF  bool
		// denyCode and denyBody are the answer to every write; zero means the caller may write.
		denyCode int
		denyBody string
	}
	callers := []caller{
		{"without a session", noSession, "", false, http.StatusUnauthorized, missingToken},
		{"without a session and with public access", publicRead, "", false, http.StatusUnauthorized, missingToken},
		{"as viewer", noSession, "viewer", false, http.StatusForbidden, adminOnly},
		{"as editor", noSession, "editor", false, http.StatusForbidden, adminOnly},
		{"as admin without the CSRF token", noSession, "admin", true, http.StatusForbidden, missingCSRF},
		{"as admin", noSession, "admin", false, 0, ""},
		{"with authentication disabled", authDisabled, "", false, http.StatusForbidden, authDisabledBody},
	}
	for _, c := range callers {
		f := newBrandingRouter(t, c.opts)
		token := map[string]string{"": "", "admin": f.adminToken, "editor": f.editorToken, "viewer": f.viewerToken}[c.session]
		send := f.send
		if c.noCSRF {
			send = f.sendWithoutCSRF
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				wantCode, wantBody := r.okCode, r.okBody
				if r.write && c.denyCode != 0 {
					wantCode, wantBody = c.denyCode, c.denyBody
				}
				test_utils.AssertResponse(t, r.call(f, token, send), wantCode, wantBody)
			})
		}
	}
}

func newTestRoutes(t *testing.T) (*Routes, *corebranding.BrandingConfigResponse) {
	t.Helper()

	svc, err := corebranding.NewBrandingService(t.TempDir())
	if err != nil {
		t.Fatalf("NewBrandingService() error: %v", err)
	}

	cfg, err := svc.GetBranding()
	if err != nil {
		t.Fatalf("GetBranding() error: %v", err)
	}

	return &Routes{
		brandingService: svc,
		log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, cfg
}

func TestResolveBrandingAssetPath_RejectsAbsolutePath(t *testing.T) {
	routes, cfg := newTestRoutes(t)

	absolutePath := filepath.Join(t.TempDir(), "logo.png")
	_, status := routes.resolveBrandingAssetPath(absolutePath, cfg)
	if status != http.StatusForbidden {
		t.Fatalf("expected forbidden for absolute path, got %d", status)
	}
}

func TestResolveBrandingAssetPath_RejectsWindowsVolumePath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("filepath volume paths are only recognized on Windows")
	}

	routes, cfg := newTestRoutes(t)

	_, status := routes.resolveBrandingAssetPath("C:logo.png", cfg)
	if status != http.StatusForbidden {
		t.Fatalf("expected forbidden for Windows volume path, got %d", status)
	}
}

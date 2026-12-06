package http_test

import (
	"archive/zip"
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
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/assets"
	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/revision"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	httpmetrics "github.com/perber/wiki/internal/http/metrics"
	"github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/pagedisplay"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/test_utils"
	"github.com/perber/wiki/internal/wiki"
	wikiinstancesettings "github.com/perber/wiki/internal/wiki/instancesettings"
)

func pageNodeKind() *tree.NodeKind {
	kind := tree.NodeKindPage
	return &kind
}

func createWikiTestInstance(t *testing.T) *wiki.Wiki {
	return createWikiTestInstanceWithRevisionFlag(t, true)
}

func createWikiTestInstanceWithRevisionFlag(t *testing.T, enableRevision bool) *wiki.Wiki {
	w, err := wiki.NewWiki(&wiki.WikiOptions{
		StorageDir:          t.TempDir(),
		AdminPassword:       "adminpassword",
		JWTSecret:           "secretkey",
		AccessTokenTimeout:  15 * time.Minute,
		RefreshTokenTimeout: 7 * 24 * time.Hour,
		EnableRevision:      enableRevision,
	})
	if err != nil {
		t.Fatalf("Failed to create wiki instance: %v", err)
	}
	return w
}

// testRouterOptions returns the RouterOptions shared by most router tests.
func testRouterOptions() httpinternal.RouterOptions {
	return httpinternal.RouterOptions{
		PublicAccess:            publicaccess.NewEnvManaged(false),
		AllowInsecure:           true,
		AccessTokenTimeout:      15 * time.Minute,
		RefreshTokenTimeout:     7 * 24 * time.Hour,
		MaxAssetUploadSizeBytes: assets.DefaultMaxUploadSizeBytes,
	}
}

// newTestRouter builds a router from testRouterOptions; override, when
// non-nil, adjusts only the options the scenario is about.
func newTestRouter(w *wiki.Wiki, override func(*httpinternal.RouterOptions)) *httpinternal.Router {
	opts := testRouterOptions()
	if override != nil {
		override(&opts)
	}
	return httpinternal.NewRouter(w.Registrars(), w.FrontendConfig(), opts)
}

func createRouterTestInstance(w *wiki.Wiki, t *testing.T) *httpinternal.Router {
	return newTestRouter(w, nil)
}

func createRouterTestInstanceWithMetricsEnabled(w *wiki.Wiki, t *testing.T) *httpinternal.Router {
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.Metrics = httpmetrics.NewHTTPMetrics("test")
	})
}

func createRouterTestInstanceWithRevision(w *wiki.Wiki, t *testing.T) *httpinternal.Router {
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.EnableRevision = true
	})
}

func createRouterTestInstanceWithMaxAssetUploadSize(w *wiki.Wiki, t *testing.T, maxAssetUploadSizeBytes int64) *httpinternal.Router {
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.MaxAssetUploadSizeBytes = maxAssetUploadSizeBytes
	})
}

func createRouterTestInstanceWithAllowInsecure(w *wiki.Wiki, allowInsecure bool, t *testing.T) *httpinternal.Router {
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.AllowInsecure = allowInsecure
	})
}

func authenticatedRequest(t *testing.T, router http.Handler, method, url string, body *strings.Reader) *httptest.ResponseRecorder {
	if body == nil {
		body = strings.NewReader("")
	}
	return loginSession(t, router, "admin", "adminpassword").send(router, method, url, body)
}

func authenticatedRequestAs(t *testing.T, router http.Handler, username, password, method, url string, body *strings.Reader) *httptest.ResponseRecorder {
	var reqBody io.Reader
	if body != nil {
		reqBody = body
	}
	return loginSession(t, router, username, password).send(router, method, url, reqBody)
}

type apiPage struct {
	ID         string                 `json:"id"`
	Title      string                 `json:"title"`
	Slug       string                 `json:"slug"`
	Content    string                 `json:"content"`
	Path       string                 `json:"path"`
	Version    string                 `json:"version"`
	Kind       tree.NodeKind          `json:"kind"`
	Children   []*apiPage             `json:"children"`
	Tags       []string               `json:"tags"`
	Properties map[string]interface{} `json:"properties"`
}

type apiPermalinkTarget struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Path string `json:"path"`
}

func createPageViaAPI(t *testing.T, router http.Handler, title, slug string, parentID *string, kind *tree.NodeKind) *apiPage {
	t.Helper()

	payload := map[string]any{
		"title": title,
		"slug":  slug,
	}
	if parentID != nil {
		payload["parentId"] = *parentID
	}
	if kind != nil {
		payload["kind"] = string(*kind)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("Marshal(create page payload) failed: %v", err)
	}

	rec := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(string(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created, got %d - %s", rec.Code, rec.Body.String())
	}

	var page apiPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("Unmarshal(create page response) failed: %v", err)
	}

	return &page
}

func getPageByPathViaAPI(t *testing.T, router http.Handler, path string) *apiPage {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path?path="+path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var page apiPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("Unmarshal(get page by path response) failed: %v", err)
	}

	return &page
}

func getPermalinkTargetViaAPI(t *testing.T, router http.Handler, id string) *apiPermalinkTarget {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/permalink/"+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var target apiPermalinkTarget
	if err := json.Unmarshal(rec.Body.Bytes(), &target); err != nil {
		t.Fatalf("Unmarshal(get permalink target response) failed: %v", err)
	}

	return &target
}

func getTreeViaAPI(t *testing.T, router http.Handler) *apiPage {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/tree", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var node apiPage
	if err := json.Unmarshal(rec.Body.Bytes(), &node); err != nil {
		t.Fatalf("Unmarshal(tree response) failed: %v", err)
	}

	return &node
}

func deletePageViaAPI(t *testing.T, router http.Handler, pageID string, version string, recursive bool) {
	t.Helper()

	url := "/api/pages/" + pageID + "?version=" + version
	if recursive {
		url += "&recursive=true"
	}

	rec := authenticatedRequest(t, router, http.MethodDelete, url, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}
}

func listAssetsViaAPI(t *testing.T, router http.Handler, pageID string) []string {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+pageID+"/assets", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Unmarshal(list assets response) failed: %v", err)
	}

	return resp.Files
}

func uploadAssetViaAPI(t *testing.T, router http.Handler, pageID, filename, content string) string {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("Write(asset payload) failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on login, got %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}
	if csrfToken == "" {
		t.Fatal("Expected CSRF token after login, got none")
	}

	uploadReq := httptest.NewRequest(http.MethodPost, "/api/pages/"+pageID+"/assets", body)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	uploadReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		uploadReq.AddCookie(cookie)
	}

	uploadRec := httptest.NewRecorder()
	router.ServeHTTP(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created on upload, got %d - %s", uploadRec.Code, uploadRec.Body.String())
	}

	var uploadResp map[string]string
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("Unmarshal(upload asset response) failed: %v", err)
	}

	return uploadResp["file"]
}

func getLatestRevisionViaAPI(t *testing.T, router http.Handler, pageID string) map[string]any {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+pageID+"/revisions/latest", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var rev map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rev); err != nil {
		t.Fatalf("Unmarshal(latest revision response) failed: %v", err)
	}
	return rev
}

func getAdminUserIDViaAPI(t *testing.T, router http.Handler) string {
	t.Helper()

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/users", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var users []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &users); err != nil {
		t.Fatalf("Unmarshal(users response) failed: %v", err)
	}
	for _, user := range users {
		if role, _ := user["role"].(string); role == "admin" {
			if id, _ := user["id"].(string); id != "" {
				return id
			}
		}
	}
	t.Fatal("admin user not found")
	return ""
}

func writePageMarkdownForTest(t *testing.T, w *wiki.Wiki, page *apiPage, raw string) {
	t.Helper()

	pagePath := filepath.Join(w.GetStorageDir(), "root", filepath.FromSlash(page.Path)+".md")
	if err := os.WriteFile(pagePath, []byte(raw), 0o644); err != nil {
		t.Fatalf("WriteFile(page markdown) failed: %v", err)
	}
}

// loginAdminAndGetCSRF logs in as the seeded test admin and returns the CSRF
// token plus session cookies needed for a subsequent authenticated request —
// shared by every branding-upload test below so each one only has to build
// the multipart request it actually cares about.
func loginAdminAndGetCSRF(t *testing.T, router http.Handler) (csrfToken string, cookies []*http.Cookie) {
	t.Helper()
	sess := loginSession(t, router, "admin", "adminpassword")
	return sess.csrf, sess.cookies
}

func uploadBrandingLogoViaAPI(t *testing.T, router http.Handler, filename string, content []byte) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("Write(logo payload) failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)

	req := httptest.NewRequest(http.MethodPost, "/api/branding/logo", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}
}

func uploadBrandingFaviconViaAPI(t *testing.T, router http.Handler, filename string, content []byte) {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("Write(favicon payload) failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)

	req := httptest.NewRequest(http.MethodPost, "/api/branding/favicon", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}
}

// The four tests below pin the pre-existing status code / error body
// contract for branding logo/favicon upload's too-large and missing-file
// cases (413/"branding_*_too_large", 400/"branding_*_missing"). They exist
// specifically as a regression guard around internal/wiki/branding/routes.go
// having been refactored onto the shared httpinternal.ParseUploadedFile
// helper (see internal/http/upload.go) — before that refactor, nothing
// exercised this error path at the HTTP layer at all, so a behavior change
// here (wrong status, wrong code, or the check silently stopping working)
// would have gone unnoticed.

func TestBrandingUploadLogo_TooLarge_Returns413(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	cfg, err := w.BrandingService().GetBranding()
	if err != nil {
		t.Fatalf("GetBranding failed: %v", err)
	}
	oversized := bytes.Repeat([]byte("a"), int(cfg.BrandingConstraints.MaxLogoSize)+1)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "logo.png")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(oversized); err != nil {
		t.Fatalf("Write(oversized logo) failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)
	req := httptest.NewRequest(http.MethodPost, "/api/branding/logo", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	test_utils.AssertResponse(t, rec, http.StatusRequestEntityTooLarge, `{"error":{"code":"branding_logo_too_large","message":"File too large","template":"file too large"}}`)
}

func TestBrandingUploadLogo_MissingFile_Returns400(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("notFile", "irrelevant"); err != nil {
		t.Fatalf("WriteField failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)
	req := httptest.NewRequest(http.MethodPost, "/api/branding/logo", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	test_utils.AssertResponse(t, rec, http.StatusBadRequest, `{"error":{"code":"branding_logo_missing","message":"Missing file","template":"missing file"}}`)
}

func TestBrandingUploadFavicon_TooLarge_Returns413(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	cfg, err := w.BrandingService().GetBranding()
	if err != nil {
		t.Fatalf("GetBranding failed: %v", err)
	}
	oversized := bytes.Repeat([]byte("a"), int(cfg.BrandingConstraints.MaxFaviconSize)+1)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "favicon.ico")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := part.Write(oversized); err != nil {
		t.Fatalf("Write(oversized favicon) failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)
	req := httptest.NewRequest(http.MethodPost, "/api/branding/favicon", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	test_utils.AssertResponse(t, rec, http.StatusRequestEntityTooLarge, `{"error":{"code":"branding_favicon_too_large","message":"File too large","template":"file too large"}}`)
}

func TestBrandingUploadFavicon_MissingFile_Returns400(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("notFile", "irrelevant"); err != nil {
		t.Fatalf("WriteField failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(writer) failed: %v", err)
	}

	csrfToken, cookies := loginAdminAndGetCSRF(t, router)
	req := httptest.NewRequest(http.MethodPost, "/api/branding/favicon", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	test_utils.AssertResponse(t, rec, http.StatusBadRequest, `{"error":{"code":"branding_favicon_missing","message":"Missing file","template":"missing file"}}`)
}

func importerFixturePathForHTTPTests(t *testing.T, rel string) string {
	t.Helper()

	return test_utils.FixturePath(t, rel, "../importer/fixtures", "internal/importer/fixtures")
}

func createZipFromDir(t *testing.T, root string) []byte {
	t.Helper()

	var body bytes.Buffer
	zipWriter := zip.NewWriter(&body)

	err := filepath.Walk(root, func(sourcePath string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		relativePath, err := filepath.Rel(root, sourcePath)
		if err != nil {
			return err
		}

		entry, err := zipWriter.Create(filepath.ToSlash(relativePath))
		if err != nil {
			return err
		}

		raw, err := os.ReadFile(sourcePath)
		if err != nil {
			return err
		}
		_, err = entry.Write(raw)
		return err
	})
	if err != nil {
		t.Fatalf("create zip from dir: %v", err)
	}

	if err := zipWriter.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}

	return body.Bytes()
}

func TestDisableRequestLog_DoesNotCrash(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = nil
		o.DisableRequestLog = true
	})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

// Invite and password-reset emails carry their secret in ?token=, and those
// links land on the SPA shell, so the request log must never contain it.
func TestRequestLogger_RedactsTokenQuery(t *testing.T) {
	const secret = "tokid123.0123456789abcdef0123456789abcdef"
	tests := []struct {
		name       string
		target     string
		wantLogged string
	}{
		{name: "invite link", target: "/accept-invite?token=" + secret, wantLogged: "/accept-invite?token=REDACTED"},
		{name: "reset link", target: "/reset-password?token=" + secret, wantLogged: "/reset-password?token=REDACTED"},
		{name: "token next to other parameters", target: "/accept-invite?lang=de&token=" + secret, wantLogged: "/accept-invite?lang=de&token=REDACTED"},
		{name: "repeated token", target: "/accept-invite?token=" + secret + "&token=" + secret, wantLogged: "/accept-invite?token=REDACTED"},
		{name: "malformed query", target: "/accept-invite?token=" + secret + "&bad=%zz", wantLogged: "/accept-invite?token=REDACTED"},
		{name: "query without token stays as sent", target: "/api/search?q=a+b&limit=5", wantLogged: "/api/search?q=a+b&limit=5"},
		{name: "empty token value", target: "/accept-invite?token=", wantLogged: "/accept-invite?token=REDACTED"},
		{name: "token key without equals sign", target: "/accept-invite?token", wantLogged: "/accept-invite?token=REDACTED"},
		{name: "percent-encoded token key", target: "/accept-invite?%74oken=" + secret, wantLogged: "/accept-invite?token=REDACTED"},
		{name: "malformed token value", target: "/accept-invite?lang=de&token=" + secret + "%zz", wantLogged: "/accept-invite?lang=de"},
		{name: "semicolon separator", target: "/accept-invite?lang=de;token=" + secret, wantLogged: "/accept-invite?"},
		{name: "very long query", target: "/accept-invite?pad=" + strings.Repeat("a", 16*1024) + "&token=" + secret, wantLogged: "/accept-invite?pad=" + strings.Repeat("a", 16*1024) + "&token=REDACTED"},
		{name: "token-like key is not redacted", target: "/api/search?tokens=abc&Token=def", wantLogged: "/api/search?tokens=abc&Token=def"},
	}

	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) { o.DisableRequestLog = false })

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			defer slog.SetDefault(prev)

			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.target, nil))

			logged := buf.String()
			if strings.Contains(logged, secret) {
				t.Fatalf("request log contains the token: %s", logged)
			}
			var entry map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logged), "\n") {
				if err := json.Unmarshal([]byte(line), &entry); err == nil && entry["msg"] == "http request" {
					break
				}
				entry = nil
			}
			if entry == nil {
				t.Fatalf("no request log entry found in: %s", logged)
			}
			if entry["path"] != tt.wantLogged {
				t.Fatalf("expected logged path %q, got %q", tt.wantLogged, entry["path"])
			}
		})
	}
}

func TestMetricsEndpoint_IsNotExposedOnAppRouterByDefault(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from disabled /metrics endpoint, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMetricsEndpoint_IsNotExposedOnAppRouterWhenMetricsEnabled(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithMetricsEnabled(w, t)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from app router /metrics endpoint, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMeEndpoint_Unauthenticated_Returns200WithNullBody(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for unauthenticated /auth/me, got %d: %s", rec.Code, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "null" {
		t.Errorf("expected null body for unauthenticated request, got %q", body)
	}
}

func TestMeEndpoint_Authenticated_ReturnsUser(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/auth/me", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated /auth/me, got %d: %s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode /auth/me response: %v", err)
	}
	if body["username"] != "admin" {
		t.Errorf("expected username=admin, got %v", body["username"])
	}
	if body["role"] != "admin" {
		t.Errorf("expected role=admin, got %v", body["role"])
	}
}

func TestMeEndpoint_HasNoCacheHeaders(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	for _, name := range []string{"unauthenticated", "authenticated"} {
		t.Run(name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if name == "authenticated" {
				rec = authenticatedRequest(t, router, http.MethodGet, "/api/auth/me", nil)
			} else {
				req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
				rec = httptest.NewRecorder()
				router.ServeHTTP(rec, req)
			}

			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("expected Cache-Control: no-store, got %q", cc)
			}
			if p := rec.Header().Get("Pragma"); p != "no-cache" {
				t.Errorf("expected Pragma: no-cache, got %q", p)
			}
			if exp := rec.Header().Get("Expires"); exp == "" {
				t.Error("expected Expires header to be set")
			}
		})
	}
}

func TestCreatePageEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	title := "Getting Started"
	expectedSlug := "getting-started"

	body := `{"title": "Getting Started", "slug": "getting-started"}`

	rec := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(body))

	if rec.Code != http.StatusCreated {
		t.Fatalf("Expected status 201, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	if resp["id"] == nil {
		t.Errorf("Expected id in response, got: %v", resp)
	}

	if resp["title"] != title {
		t.Errorf("Expected title in response, got: %v", resp)
	}

	if resp["slug"] != expectedSlug {
		t.Errorf("Expected slug in response, got: %v", resp)
	}
}

func TestConfigEndpoint_ExplainsAllowInsecureRequirementOnHTTP(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithAllowInsecure(w, false, t)

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", rec.Code)
	}

	if !strings.Contains(rec.Body.String(), "--allow-insecure") {
		t.Fatalf("expected response to explain allow-insecure requirement, got %s", rec.Body.String())
	}
}

func TestLoginEndpoint_ExplainsAllowInsecureRequirementOnHTTP(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithAllowInsecure(w, false, t)

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d with body %s", rec.Code, rec.Body.String())
	}

	if !strings.Contains(rec.Body.String(), "--allow-insecure") {
		t.Fatalf("expected response to explain allow-insecure requirement, got %s", rec.Body.String())
	}
}

func TestCreatePageEndpoint_MissingTitle(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"title": ""}`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(body))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 Bad Request for missing title, got %d", rec.Code)
	}
}

func TestCreatePageEndpoint_InvalidJSON(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `this is not valid json`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(body))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 Bad Request for invalid JSON, got %d", rec.Code)
	}
}

func TestCreatePageEndpoint_PageAlreadyExists(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"title": "Page Exists", "slug": "page-exists"}`
	rec1 := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(body))

	if rec1.Code != http.StatusCreated {
		t.Fatalf("Expected status 201, got %d", rec1.Code)
	}

	rec2 := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(body))

	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec2.Code)
	}
}

// A route name at the top level is a validation_error on the slug field, like
// any other slug rule, so the form shows it under the slug input; its message
// is the errors key the UI translates. assets is a slug validation error at
// every level. A move has no slug field and gets page_slug_reserved.
func TestPageEndpoints_RootReservedSlug_ErrorSurface(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)
	notes := createPageViaAPI(t, router, "Notes", "notes", nil, pageNodeKind())
	docs := createPageViaAPI(t, router, "Docs", "docs", nil, pageNodeKind())
	archive := createPageViaAPI(t, router, "Archive", "archive", nil, pageNodeKind())
	nestedHistory := createPageViaAPI(t, router, "History", "history", &archive.ID, pageNodeKind())

	type localized struct {
		Error struct {
			Code     string `json:"code"`
			Template string `json:"template"`
		} `json:"error"`
	}
	type validation struct {
		Error  string `json:"error"`
		Fields []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"fields"`
	}

	tests := []struct {
		name         string
		method       string
		url          string
		body         string
		wantStatus   int
		wantCode     string
		wantFieldErr string
		wantFieldMsg string
	}{
		{name: "create history at root", method: http.MethodPost, url: "/api/pages", body: `{"title":"History","slug":"history"}`, wantStatus: http.StatusBadRequest, wantFieldErr: "slug", wantFieldMsg: "slug is reserved at the top level"},
		{name: "create History at root", method: http.MethodPost, url: "/api/pages", body: `{"title":"History","slug":"History"}`, wantStatus: http.StatusBadRequest, wantFieldErr: "slug", wantFieldMsg: "slug is reserved at the top level"},
		{name: "rename to history at root", method: http.MethodPut, url: "/api/pages/" + notes.ID, body: `{"title":"Notes","slug":"history","content":"x","version":"` + notes.Version + `"}`, wantStatus: http.StatusBadRequest, wantFieldErr: "slug", wantFieldMsg: "slug is reserved at the top level"},
		{name: "move history to root", method: http.MethodPut, url: "/api/pages/" + nestedHistory.ID + "/move", body: `{"parentId":"root","version":"` + nestedHistory.Version + `"}`, wantStatus: http.StatusBadRequest, wantCode: "page_slug_reserved"},
		{name: "create history below root", method: http.MethodPost, url: "/api/pages", body: `{"title":"History","slug":"history","parentId":"` + docs.ID + `"}`, wantStatus: http.StatusCreated},
		{name: "create assets at root", method: http.MethodPost, url: "/api/pages", body: `{"title":"Assets","slug":"assets"}`, wantStatus: http.StatusBadRequest, wantFieldErr: "slug"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := authenticatedRequest(t, router, tc.method, tc.url, strings.NewReader(tc.body))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode != "" {
				var resp localized
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("body %s: %v", rec.Body.String(), err)
				}
				if resp.Error.Code != tc.wantCode || resp.Error.Template != "slug is reserved at the top level" {
					t.Fatalf("error = %+v, want code %s with the localized template; body %s", resp.Error, tc.wantCode, rec.Body.String())
				}
			}
			if tc.wantFieldErr != "" {
				var resp validation
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("body %s: %v", rec.Body.String(), err)
				}
				if resp.Error != "validation_error" || len(resp.Fields) != 1 || resp.Fields[0].Field != tc.wantFieldErr {
					t.Fatalf("response = %+v, want validation_error on %s", resp, tc.wantFieldErr)
				}
				if tc.wantFieldMsg != "" && resp.Fields[0].Message != tc.wantFieldMsg {
					t.Fatalf("field message = %q, want %q", resp.Fields[0].Message, tc.wantFieldMsg)
				}
			}
		})
	}
}

func TestGetTreeEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/tree", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	var resp map[string]interface{}

	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	if _, ok := resp["id"]; !ok {
		t.Errorf("Expected root node in response")
	}

	if resp["title"] != "root" {
		t.Errorf("Expected root node title to be 'Root', got: %v", resp)
	}

	if resp["slug"] != "root" {
		t.Errorf("Expected root node slug to be 'root', got: %v", resp)
	}

	if resp["id"] != "root" {
		t.Errorf("Expected root node id to be 'root', got: %v", resp)
	}
}

func TestConfigEndpoint_IncludesMaxAssetUploadSizeBytes(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	const maxAssetUploadSizeBytes int64 = 123456
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.MaxAssetUploadSizeBytes = maxAssetUploadSizeBytes
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotSize, ok := resp["maxAssetUploadSizeBytes"].(float64)
	if !ok {
		t.Fatalf("Expected maxAssetUploadSizeBytes in config response, got %v", resp)
	}

	if int64(gotSize) != maxAssetUploadSizeBytes {
		t.Fatalf("Expected maxAssetUploadSizeBytes=%d, got %v", maxAssetUploadSizeBytes, gotSize)
	}
}

func TestConfigEndpoint_IncludesEnableLinkRefactor(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.EnableLinkRefactor = true
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotEnabled, ok := resp["enableLinkRefactor"].(bool)
	if !ok {
		t.Fatalf("Expected enableLinkRefactor in config response, got %v", resp)
	}

	if !gotEnabled {
		t.Fatalf("Expected enableLinkRefactor=true, got %v", gotEnabled)
	}
}

func TestConfigEndpoint_IncludesEnableAPIKeyManagement(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.EnableAPIKeyManagement = true
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotEnabled, ok := resp["enableApiKeyManagement"].(bool)
	if !ok {
		t.Fatalf("Expected enableApiKeyManagement in config response, got %v", resp)
	}

	if !gotEnabled {
		t.Fatalf("Expected enableApiKeyManagement=true, got %v", gotEnabled)
	}
}

func TestConfigEndpoint_EnableAPIKeyManagementDefaultsToFalse(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotEnabled, ok := resp["enableApiKeyManagement"].(bool)
	if !ok {
		t.Fatalf("Expected enableApiKeyManagement in config response, got %v", resp)
	}

	if gotEnabled {
		t.Fatalf("Expected enableApiKeyManagement=false by default, got %v", gotEnabled)
	}
}

func TestConfigEndpoint_IncludesTOTPAvailable(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.TOTPAvailable = true
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotAvailable, ok := resp["totpAvailable"].(bool)
	if !ok {
		t.Fatalf("Expected totpAvailable in config response, got %v", resp)
	}

	if !gotAvailable {
		t.Fatalf("Expected totpAvailable=true, got %v", gotAvailable)
	}
}

func TestConfigEndpoint_TOTPAvailableDefaultsToFalse(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotAvailable, ok := resp["totpAvailable"].(bool)
	if !ok {
		t.Fatalf("Expected totpAvailable in config response, got %v", resp)
	}

	if gotAvailable {
		t.Fatalf("Expected totpAvailable=false by default, got %v", gotAvailable)
	}
}

func TestConfigEndpoint_IncludesUserManagementUrl(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.UserManagementURL = "https://control-plane.example.com/users"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	got, ok := resp["userManagementUrl"].(string)
	if !ok {
		t.Fatalf("Expected userManagementUrl in config response, got %v", resp)
	}

	if got != "https://control-plane.example.com/users" {
		t.Fatalf("Expected userManagementUrl=%q, got %q", "https://control-plane.example.com/users", got)
	}
}

func TestConfigEndpoint_UserManagementUrlDefaultsToEmpty(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	got, ok := resp["userManagementUrl"].(string)
	if !ok {
		t.Fatalf("Expected userManagementUrl in config response, got %v", resp)
	}

	if got != "" {
		t.Fatalf("Expected userManagementUrl to default to empty string, got %q", got)
	}
}

func TestConfigEndpoint_IncludesLoginAndLogoutUrl(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.LoginURL = "https://idp.example.com/login"
		o.LogoutURL = "https://idp.example.com/logout"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotLogin, ok := resp["loginUrl"].(string)
	if !ok {
		t.Fatalf("Expected loginUrl in config response, got %v", resp)
	}
	if gotLogin != "https://idp.example.com/login" {
		t.Fatalf("Expected loginUrl=%q, got %q", "https://idp.example.com/login", gotLogin)
	}

	gotLogout, ok := resp["logoutUrl"].(string)
	if !ok {
		t.Fatalf("Expected logoutUrl in config response, got %v", resp)
	}
	if gotLogout != "https://idp.example.com/logout" {
		t.Fatalf("Expected logoutUrl=%q, got %q", "https://idp.example.com/logout", gotLogout)
	}
}

func TestConfigEndpoint_LoginAndLogoutUrlDefaultToEmpty(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	gotLogin, ok := resp["loginUrl"].(string)
	if !ok {
		t.Fatalf("Expected loginUrl in config response, got %v", resp)
	}
	if gotLogin != "" {
		t.Fatalf("Expected loginUrl to default to empty string, got %q", gotLogin)
	}

	gotLogout, ok := resp["logoutUrl"].(string)
	if !ok {
		t.Fatalf("Expected logoutUrl in config response, got %v", resp)
	}
	if gotLogout != "" {
		t.Fatalf("Expected logoutUrl to default to empty string, got %q", gotLogout)
	}
}

func TestConfigEndpoint_IncludesDefaultLanguage(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
		o.DefaultLanguage = "de"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	got, ok := resp["defaultLanguage"].(string)
	if !ok {
		t.Fatalf("Expected defaultLanguage in config response, got %v", resp)
	}

	if got != "de" {
		t.Fatalf("Expected defaultLanguage=%q, got %q", "de", got)
	}
}

func TestConfigEndpoint_DefaultLanguageDefaultsToEmpty(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	got, ok := resp["defaultLanguage"].(string)
	if !ok {
		t.Fatalf("Expected defaultLanguage in config response, got %v", resp)
	}

	if got != "" {
		t.Fatalf("Expected defaultLanguage to default to empty string, got %q", got)
	}
}

func TestRefactorPreviewEndpoint_UsesFrontendJSONShape(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.EnableLinkRefactor = true
	})
	target := createPageViaAPI(t, router, "Target", "target", nil, pageNodeKind())
	ref := createPageViaAPI(t, router, "Ref", "ref", nil, pageNodeKind())

	updateBody := strings.NewReader(`{"version":"` + ref.Version + `","title":"Ref","slug":"ref","content":"[Target](/target)"}`)
	updateRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+ref.ID, updateBody)
	if updateRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on page update, got %d - %s", updateRec.Code, updateRec.Body.String())
	}

	previewBody := strings.NewReader(`{"kind":"rename","title":"Target","slug":"target-renamed"}`)
	previewRec := authenticatedRequest(t, router, http.MethodPost, "/api/pages/"+target.ID+"/refactor/preview", previewBody)
	if previewRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on refactor preview, got %d - %s", previewRec.Code, previewRec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(previewRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid refactor preview JSON: %v", err)
	}

	if _, ok := resp["counts"]; !ok {
		t.Fatalf("Expected lowercase counts in response, got %v", resp)
	}
	if _, ok := resp["affectedPages"]; !ok {
		t.Fatalf("Expected lowercase affectedPages in response, got %v", resp)
	}
	if _, ok := resp["Counts"]; ok {
		t.Fatalf("Did not expect legacy Counts key in response, got %v", resp)
	}
	if _, ok := resp["AffectedPages"]; ok {
		t.Fatalf("Did not expect legacy AffectedPages key in response, got %v", resp)
	}

	counts, ok := resp["counts"].(map[string]any)
	if !ok {
		t.Fatalf("Expected counts object, got %T", resp["counts"])
	}
	if got := counts["affectedPages"]; got != float64(1) {
		t.Fatalf("Expected counts.affectedPages=1, got %v", got)
	}
	if _, ok := counts["matchedLinks"]; !ok {
		t.Fatalf("Expected counts.matchedLinks in response, got %v", counts)
	}
}

func TestRefactorPreviewEndpoint_IsDisabledWhenFlagIsOff(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.EnableLinkRefactor = false
	})

	target := createPageViaAPI(t, router, "Target", "target", nil, pageNodeKind())
	previewBody := strings.NewReader(`{"kind":"rename","title":"Target","slug":"target-renamed"}`)
	previewRec := authenticatedRequest(t, router, http.MethodPost, "/api/pages/"+target.ID+"/refactor/preview", previewBody)
	if previewRec.Code != http.StatusNotFound {
		t.Fatalf("Expected 404 when link refactor is disabled, got %d - %s", previewRec.Code, previewRec.Body.String())
	}
}

func TestRefactorApply_DoesNotPersistRevisionsWhenRevisionDisabled(t *testing.T) {
	w := createWikiTestInstanceWithRevisionFlag(t, false)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.EnableRevision = false
		o.EnableLinkRefactor = true
	})

	target := createPageViaAPI(t, router, "Target", "target", nil, pageNodeKind())
	ref := createPageViaAPI(t, router, "Ref", "ref", nil, pageNodeKind())

	updateBody := strings.NewReader(`{"version":"` + ref.Version + `","title":"Ref","slug":"ref","content":"[Target](/target)"}`)
	updateRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+ref.ID, updateBody)
	if updateRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on page update, got %d - %s", updateRec.Code, updateRec.Body.String())
	}

	applyBody := strings.NewReader(`{"kind":"rename","version":"` + target.Version + `","title":"Target","slug":"target-renamed","rewriteLinks":true}`)
	applyRec := authenticatedRequest(t, router, http.MethodPost, "/api/pages/"+target.ID+"/refactor/apply", applyBody)
	if applyRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on refactor apply, got %d - %s", applyRec.Code, applyRec.Body.String())
	}

	refPageRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+ref.ID, strings.NewReader(""))
	if refPageRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on ref page fetch, got %d - %s", refPageRec.Code, refPageRec.Body.String())
	}

	var refPage map[string]any
	if err := json.Unmarshal(refPageRec.Body.Bytes(), &refPage); err != nil {
		t.Fatalf("Invalid ref page JSON: %v", err)
	}

	if got, _ := refPage["content"].(string); got != "[Target](/target-renamed)" {
		t.Fatalf("Expected rewritten ref content, got %q", got)
	}

	revisionsRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+target.ID+"/revisions", strings.NewReader(""))
	if revisionsRec.Code != http.StatusNotFound {
		t.Fatalf("Expected 404 on revisions endpoint when revision is disabled, got %d - %s", revisionsRec.Code, revisionsRec.Body.String())
	}

	revisionsDir := filepath.Join(w.GetStorageDir(), ".leafwiki", "revisions")
	if _, err := os.Stat(revisionsDir); !os.IsNotExist(err) {
		t.Fatalf("Expected no revision storage directory, got err=%v", err)
	}
}

func TestUploadAssetEndpoint_RejectsFilesExceedingConfiguredLimit(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.MaxAssetUploadSizeBytes = 32
	})

	page := createPageViaAPI(t, router, "Asset Limit Test", "asset-limit-test", nil, pageNodeKind())

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Failed to login: %d - %s", loginRec.Code, loginRec.Body.String())
	}

	cookies := loginRec.Result().Cookies()
	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "large.txt")
	if err != nil {
		t.Fatalf("Failed to create form file: %v", err)
	}
	if _, err := part.Write([]byte(strings.Repeat("a", 128))); err != nil {
		t.Fatalf("Failed to write file content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Failed to close multipart writer: %v", err)
	}

	uploadReq := httptest.NewRequest(http.MethodPost, "/api/pages/"+page.ID+"/assets", body)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	uploadReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		uploadReq.AddCookie(cookie)
	}

	uploadRec := httptest.NewRecorder()
	router.ServeHTTP(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("Expected 413 Request Entity Too Large, got %d - %s", uploadRec.Code, uploadRec.Body.String())
	}

	assetDir := filepath.Join(w.GetStorageDir(), "assets", page.ID)
	entries, err := os.ReadDir(assetDir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("Failed to read asset directory: %v", err)
	}

	if len(entries) != 0 {
		t.Fatalf("Expected no files after rejected upload, got %d", len(entries))
	}
}

func TestSuggestSlugEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithRevision(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/slug-suggestion?title=NewPage", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	if resp["slug"] == "" {
		t.Errorf("Expected a slug suggestion, got: %v", resp)
	}

	if resp["slug"] != "newpage" {
		t.Errorf("Expected 'newpage' as slug suggestion, got: %v", resp)
	}
}

func TestCancelImportPlanEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	fileWriter, err := writer.CreateFormFile("file", "fixture-1.zip")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}

	zipFile, err := os.Open("../importer/fixtures/fixture-1.zip")
	if err != nil {
		t.Fatalf("Open fixture zip failed: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(zipFile.Close, t)

	if _, err := io.Copy(fileWriter, zipFile); err != nil {
		t.Fatalf("Copy zip fixture failed: %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart writer failed: %v", err)
	}

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Failed to login: %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies on login response, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}

	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	createReq := httptest.NewRequest(http.MethodPost, "/api/import/plan", &body)
	createReq.Header.Set("Content-Type", writer.FormDataContentType())
	createReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		createReq.AddCookie(cookie)
	}

	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 when creating import plan, got %d: %s", createRec.Code, createRec.Body.String())
	}

	cancelReq := httptest.NewRequest(http.MethodDelete, "/api/import/plan", nil)
	cancelReq.Header.Set("Content-Type", "application/json")
	cancelReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		cancelReq.AddCookie(cookie)
	}

	cancelRec := httptest.NewRecorder()
	router.ServeHTTP(cancelRec, cancelReq)

	if cancelRec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 when canceling import plan, got %d: %s", cancelRec.Code, cancelRec.Body.String())
	}
	if got := strings.TrimSpace(cancelRec.Body.String()); got != "null" {
		t.Fatalf("Expected null response body when clearing import plan, got %q", got)
	}

	getRec := authenticatedRequest(t, router, http.MethodGet, "/api/import/plan", nil)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404 when fetching canceled import plan, got %d: %s", getRec.Code, getRec.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	errObj, ok := resp["error"].(map[string]interface{})
	if !ok || errObj["code"] == nil {
		t.Fatalf("Expected structured error response after canceling import plan, got: %v", resp)
	}
}

// importCompletionTimeout is generous because the Windows CI runner can take well over 5 s to
// finish a small import (#1875); green runs return as soon as the import is completed.
const importCompletionTimeout = 30 * time.Second

// waitForImportCompleted polls GET /api/import/plan until the import reaches a terminal status.
// On completed it decodes the final response into out; on failed or canceled it fails at once.
func waitForImportCompleted(t *testing.T, router http.Handler, cookies []*http.Cookie, out any) {
	t.Helper()

	var status struct {
		ExecutionStatus importer.ExecutionStatus `json:"execution_status"`
	}
	var lastBody string
	deadline := time.Now().Add(importCompletionTimeout)
	for time.Now().Before(deadline) {
		statusReq := httptest.NewRequest(http.MethodGet, "/api/import/plan", nil)
		for _, cookie := range cookies {
			statusReq.AddCookie(cookie)
		}

		statusRec := httptest.NewRecorder()
		router.ServeHTTP(statusRec, statusReq)

		if statusRec.Code != http.StatusOK {
			t.Fatalf("Expected status 200 when fetching import plan, got %d: %s", statusRec.Code, statusRec.Body.String())
		}
		lastBody = statusRec.Body.String()
		if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil {
			t.Fatalf("Invalid import status response JSON: %v", err)
		}
		switch status.ExecutionStatus {
		case importer.ExecutionStatusCompleted:
			if err := json.Unmarshal(statusRec.Body.Bytes(), out); err != nil {
				t.Fatalf("Invalid import status response JSON: %v", err)
			}
			return
		case importer.ExecutionStatusFailed, importer.ExecutionStatusCanceled:
			t.Fatalf("import ended with status %q instead of completed: %s", status.ExecutionStatus, lastBody)
		}

		time.Sleep(50 * time.Millisecond)
	}

	t.Fatalf("import not completed within %s, last status %q: %s", importCompletionTimeout, status.ExecutionStatus, lastBody)
}

func TestImportExecuteEndpoint_WithZipUpload_ImportsPagesLinksAndAssets(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	fixtureDir := importerFixturePathForHTTPTests(t, "link-assets-package")
	zipBytes := createZipFromDir(t, fixtureDir)

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Failed to login: %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies on login response, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}
	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	var planBody bytes.Buffer
	planWriter := multipart.NewWriter(&planBody)
	fileWriter, err := planWriter.CreateFormFile("file", "link-assets-package.zip")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := fileWriter.Write(zipBytes); err != nil {
		t.Fatalf("Write zip bytes failed: %v", err)
	}
	if err := planWriter.Close(); err != nil {
		t.Fatalf("Close multipart writer failed: %v", err)
	}

	planReq := httptest.NewRequest(http.MethodPost, "/api/import/plan", &planBody)
	planReq.Header.Set("Content-Type", planWriter.FormDataContentType())
	planReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		planReq.AddCookie(cookie)
	}

	planRec := httptest.NewRecorder()
	router.ServeHTTP(planRec, planReq)

	if planRec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 when creating import plan, got %d: %s", planRec.Code, planRec.Body.String())
	}

	var planResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(planRec.Body.Bytes(), &planResp); err != nil {
		t.Fatalf("Invalid import plan response JSON: %v", err)
	}
	if len(planResp.Items) != 5 {
		t.Fatalf("expected 5 plan items, got %d", len(planResp.Items))
	}

	execReq := httptest.NewRequest(http.MethodPost, "/api/import/execute", strings.NewReader(""))
	execReq.Header.Set("Content-Type", "application/json")
	execReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		execReq.AddCookie(cookie)
	}

	execRec := httptest.NewRecorder()
	router.ServeHTTP(execRec, execReq)

	if execRec.Code != http.StatusAccepted {
		t.Fatalf("Expected status 202 when starting import, got %d: %s", execRec.Code, execRec.Body.String())
	}

	var execResp struct {
		ImportedCount   int    `json:"imported_count"`
		SkippedCount    int    `json:"skipped_count"`
		ExecutionStatus string `json:"execution_status"`
		ExecutionResult *struct {
			ImportedCount int `json:"imported_count"`
			SkippedCount  int `json:"skipped_count"`
		} `json:"execution_result"`
	}
	if err := json.Unmarshal(execRec.Body.Bytes(), &execResp); err != nil {
		t.Fatalf("Invalid import execute response JSON: %v", err)
	}

	if execResp.ExecutionStatus != "running" {
		t.Fatalf("expected running execution status, got %q", execResp.ExecutionStatus)
	}

	var completedResp struct {
		ExecutionStatus string `json:"execution_status"`
		ExecutionResult *struct {
			ImportedCount int `json:"imported_count"`
			SkippedCount  int `json:"skipped_count"`
		} `json:"execution_result"`
	}

	waitForImportCompleted(t, router, cookies, &completedResp)

	if completedResp.ExecutionStatus != "completed" || completedResp.ExecutionResult == nil {
		t.Fatalf("expected completed execution result, got %#v", completedResp)
	}
	if completedResp.ExecutionResult.ImportedCount != 5 || completedResp.ExecutionResult.SkippedCount != 0 {
		t.Fatalf(
			"unexpected execution result: imported=%d skipped=%d",
			completedResp.ExecutionResult.ImportedCount,
			completedResp.ExecutionResult.SkippedCount,
		)
	}

	setupPage := getPageByPathViaAPI(t, router, "guides/setup")
	for _, expected := range []string{
		"[Relative MD](/reference/endpoints)",
		"[Absolute MD](/reference/endpoints)",
		"[Container](/guides)",
		"[[reference/endpoints]]",
		"[[reference/endpoints|API Alias]]",
		"![Relative Image](/assets/" + setupPage.ID + "/logo.png)",
		"[Manual](/assets/" + setupPage.ID + "/manual.pdf)",
	} {
		if !strings.Contains(setupPage.Content, expected) {
			t.Fatalf("expected setup content to contain %q, got:\n%s", expected, setupPage.Content)
		}
	}

	assets := listAssetsViaAPI(t, router, setupPage.ID)
	if len(assets) != 2 {
		t.Fatalf("expected 2 uploaded assets, got %#v", assets)
	}
	_ = getPageByPathViaAPI(t, router, "reference/api")
}

func TestImportExecuteEndpoint_UsesConfiguredAssetUploadLimit(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithMaxAssetUploadSize(w, t, 1024)

	fixtureDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fixtureDir, "docs"), 0o755); err != nil {
		t.Fatalf("mkdir fixture dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "docs", "setup.md"), []byte("# Setup\n\n[Manual](./manual.pdf)\n"), 0o644); err != nil {
		t.Fatalf("write markdown fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "docs", "manual.pdf"), bytes.Repeat([]byte("a"), 2048), 0o644); err != nil {
		t.Fatalf("write oversized asset fixture: %v", err)
	}

	zipBytes := createZipFromDir(t, fixtureDir)

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Failed to login: %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies on login response, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}
	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	var planBody bytes.Buffer
	planWriter := multipart.NewWriter(&planBody)
	fileWriter, err := planWriter.CreateFormFile("file", "oversized-assets.zip")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := fileWriter.Write(zipBytes); err != nil {
		t.Fatalf("Write zip bytes failed: %v", err)
	}
	if err := planWriter.Close(); err != nil {
		t.Fatalf("Close multipart writer failed: %v", err)
	}

	planReq := httptest.NewRequest(http.MethodPost, "/api/import/plan", &planBody)
	planReq.Header.Set("Content-Type", planWriter.FormDataContentType())
	planReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		planReq.AddCookie(cookie)
	}

	planRec := httptest.NewRecorder()
	router.ServeHTTP(planRec, planReq)

	if planRec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 when creating import plan, got %d: %s", planRec.Code, planRec.Body.String())
	}

	execReq := httptest.NewRequest(http.MethodPost, "/api/import/execute", strings.NewReader(""))
	execReq.Header.Set("Content-Type", "application/json")
	execReq.Header.Set("X-CSRF-Token", csrfToken)
	for _, cookie := range cookies {
		execReq.AddCookie(cookie)
	}

	execRec := httptest.NewRecorder()
	router.ServeHTTP(execRec, execReq)

	if execRec.Code != http.StatusAccepted {
		t.Fatalf("Expected status 202 when starting import, got %d: %s", execRec.Code, execRec.Body.String())
	}

	var execResp struct {
		ExecutionStatus string `json:"execution_status"`
	}
	if err := json.Unmarshal(execRec.Body.Bytes(), &execResp); err != nil {
		t.Fatalf("Invalid import execute response JSON: %v", err)
	}
	if execResp.ExecutionStatus != "running" {
		t.Fatalf("expected running execution status, got %q", execResp.ExecutionStatus)
	}

	var completedResp struct {
		ExecutionStatus string `json:"execution_status"`
		ExecutionResult *struct {
			ImportedCount int `json:"imported_count"`
			SkippedCount  int `json:"skipped_count"`
			Items         []struct {
				Error *string `json:"error"`
			} `json:"items"`
		} `json:"execution_result"`
	}

	waitForImportCompleted(t, router, cookies, &completedResp)

	if completedResp.ExecutionStatus != "completed" || completedResp.ExecutionResult == nil {
		t.Fatalf("expected completed execution result, got %#v", completedResp)
	}
	if completedResp.ExecutionResult.ImportedCount != 0 || completedResp.ExecutionResult.SkippedCount != 1 {
		t.Fatalf(
			"unexpected execution result: imported=%d skipped=%d",
			completedResp.ExecutionResult.ImportedCount,
			completedResp.ExecutionResult.SkippedCount,
		)
	}
	if len(completedResp.ExecutionResult.Items) != 1 || completedResp.ExecutionResult.Items[0].Error == nil || !strings.Contains(*completedResp.ExecutionResult.Items[0].Error, "file too large") {
		t.Fatalf("expected import error about configured asset limit, got %#v", completedResp.ExecutionResult.Items)
	}
}

func TestSuggestSlugEndpoint_MissingTitle(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/slug-suggestion", nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestDeletePageEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Delete Me", "delete-me", nil, pageNodeKind())
	rec := authenticatedRequest(t, router, http.MethodDelete, "/api/pages/"+page.ID+"?version="+page.Version, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	getRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+page.ID, nil)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("Expected deleted page to return 404, got %d", getRec.Code)
	}
}

func TestDeletePageEndpoint_NotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodDelete, "/api/pages/not-found-id", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected 404 Not Found, got %d", rec.Code)
	}
}

func TestDeletePageEndpoint_HasChildren(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	parent := createPageViaAPI(t, router, "Parent", "parent", nil, pageNodeKind())
	createPageViaAPI(t, router, "Child", "child", &parent.ID, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodDelete, "/api/pages/"+parent.ID+"?version="+parent.Version, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 Bad Request, got %d", rec.Code)
	}
}

func TestDeletePageEndpoint_Recursive(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	parent := createPageViaAPI(t, router, "Parent", "parent", nil, pageNodeKind())
	createPageViaAPI(t, router, "Child", "child", &parent.ID, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodDelete, "/api/pages/"+parent.ID+"?recursive=true&version="+parent.Version, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	getRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+parent.ID, nil)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("Expected deleted page to return 404, got %d", getRec.Code)
	}
}

func TestUpdatePageEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())

	payload := map[string]string{
		"version": page.Version,
		"title":   "Updated Title",
		"slug":    "updated-title",
		"content": "# Updated Content\nWith **Markdown** support.",
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid JSON response: %v", err)
	}

	if resp["title"] != "Updated Title" {
		t.Errorf("Expected updated title, got %q", resp["title"])
	}
	if resp["slug"] != "updated-title" {
		t.Errorf("Expected updated slug, got %q", resp["slug"])
	}
	if resp["content"] != "# Updated Content\nWith **Markdown** support." {
		t.Errorf("Expected updated content, got %q", resp["content"])
	}
}

func TestUpdatePageEndpoint_WritesTagsAndStringProperties(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "Updated Title",
		"slug":    "updated-title",
		"content": "# Updated Content",
		"tags":    []string{"React", "TypeScript"},
		"properties": map[string]string{
			"status": "published",
			"author": "alice",
		},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	getRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+page.ID, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on get, got %d", getRec.Code)
	}

	var fetched apiPage
	if err := json.Unmarshal(getRec.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("Invalid get response JSON: %v", err)
	}

	if len(fetched.Tags) != 2 {
		t.Fatalf("expected 2 tags, got %#v", fetched.Tags)
	}
	if fetched.Tags[0] != "react" || fetched.Tags[1] != "typescript" {
		t.Fatalf("expected lowercase normalized tags, got %#v", fetched.Tags)
	}
	if fetched.Properties["status"] != "published" {
		t.Fatalf("expected status=published, got %#v", fetched.Properties)
	}
	if fetched.Properties["author"] != "alice" {
		t.Fatalf("expected author=alice, got %#v", fetched.Properties)
	}
}

func TestUpdatePageEndpoint_RemovesTagsWhenEmptyListIsSent(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())

	firstPayload := map[string]interface{}{
		"version": page.Version,
		"title":   "Original Title",
		"slug":    "original-title",
		"content": "# Updated Content",
		"tags":    []string{"React", "TypeScript"},
	}
	firstBody, _ := json.Marshal(firstPayload)

	firstRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(firstBody)))
	if firstRec.Code != http.StatusOK {
		t.Fatalf("Expected first update to return 200 OK, got %d - %s", firstRec.Code, firstRec.Body.String())
	}

	var updated apiPage
	if err := json.Unmarshal(firstRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("Invalid first update response JSON: %v", err)
	}

	secondPayload := map[string]interface{}{
		"version": updated.Version,
		"title":   updated.Title,
		"slug":    updated.Slug,
		"content": updated.Content,
		"tags":    []string{},
	}
	secondBody, _ := json.Marshal(secondPayload)

	secondRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(secondBody)))
	if secondRec.Code != http.StatusOK {
		t.Fatalf("Expected second update to return 200 OK, got %d - %s", secondRec.Code, secondRec.Body.String())
	}

	getRec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+page.ID, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on get, got %d", getRec.Code)
	}

	var fetched apiPage
	if err := json.Unmarshal(getRec.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("Invalid get response JSON: %v", err)
	}

	if len(fetched.Tags) != 0 {
		t.Fatalf("expected tags to be removed, got %#v", fetched.Tags)
	}

	tagsRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags?q=react&limit=20", nil)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags endpoint, got %d - %s", tagsRec.Code, tagsRec.Body.String())
	}

	var tagsResp []map[string]interface{}
	if err := json.Unmarshal(tagsRec.Body.Bytes(), &tagsResp); err != nil {
		t.Fatalf("Invalid tags response JSON: %v", err)
	}

	for _, entry := range tagsResp {
		if entry["tag"] == "react" {
			t.Fatalf("expected react tag to be removed from index, got %#v", tagsResp)
		}
	}
}

func TestUpdatePageEndpoint_IndexesTagsForTagsEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "Updated Title",
		"slug":    "updated-title",
		"content": "# Updated Content",
		"tags":    []string{"react", "typescript"},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	tagsRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags?q=react&limit=20", nil)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags endpoint, got %d - %s", tagsRec.Code, tagsRec.Body.String())
	}

	var tagsResp []map[string]interface{}
	if err := json.Unmarshal(tagsRec.Body.Bytes(), &tagsResp); err != nil {
		t.Fatalf("Invalid tags response JSON: %v", err)
	}

	if len(tagsResp) == 0 {
		t.Fatalf("expected indexed tags, got empty response")
	}
	if tagsResp[0]["tag"] != "react" {
		t.Fatalf("expected first indexed tag to be react, got %#v", tagsResp)
	}
}

func TestGetTagsEndpoint_CountsSuggestionsWithinSelectedTags(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	pageA := createPageViaAPI(t, router, "Page A", "page-a", nil, pageNodeKind())
	pageB := createPageViaAPI(t, router, "Page B", "page-b", nil, pageNodeKind())
	pageC := createPageViaAPI(t, router, "Page C", "page-c", nil, pageNodeKind())

	updatePageTags := func(page *apiPage, title, slug string, tags []string) {
		payload := map[string]interface{}{
			"version": page.Version,
			"title":   title,
			"slug":    slug,
			"content": "# Content",
			"tags":    tags,
		}
		body, _ := json.Marshal(payload)
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
		}
	}

	updatePageTags(pageA, "Page A", "page-a", []string{"react", "typescript"})
	updatePageTags(pageB, "Page B", "page-b", []string{"react", "testing"})
	updatePageTags(pageC, "Page C", "page-c", []string{"react", "typescript"})

	tagsRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags?q=t&limit=20&selected=react", nil)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags endpoint, got %d - %s", tagsRec.Code, tagsRec.Body.String())
	}

	var tagsResp []map[string]interface{}
	if err := json.Unmarshal(tagsRec.Body.Bytes(), &tagsResp); err != nil {
		t.Fatalf("Invalid tags response JSON: %v", err)
	}

	if len(tagsResp) != 2 {
		t.Fatalf("expected 2 suggestion tags, got %#v", tagsResp)
	}
	if tagsResp[0]["tag"] != "typescript" || tagsResp[0]["count"] != float64(2) {
		t.Fatalf("expected first suggestion to be typescript with count 2, got %#v", tagsResp[0])
	}
	if tagsResp[1]["tag"] != "testing" || tagsResp[1]["count"] != float64(1) {
		t.Fatalf("expected second suggestion to be testing with count 1, got %#v", tagsResp[1])
	}
}

func TestGetTagsEndpoint_AcceptsRepeatedSelectedParams(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Page A", "page-a", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "Page A",
		"slug":    "page-a",
		"content": "# Content",
		"tags":    []string{"react", "typescript", "testing"},
	}
	body, _ := json.Marshal(payload)
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	tagsRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags?q=t&limit=20&selected=react&selected=typescript", nil)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags endpoint, got %d - %s", tagsRec.Code, tagsRec.Body.String())
	}

	var tagsResp []map[string]interface{}
	if err := json.Unmarshal(tagsRec.Body.Bytes(), &tagsResp); err != nil {
		t.Fatalf("Invalid tags response JSON: %v", err)
	}

	if len(tagsResp) != 1 {
		t.Fatalf("expected 1 suggestion tag, got %#v", tagsResp)
	}
	if tagsResp[0]["tag"] != "testing" || tagsResp[0]["count"] != float64(1) {
		t.Fatalf("expected testing with count 1, got %#v", tagsResp[0])
	}
}

func TestSearchEndpoint_FiltersResultsByTags(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	reactPage := createPageViaAPI(t, router, "React Search Match", "react-search-match", nil, pageNodeKind())
	plainPage := createPageViaAPI(t, router, "Plain Search Match", "plain-search-match", nil, pageNodeKind())

	updatePage := func(page *apiPage, title, slug, content string, tags []string) {
		payload := map[string]interface{}{
			"version": page.Version,
			"title":   title,
			"slug":    slug,
			"content": content,
			"tags":    tags,
		}
		body, _ := json.Marshal(payload)
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
		}
	}

	updatePage(reactPage, "React Search Match", "react-search-match", "Body with shared search token.", []string{"react"})
	updatePage(plainPage, "Plain Search Match", "plain-search-match", "Body with shared search token.", []string{"docs"})

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/search?q=shared%20search&tags=react", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Count     int `json:"count"`
		TagFacets []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"tag_facets"`
		Items []struct {
			PageID string `json:"page_id"`
			Title  string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid search response JSON: %v", err)
	}

	if resp.Count != 1 {
		t.Fatalf("expected 1 filtered search result, got %d", resp.Count)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("expected 1 filtered search item, got %d", len(resp.Items))
	}
	if resp.Items[0].PageID != reactPage.ID {
		t.Fatalf("expected filtered page %q, got %#v", reactPage.ID, resp.Items)
	}
	if len(resp.TagFacets) != 1 || resp.TagFacets[0].Tag != "react" || resp.TagFacets[0].Count != 1 {
		t.Fatalf("expected tag facets to contain only react=1, got %#v", resp.TagFacets)
	}
}

func TestSearchEndpoint_ReturnsTagMatchesWithoutQuery(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	reactPage := createPageViaAPI(t, router, "React Tag Match", "react-tag-match", nil, pageNodeKind())
	plainPage := createPageViaAPI(t, router, "Plain Tag Match", "plain-tag-match", nil, pageNodeKind())

	updatePage := func(page *apiPage, title, slug, content string, tags []string) {
		payload := map[string]interface{}{
			"version": page.Version,
			"title":   title,
			"slug":    slug,
			"content": content,
			"tags":    tags,
		}
		body, _ := json.Marshal(payload)
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
		}
	}

	updatePage(reactPage, "React Tag Match", "react-tag-match", "Body without search token.", []string{"react"})
	updatePage(plainPage, "Plain Tag Match", "plain-tag-match", "Body without search token.", []string{"docs"})

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/search?tags=react", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Count     int `json:"count"`
		TagFacets []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"tag_facets"`
		Items []struct {
			PageID string `json:"page_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid search response JSON: %v", err)
	}

	if resp.Count != 1 {
		t.Fatalf("expected 1 tag-only result, got %d", resp.Count)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("expected 1 tag-only item, got %d", len(resp.Items))
	}
	if resp.Items[0].PageID != reactPage.ID {
		t.Fatalf("expected tag-only page %q, got %#v", reactPage.ID, resp.Items)
	}
	if len(resp.TagFacets) != 1 || resp.TagFacets[0].Tag != "react" || resp.TagFacets[0].Count != 1 {
		t.Fatalf("expected tag facets to contain only react=1, got %#v", resp.TagFacets)
	}
}

func TestSearchEndpoint_NormalizesTagOnlyPaginationBounds(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "React Tag Match", "react-tag-match-bounds", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "React Tag Match",
		"slug":    "react-tag-match-bounds",
		"content": "Body without search token.",
		"tags":    []string{"react"},
	}
	body, _ := json.Marshal(payload)
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	boundsRec := authenticatedRequest(t, router, http.MethodGet, "/api/search?tags=react&offset=-1&limit=0", nil)
	if boundsRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", boundsRec.Code, boundsRec.Body.String())
	}

	var resp struct {
		Count  int `json:"count"`
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
		Items  []struct {
			PageID string `json:"page_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(boundsRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid search response JSON: %v", err)
	}

	if resp.Count != 1 {
		t.Fatalf("expected 1 tag-only result, got %d", resp.Count)
	}
	if resp.Offset != 0 {
		t.Fatalf("expected offset to normalize to 0, got %d", resp.Offset)
	}
	if resp.Limit != 20 {
		t.Fatalf("expected limit to normalize to 20, got %d", resp.Limit)
	}
	if len(resp.Items) != 1 || resp.Items[0].PageID != page.ID {
		t.Fatalf("expected normalized request to return page %q, got %#v", page.ID, resp.Items)
	}
}

func TestSearchEndpoint_TagFacetsShrinkWithAdditionalFilters(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	type searchResponse struct {
		Count     int `json:"count"`
		TagFacets []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"tag_facets"`
	}

	updatePage := func(page *apiPage, title, slug, content string, tags []string) {
		payload := map[string]interface{}{
			"version": page.Version,
			"title":   title,
			"slug":    slug,
			"content": content,
			"tags":    tags,
		}
		body, _ := json.Marshal(payload)
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
		}
	}

	pageOne := createPageViaAPI(t, router, "Facet Alpha", "facet-alpha", nil, pageNodeKind())
	pageTwo := createPageViaAPI(t, router, "Facet Beta", "facet-beta", nil, pageNodeKind())
	pageThree := createPageViaAPI(t, router, "Facet Gamma", "facet-gamma", nil, pageNodeKind())

	updatePage(pageOne, "Facet Alpha", "facet-alpha", "Body with facet token.", []string{"alpha", "shared"})
	updatePage(pageTwo, "Facet Beta", "facet-beta", "Body with facet token.", []string{"beta", "shared"})
	updatePage(pageThree, "Facet Gamma", "facet-gamma", "Body with facet token.", []string{"alpha", "shared", "narrow"})

	baseRec := authenticatedRequest(t, router, http.MethodGet, "/api/search?q=facet%20token", nil)
	if baseRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", baseRec.Code, baseRec.Body.String())
	}

	var baseResp searchResponse
	if err := json.Unmarshal(baseRec.Body.Bytes(), &baseResp); err != nil {
		t.Fatalf("Invalid search response JSON: %v", err)
	}

	narrowRec := authenticatedRequest(t, router, http.MethodGet, "/api/search?q=facet%20token&tags=alpha", nil)
	if narrowRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", narrowRec.Code, narrowRec.Body.String())
	}

	var narrowResp searchResponse
	if err := json.Unmarshal(narrowRec.Body.Bytes(), &narrowResp); err != nil {
		t.Fatalf("Invalid filtered search response JSON: %v", err)
	}

	if baseResp.Count != 3 {
		t.Fatalf("expected 3 base results, got %d", baseResp.Count)
	}
	if narrowResp.Count != 2 {
		t.Fatalf("expected 2 narrowed results, got %d", narrowResp.Count)
	}

	baseFacets := map[string]int{}
	for _, facet := range baseResp.TagFacets {
		baseFacets[facet.Tag] = facet.Count
	}
	narrowFacets := map[string]int{}
	for _, facet := range narrowResp.TagFacets {
		narrowFacets[facet.Tag] = facet.Count
	}

	if len(baseFacets) != 4 {
		t.Fatalf("expected 4 base facets, got %#v", baseResp.TagFacets)
	}
	if len(narrowFacets) != 3 {
		t.Fatalf("expected 3 narrowed facets, got %#v", narrowResp.TagFacets)
	}
	if baseFacets["beta"] != 1 {
		t.Fatalf("expected base facets to include beta=1, got %#v", baseResp.TagFacets)
	}
	if _, ok := narrowFacets["beta"]; ok {
		t.Fatalf("expected beta to disappear after narrowing, got %#v", narrowResp.TagFacets)
	}
	if narrowFacets["alpha"] != 2 || narrowFacets["shared"] != 2 || narrowFacets["narrow"] != 1 {
		t.Fatalf("unexpected narrowed facets: %#v", narrowResp.TagFacets)
	}
}

func TestGetPagesByTagsEndpoint_ReturnsExcerpt(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Excerpt Page", "excerpt-page", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "Excerpt Page",
		"slug":    "excerpt-page",
		"content": "# Heading\n\nThis is a tagged page with useful excerpt text and a [link](/docs) inside the content.",
		"tags":    []string{"react"},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	pagesRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags/pages?tags=react", nil)
	if pagesRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags pages endpoint, got %d - %s", pagesRec.Code, pagesRec.Body.String())
	}

	var pagesResp []map[string]interface{}
	if err := json.Unmarshal(pagesRec.Body.Bytes(), &pagesResp); err != nil {
		t.Fatalf("Invalid pages response JSON: %v", err)
	}

	if len(pagesResp) != 1 {
		t.Fatalf("expected 1 tagged page, got %#v", pagesResp)
	}

	excerpt, _ := pagesResp[0]["excerpt"].(string)
	if excerpt == "" {
		t.Fatalf("expected excerpt to be present, got %#v", pagesResp[0])
	}
	if strings.Contains(excerpt, "#") {
		t.Fatalf("expected excerpt without markdown heading markers, got %q", excerpt)
	}
	if strings.Contains(excerpt, "[link]") {
		t.Fatalf("expected excerpt without markdown link syntax, got %q", excerpt)
	}
	if !strings.Contains(excerpt, "This is a tagged page with useful excerpt text") {
		t.Fatalf("expected excerpt to contain page text, got %q", excerpt)
	}
}

func TestGetPagesByTagsEndpoint_AcceptsRepeatedTagsParams(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	pageA := createPageViaAPI(t, router, "Page A", "page-a", nil, pageNodeKind())
	pageB := createPageViaAPI(t, router, "Page B", "page-b", nil, pageNodeKind())

	updatePageTags := func(page *apiPage, title, slug string, tags []string) {
		payload := map[string]interface{}{
			"version": page.Version,
			"title":   title,
			"slug":    slug,
			"content": "# Content",
			"tags":    tags,
		}
		body, _ := json.Marshal(payload)
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
		}
	}

	updatePageTags(pageA, "Page A", "page-a", []string{"react", "typescript"})
	updatePageTags(pageB, "Page B", "page-b", []string{"react"})

	pagesRec := authenticatedRequest(t, router, http.MethodGet, "/api/tags/pages?tags=react&tags=typescript", nil)
	if pagesRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from tags pages endpoint, got %d - %s", pagesRec.Code, pagesRec.Body.String())
	}

	var pagesResp []map[string]interface{}
	if err := json.Unmarshal(pagesRec.Body.Bytes(), &pagesResp); err != nil {
		t.Fatalf("Invalid pages response JSON: %v", err)
	}

	if len(pagesResp) != 1 {
		t.Fatalf("expected 1 tagged page, got %#v", pagesResp)
	}
	if pagesResp[0]["title"] != "Page A" {
		t.Fatalf("expected Page A, got %#v", pagesResp[0])
	}
}

func TestUpdatePage_NotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"version":"stale-version","title":"Updated","slug":"updated","content":"New content"}`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/not-found-id", strings.NewReader(string(body)))
	if rec.Code != http.StatusNotFound {
		t.Errorf("Expected 404 for unknown page, got %d", rec.Code)
	}
}

func TestUpdatePage_SlugRemainsIfUnchanged(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a page
	created := createPageViaAPI(t, router, "Immutable Slug", "immutable-slug", nil, pageNodeKind())

	// Update title, but reuse slug
	payload := map[string]string{
		"version": created.Version,
		"title":   "Updated Title",
		"slug":    created.Slug,
		"content": "Updated content",
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+created.ID, strings.NewReader(string(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	var updated map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("Invalid response JSON: %v", err)
	}

	if updated["slug"] != created.Slug {
		t.Errorf("Expected slug to remain unchanged, got: %v", updated["slug"])
	}
}

func TestUpdatePage_PageAlreadyExists(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())
	createPageViaAPI(t, router, "Conflict Title", "conflict-title", nil, pageNodeKind())

	payload := map[string]string{
		"version": page.Version,
		"title":   "Conflict Title",
		"slug":    "conflict-title",
		"content": "Updated content",
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 Bad Request, got %d", rec.Code)
	}
}

func TestUpdatePage_InvalidJSON(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `this is not valid json`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/invalid-id", strings.NewReader(string(body)))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for invalid JSON, got %d", rec.Code)
	}
}

func TestUpdatePage_MissingTitle(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"version":"required","slug":"updated","content":"New content"}`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/missing-title", strings.NewReader(string(body)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for missing title, got %d", rec.Code)
	}
}

func TestUpdatePage_MissingSlug(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"version":"required","title":"Updated","content":"New content"}`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/missing-slug", strings.NewReader(string(body)))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for missing slug, got %d", rec.Code)
	}
}

func TestUpdatePage_InvalidProperties(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	page := createPageViaAPI(t, router, "Original Title", "original-title", nil, pageNodeKind())

	payload := map[string]interface{}{
		"version": page.Version,
		"title":   "Updated Title",
		"slug":    "updated-title",
		"content": "Updated content",
		"properties": map[string]string{
			"leafwiki_hidden": "forbidden",
		},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+page.ID, strings.NewReader(string(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 Bad Request, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Error  string `json:"error"`
		Fields []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Invalid validation response JSON: %v", err)
	}

	if resp.Error != "validation_error" {
		t.Fatalf("expected validation_error, got %q", resp.Error)
	}

	gotFields := map[string]string{}
	for _, field := range resp.Fields {
		gotFields[field.Field] = field.Message
	}

	if gotFields["properties.leafwiki_hidden"] != "Property key is reserved" {
		t.Fatalf("expected reserved key validation error, got %#v", gotFields)
	}
}

func TestGetPageEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a page
	page := createPageViaAPI(t, router, "Welcome", "welcome", nil, pageNodeKind())
	writePageMarkdownForTest(t, w, page, `---
leafwiki_id: `+page.ID+`
leafwiki_title: Welcome
tags:
  - alpha
  - beta
priority: 2
published: true
owners:
  - alice
  - bob
---
# Welcome
Body
`)

	// Get page
	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/"+page.ID, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse JSON: %v", err)
	}

	if resp["id"] == nil {
		t.Errorf("Expected id in response, got: %v", resp)
	}

	if resp["title"] != page.Title {
		t.Errorf("Expected title in response, got: %v", resp)
	}

	if resp["slug"] != page.Slug {
		t.Errorf("Expected slug in response, got: %v", resp)
	}

	tagsValue, ok := resp["tags"].([]interface{})
	if !ok || len(tagsValue) != 2 || tagsValue[0] != "alpha" || tagsValue[1] != "beta" {
		t.Fatalf("Expected tags in response, got %#v", resp["tags"])
	}

	// Only string scalar properties are returned; numbers, booleans, and lists are excluded.
	propertiesValue, ok := resp["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected properties map in response, got %#v", resp["properties"])
	}
	if _, exists := propertiesValue["priority"]; exists {
		t.Fatalf("Numeric property must not be returned, got %#v", propertiesValue)
	}
	if _, exists := propertiesValue["published"]; exists {
		t.Fatalf("Boolean property must not be returned, got %#v", propertiesValue)
	}
	if _, exists := propertiesValue["owners"]; exists {
		t.Fatalf("List property must not be returned, got %#v", propertiesValue)
	}
}

func TestGetPageEndpoint_NotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/not-found-id", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestGetPageEndpoint_MissingID(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestGetPageByPathEndpoint_MissingPath(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path", nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestGetPageByPathEndpoint_NotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path?path=does-not-exist", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestGetPageByPathEndpoint_PageReturnsNoChildren(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a standalone page (no children – adding children auto-converts it to a section)
	createPageViaAPI(t, router, "My Page", "my-page", nil, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path?path=my-page", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse JSON: %v", err)
	}

	// Page kind (depth=0): the node must be returned with children absent or null
	if resp["kind"] != "page" {
		t.Errorf("Expected kind 'page', got: %v", resp["kind"])
	}
	if children, ok := resp["children"]; ok && children != nil {
		t.Errorf("Expected no children for page kind (depth=0), got: %v", children)
	}
}

func TestGetPageByPathEndpoint_SectionReturnsDirectChildrenOnly(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	sectionKind := tree.NodeKindSection

	// Create a section with a child page that itself has a grandchild
	section := createPageViaAPI(t, router, "My Section", "my-section", nil, &sectionKind)
	child := createPageViaAPI(t, router, "Child Page", "child-page", &section.ID, pageNodeKind())
	createPageViaAPI(t, router, "Grandchild Page", "grandchild-page", &child.ID, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path?path=my-section", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d - %s", rec.Code, rec.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse JSON: %v", err)
	}

	// Section kind (depth=1): direct children must be present
	children, ok := resp["children"].([]interface{})
	if !ok || len(children) == 0 {
		t.Fatalf("Expected direct children for section kind (depth=1), got: %v", resp["children"])
	}

	// Grandchildren must be absent or null (depth=1 means children's children are not included)
	firstChild, ok := children[0].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected child to be an object, got: %v", children[0])
	}
	if grandchildren, ok := firstChild["children"]; ok && grandchildren != nil {
		t.Errorf("Expected no grandchildren for section kind (depth=1), got: %v", grandchildren)
	}
}

func TestGetPageByPathEndpoint_ReturnsTagsAndProperties(t *testing.T) {
	sectionKind := tree.NodeKindSection
	frontmatter := func(id, title string) string {
		return "---\nleafwiki_id: " + id + "\nleafwiki_title: " + title + `
tags:
  - Alpha
  - beta
status: published
meta:
  owner: alice
priority: 2
---
# Body
`
	}

	tests := []struct {
		name           string
		kind           *tree.NodeKind
		markdownFile   func(storageDir string, page *apiPage) string
		withMetadata   bool
		wantRawSnippet []string
	}{
		{
			name: "page with frontmatter",
			kind: pageNodeKind(),
			markdownFile: func(storageDir string, page *apiPage) string {
				return filepath.Join(storageDir, "root", filepath.FromSlash(page.Path)+".md")
			},
			withMetadata:   true,
			wantRawSnippet: []string{`"tags":["alpha","beta"]`},
		},
		{
			name: "section with frontmatter",
			kind: &sectionKind,
			markdownFile: func(storageDir string, page *apiPage) string {
				return filepath.Join(storageDir, "root", filepath.FromSlash(page.Path), "index.md")
			},
			withMetadata:   true,
			wantRawSnippet: []string{`"tags":["alpha","beta"]`},
		},
		{
			name:           "page without frontmatter serializes empty tags and properties",
			kind:           pageNodeKind(),
			wantRawSnippet: []string{`"tags":[]`, `"properties":{}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := createWikiTestInstance(t)
			defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
			router := createRouterTestInstance(w, t)

			page := createPageViaAPI(t, router, "Meta", "meta", nil, tt.kind)
			if tt.withMetadata {
				target := tt.markdownFile(w.GetStorageDir(), page)
				if err := os.WriteFile(target, []byte(frontmatter(page.ID, "Meta")), 0o644); err != nil {
					t.Fatalf("WriteFile(%s) failed: %v", target, err)
				}
			}

			rec := authenticatedRequest(t, router, http.MethodGet, "/api/pages/by-path?path=meta", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("Expected status 200, got %d - %s", rec.Code, rec.Body.String())
			}
			for _, snippet := range tt.wantRawSnippet {
				if !strings.Contains(rec.Body.String(), snippet) {
					t.Errorf("expected response to contain %s, got %s", snippet, rec.Body.String())
				}
			}

			var resp apiPage
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("Failed to parse JSON: %v", err)
			}
			if resp.Kind != *tt.kind {
				t.Errorf("kind = %q, want %q", resp.Kind, *tt.kind)
			}
			if !tt.withMetadata {
				return
			}
			wantProps := map[string]interface{}{"status": "published", "meta.owner": "alice"}
			if len(resp.Properties) != len(wantProps) {
				t.Fatalf("properties = %#v, want %#v", resp.Properties, wantProps)
			}
			for key, want := range wantProps {
				if resp.Properties[key] != want {
					t.Errorf("properties[%q] = %#v, want %#v", key, resp.Properties[key], want)
				}
			}
		})
	}
}

// TestGetPageEndpoints_UnusualFrontmatter_ReturnsSameMetadata pins the exact tags/properties JSON
// that GET /api/pages/:id and GET /api/pages/by-path return for unusual
// frontmatter; both endpoints must agree.
func TestGetPageEndpoints_UnusualFrontmatter_ReturnsSameMetadata(t *testing.T) {
	tests := []struct {
		name      string
		extraYAML string // appended after the leafwiki_* system keys
		rawBody   string // replaces the whole file when set
		wantTags  string
		wantProps string
		// wantStatus defaults to 200. Invalid YAML already fails while the
		// tree reads the page content, before metadata is extracted.
		wantStatus int
	}{
		{
			name:      "only tags",
			extraYAML: "tags:\n  - One\n  - two\n",
			wantTags:  `"tags":["one","two"]`,
			wantProps: `"properties":{}`,
		},
		{
			name:      "tags key in upper case",
			extraYAML: "Tags:\n  - X\n",
			wantTags:  `"tags":["x"]`,
			wantProps: `"properties":{}`,
		},
		{
			name:      "tags as scalar are ignored",
			extraYAML: "tags: single\n",
			wantTags:  `"tags":[]`,
			wantProps: `"properties":{}`,
		},
		{
			name:      "list, number, bool and multiline properties are skipped",
			extraYAML: "list:\n  - a\n  - b\nnum: 3\nflag: true\nmulti: |\n  l1\n  l2\nkeep: yes please\n",
			wantTags:  `"tags":[]`,
			wantProps: `"properties":{"keep":"yes please"}`,
		},
		{
			name:      "nested properties are flattened without leafwiki children",
			extraYAML: "meta:\n  owner: alice\n  leafwiki_hidden: x\n  deep:\n    level: two\n",
			wantTags:  `"tags":[]`,
			wantProps: `"properties":{"meta.deep.level":"two","meta.owner":"alice"}`,
		},
		{
			name:      "unicode keys, values and tags",
			extraYAML: "tags:\n  - Über\n  - 日本\ngröße: groß\n\"emoji 🎉\": \"ja ✓\"\n",
			wantTags:  `"tags":["über","日本"]`,
			wantProps: `"properties":{"emoji 🎉":"ja ✓","größe":"groß"}`,
		},
		{
			name:      "unknown leafwiki_ system key is excluded",
			extraYAML: "leafwiki_future: secret\nstatus: ok\n",
			wantTags:  `"tags":[]`,
			wantProps: `"properties":{"status":"ok"}`,
		},
		{
			name:       "invalid frontmatter fails the content read",
			rawBody:    "---\ntags: [unclosed\nstatus: : :\n---\n# Body\n",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:      "unterminated frontmatter yields empty metadata",
			rawBody:   "---\ntags:\n  - a\n# Body without closing fence\n",
			wantTags:  `"tags":[]`,
			wantProps: `"properties":{}`,
		},
	}

	// One instance for all rows keeps this test cheap; each row owns its page.
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slug := fmt.Sprintf("meta-%d", i)
			page := createPageViaAPI(t, router, "Meta", slug, nil, pageNodeKind())
			content := tt.rawBody
			if content == "" {
				content = "---\nleafwiki_id: " + page.ID + "\nleafwiki_title: Meta\n" + tt.extraYAML + "---\n# Body\n"
			}
			target := filepath.Join(w.GetStorageDir(), "root", slug+".md")
			if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%s) failed: %v", target, err)
			}

			wantStatus := tt.wantStatus
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			for _, url := range []string{"/api/pages/" + page.ID, "/api/pages/by-path?path=" + slug} {
				rec := authenticatedRequest(t, router, http.MethodGet, url, nil)
				if rec.Code != wantStatus {
					t.Fatalf("GET %s: expected %d, got %d - %s", url, wantStatus, rec.Code, rec.Body.String())
				}
				if wantStatus != http.StatusOK {
					continue
				}
				body := rec.Body.String()
				for _, want := range []string{tt.wantTags, tt.wantProps} {
					if !strings.Contains(body, want) {
						t.Errorf("GET %s: expected %s in %s", url, want, body)
					}
				}
			}
		})
	}
}

func TestGetPageEndpoints_BlankIdentifier_ReturnsBadRequest(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		wantCode string
	}{
		{name: "whitespace id", url: "/api/pages/%20%20", wantCode: "page_missing_id"},
		{name: "empty path", url: "/api/pages/by-path?path=", wantCode: "page_missing_path"},
		{name: "whitespace path", url: "/api/pages/by-path?path=%20", wantCode: "page_missing_path"},
	}

	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := authenticatedRequest(t, router, http.MethodGet, tt.url, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d - %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"`+tt.wantCode+`"`) {
				t.Errorf("expected error code %q, got %s", tt.wantCode, rec.Body.String())
			}
		})
	}
}

// TestGetPageEndpoints_Section_ChildDepthPerEndpoint pins that by-path returns a
// section with direct children only while by-id returns the full subtree,
// and that the children never carry the parent's or their own metadata.
func TestGetPageEndpoints_Section_ChildDepthPerEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	sectionKind := tree.NodeKindSection
	section := createPageViaAPI(t, router, "Docs", "docs", nil, &sectionKind)
	child := createPageViaAPI(t, router, "Child", "child", &section.ID, pageNodeKind())
	createPageViaAPI(t, router, "Grand", "grand", &child.ID, pageNodeKind())

	childFile := filepath.Join(w.GetStorageDir(), "root", "docs", "child", "index.md")
	if _, err := os.Stat(childFile); err != nil {
		t.Fatalf("expected child converted to section at %s: %v", childFile, err)
	}
	childContent := "---\nleafwiki_id: " + child.ID + "\nleafwiki_title: Child\ntags:\n  - childtag\nowner: bob\n---\n# Child\n"
	if err := os.WriteFile(childFile, []byte(childContent), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	sectionFile := filepath.Join(w.GetStorageDir(), "root", "docs", "index.md")
	sectionContent := "---\nleafwiki_id: " + section.ID + "\nleafwiki_title: Docs\ntags:\n  - sectiontag\n---\n# Docs\n"
	if err := os.WriteFile(sectionFile, []byte(sectionContent), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	tests := []struct {
		name           string
		url            string
		wantGrandchild bool
	}{
		{name: "by path", url: "/api/pages/by-path?path=docs", wantGrandchild: false},
		{name: "by id", url: "/api/pages/" + section.ID, wantGrandchild: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := authenticatedRequest(t, router, http.MethodGet, tt.url, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d - %s", rec.Code, rec.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("Failed to parse JSON: %v", err)
			}
			if !strings.Contains(rec.Body.String(), `"tags":["sectiontag"]`) || !strings.Contains(rec.Body.String(), `"properties":{}`) {
				t.Errorf("expected section's own metadata, got %s", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "childtag") || strings.Contains(rec.Body.String(), "bob") {
				t.Errorf("child metadata must not leak into the response, got %s", rec.Body.String())
			}
			children, ok := resp["children"].([]interface{})
			if !ok || len(children) != 1 {
				t.Fatalf("expected one child, got %v", resp["children"])
			}
			first := children[0].(map[string]interface{})
			grand, _ := first["children"].([]interface{})
			if got := len(grand) == 1; got != tt.wantGrandchild {
				t.Errorf("grandchild present = %v, want %v (children: %v)", got, tt.wantGrandchild, first["children"])
			}
		})
	}
}

func TestGetPagePermalinkEndpoint_ReturnsCurrentPath(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	docs := createPageViaAPI(t, router, "Docs", "docs", nil, pageNodeKind())
	guide := createPageViaAPI(t, router, "Guide", "guide", &docs.ID, pageNodeKind())
	archive := createPageViaAPI(t, router, "Archive", "archive", nil, pageNodeKind())

	movePayload := `{"version":"` + guide.Version + `","parentId":"` + archive.ID + `"}`
	moveRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+guide.ID+"/move", strings.NewReader(movePayload))
	if moveRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on move, got %d - %s", moveRec.Code, moveRec.Body.String())
	}

	guide = getPageByPathViaAPI(t, router, "archive/guide")

	updatePayload := `{"version":"` + guide.Version + `","title":"User Guide","slug":"user-guide","content":""}`
	updateRec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+guide.ID, strings.NewReader(updatePayload))
	if updateRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on update, got %d - %s", updateRec.Code, updateRec.Body.String())
	}

	target := getPermalinkTargetViaAPI(t, router, guide.ID)
	if target.ID != guide.ID {
		t.Fatalf("expected ID %q, got %q", guide.ID, target.ID)
	}
	if target.Slug != "user-guide" {
		t.Fatalf("expected slug user-guide, got %q", target.Slug)
	}
	if target.Path != "archive/user-guide" {
		t.Fatalf("expected path archive/user-guide, got %q", target.Path)
	}
}

func TestGetPagePermalinkEndpoint_PublicAccessAllowsUnauthenticatedReads(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = publicaccess.NewEnvManaged(true)
	})

	page := createPageViaAPI(t, router, "Public Page", "public-page", nil, pageNodeKind())

	req := httptest.NewRequest(http.MethodGet, "/api/pages/permalink/"+page.ID, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d - %s", rec.Code, rec.Body.String())
	}

	var target apiPermalinkTarget
	if err := json.Unmarshal(rec.Body.Bytes(), &target); err != nil {
		t.Fatalf("Unmarshal(permalink response) failed: %v", err)
	}
	if target.Path != "public-page" {
		t.Fatalf("expected path public-page, got %q", target.Path)
	}
}

// TestReadRouteAccessMatrix pins the PR-2 refactor that collapsed the
// per-domain "public group vs authed group" fork into a single group gated by
// RequireAuthOrPublicRead. It asserts the auth *decision* (401 vs. not) for
// every read endpoint that used to be duplicated, across public on/off and
// anonymous/authenticated — without depending on seeded business data.
func TestReadRouteAccessMatrix(t *testing.T) {
	buildRouter := func(t *testing.T, public bool) (*httpinternal.Router, *wiki.Wiki) {
		t.Helper()
		w := createWikiTestInstance(t)
		t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
		router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
			o.PublicAccess = publicaccess.NewEnvManaged(public)
		})
		return router, w
	}

	// Every read endpoint that had a public/authed duplication before PR 2.
	// A bogus :id is fine — we only care that the auth gate, not the handler,
	// decides the outcome.
	readPaths := []string{
		"/api/tree",
		"/api/pages/bogus-id",
		"/api/pages/by-path?path=whatever",
		"/api/pages/by-title?title=whatever",
		"/api/pages/lookup?path=whatever",
		"/api/pages/permalink/bogus-id",
		"/api/pages/bogus-id/links",
		"/api/pages/bogus-id/assets",
		"/api/search?q=whatever",
		"/api/search/status",
		"/api/tags",
		"/api/tags/pages?tags=whatever",
		"/api/properties",
		"/api/properties/pages?key=k&value=v",
		"/assets/whatever.txt",
	}

	get := func(router http.Handler, path string, cookies []*http.Cookie) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	t.Run("PublicOff_Anonymous_Every401", func(t *testing.T) {
		router, _ := buildRouter(t, false)
		for _, p := range readPaths {
			if code := get(router, p, nil); code != http.StatusUnauthorized {
				t.Errorf("GET %s (public off, anon): want 401, got %d", p, code)
			}
		}
	})

	t.Run("PublicOn_Anonymous_Never401", func(t *testing.T) {
		router, _ := buildRouter(t, true)
		for _, p := range readPaths {
			if code := get(router, p, nil); code == http.StatusUnauthorized {
				t.Errorf("GET %s (public on, anon): want a non-401 business code, got 401", p)
			}
		}
	})

	for _, public := range []bool{false, true} {
		public := public
		t.Run(fmt.Sprintf("Public%v_Authenticated_Never401", public), func(t *testing.T) {
			router, _ := buildRouter(t, public)
			_, cookies := loginAdminAndGetCSRF(t, router)
			for _, p := range readPaths {
				if code := get(router, p, cookies); code == http.StatusUnauthorized {
					t.Errorf("GET %s (public=%v, authed): want a non-401 business code, got 401", p, public)
				}
			}
		})
	}

	// The collapse must not have loosened writes: an unauthenticated POST is
	// still rejected (401 missing auth, or 403 missing CSRF) in both modes.
	for _, public := range []bool{false, true} {
		public := public
		t.Run(fmt.Sprintf("Public%v_AnonymousWrite_StillRejected", public), func(t *testing.T) {
			router, _ := buildRouter(t, public)
			req := httptest.NewRequest(http.MethodPost, "/api/pages", strings.NewReader(`{"title":"x","slug":"x","parentId":"root"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Errorf("POST /api/pages (public=%v, anon): want 401/403, got %d", public, rec.Code)
			}
		})
	}
}

// routerWithPublicAccess wires the instance-settings registrar (the runtime
// public-mode toggle endpoint) into a test router, with the same
// publicaccess.Service backing both the toggle and the read-route gate. The
// pagedisplay service is an unrelated throwaway — these tests don't assert
// on it.
func routerWithPublicAccess(t *testing.T, w *wiki.Wiki, svc *publicaccess.Service) *httpinternal.Router {
	t.Helper()
	tocSvc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	w.SetInstanceSettingsRoutes(wikiinstancesettings.NewRoutes(svc, tocSvc, w.AuthService(), slog.Default()))
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = svc
	})
}

// routerWithTocDisplay wires the instance-settings registrar's toc-display
// toggle endpoint into a test router, with the same pagedisplay.Service
// backing both the toggle and /api/config. The public-access service is an
// unrelated throwaway — these tests don't assert on it.
func routerWithTocDisplay(t *testing.T, w *wiki.Wiki, svc *pagedisplay.Service) *httpinternal.Router {
	t.Helper()
	paSvc, err := publicaccess.NewSettingsManaged(t.TempDir())
	if err != nil {
		t.Fatalf("publicaccess.NewSettingsManaged: %v", err)
	}
	w.SetInstanceSettingsRoutes(wikiinstancesettings.NewRoutes(paSvc, svc, w.AuthService(), slog.Default()))
	return newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.PublicAccess = paSvc
		o.PageDisplay = svc
	})
}

// readConfigJSON fetches GET /api/config anonymously and decodes the body.
func readConfigJSON(t *testing.T, router http.Handler) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/config: %d", rec.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode /api/config: %v", err)
	}
	return m
}

func anonStatus(router http.Handler, method, path string) int {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code
}

// TestPublicAccessToggle_SettingsManaged_FlipsReadAccessOnTheSameEngine is the
// "no restart" regression pin: one *httpinternal.Router, an anonymous GET /api/tree
// goes 401 → 200 → 401 as the toggle endpoint is called.
func TestPublicAccessToggle_SettingsManaged_FlipsReadAccessOnTheSameEngine(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := publicaccess.NewSettingsManaged(t.TempDir())
	if err != nil {
		t.Fatalf("NewSettingsManaged: %v", err)
	}
	router := routerWithPublicAccess(t, w, svc)

	if code := anonStatus(router, http.MethodGet, "/api/tree"); code != http.StatusUnauthorized {
		t.Fatalf("before toggle: want 401, got %d", code)
	}

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":true}`))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"enabled":true}` {
		t.Fatalf("enable: want 200 {\"enabled\":true}, got %d %s", rec.Code, rec.Body.String())
	}

	if code := anonStatus(router, http.MethodGet, "/api/tree"); code != http.StatusOK {
		t.Fatalf("after enable: want 200 on the same engine, got %d", code)
	}

	rec = authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":false}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable: want 200, got %d %s", rec.Code, rec.Body.String())
	}

	if code := anonStatus(router, http.MethodGet, "/api/tree"); code != http.StatusUnauthorized {
		t.Fatalf("after disable: want 401 again, got %d", code)
	}
}

func TestPublicAccessToggle_ConfigEndpointReflectsTheChange(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := publicaccess.NewSettingsManaged(t.TempDir())
	if err != nil {
		t.Fatalf("NewSettingsManaged: %v", err)
	}
	router := routerWithPublicAccess(t, w, svc)

	cfg := readConfigJSON(t, router)
	if cfg["publicAccess"] != false || cfg["publicAccessEnvManaged"] != false {
		t.Fatalf("initial config: want publicAccess=false envManaged=false, got %v / %v", cfg["publicAccess"], cfg["publicAccessEnvManaged"])
	}

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":true}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}

	if cfg := readConfigJSON(t, router); cfg["publicAccess"] != true {
		t.Fatalf("after enable: want publicAccess=true, got %v", cfg["publicAccess"])
	}
}

func TestPublicAccessToggle_EnvManaged_Returns409AndDoesNotChange(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc := publicaccess.NewEnvManaged(false)
	router := routerWithPublicAccess(t, w, svc)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":true}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("want 409 for env-managed, got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), publicaccess.ErrCodeEnvManaged) {
		t.Fatalf("want error code %q in body, got %s", publicaccess.ErrCodeEnvManaged, rec.Body.String())
	}
	if code := anonStatus(router, http.MethodGet, "/api/tree"); code != http.StatusUnauthorized {
		t.Fatalf("env-managed stayed off, but anon tree is %d", code)
	}
}

func TestPublicAccessToggle_WriteFailure_Returns500AndDoesNotChange(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	dir := t.TempDir()
	svc, err := publicaccess.NewSettingsManaged(dir)
	if err != nil {
		t.Fatalf("NewSettingsManaged: %v", err)
	}
	// A directory at the file path makes the atomic rename fail on every OS.
	if err := os.Mkdir(filepath.Join(dir, "public-access.json"), 0o755); err != nil {
		t.Fatalf("mkdir at file path: %v", err)
	}
	router := routerWithPublicAccess(t, w, svc)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":true}`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("want 500 for a failed write, got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"public_access_update_failed"`) {
		t.Fatalf("want error code public_access_update_failed in body, got %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "public-access.json") {
		t.Fatalf("response leaks the underlying write error: %s", rec.Body.String())
	}
	if code := anonStatus(router, http.MethodGet, "/api/tree"); code != http.StatusUnauthorized {
		t.Fatalf("failed write left public access on: anon tree is %d", code)
	}
}

func TestPublicAccessToggle_RequiresAdmin(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := publicaccess.NewSettingsManaged(t.TempDir())
	if err != nil {
		t.Fatalf("NewSettingsManaged: %v", err)
	}
	router := routerWithPublicAccess(t, w, svc)

	// Anonymous → 401.
	if code := anonStatus(router, http.MethodPut, "/api/admin/settings/public-access"); code != http.StatusUnauthorized {
		t.Fatalf("anon PUT: want 401, got %d", code)
	}

	// Editor → 403.
	authenticatedRequest(t, router, http.MethodPost, "/api/users",
		strings.NewReader(`{"username":"ed","email":"ed@example.com","password":"editorpass","role":"editor"}`))
	rec := authenticatedRequestAs(t, router, "ed", "editorpass", http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(`{"enabled":true}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("editor PUT: want 403, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestPublicAccessToggle_BadPayload_Returns400(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := publicaccess.NewSettingsManaged(t.TempDir())
	if err != nil {
		t.Fatalf("NewSettingsManaged: %v", err)
	}
	router := routerWithPublicAccess(t, w, svc)

	for _, body := range []string{`{}`, `{"enabled":"yes"}`, `not json`} {
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/public-access", strings.NewReader(body))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("payload %q: want 400, got %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestTocDisplayToggle_ConfigEndpointReflectsTheChangeOnTheSameEngine(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	if cfg := readConfigJSON(t, router); cfg["alwaysShowToc"] != false {
		t.Fatalf("initial config: want alwaysShowToc=false, got %v", cfg["alwaysShowToc"])
	}

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/toc-display", strings.NewReader(`{"alwaysShow":true}`))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"alwaysShow":true}` {
		t.Fatalf("enable: want 200 {\"alwaysShow\":true}, got %d %s", rec.Code, rec.Body.String())
	}

	if cfg := readConfigJSON(t, router); cfg["alwaysShowToc"] != true {
		t.Fatalf("after enable: want alwaysShowToc=true, got %v", cfg["alwaysShowToc"])
	}

	rec = authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/toc-display", strings.NewReader(`{"alwaysShow":false}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable: want 200, got %d %s", rec.Code, rec.Body.String())
	}

	if cfg := readConfigJSON(t, router); cfg["alwaysShowToc"] != false {
		t.Fatalf("after disable: want alwaysShowToc=false, got %v", cfg["alwaysShowToc"])
	}
}

func TestTocDisplayToggle_RequiresAdmin(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	// Anonymous → 401.
	if code := anonStatus(router, http.MethodPut, "/api/admin/settings/toc-display"); code != http.StatusUnauthorized {
		t.Fatalf("anon PUT: want 401, got %d", code)
	}

	// Editor → 403.
	authenticatedRequest(t, router, http.MethodPost, "/api/users",
		strings.NewReader(`{"username":"ed2","email":"ed2@example.com","password":"editorpass","role":"editor"}`))
	rec := authenticatedRequestAs(t, router, "ed2", "editorpass", http.MethodPut, "/api/admin/settings/toc-display", strings.NewReader(`{"alwaysShow":true}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("editor PUT: want 403, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestTocDisplayToggle_BadPayload_Returns400(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	for _, body := range []string{`{}`, `{"alwaysShow":"yes"}`, `not json`} {
		rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/toc-display", strings.NewReader(body))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("payload %q: want 400, got %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestContentWidthSetting_ConfigEndpointReflectsTheChange(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	if cfg := readConfigJSON(t, router); cfg["contentWidth"] != "default" || cfg["alwaysShowToc"] != false {
		t.Fatalf("initial config: want contentWidth=default alwaysShowToc=false, got %v / %v", cfg["contentWidth"], cfg["alwaysShowToc"])
	}

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/content-width", strings.NewReader(`{"contentWidth":"wide"}`))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"contentWidth":"wide"}` {
		t.Fatalf("set wide: want 200 {\"contentWidth\":\"wide\"}, got %d %s", rec.Code, rec.Body.String())
	}
	if cfg := readConfigJSON(t, router); cfg["contentWidth"] != "wide" {
		t.Fatalf("after set: want contentWidth=wide, got %v", cfg["contentWidth"])
	}
}

func TestContentWidthSetting_RequiresAdmin(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	if code := anonStatus(router, http.MethodPut, "/api/admin/settings/content-width"); code != http.StatusUnauthorized {
		t.Fatalf("anon PUT: want 401, got %d", code)
	}

	authenticatedRequest(t, router, http.MethodPost, "/api/users",
		strings.NewReader(`{"username":"ed3","email":"ed3@example.com","password":"editorpass","role":"editor"}`))
	rec := authenticatedRequestAs(t, router, "ed3", "editorpass", http.MethodPut, "/api/admin/settings/content-width", strings.NewReader(`{"contentWidth":"wide"}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("editor PUT: want 403, got %d %s", rec.Code, rec.Body.String())
	}
	if got := svc.Settings().ContentWidth; got != pagedisplay.ContentWidthDefault {
		t.Fatalf("content width changed by a rejected request: %q", got)
	}
}

func TestContentWidthSetting_BadPayload_Returns400(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	router := routerWithTocDisplay(t, w, svc)

	tests := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "missing field", body: `{}`, wantCode: "instance_settings_invalid_payload"},
		{name: "wrong type", body: `{"contentWidth":true}`, wantCode: "instance_settings_invalid_payload"},
		{name: "not json", body: `not json`, wantCode: "instance_settings_invalid_payload"},
		{name: "unknown width", body: `{"contentWidth":"huge"}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "empty width", body: `{"contentWidth":""}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "null width", body: `{"contentWidth":null}`, wantCode: "instance_settings_invalid_payload"},
		{name: "capitalised width", body: `{"contentWidth":"Wide"}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "leading space", body: `{"contentWidth":" wide"}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "trailing newline", body: `{"contentWidth":"wide\n"}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "html in width", body: `{"contentWidth":"<script>alert(1)</script>"}`, wantCode: pagedisplay.ErrCodeInvalidContentWidth},
		{name: "array", body: `{"contentWidth":["wide"]}`, wantCode: "instance_settings_invalid_payload"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := authenticatedRequest(t, router, http.MethodPut, "/api/admin/settings/content-width", strings.NewReader(tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("payload %q: want 400, got %d %s", tc.body, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
				t.Fatalf("payload %q: want error code %q, got %s", tc.body, tc.wantCode, rec.Body.String())
			}
		})
	}
	if got := svc.Settings().ContentWidth; got != pagedisplay.ContentWidthDefault {
		t.Fatalf("content width changed by rejected requests: %q", got)
	}
}

// Bearer API keys follow role(user) ∩ role(key) on the display-settings
// routes too: only an admin-scoped key owned by an admin may change them,
// and the content-width route answers exactly like its toc-display sibling.
func TestContentWidthSetting_APIKey_OnlyAdminKeyOfAdminMayChange(t *testing.T) {
	w, router, svc := routerWithDisplayAPIKeys(t)

	tests := []struct {
		name     string
		userRole string
		keyRole  string
		want     int
	}{
		{name: "viewer key of a viewer", userRole: coreauth.RoleViewer, keyRole: coreauth.RoleViewer, want: http.StatusForbidden},
		{name: "editor key of an editor", userRole: coreauth.RoleEditor, keyRole: coreauth.RoleEditor, want: http.StatusForbidden},
		{name: "viewer key of an admin", userRole: coreauth.RoleAdmin, keyRole: coreauth.RoleViewer, want: http.StatusForbidden},
		{name: "editor key of an admin", userRole: coreauth.RoleAdmin, keyRole: coreauth.RoleEditor, want: http.StatusForbidden},
		{name: "admin key of an admin", userRole: coreauth.RoleAdmin, keyRole: coreauth.RoleAdmin, want: http.StatusOK},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			secret := createAPIKeyFor(t, w, router, fmt.Sprintf("cwkey%d", i), tc.userRole, tc.keyRole)

			tocRec := httptest.NewRecorder()
			router.ServeHTTP(tocRec, bearerJSONRequest(http.MethodPut, "/api/admin/settings/toc-display", secret, `{"alwaysShow":false}`))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, bearerJSONRequest(http.MethodPut, "/api/admin/settings/content-width", secret, `{"contentWidth":"wide"}`))

			if rec.Code != tc.want {
				t.Fatalf("content-width: want %d, got %d %s", tc.want, rec.Code, rec.Body.String())
			}
			if rec.Code != tocRec.Code {
				t.Fatalf("content-width answered %d, toc-display %d for the same key", rec.Code, tocRec.Code)
			}
			wantWidth := pagedisplay.ContentWidthDefault
			if tc.want == http.StatusOK {
				wantWidth = pagedisplay.ContentWidthWide
			}
			if got := svc.Settings().ContentWidth; got != wantWidth {
				t.Fatalf("content width after request = %q, want %q", got, wantWidth)
			}
		})
	}
}

// Anonymous visitors of a public wiki render pages with the admin's width:
// /api/config must carry it whether public access is on or off.
func TestContentWidthSetting_AnonymousConfig_CarriesWidthWithOrWithoutPublicAccess(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	svc, err := pagedisplay.New(t.TempDir())
	if err != nil {
		t.Fatalf("pagedisplay.New: %v", err)
	}
	if err := svc.SetContentWidth(pagedisplay.ContentWidthWide); err != nil {
		t.Fatalf("SetContentWidth: %v", err)
	}
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%v", public), func(t *testing.T) {
			router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
				o.PublicAccess = publicaccess.Fixed(public)
				o.PageDisplay = svc
			})
			cfg := readConfigJSON(t, router)
			if cfg["contentWidth"] != pagedisplay.ContentWidthWide || cfg["publicAccess"] != public {
				t.Fatalf("anonymous config: want contentWidth=wide publicAccess=%v, got %v / %v", public, cfg["contentWidth"], cfg["publicAccess"])
			}
		})
	}
}

func TestMovePageEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create two pages a and b
	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())
	b := createPageViaAPI(t, router, "Section B", "section-b", nil, pageNodeKind())

	// Move a under b
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+a.ID+"/move", strings.NewReader(`{"version":"`+a.Version+`","parentId":"`+b.ID+`"}`))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	// Check if a is now a child of b
	movedParent := getPageByPathViaAPI(t, router, "section-b")
	if len(movedParent.Children) != 1 || movedParent.Children[0].ID != a.ID {
		t.Errorf("Expected page to be moved under new parent")
	}
}

func TestMovePageEndpoint_NotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/not-found-id/move", strings.NewReader(`{"version":"missing","parentId":"root"}`))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestMovePageEndpoint_InvalidJSON(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/invalid-id/move", strings.NewReader(`this is not valid json`))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestMovePageEndpoint_MissingParentID(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/missing-parent/move", strings.NewReader(`{"version":"missing","parentId":""}`))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestMovePageEndpoint_ParentNotFound(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+a.ID+"/move", strings.NewReader(`{"version":"`+a.Version+`","parentId":"not-found-id"}`))

	t.Logf("Response: %s", rec.Body.String())
	t.Logf("Response Code: %d", rec.Code)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", rec.Code)
	}
}

func TestMovePageEndpoint_CircularReference(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())
	b := createPageViaAPI(t, router, "Section B", "section-b", &a.ID, pageNodeKind())

	// Verschiebe a → unter b
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+b.ID+"/move", strings.NewReader(`{"version":"`+b.Version+`","parentId":"`+a.ID+`"}`))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestMovePage_FailsIfTargetAlreadyHasPageWithSameSlug(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())
	createPageViaAPI(t, router, "Section B", "section-b", nil, pageNodeKind())

	// Create Conflict Page in b
	conflictPage := createPageViaAPI(t, router, "Section B", "section-b", &a.ID, pageNodeKind())

	// move conflictPage under root (where section-b already exists)
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+conflictPage.ID+"/move", strings.NewReader(`{"version":"`+conflictPage.Version+`","parentId":"root"}`))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestMovePage_InTheSamePlace(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/"+a.ID+"/move", strings.NewReader(`{"version":"`+a.Version+`","parentId":"root"}`))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", rec.Code)
	}
}

func TestSortPagesEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create pages
	page1 := createPageViaAPI(t, router, "Page 1", "page-1", nil, pageNodeKind())
	page2 := createPageViaAPI(t, router, "Page 2", "page-2", nil, pageNodeKind())
	page3 := createPageViaAPI(t, router, "Page 3", "page-3", nil, pageNodeKind())
	welcomePage := getPageByPathViaAPI(t, router, "welcome-to-leafwiki")
	deletePageViaAPI(t, router, welcomePage.ID, welcomePage.Version, false)

	// Sort pages
	payload := map[string]interface{}{
		"orderedIds": []string{page3.ID, page1.ID, page2.ID},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequest(t, router, http.MethodPut, "/api/pages/root/sort", strings.NewReader(string(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse JSON: %v", err)
	}

	if resp["message"] != "Pages sorted successfully" {
		t.Errorf("Expected success message, got: %v", resp["message"])
	}

	root := getTreeViaAPI(t, router)
	if len(root.Children) != 3 {
		t.Fatalf("Expected 3 children in root, got: %d", len(root.Children))
	}

	if root.Children[0].ID != page3.ID {
		t.Errorf("Expected first child to be page 3, got: %v", root.Children[0].ID)
	}
	if root.Children[1].ID != page1.ID {
		t.Errorf("Expected second child to be page 1, got: %v", root.Children[1].ID)
	}
	if root.Children[2].ID != page2.ID {
		t.Errorf("Expected third child to be page 2, got: %v", root.Children[2].ID)
	}
}

func TestAuthLoginEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"identifier": "admin", "password": "adminpassword"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for valid login, got %d", rec.Code)
	}

	res := rec.Result()
	defer test_utils.WrapCloseWithErrorCheck(res.Body.Close, t)

	// Prüfen, ob Cookies gesetzt wurden
	cookies := res.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies to be set on login")
	}
}

func TestAuthLogin_InvalidCredentials(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"identifier": "admin", "password": "wrong"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 Unauthorized for wrong credentials, got %d", rec.Code)
	}
}

func TestAuthRefreshToken(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	type authResponse struct {
		AccessTokenExpiresAt int64 `json:"accessTokenExpiresAt"`
	}

	// 1) Login
	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on login, got %d", loginRec.Code)
	}

	var loginPayload authResponse
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginPayload); err != nil {
		t.Fatalf("Expected valid login JSON response, got error: %v", err)
	}
	if loginPayload.AccessTokenExpiresAt <= time.Now().Unix() {
		t.Fatalf("Expected login response to include a future access token expiry, got %d", loginPayload.AccessTokenExpiresAt)
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)
	cookies := loginRes.Cookies()

	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies on login response, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}

	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	// call refresh token endpoint with cookies from login
	req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh-token", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", csrfToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on refresh, got %d - %s", rec.Code, rec.Body.String())
	}

	var refreshPayload authResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &refreshPayload); err != nil {
		t.Fatalf("Expected valid refresh JSON response, got error: %v", err)
	}
	if refreshPayload.AccessTokenExpiresAt <= time.Now().Unix() {
		t.Fatalf("Expected refresh response to include a future access token expiry, got %d", refreshPayload.AccessTokenExpiresAt)
	}

	// optional: check if new cookies are set
	refreshRes := rec.Result()
	defer test_utils.WrapCloseWithErrorCheck(refreshRes.Body.Close, t)
	newCookies := refreshRes.Cookies()
	if len(newCookies) == 0 {
		t.Fatalf("Expected new auth cookies on refresh")
	}
}

func TestCreateUserEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"username": "john", "email": "john@example.com", "password": "secret123", "role": "editor"}`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(body))

	if rec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created, got %d", rec.Code)
	}
}

func TestCreateUser_DuplicateEmailOrUsername(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create initial user
	payload := `{"username": "john", "email": "john@example.com", "password": "secret", "role": "editor"}`
	_ = authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(payload))

	// Attempt with duplicate username
	payloadDuplicate := `{"username": "john", "email": "john2@example.com", "password": "secret", "role": "editor"}`
	rec1 := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(payloadDuplicate))
	if rec1.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for duplicate username, got %d", rec1.Code)
	}

	// Attempt with duplicate email
	payloadDuplicateEmail := `{"username": "johnny", "email": "john@example.com", "password": "secret", "role": "editor"}`
	rec2 := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(payloadDuplicateEmail))
	if rec2.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for duplicate email, got %d", rec2.Code)
	}
}

func TestCreateUser_InvalidRole(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"username": "sam", "email": "sam@example.com", "password": "secret1234", "role": "undefined"}`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(body))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 Bad Request for invalid role, got %d", rec.Code)
	}
}

func TestCreateUser_WithViewerRole(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	body := `{"username": "vieweruser", "email": "viewer@example.com", "password": "secret1234", "role": "viewer"}`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(body))

	if rec.Code != http.StatusCreated {
		t.Errorf("Expected 201 Created for viewer role, got %d", rec.Code)
	}
}

func TestUpdateUser_RoleToViewer(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create user
	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	updatePayload := map[string]string{
		"username": "jane-updated",
		"email":    "jane-updated@example.com",
		"password": "newpassword",
		"role":     "viewer",
	}
	data, _ := json.Marshal(updatePayload)
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/users/"+user["id"].(string), strings.NewReader(string(data)))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for user update, got %d", rec.Code)
	}
}

func TestViewer_CannotCreatePage(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser", "email": "viewer@example.com", "password": "viewerpass", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// Try to create a page as viewer
	pageBody := `{"title": "Test Page", "slug": "test-page"}`
	rec := authenticatedRequestAs(t, router, "vieweruser", "viewerpass", http.MethodPost, "/api/pages", strings.NewReader(pageBody))

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer creating page, got %d", rec.Code)
	}
}

func TestViewer_CannotUploadAsset(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser2", "email": "viewer2@example.com", "password": "viewerpass2", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// First create a page as admin to have a page ID
	pageBody := `{"title": "Test Page for Assets", "slug": "test-page-assets"}`
	pageResp := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(pageBody))
	var page map[string]interface{}
	_ = json.Unmarshal(pageResp.Body.Bytes(), &page)
	pageID := page["id"].(string)

	// Try to upload an asset as viewer
	rec := authenticatedRequestAs(t, router, "vieweruser2", "viewerpass2", http.MethodPost, "/api/pages/"+pageID+"/assets", strings.NewReader(""))

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer uploading asset, got %d", rec.Code)
	}
}

func TestViewer_CannotUpdatePage(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser3", "email": "viewer3@example.com", "password": "viewerpass3", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// First create a page as admin
	pageBody := `{"title": "Test Page to Update", "slug": "test-page-update"}`
	pageResp := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(pageBody))
	var page map[string]interface{}
	_ = json.Unmarshal(pageResp.Body.Bytes(), &page)
	pageID := page["id"].(string)

	// Try to update the page as viewer
	updateBody := `{"title": "Updated Title", "slug": "updated-slug"}`
	rec := authenticatedRequestAs(t, router, "vieweruser3", "viewerpass3", http.MethodPut, "/api/pages/"+pageID, strings.NewReader(updateBody))

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer updating page, got %d", rec.Code)
	}
}

func TestViewer_CannotDeletePage(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser4", "email": "viewer4@example.com", "password": "viewerpass4", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// First create a page as admin
	pageBody := `{"title": "Test Page to Delete", "slug": "test-page-delete"}`
	pageResp := authenticatedRequest(t, router, http.MethodPost, "/api/pages", strings.NewReader(pageBody))
	var page map[string]interface{}
	_ = json.Unmarshal(pageResp.Body.Bytes(), &page)
	pageID := page["id"].(string)

	// Try to delete the page as viewer
	rec := authenticatedRequestAs(t, router, "vieweruser4", "viewerpass4", http.MethodDelete, "/api/pages/"+pageID, nil)

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer deleting page, got %d", rec.Code)
	}
}

func TestViewer_CannotMovePage(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser5", "email": "viewer5@example.com", "password": "viewerpass5", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// Create two pages as admin
	a := createPageViaAPI(t, router, "Section A", "section-a", nil, pageNodeKind())
	b := createPageViaAPI(t, router, "Section B", "section-b", nil, pageNodeKind())

	// Try to move a under b as viewer
	rec := authenticatedRequestAs(t, router, "vieweruser5", "viewerpass5", http.MethodPut, "/api/pages/"+a.ID+"/move", strings.NewReader(`{"version":"`+a.Version+`","parentId":"`+b.ID+`"}`))

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer moving page, got %d", rec.Code)
	}
}

func TestViewer_CannotSortPages(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create a viewer user
	createUserBody := `{"username": "vieweruser6", "email": "viewer6@example.com", "password": "viewerpass6", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	// Create pages as admin
	page1 := createPageViaAPI(t, router, "Page 1", "page-1", nil, pageNodeKind())
	page2 := createPageViaAPI(t, router, "Page 2", "page-2", nil, pageNodeKind())

	// Try to sort pages as viewer
	payload := map[string]interface{}{
		"orderedIds": []string{page2.ID, page1.ID},
	}
	body, _ := json.Marshal(payload)

	rec := authenticatedRequestAs(t, router, "vieweruser6", "viewerpass6", http.MethodPut, "/api/pages/root/sort", strings.NewReader(string(body)))

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for viewer sorting pages, got %d", rec.Code)
	}
}

func TestGetUsersEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/users", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var users []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &users); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	if len(users) == 0 {
		t.Errorf("Expected at least one user (admin), got none")
	}
}

func TestUpdateUserEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create user
	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	updatePayload := map[string]string{
		"username": "jane-updated",
		"email":    "jane-updated@example.com",
		"password": "newpassword",
		"role":     "editor",
	}
	data, _ := json.Marshal(updatePayload)
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/users/"+user["id"].(string), strings.NewReader(string(data)))

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for user update, got %d", rec.Code)
	}

}

func loginStatus(t *testing.T, router http.Handler, identifier, password string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"identifier": identifier, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code
}

func TestUpdateUserEndpoint_NonAdminOnOwnAccount_Forbidden(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "viewer"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	update := `{"username": "jane", "email": "other@example.com", "password": "otherpassword"}`
	rec := authenticatedRequestAs(t, router, "jane", "secretpassword", http.MethodPut, "/api/users/"+user["id"].(string), strings.NewReader(update))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("Expected 403 Forbidden for non-admin user update, got %d - %s", rec.Code, rec.Body.String())
	}
	if code := loginStatus(t, router, "jane", "secretpassword"); code != http.StatusOK {
		t.Fatalf("Expected original password to still work, got %d", code)
	}
}

func TestUpdateUserEndpoint_AdminOwnPassword_Rejected(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	meRec := authenticatedRequest(t, router, http.MethodGet, "/api/auth/me", nil)
	var me map[string]interface{}
	_ = json.Unmarshal(meRec.Body.Bytes(), &me)

	update, _ := json.Marshal(map[string]string{
		"username": "admin",
		"email":    me["email"].(string),
		"password": "brandnewpassword",
	})
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/users/"+me["id"].(string), strings.NewReader(string(update)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 Bad Request for own password via user update, got %d - %s", rec.Code, rec.Body.String())
	}
	if code := loginStatus(t, router, "admin", "adminpassword"); code != http.StatusOK {
		t.Fatalf("Expected original admin password to still work, got %d", code)
	}
}

type testSession struct {
	cookies []*http.Cookie
	csrf    string
}

// loginSession logs in through the API and returns the session cookies and
// CSRF token, failing the test if login does not yield both.
func loginSession(t *testing.T, router http.Handler, identifier, password string) testSession {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"identifier": identifier, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Failed to login as %s: %d - %s", identifier, rec.Code, rec.Body.String())
	}
	res := rec.Result()
	defer test_utils.WrapCloseWithErrorCheck(res.Body.Close, t)
	sess := testSession{cookies: res.Cookies(), csrf: rec.Header().Get("X-CSRF-Token")}
	if len(sess.cookies) == 0 {
		t.Fatalf("Expected auth cookies on login response, got none")
	}
	if sess.csrf == "" {
		for _, c := range sess.cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				sess.csrf = c.Value
				break
			}
		}
	}
	if sess.csrf == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}
	return sess
}

// send issues a JSON request with the session cookies, adding the CSRF
// header only for state-changing methods.
func (s testSession) send(router http.Handler, method, url string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, body)
	req.Header.Set("Content-Type", "application/json")
	for _, c := range s.cookies {
		req.AddCookie(c)
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func (s testSession) do(router http.Handler, method, url, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range s.cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", s.csrf)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestChangeOwnPasswordEndpoint_RevokesOtherSessionsKeepsCurrent(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))

	current := loginSession(t, router, "jane", "secretpassword")
	other := loginSession(t, router, "jane", "secretpassword")

	rec := current.do(router, http.MethodPut, "/api/users/me/password", `{"oldPassword":"secretpassword","newPassword":"newsecretpassword"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("Expected 204 No Content for own password change, got %d - %s", rec.Code, rec.Body.String())
	}

	if rec := other.do(router, http.MethodPost, "/api/auth/refresh-token", ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("Expected other session's refresh to be rejected with 422, got %d - %s", rec.Code, rec.Body.String())
	}
	if rec := current.do(router, http.MethodPost, "/api/auth/refresh-token", ""); rec.Code != http.StatusOK {
		t.Fatalf("Expected current session's refresh to still work, got %d - %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateUserEndpoint_AdminSetsPassword_RevokesTargetSessions(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	jane := loginSession(t, router, "jane", "secretpassword")

	update := `{"username": "jane", "email": "jane@example.com", "password": "adminsetpassword"}`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/users/"+user["id"].(string), strings.NewReader(update))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for admin password update, got %d - %s", rec.Code, rec.Body.String())
	}

	if rec := jane.do(router, http.MethodPost, "/api/auth/refresh-token", ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("Expected target user's refresh to be rejected with 422, got %d - %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateUserEndpoint_AdminEditsProfileOnly_KeepsTargetSessions(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	jane := loginSession(t, router, "jane", "secretpassword")

	update := `{"username": "jane-renamed", "email": "jane@example.com"}`
	rec := authenticatedRequest(t, router, http.MethodPut, "/api/users/"+user["id"].(string), strings.NewReader(update))
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK for admin profile update, got %d - %s", rec.Code, rec.Body.String())
	}

	if rec := jane.do(router, http.MethodPost, "/api/auth/refresh-token", ""); rec.Code != http.StatusOK {
		t.Fatalf("Expected target user's session to survive a profile-only edit, got %d - %s", rec.Code, rec.Body.String())
	}
}

func TestChangeOwnPasswordEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	create := `{"username": "jane", "email": "jane@example.com", "password": "secretpassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	changePayload := `{"oldPassword":"secretpassword","newPassword":"newsecretpassword"}`
	rec := authenticatedRequestAs(t, router, "jane", "secretpassword", http.MethodPut, "/api/users/me/password", strings.NewReader(changePayload))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("Expected 204 No Content for own password change, got %d - %s", rec.Code, rec.Body.String())
	}

	loginWithOld := map[string]string{
		"identifier": "jane",
		"password":   "secretpassword",
	}
	loginWithOldBody, _ := json.Marshal(loginWithOld)
	oldReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(loginWithOldBody))
	oldReq.Header.Set("Content-Type", "application/json")
	oldRec := httptest.NewRecorder()
	router.ServeHTTP(oldRec, oldReq)

	if oldRec.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 Unauthorized with old password, got %d - %s", oldRec.Code, oldRec.Body.String())
	}

	loginWithNew := map[string]string{
		"identifier": "jane",
		"password":   "newsecretpassword",
	}
	loginWithNewBody, _ := json.Marshal(loginWithNew)
	newReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(loginWithNewBody))
	newReq.Header.Set("Content-Type", "application/json")
	newRec := httptest.NewRecorder()
	router.ServeHTTP(newRec, newReq)

	if newRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK with new password, got %d - %s", newRec.Code, newRec.Body.String())
	}
}

func TestDeleteUserEndpoint(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Create user
	create := `{"username": "todelete", "email": "delete@example.com", "password": "secrepassword", "role": "editor"}`
	resp := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(create))
	var user map[string]interface{}
	_ = json.Unmarshal(resp.Body.Bytes(), &user)

	// Delete user
	rec := authenticatedRequest(t, router, http.MethodDelete, "/api/users/"+user["id"].(string), nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("Expected 204 OK on delete, got %d", rec.Code)
	}
}

func TestDeleteAdminUser_ShouldFail(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Get default admin
	rec := authenticatedRequest(t, router, http.MethodGet, "/api/users", nil)
	var users []map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &users)

	var adminID string
	for _, u := range users {
		if u["role"] == "admin" {
			adminID = u["id"].(string)
		}
	}

	if adminID == "" {
		t.Fatal("No admin user found")
	}

	// Attempt to delete the admin
	recDel := authenticatedRequest(t, router, http.MethodDelete, "/api/users/"+adminID, nil)
	if recDel.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 when deleting admin user, got %d", recDel.Code)
	}
}

func TestRequireAdminMiddleware(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Default Admin create user should succeed
	body := `{"username": "mod", "email": "mod@example.com", "password": "secretpassword", "role": "editor"}`
	rec := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(body))

	if rec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created by admin, got %d", rec.Code)
	}
}

func TestRequireAdminMiddleware_BlockedWhenAuthDisabled(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	// Create router with auth disabled
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.AuthDisabled = true
	})

	// Test POST /api/users (admin-only endpoint)
	createUserBody := `{"username": "testuser", "email": "test@example.com", "password": "password", "role": "editor"}`
	req := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(createUserBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for POST /api/users when auth disabled, got %d - %s", rec.Code, rec.Body.String())
	}

	// Test GET /api/users (admin-only endpoint)
	req = httptest.NewRequest(http.MethodGet, "/api/users", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for GET /api/users when auth disabled, got %d - %s", rec.Code, rec.Body.String())
	}

	// Test DELETE /api/users/:id (admin-only endpoint)
	req = httptest.NewRequest(http.MethodDelete, "/api/users/some-user-id", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for DELETE /api/users/:id when auth disabled, got %d - %s", rec.Code, rec.Body.String())
	}
}

func TestRequireAuthMiddleware_Unauthorized(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Request ohne Token
	req := httptest.NewRequest(http.MethodPost, "/api/pages", strings.NewReader(`{"title": "Oops", "slug": "oops"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 Unauthorized, got %d", rec.Code)
	}
}

func TestRequireAuthMiddleware_InvalidToken(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	req := httptest.NewRequest(http.MethodPost, "/api/pages", strings.NewReader(`{"title": "Bad", "slug": "bad"}`))
	req.Header.Set("Authorization", "Bearer invalidtoken")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 Unauthorized for invalid token, got %d", rec.Code)
	}
}

func TestAssetEndpoints(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Step 0: Login als Admin und Cookies holen
	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()

	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on login, got %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies after login, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}

	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	addCookies := func(req *http.Request) {
		for _, c := range cookies {
			req.AddCookie(c)
		}

		if req.Method != http.MethodGet && req.Method != http.MethodHead && req.Method != http.MethodOptions {
			req.Header.Set("X-CSRF-Token", csrfToken)
		}
	}

	// Step 1: Create page direkt über Wiki-API
	page := createPageViaAPI(t, router, "Assets Page", "assets-page", nil, pageNodeKind())

	// Step 2: Upload file
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", "testfile.txt")
	if err != nil {
		t.Fatalf("Failed to create form file: %v", err)
	}
	if _, err := part.Write([]byte("Hello, asset!")); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Failed to close multipart writer: %v", err)
	}

	uploadReq := httptest.NewRequest(http.MethodPost, "/api/pages/"+page.ID+"/assets", body)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	addCookies(uploadReq)

	uploadRec := httptest.NewRecorder()
	router.ServeHTTP(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created on upload, got %d - %s", uploadRec.Code, uploadRec.Body.String())
	}

	var uploadResp map[string]string
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("Invalid upload JSON: %v", err)
	}
	if uploadResp["file"] == "" {
		t.Error("Expected file field in upload response")
	}

	// Step 3: List assets
	listReq := httptest.NewRequest(http.MethodGet, "/api/pages/"+page.ID+"/assets", nil)
	addCookies(listReq)

	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)

	if listRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on listing, got %d - %s", listRec.Code, listRec.Body.String())
	}

	var listResp map[string][]string
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("Invalid listing JSON: %v", err)
	}
	if len(listResp["files"]) != 1 || listResp["files"][0] != "/assets/"+page.ID+"/testfile.txt" {
		t.Errorf("Expected file in listing, got: %v", listResp["files"])
	}

	// Step 4: Delete asset
	delReq := httptest.NewRequest(http.MethodDelete, "/api/pages/"+page.ID+"/assets/testfile.txt", nil)
	addCookies(delReq)

	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)

	if delRec.Code != http.StatusOK {
		t.Errorf("Expected 200 OK on delete, got %d - %s", delRec.Code, delRec.Body.String())
	}

	// Step 5: Verify asset is gone
	listReq2 := httptest.NewRequest(http.MethodGet, "/api/pages/"+page.ID+"/assets", nil)
	addCookies(listReq2)

	listRec2 := httptest.NewRecorder()
	router.ServeHTTP(listRec2, listReq2)

	if listRec2.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on listing after delete, got %d - %s", listRec2.Code, listRec2.Body.String())
	}

	var listResp2 map[string][]string
	if err := json.Unmarshal(listRec2.Body.Bytes(), &listResp2); err != nil {
		t.Fatalf("Invalid listing JSON: %v", err)
	}
	if len(listResp2["files"]) != 0 {
		t.Errorf("Expected asset to be deleted, got: %v", listResp2["files"])
	}
}

func TestAssetMutationRevisionsUseAuthenticatedUser(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstanceWithRevision(w, t)
	adminUserID := getAdminUserIDViaAPI(t, router)

	loginBody := `{"identifier": "admin", "password": "adminpassword"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK on login, got %d - %s", loginRec.Code, loginRec.Body.String())
	}

	loginRes := loginRec.Result()
	defer test_utils.WrapCloseWithErrorCheck(loginRes.Body.Close, t)

	cookies := loginRes.Cookies()
	if len(cookies) == 0 {
		t.Fatalf("Expected auth cookies after login, got none")
	}

	csrfToken := loginRec.Header().Get("X-CSRF-Token")
	if csrfToken == "" {
		for _, c := range cookies {
			if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
				csrfToken = c.Value
				break
			}
		}
	}
	if csrfToken == "" {
		t.Fatalf("Expected CSRF token after login, got none")
	}

	addCookies := func(req *http.Request) {
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead && req.Method != http.MethodOptions {
			req.Header.Set("X-CSRF-Token", csrfToken)
		}
	}

	writeAsset := func(t *testing.T, pageID, name string) {
		t.Helper()

		assetDir := filepath.Join(w.GetStorageDir(), "assets", pageID)
		if err := os.MkdirAll(assetDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(assetDir) failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(assetDir, name), []byte("payload"), 0o644); err != nil {
			t.Fatalf("WriteFile(asset) failed: %v", err)
		}
	}

	tests := []struct {
		name    string
		setup   func(t *testing.T, pageID string)
		request func(t *testing.T, pageID string) *http.Request
	}{
		{
			name: "upload",
			request: func(t *testing.T, pageID string) *http.Request {
				t.Helper()

				body := &bytes.Buffer{}
				writer := multipart.NewWriter(body)
				part, err := writer.CreateFormFile("file", "upload.txt")
				if err != nil {
					t.Fatalf("CreateFormFile failed: %v", err)
				}
				if _, err := part.Write([]byte("payload")); err != nil {
					t.Fatalf("Write(asset payload) failed: %v", err)
				}
				if err := writer.Close(); err != nil {
					t.Fatalf("Close(writer) failed: %v", err)
				}

				req := httptest.NewRequest(http.MethodPost, "/api/pages/"+pageID+"/assets", body)
				req.Header.Set("Content-Type", writer.FormDataContentType())
				return req
			},
		},
		{
			name: "rename",
			setup: func(t *testing.T, pageID string) {
				t.Helper()
				writeAsset(t, pageID, "old.txt")
			},
			request: func(t *testing.T, pageID string) *http.Request {
				t.Helper()
				req := httptest.NewRequest(http.MethodPut, "/api/pages/"+pageID+"/assets/rename", strings.NewReader(`{"old_filename":"old.txt","new_filename":"new.txt"}`))
				req.Header.Set("Content-Type", "application/json")
				return req
			},
		},
		{
			name: "delete",
			setup: func(t *testing.T, pageID string) {
				t.Helper()
				// Upload through the HTTP API so the setup exercises the same path as production.
				uploadAssetViaAPI(t, router, pageID, "delete.txt", "payload")
			},
			request: func(t *testing.T, pageID string) *http.Request {
				t.Helper()
				return httptest.NewRequest(http.MethodDelete, "/api/pages/"+pageID+"/assets/delete.txt", nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := createPageViaAPI(t, router, "Assets "+tc.name, "assets-"+tc.name, nil, pageNodeKind())

			if tc.setup != nil {
				tc.setup(t, page.ID)
			}

			req := tc.request(t, page.ID)
			addCookies(req)

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code < http.StatusOK || rec.Code >= http.StatusMultipleChoices {
				t.Fatalf("Expected 2xx response, got %d - %s", rec.Code, rec.Body.String())
			}

			latest := getLatestRevisionViaAPI(t, router, page.ID)
			if latest["type"] != string(revision.RevisionTypeAssetUpdate) {
				t.Fatalf("latest type = %v, want %q", latest["type"], revision.RevisionTypeAssetUpdate)
			}
			if latest["authorId"] != adminUserID {
				t.Fatalf("latest author = %v, want %q", latest["authorId"], adminUserID)
			}
		})
	}
}

// Lets check the indexing status
func TestIndexingStatusEndpoint(t *testing.T) {
	// Lets call /api/search/status
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// Default Admin holen
	rec := authenticatedRequest(t, router, http.MethodGet, "/api/search/status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", rec.Code)
	}

	var status map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("Failed to parse JSON: %v", err)
	}

	if status["active"] == nil {
		t.Errorf("Expected 'active' field in response, got: %v", status)
	}
}

// uploadTestAsset is a helper function that creates a page, uploads an asset, and returns the asset URL and auth cookies.
// If needsAuth is true, it will obtain authentication cookies; otherwise it will get CSRF token only (for AuthDisabled mode).
func uploadTestAsset(t *testing.T, router *httpinternal.Router, w *wiki.Wiki, content string, needsAuth bool) (assetURL string, cookies []*http.Cookie) {
	// Create a page
	pageID := ""
	if needsAuth {
		pageID = createPageViaAPI(t, router, "Test Page", "test-page", nil, pageNodeKind()).ID
	}

	// Prepare the file upload
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatalf("Failed to create form file: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Failed to close multipart writer: %v", err)
	}

	var csrfToken string

	if needsAuth {
		// Login to get auth cookies
		loginBody := `{"identifier": "admin", "password": "adminpassword"}`
		loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(loginBody))
		loginReq.Header.Set("Content-Type", "application/json")
		loginRec := httptest.NewRecorder()
		router.ServeHTTP(loginRec, loginReq)

		if loginRec.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK on login, got %d", loginRec.Code)
		}

		cookies = loginRec.Result().Cookies()
		csrfToken = loginRec.Header().Get("X-CSRF-Token")
		if csrfToken == "" {
			for _, c := range cookies {
				if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
					csrfToken = c.Value
					break
				}
			}
		}
	} else {
		createBody := `{"title":"Test Page","slug":"test-page"}`
		createReq := httptest.NewRequest(http.MethodPost, "/api/pages", strings.NewReader(createBody))
		createReq.Header.Set("Content-Type", "application/json")

		// Get CSRF token only (for AuthDisabled mode)
		configReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
		configRec := httptest.NewRecorder()
		router.ServeHTTP(configRec, configReq)

		cookies = configRec.Result().Cookies()
		csrfToken = configRec.Header().Get("X-CSRF-Token")
		if csrfToken == "" {
			for _, c := range cookies {
				if c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf" {
					csrfToken = c.Value
					break
				}
			}
		}

		for _, cookie := range cookies {
			createReq.AddCookie(cookie)
		}
		createReq.Header.Set("X-CSRF-Token", csrfToken)

		createRec := httptest.NewRecorder()
		router.ServeHTTP(createRec, createReq)

		if createRec.Code != http.StatusCreated {
			t.Fatalf("Expected 201 Created on page creation, got %d - %s", createRec.Code, createRec.Body.String())
		}

		var pageResp apiPage
		if err := json.Unmarshal(createRec.Body.Bytes(), &pageResp); err != nil {
			t.Fatalf("Invalid page creation JSON: %v", err)
		}
		pageID = pageResp.ID
	}

	// Upload the asset
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/pages/"+pageID+"/assets", body)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	for _, cookie := range cookies {
		uploadReq.AddCookie(cookie)
	}
	uploadReq.Header.Set("X-CSRF-Token", csrfToken)

	uploadRec := httptest.NewRecorder()
	router.ServeHTTP(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusCreated {
		t.Fatalf("Expected 201 Created on upload, got %d - %s", uploadRec.Code, uploadRec.Body.String())
	}

	var uploadResp map[string]string
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("Invalid upload JSON: %v", err)
	}

	assetURL = uploadResp["file"]
	if assetURL == "" {
		t.Fatal("Expected file URL in upload response")
	}

	return assetURL, cookies
}

// TestAssetAccessControl tests the access control for static asset routes
func TestAssetAccessControl(t *testing.T) {
	t.Run("PrivateMode_UnauthenticatedAccess_Returns401", func(t *testing.T) {
		w := createWikiTestInstance(t)
		defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

		// Create router with PublicAccess=false and AuthDisabled=false
		router := newTestRouter(w, nil)

		// Upload an asset (with auth)
		assetURL, _ := uploadTestAsset(t, router, w, "test content", true)

		// Try to access the asset without authentication
		assetReq := httptest.NewRequest(http.MethodGet, assetURL, nil)
		assetRec := httptest.NewRecorder()
		router.ServeHTTP(assetRec, assetReq)

		// Should return 401 Unauthorized
		if assetRec.Code != http.StatusUnauthorized {
			t.Errorf("Expected 401 Unauthorized when accessing asset without auth in private mode, got %d", assetRec.Code)
		}
	})

	t.Run("PrivateMode_AuthenticatedAccess_Returns200", func(t *testing.T) {
		w := createWikiTestInstance(t)
		defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

		// Create router with PublicAccess=false and AuthDisabled=false
		router := newTestRouter(w, nil)

		// Upload an asset (with auth) and get cookies
		assetURL, cookies := uploadTestAsset(t, router, w, "test content", true)

		// Access the asset with authentication
		assetReq := httptest.NewRequest(http.MethodGet, assetURL, nil)
		for _, cookie := range cookies {
			assetReq.AddCookie(cookie)
		}
		assetRec := httptest.NewRecorder()
		router.ServeHTTP(assetRec, assetReq)

		// Should return 200 OK
		if assetRec.Code != http.StatusOK {
			t.Errorf("Expected 200 OK when accessing asset with auth in private mode, got %d", assetRec.Code)
		}

		// Verify content
		content := assetRec.Body.String()
		if content != "test content" {
			t.Errorf("Expected 'test content', got '%s'", content)
		}
	})

	t.Run("PublicAccessMode_UnauthenticatedAccess_Returns200", func(t *testing.T) {
		w := createWikiTestInstance(t)
		defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

		// Create router with PublicAccess=true
		router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
			o.PublicAccess = publicaccess.NewEnvManaged(true)
		})

		// Upload an asset (with auth)
		assetURL, _ := uploadTestAsset(t, router, w, "test content public", true)

		// Try to access the asset without authentication
		assetReq := httptest.NewRequest(http.MethodGet, assetURL, nil)
		assetRec := httptest.NewRecorder()
		router.ServeHTTP(assetRec, assetReq)

		// Should return 200 OK in public mode
		if assetRec.Code != http.StatusOK {
			t.Errorf("Expected 200 OK when accessing asset without auth in public mode, got %d", assetRec.Code)
		}

		// Verify content
		content := assetRec.Body.String()
		if content != "test content public" {
			t.Errorf("Expected 'test content public', got '%s'", content)
		}
	})

	t.Run("AuthDisabledMode_UnauthenticatedAccess_Returns200", func(t *testing.T) {
		w := createWikiTestInstance(t)
		defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

		// Create router with AuthDisabled=true
		router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
			o.AuthDisabled = true
		})

		// Upload an asset (no auth needed, but CSRF token still required)
		assetURL, _ := uploadTestAsset(t, router, w, "test content no auth", false)

		// Try to access the asset without authentication
		assetReq := httptest.NewRequest(http.MethodGet, assetURL, nil)
		assetRec := httptest.NewRecorder()
		router.ServeHTTP(assetRec, assetReq)

		// Should return 200 OK when auth is disabled
		if assetRec.Code != http.StatusOK {
			t.Errorf("Expected 200 OK when accessing asset without auth when AuthDisabled=true, got %d", assetRec.Code)
		}

		// Verify content
		content := assetRec.Body.String()
		if content != "test content no auth" {
			t.Errorf("Expected 'test content no auth', got '%s'", content)
		}
	})
}

func TestBuildCustomStylesheetTag(t *testing.T) {
	tag := httpinternal.BuildCustomStylesheetTag("/wiki", "/tmp/custom.css")

	expected := `<link rel="stylesheet" href="/wiki/custom.css">`
	if tag != expected {
		t.Fatalf("expected %q, got %q", expected, tag)
	}
}

func TestBuildCustomStylesheetTag_EmptyPath(t *testing.T) {
	tag := httpinternal.BuildCustomStylesheetTag("", "")
	if tag != "" {
		t.Fatalf("expected empty tag, got %q", tag)
	}
}

func TestInjectIntoHead(t *testing.T) {
	html := "<html><head></head><body></body></html>"
	got := httpinternal.InjectIntoHead(html, `<link rel="stylesheet" href="/custom.css">`)

	if !strings.Contains(got, `<link rel="stylesheet" href="/custom.css">`) {
		t.Fatalf("expected stylesheet link to be injected, got %q", got)
	}
}

func TestBuildFrontendFaviconHref(t *testing.T) {
	tests := []struct {
		name        string
		basePath    string
		faviconFile string
		want        string
	}{
		{
			name:     "default favicon without base path",
			want:     "/favicon.svg",
			basePath: "",
		},
		{
			name:     "default favicon with base path",
			basePath: "/wiki",
			want:     "/wiki/favicon.svg",
		},
		{
			name:        "custom favicon without base path",
			faviconFile: "favicon.ico",
			want:        "/branding/favicon.ico",
		},
		{
			name:        "custom favicon with base path",
			basePath:    "/wiki",
			faviconFile: "favicon.webp",
			want:        "/wiki/branding/favicon.webp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := httpinternal.BuildFrontendFaviconHref(tt.basePath, tt.faviconFile)
			if got != tt.want {
				t.Fatalf("BuildFrontendFaviconHref(%q, %q) = %q, want %q", tt.basePath, tt.faviconFile, got, tt.want)
			}
		})
	}
}

func TestCustomStylesheetRoute(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	customCSSPath := filepath.Join(w.GetStorageDir(), "custom.css")
	if err := os.WriteFile(customCSSPath, []byte("body { color: red; }"), 0644); err != nil {
		t.Fatalf("failed to create custom stylesheet: %v", err)
	}

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.CustomStylesheet = customCSSPath
	})

	req := httptest.NewRequest(http.MethodGet, "/custom.css", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := rec.Header().Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Fatalf("expected css content-type, got %q", got)
	}

	if !strings.Contains(rec.Body.String(), "body { color: red; }") {
		t.Fatalf("expected CSS body, got %q", rec.Body.String())
	}
}

func TestCustomStylesheetRoute_RejectsPathOutsideStorageDir(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	outsideCSSPath := filepath.Join(t.TempDir(), "outside.css")
	if err := os.WriteFile(outsideCSSPath, []byte("body { color: blue; }"), 0644); err != nil {
		t.Fatalf("failed to create stylesheet outside storage dir: %v", err)
	}

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.CustomStylesheet = outsideCSSPath
	})

	req := httptest.NewRequest(http.MethodGet, "/custom.css", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when stylesheet path is outside storage dir, got %d", rec.Code)
	}
}

func TestCustomStylesheetRoute_RejectsNonCSSFile(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	textFilePath := filepath.Join(w.GetStorageDir(), "custom.txt")
	if err := os.WriteFile(textFilePath, []byte("not css"), 0644); err != nil {
		t.Fatalf("failed to create non-css file: %v", err)
	}

	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.CustomStylesheet = textFilePath
	})

	req := httptest.NewRequest(http.MethodGet, "/custom.css", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when stylesheet path is not a css file, got %d", rec.Code)
	}
}

func TestBrandingAssetRoute_DisablesClientCache(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := createRouterTestInstance(w, t)
	uploadBrandingLogoViaAPI(t, router, "logo.png", []byte("logo"))

	req := httptest.NewRequest(http.MethodGet, "/branding/logo.png", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", got)
	}
}

func TestFaviconRoute_DisablesClientCache(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	EmbedFrontendOrig := httpinternal.EmbedFrontend
	httpinternal.EmbedFrontend = "true"
	defer func() {
		httpinternal.EmbedFrontend = EmbedFrontendOrig
	}()

	router := newTestRouter(w, nil)

	req := httptest.NewRequest(http.MethodGet, "/favicon.svg", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", got)
	}
}

func TestFaviconICORoute_ServesCustomBrandingFavicon(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := createRouterTestInstance(w, t)
	uploadBrandingFaviconViaAPI(t, router, "favicon.ico", []byte("custom-favicon"))

	req := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", got)
	}

	if got := rec.Body.String(); got != "custom-favicon" {
		t.Fatalf("expected custom favicon payload, got %q", got)
	}
}

func TestFaviconICORoute_FallsBackToDefaultSVG(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)

	router := createRouterTestInstance(w, t)

	req := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", got)
	}

	if got := rec.Body.String(); !strings.Contains(got, "<svg") {
		t.Fatalf("expected default svg favicon response, got %q", got)
	}
}

func TestBuildCustomStylesheetTag_WhitespacePath(t *testing.T) {
	tag := httpinternal.BuildCustomStylesheetTag("/wiki", "   ")
	if tag != "" {
		t.Fatalf("expected empty tag for whitespace path, got %q", tag)
	}
}

func TestBrokenLinksEndpoint_AdminGetsLinksArray(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	rec := authenticatedRequest(t, router, http.MethodGet, "/api/links/broken", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Links []map[string]any `json:"links"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if resp.Links == nil {
		t.Errorf("expected a (possibly empty) links array, got null")
	}
}

func TestBrokenLinksEndpoint_ViewerForbidden(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)

	// The broken-links audit is admin-only maintenance data — a non-admin
	// authenticated user must not be able to enumerate it.
	createUserBody := `{"username": "vieweruser", "email": "viewer@example.com", "password": "viewerpass", "role": "viewer"}`
	authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(createUserBody))

	rec := authenticatedRequestAs(t, router, "vieweruser", "viewerpass", http.MethodGet, "/api/links/broken", nil)

	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for viewer, got %d: %s", rec.Code, rec.Body.String())
	}
}

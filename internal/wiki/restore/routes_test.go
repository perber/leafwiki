// White-box test: package wikirestore so we can register the real handler methods.
package wikirestore

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/perber/wiki/internal/branding"
	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/settings"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/restore"
	snapshotSvc "github.com/perber/wiki/internal/snapshot"
	"github.com/perber/wiki/internal/test_utils"
	_ "modernc.org/sqlite" // Import SQLite driver
)

func init() {
	gin.SetMode(gin.TestMode)
}

// newTestManager wires a real restore.Manager (real snapshot manager, real
// AuthService, real BrandingService) against fresh temp dirs — the
// Manager-level behavior itself is covered exhaustively in
// internal/restore's own tests; this package only needs to verify the HTTP
// wiring (routing, status codes, response shapes) on top of it.
func newTestManager(t *testing.T) *restore.Manager {
	return newTestManagerWithMaxUploadSize(t, 0)
}

// newTestManagerWithMaxUploadSize is newTestManager with control over
// Config.MaxUploadSizeBytes, used to exercise the 413-too-large path with a
// small configured limit instead of the real (500 MiB) default.
func newTestManagerWithMaxUploadSize(t *testing.T, maxUploadSizeBytes int64) *restore.Manager {
	t.Helper()
	base := t.TempDir()

	rootDir := filepath.Join(base, "root")
	test_utils.WriteFile(t, rootDir, "page.md", "# Hello\n")

	userStore, err := coreauth.NewUserStore(base)
	if err != nil {
		t.Fatalf("NewUserStore failed: %v", err)
	}
	sessionStore, err := coreauth.NewSessionStore(base)
	if err != nil {
		t.Fatalf("NewSessionStore failed: %v", err)
	}
	sessions := coreauth.NewSessionManager(sessionStore, "test-secret-key-for-unit-tests-1", time.Hour, 24*time.Hour)
	authService := coreauth.NewAuthService(coreauth.NewUserService(userStore), sessions, nil)
	t.Cleanup(func() { _ = authService.Close() })

	brandingService, err := branding.NewBrandingService(base)
	if err != nil {
		t.Fatalf("NewBrandingService failed: %v", err)
	}

	snapshotManager := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:  filepath.Join(base, "backups"),
		RootDir:     rootDir,
		UsersDBPath: filepath.Join(base, "users.db"),
		WikiVersion: "v0.0.0-test",
	})

	return restore.NewManager(restore.Config{
		SnapshotManager:    snapshotManager,
		DataDir:            base,
		WikiVersion:        "v0.0.0-test",
		WriteGate:          restore.NewWriteGate(),
		AuthService:        authService,
		Reloadables:        []settings.Reloadable{brandingService},
		TriggerResync:      func() {},
		MaxUploadSizeBytes: maxUploadSizeBytes,
	})
}

func newTestRouter(routes *Routes) *gin.Engine {
	r := gin.New()
	r.POST("/restore/upload", routes.handleTriggerUpload)
	r.POST("/restore/:id", routes.handleTrigger)
	r.GET("/restore/status", routes.handleStatus)
	r.POST("/restore/self-restart", routes.handleSelfRestart)
	return r
}

// buildFixtureZipPath builds a real, minimal-but-valid backup ZIP (the shape
// extractAndValidate requires: backup-meta.json + users.db) from a fresh
// source layout, independent of whatever dataDir a given test's Manager is
// wired against, and returns the path to the resulting ZIP file.
func buildFixtureZipPath(t *testing.T) string {
	t.Helper()
	src := t.TempDir()

	rootDir := filepath.Join(src, "root")
	test_utils.WriteFile(t, rootDir, "welcome.md", "# Uploaded backup content\n")

	userStore, err := coreauth.NewUserStore(src)
	if err != nil {
		t.Fatalf("NewUserStore failed: %v", err)
	}
	if _, err := coreauth.NewUserService(userStore).CreateUser("upload-admin", "upload-admin@example.com", "upload-password-123", "admin"); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	if err := userStore.Close(); err != nil {
		t.Fatalf("failed to close user store: %v", err)
	}

	snapshotManager := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:  filepath.Join(src, "backups"),
		RootDir:     rootDir,
		UsersDBPath: filepath.Join(src, "users.db"),
		WikiVersion: "v0.0.0-test",
	})
	if err := snapshotManager.RunOnce(context.Background()); err != nil {
		t.Fatalf("failed to build fixture snapshot: %v", err)
	}
	entries, err := snapshotManager.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 fixture snapshot, got %v (err=%v)", entries, err)
	}
	zipPath, err := snapshotManager.SnapshotZipPath(entries[0].ID)
	if err != nil {
		t.Fatalf("SnapshotZipPath failed: %v", err)
	}
	return zipPath
}

// newMultipartUploadRequest builds a POST request whose body is a multipart
// form carrying zipPath's contents under the "file" field, mirroring what the
// frontend's FormData-based upload sends.
func newMultipartUploadRequest(t *testing.T, url, zipPath string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", filepath.Base(zipPath))
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	src, err := os.Open(zipPath)
	if err != nil {
		t.Fatalf("failed to open fixture zip: %v", err)
	}
	defer func() { _ = src.Close() }()
	if _, err := io.Copy(fw, src); err != nil {
		t.Fatalf("failed to copy fixture zip into multipart body: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("failed to close multipart writer: %v", err)
	}

	req, _ := http.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// The upload rejections: 413 for a multipart body over the cap, 400 for a
// body not parseable as multipart or without a "file" part.
const (
	uploadTooLargeBody = `{"error":{"code":"restore_upload_too_large","message":"Upload exceeds the maximum allowed size","template":"upload exceeds the maximum allowed size"}}`
	uploadInvalidBody  = `{"error":{"code":"restore_upload_invalid","message":"Failed to parse the uploaded file","template":"failed to parse the uploaded file"}}`
	missingFileBody    = `{"error":{"code":"restore_missing_file","message":"Missing file","template":"missing file"}}`
)

// triggerUpload sends body to handleTriggerUpload through the test router.
func triggerUpload(m *restore.Manager, url string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	newTestRouter(&Routes{manager: m}).ServeHTTP(rec, req)
	return rec
}

// multipartBody returns a multipart/form-data body with one file part and
// its Content-Type.
func multipartBody(t *testing.T, field, filename string, content []byte) (body, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("failed to write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("failed to close multipart writer: %v", err)
	}
	return buf.String(), mw.FormDataContentType()
}

// zeroReader yields zero bytes without end.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// streamedMultipartBody returns a multipart/form-data body of exactly size
// bytes with one zero-filled file part under field, and its Content-Type.
// The part is generated while it is read, so a test holds no buffer of that
// size.
func streamedMultipartBody(field string, size int64) (io.Reader, string) {
	const boundary = "b0undary"
	head := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + field + "\"; filename=\"big.zip\"\r\n" +
		"Content-Type: application/octet-stream\r\n\r\n"
	const tail = "\r\n--" + boundary + "--\r\n"
	partSize := size - int64(len(head)+len(tail))
	body := io.MultiReader(strings.NewReader(head), io.LimitReader(zeroReader{}, partSize), strings.NewReader(tail))
	return body, "multipart/form-data; boundary=" + boundary
}

func TestHandleTrigger_NotEnabledWhenManagerNil(t *testing.T) {
	router := newTestRouter(&Routes{})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/restore/snapshot-20260101-000000", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", w.Code)
	}
}

func TestHandleStatus_NotEnabledWhenManagerNil(t *testing.T) {
	router := newTestRouter(&Routes{})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/restore/status", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", w.Code)
	}
}

func TestHandleTrigger_UnknownSnapshotID_AsyncJobReportsError(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/restore/snapshot-does-not-exist", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202 (validation runs async), got %d: %s", w.Code, w.Body.String())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status().Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.Status().Error == "" {
		t.Error("expected the async job to report an error for an unknown snapshot id")
	}
}

func TestHandleStatus_ReturnsJobStatus(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/restore/status", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var status restore.JobStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if status.Running {
		t.Error("expected a fresh manager to report running=false")
	}
}

func TestHandleSelfRestart_NotEnabledWhenManagerNil(t *testing.T) {
	router := newTestRouter(&Routes{})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/restore/self-restart", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", w.Code)
	}
}

func TestHandleTriggerUpload_NotEnabledWhenManagerNil(t *testing.T) {
	router := newTestRouter(&Routes{})

	zipPath := buildFixtureZipPath(t)
	w := httptest.NewRecorder()
	req := newMultipartUploadRequest(t, "/restore/upload", zipPath)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", w.Code)
	}
}

func TestHandleTriggerUpload_HappyPath_AsyncJobCompletes(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	zipPath := buildFixtureZipPath(t)
	w := httptest.NewRecorder()
	req := newMultipartUploadRequest(t, "/restore/upload", zipPath)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", w.Code, w.Body.String())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status().Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	status := m.Status()
	if status.Error != "" {
		t.Fatalf("expected successful restore, got error: %s", status.Error)
	}
}

func TestHandleTriggerUpload_ExceedsConfiguredMaxSize(t *testing.T) {
	m := newTestManagerWithMaxUploadSize(t, 8) // smaller than any real fixture zip
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	zipPath := buildFixtureZipPath(t)
	w := httptest.NewRecorder()
	req := newMultipartUploadRequest(t, "/restore/upload", zipPath)
	router.ServeHTTP(w, req)

	test_utils.AssertResponse(t, w, http.StatusRequestEntityTooLarge, uploadTooLargeBody)
}

// TestHandleTriggerUpload_MalformedMultipartBody_DistinctFromTooLarge is the
// regression test for a review finding: every ParseMultipartForm error used
// to be reported as ErrCodeRestoreUploadTooLarge (413), even when the body
// wasn't too large at all — e.g. malformed multipart framing from a broken
// client or a mangled proxy. That masked the real cause. A malformed-but-not-
// oversized body should surface as ErrCodeRestoreUploadInvalid (400) instead.
func TestHandleTriggerUpload_MalformedMultipartBody_DistinctFromTooLarge(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	req, _ := http.NewRequest(http.MethodPost, "/restore/upload", bytes.NewBufferString("not a multipart body"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=broken")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	test_utils.AssertResponse(t, w, http.StatusBadRequest, uploadInvalidBody)
}

func TestHandleTriggerUpload_MissingFile(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.Close(); err != nil {
		t.Fatalf("failed to close empty multipart writer: %v", err)
	}
	req, _ := http.NewRequest(http.MethodPost, "/restore/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	test_utils.AssertResponse(t, w, http.StatusBadRequest, missingFileBody)
}

// TestHandleTriggerUpload_UnparseableBody_Returns400Invalid pins that a body
// that cannot be parsed as multipart/form-data answers 400
// restore_upload_invalid, also when it is larger than the upload cap: only a
// multipart body over the cap answers 413.
func TestHandleTriggerUpload_UnparseableBody_Returns400Invalid(t *testing.T) {
	const limit = 1 << 10
	filePart, filePartType := multipartBody(t, "file", "backup.zip", []byte("zip"))

	tests := []struct {
		name, query, body, contentType string
	}{
		{"URL-encoded body", "", "file=x", "application/x-www-form-urlencoded"},
		{"URL-encoded body over the cap", "", "file=" + strings.Repeat("x", 2*limit), "application/x-www-form-urlencoded"},
		{"JSON body", "", `{"file":"x"}`, "application/json"},
		{"no Content-Type", "", "file=x", ""},
		{"multipart/mixed", "", "--x--\r\n", "multipart/mixed; boundary=x"},
		{"multipart without boundary", "", "x", "multipart/form-data"},
		{"broken multipart body", "", "not multipart", "multipart/form-data; boundary=x"},
		{"malformed query string", "?a=%zz", filePart, filePartType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManagerWithMaxUploadSize(t, limit)

			rec := triggerUpload(m, "/restore/upload"+tt.query, strings.NewReader(tt.body), tt.contentType)

			test_utils.AssertResponse(t, rec, http.StatusBadRequest, uploadInvalidBody)
		})
	}
}

// TestHandleTriggerUpload_DefaultUploadCap_Is500MiB pins the production cap
// that the limit tests run with a small stand-in for.
func TestHandleTriggerUpload_DefaultUploadCap_Is500MiB(t *testing.T) {
	// Spelled out rather than restore.DefaultMaxUploadSizeBytes, so a changed
	// cap fails here.
	if got := newTestManager(t).MaxUploadSizeBytes(); got != 500<<20 {
		t.Errorf("MaxUploadSizeBytes() = %d, want %d", got, 500<<20)
	}
}

// TestHandleTriggerUpload_BodyAtLimit_IsParsedAndOverLimitIs413 pins the
// boundary of the upload cap: a body of exactly the cap is parsed (its part
// sits under another field, so the answer is 400 restore_missing_file), one
// byte more is 413. Either way no spilled part is left behind.
func TestHandleTriggerUpload_BodyAtLimit_IsParsedAndOverLimitIs413(t *testing.T) {
	// A small cap above MultipartMaxMemory, so the part at the limit still
	// spills to disk; the production cap is pinned by
	// TestHandleTriggerUpload_DefaultUploadCap_Is500MiB.
	const limit = httpinternal.MultipartMaxMemory + 1<<20

	tests := []struct {
		name     string
		size     int64
		wantCode int
		wantBody string
	}{
		{"at the limit", limit, http.StatusBadRequest, missingFileBody},
		{"one byte over the limit", limit + 1, http.StatusRequestEntityTooLarge, uploadTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := test_utils.UseTempDir(t)
			m := newTestManagerWithMaxUploadSize(t, limit)
			body, contentType := streamedMultipartBody("attachment", tt.size)

			rec := triggerUpload(m, "/restore/upload", body, contentType)

			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
			if names := test_utils.DirEntryNames(t, tempDir); len(names) != 0 {
				t.Errorf("temp files left after the rejection: %v", names)
			}
		})
	}
}

// TestHandleSelfRestart_RejectedWithoutNeedsIntervention is the only
// self-restart HTTP test: it deliberately never reaches restore.SelfRestart()
// (which would syscall.Exec / os.Exit the *test process itself*). A fresh
// Manager never has NeedsIntervention set, so this only exercises the guard.
func TestHandleSelfRestart_RejectedWithoutNeedsIntervention(t *testing.T) {
	m := newTestManager(t)
	routes := &Routes{manager: m}
	router := newTestRouter(routes)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/restore/self-restart", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("expected 409 when the job hasn't reported NeedsIntervention, got %d", w.Code)
	}
}

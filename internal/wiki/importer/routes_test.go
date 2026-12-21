package importer

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/http/dto"
	coreimporter "github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/test_utils"
)

// The plan upload rejections: 413 for a body over the limit or not parseable
// as multipart, 400 for a multipart body without a "file" part.
const (
	uploadTooLargeBody = `{"error":{"code":"importer_upload_too_large","message":"Upload exceeds maximum size limit of 500 MiB","template":"upload exceeds maximum size limit"}}`
	missingFileBody    = `{"error":{"code":"importer_missing_file","message":"Missing file","template":"missing file"}}`
)

// createPlan sends body to handleCreatePlan with the production upload cap,
// signed in as an editor unless withUser is false. The rejections answer
// before the use case runs, so the routes need none.
func createPlan(t *testing.T, withUser bool, url string, body io.Reader, contentType string) (*httptest.ResponseRecorder, *http.Request) {
	t.Helper()
	return createPlanWithLimit(t, importMaxUploadSize, withUser, url, body, contentType)
}

// createPlanWithLimit is createPlan with the upload cap overridden, so a
// limit test does not have to stream the production cap.
func createPlanWithLimit(t *testing.T, limit int64, withUser bool, url string, body io.Reader, contentType string) (*httptest.ResponseRecorder, *http.Request) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	req := httptest.NewRequest(http.MethodPost, url, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	if withUser {
		c.Set("user", &coreauth.User{ID: "editor-1"})
	}

	routes := &Routes{log: slog.New(slog.NewTextHandler(io.Discard, nil)), maxUploadSize: limit}
	routes.handleCreatePlan(c)
	return rec, req
}

// multipartFile returns a multipart/form-data body with one file part and
// its Content-Type.
func multipartFile(t *testing.T, field, filename string, content []byte) (body, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile() error: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return buf.String(), mw.FormDataContentType()
}

// TestHandleCreatePlan_RejectedUpload_AnswersBeforeUseCase pins the full
// answer to a plan upload that is rejected before the use case runs.
func TestHandleCreatePlan_RejectedUpload_AnswersBeforeUseCase(t *testing.T) {
	filePart, filePartType := multipartFile(t, "file", "plan.zip", []byte("zip"))
	otherPart, otherPartType := multipartFile(t, "attachment", "plan.zip", []byte("zip"))

	tests := []struct {
		name, query, body, contentType string
		wantCode                       int
		wantBody                       string
	}{
		{"other field name", "", otherPart, otherPartType, http.StatusBadRequest, missingFileBody},
		{"URL-encoded body", "", "file=x", "application/x-www-form-urlencoded", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"JSON body", "", `{"file":"x"}`, "application/json", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"empty body", "", "", "", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"multipart/mixed", "", "--x--\r\n", "multipart/mixed; boundary=x", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"multipart without boundary", "", "x", "multipart/form-data", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"broken multipart body", "", "not multipart", "multipart/form-data; boundary=x", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"malformed query string", "?a=%zz", filePart, filePartType, http.StatusRequestEntityTooLarge, uploadTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, _ := createPlan(t, true, "/api/import/plan"+tt.query, strings.NewReader(tt.body), tt.contentType)
			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
		})
	}
}

// TestHandleCreatePlan_WithoutUser_DoesNotParseTheBody pins that the user
// check answers before the upload is parsed.
func TestHandleCreatePlan_WithoutUser_DoesNotParseTheBody(t *testing.T) {
	body, contentType := multipartFile(t, "file", "plan.zip", []byte("zip"))

	rec, req := createPlan(t, false, "/api/import/plan", strings.NewReader(body), contentType)

	test_utils.AssertResponse(t, rec, http.StatusForbidden, `{"error":"User not authenticated"}`)
	if req.MultipartForm != nil {
		t.Error("handler parsed the multipart form before checking the user")
	}
}

// TestHandleCreatePlan_LargeUploadIsSpooledToDisk pins that the import
// upload is parsed with a small in-memory threshold: a part larger than that
// threshold must end up in a temp file rather than in RAM, so concurrent
// uploads cannot each pin up to the full upload cap in memory. The part is
// sent under a field other than "file", so the handler stops right after
// parsing with 400 importer_missing_file and needs no use case. That no
// spilled part is left behind is pinned by
// TestHandleCreatePlan_BodyAtLimit_IsParsedAndOverLimitIs413.
func TestHandleCreatePlan_LargeUploadIsSpooledToDisk(t *testing.T) {
	test_utils.UseTempDir(t)
	// Just above the in-memory threshold, far below the 500 MiB upload cap.
	const partSize = httpinternal.MultipartMaxMemory + 4<<20
	body, contentType := multipartFile(t, "attachment", "big.zip", make([]byte, partSize))

	rec, req := createPlan(t, true, "/api/import/plan", strings.NewReader(body), contentType)

	test_utils.AssertResponse(t, rec, http.StatusBadRequest, missingFileBody)
	if req.MultipartForm == nil {
		t.Fatal("handler did not parse the multipart form")
	}
	t.Cleanup(func() { _ = req.MultipartForm.RemoveAll() })

	parts := req.MultipartForm.File["attachment"]
	if len(parts) != 1 {
		t.Fatalf("got %d parts named attachment, want 1", len(parts))
	}
	// A part held in memory can always be opened again. A spilled part opens
	// as an *os.File, or fails to open once its temp file is removed.
	f, err := parts[0].Open()
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if _, onDisk := f.(*os.File); !onDisk {
		t.Fatalf("%d MiB part is held in memory (%T), want it spooled to a temp file", partSize>>20, f)
	}
}

// countingReader counts the bytes read from it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// TestHandleCreatePlan_NonMultipartBody_IsNotRead pins that a body of
// another type is rejected before any of it is read. A URL-encoded body is
// the one type net/http would read while parsing a form.
func TestHandleCreatePlan_NonMultipartBody_IsNotRead(t *testing.T) {
	body := &countingReader{r: strings.NewReader("file=" + strings.Repeat("x", 1<<20))}

	rec, _ := createPlan(t, true, "/api/import/plan", body, "application/x-www-form-urlencoded")

	test_utils.AssertResponse(t, rec, http.StatusRequestEntityTooLarge, uploadTooLargeBody)
	if body.n != 0 {
		t.Errorf("handler read %d bytes of the body, want 0", body.n)
	}
}

// zeroReader yields zero bytes without end.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestNewRoutes_UploadCap_Is500MiB pins the production cap that
// TestHandleCreatePlan_BodyAtLimit_IsParsedAndOverLimitIs413 runs with a
// small stand-in for.
func TestNewRoutes_UploadCap_Is500MiB(t *testing.T) {
	// Spelled out rather than importMaxUploadSize, so a changed cap fails here.
	if got := NewRoutes(RoutesConfig{}).maxUploadSize; got != 500<<20 {
		t.Errorf("maxUploadSize = %d, want %d", got, 500<<20)
	}
}

// TestHandleCreatePlan_BodyAtLimit_IsParsedAndOverLimitIs413 pins the
// boundary of the upload cap: a body of exactly the cap is parsed (its part
// sits under another field, so the answer is 400 importer_missing_file), one
// byte more is 413. Either way no spilled part is left behind. The body is
// generated while it is read, so the test holds no buffer of that size.
func TestHandleCreatePlan_BodyAtLimit_IsParsedAndOverLimitIs413(t *testing.T) {
	// A small cap: the boundary behaviour does not depend on its size, and the
	// production cap is pinned by TestNewRoutes_UploadCap_Is500MiB. It is
	// above MultipartMaxMemory, so the part at the limit still spills to disk.
	const limit = httpinternal.MultipartMaxMemory + 1<<20
	const boundary = "b0undary"
	const head = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"attachment\"; filename=\"big.zip\"\r\n" +
		"Content-Type: application/octet-stream\r\n\r\n"
	const tail = "\r\n--" + boundary + "--\r\n"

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
			partSize := tt.size - int64(len(head)+len(tail))
			body := io.MultiReader(strings.NewReader(head), io.LimitReader(zeroReader{}, partSize), strings.NewReader(tail))

			rec, _ := createPlanWithLimit(t, limit, true, "/api/import/plan", body, "multipart/form-data; boundary="+boundary)

			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
			if names := test_utils.DirEntryNames(t, tempDir); len(names) != 0 {
				t.Errorf("temp files left after the rejection: %v", names)
			}
		})
	}
}

// TestImporterErrorStatus_ZipLimitCodesAre413 pins that every zip extraction
// limit, including the entry-count cap, answers 413 like the upload cap.
func TestImporterErrorStatus_ZipLimitCodesAre413(t *testing.T) {
	for _, code := range []string{
		ErrCodeImporterUploadTooLarge,
		ErrCodeImporterZipEntryTooLarge,
		ErrCodeImporterZipExtractedTooLarge,
		ErrCodeImporterZipRatioTooHigh,
		ErrCodeImporterZipTooManyEntries,
	} {
		if got := importerErrorStatus(code); got != http.StatusRequestEntityTooLarge {
			t.Errorf("importerErrorStatus(%q) = %d, want %d", code, got, http.StatusRequestEntityTooLarge)
		}
	}
}

// emptyTreeWiki plans against a real, empty tree with the production
// root-reserved names. The plan request is rejected before any other wiki
// method is called.
type emptyTreeWiki struct {
	coreimporter.ImporterWiki
	tree *tree.TreeService
}

func newEmptyTreeWiki(t *testing.T, slugs *tree.SlugService) emptyTreeWiki {
	t.Helper()
	svc := tree.NewTreeService(t.TempDir(), slugs)
	if err := svc.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}
	return emptyTreeWiki{tree: svc}
}

func (emptyTreeWiki) TreeHash() string { return "" }

func (w emptyTreeWiki) LookupPagePath(p string) (*tree.PathLookup, error) {
	return w.tree.LookupPagePath(p)
}

// A target base path the tree would refuse to create is rejected when the plan
// is created, with 400 and the offending segment, instead of a plan whose
// every item fails on execution.
func TestHandleCreatePlan_UncreatableTargetBasePath_Returns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		targetBase  string
		wantSegment string
	}{
		{targetBase: "settings", wantSegment: "settings"},
		{targetBase: "Settings/x", wantSegment: "Settings"},
		{targetBase: "api/docs", wantSegment: "api"},
		{targetBase: "docs/index", wantSegment: "index"},
	}
	for _, tc := range tests {
		t.Run(tc.targetBase, func(t *testing.T) {
			slugs := tree.NewSlugService(httpinternal.ReservedTopLevelSegments())
			svc := newTestImporterService(t, newEmptyTreeWiki(t, slugs), slugs)
			routes := &Routes{createPlan: NewCreateImportPlanUseCase(svc), log: slog.New(slog.NewTextHandler(io.Discard, nil)), maxUploadSize: importMaxUploadSize}

			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			fw, err := mw.CreateFormFile("file", "import.zip")
			if err != nil {
				t.Fatalf("CreateFormFile() error: %v", err)
			}
			if _, err := io.Copy(fw, buildZipUpload(t, map[string]string{"page.md": "# Page"})); err != nil {
				t.Fatalf("write zip part: %v", err)
			}
			if err := mw.WriteField("targetBasePath", tc.targetBase); err != nil {
				t.Fatalf("WriteField() error: %v", err)
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/import/plan", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = req
			c.Set("user", &coreauth.User{ID: "editor-1"})

			routes.handleCreatePlan(c)
			t.Cleanup(func() {
				if req.MultipartForm != nil {
					_ = req.MultipartForm.RemoveAll()
				}
			})

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			var got dto.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode body %s: %v", rec.Body.String(), err)
			}
			want := dto.ErrorDetail{
				Code:     ErrCodeImporterInvalidTargetBasePath,
				Message:  "Target path segment '" + tc.wantSegment + "' cannot be used for a new page",
				Template: "target path segment %s cannot be used for a new page",
				Args:     []string{tc.wantSegment},
			}
			if got.Error.Code != want.Code || got.Error.Message != want.Message || got.Error.Template != want.Template ||
				len(got.Error.Args) != 1 || got.Error.Args[0] != want.Args[0] {
				t.Fatalf("error = %+v, want %+v", got.Error, want)
			}
			if _, err := svc.GetCurrentPlan(); err == nil {
				t.Fatal("a plan was stored for a rejected target base path")
			}
		})
	}
}

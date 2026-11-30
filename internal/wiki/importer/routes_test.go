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
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	coreimporter "github.com/perber/wiki/internal/importer"
)

// TestHandleCreatePlan_LargeUploadIsSpooledToDisk pins that the import
// upload is parsed with a small in-memory threshold: a part larger than that
// threshold must end up in a temp file rather than in RAM, so concurrent
// uploads cannot each pin up to the full upload cap in memory. The part is
// sent under a field other than "file", so the handler stops right after
// parsing with 400 importer_missing_file and needs no use case.
func TestHandleCreatePlan_LargeUploadIsSpooledToDisk(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Just above the in-memory threshold, far below the 500 MiB upload cap.
	const partSize = httpinternal.MultipartMaxMemory + 4<<20

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("attachment", "big.zip")
	if err != nil {
		t.Fatalf("CreateFormFile() error: %v", err)
	}
	if _, err := fw.Write(make([]byte, partSize)); err != nil {
		t.Fatalf("write part: %v", err)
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

	routes := &Routes{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	routes.handleCreatePlan(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d (missing file); body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if req.MultipartForm == nil {
		t.Fatal("handler did not parse the multipart form")
	}
	t.Cleanup(func() { _ = req.MultipartForm.RemoveAll() })

	parts := req.MultipartForm.File["attachment"]
	if len(parts) != 1 {
		t.Fatalf("got %d parts named attachment, want 1", len(parts))
	}
	f, err := parts[0].Open()
	if err != nil {
		t.Fatalf("open part: %v", err)
	}
	defer func() { _ = f.Close() }()
	if _, onDisk := f.(*os.File); !onDisk {
		t.Fatalf("%d MiB part is held in memory (%T), want it spooled to a temp file", partSize>>20, f)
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
			importerDir := filepath.Join(t.TempDir(), ".importer")
			slugs := tree.NewSlugService(httpinternal.ReservedTopLevelSegments())
			planner := coreimporter.NewPlanner(newEmptyTreeWiki(t, slugs), slugs, "")
			store := coreimporter.NewPlanStore(filepath.Join(importerDir, "current-plan.json"))
			svc := coreimporter.NewImporterService(planner, store, filepath.Join(importerDir, "workspaces"), 0)
			routes := &Routes{createPlan: NewCreateImportPlanUseCase(svc), log: slog.New(slog.NewTextHandler(io.Discard, nil))}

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
			var got ImporterErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode body %s: %v", rec.Body.String(), err)
			}
			want := ImporterErrorDetail{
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

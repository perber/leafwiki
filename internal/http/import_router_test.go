package http_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/test_utils"
)

// createImportPlanViaAPI posts zipBytes as the "file" part of an import plan
// upload, with fields as further form values, and returns the answer.
func createImportPlanViaAPI(t *testing.T, router http.Handler, sess testSession, zipName string, zipBytes []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("WriteField(%s) failed: %v", name, err)
		}
	}
	fileWriter, err := writer.CreateFormFile("file", zipName)
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	if _, err := fileWriter.Write(zipBytes); err != nil {
		t.Fatalf("Write zip bytes failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart writer failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/import/plan", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", sess.csrf)
	for _, cookie := range sess.cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestImportPlan_TargetBasePath_PlacesItemsBelowIt pins that the
// targetBasePath form value sent next to the zip places every planned page
// below that path.
func TestImportPlan_TargetBasePath_PlacesItemsBelowIt(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)
	sess := loginSession(t, router, "admin", "adminpassword")
	zipBytes := createZipFromDir(t, importerFixturePathForHTTPTests(t, "link-assets-package"))

	rec := createImportPlanViaAPI(t, router, sess, "link-assets-package.zip", zipBytes, map[string]string{"targetBasePath": "docs"})

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 when creating import plan, got %d: %s", rec.Code, rec.Body.String())
	}
	var plan struct {
		Items []struct {
			TargetPath string `json:"target_path"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("Invalid import plan response JSON: %v", err)
	}
	if len(plan.Items) != 5 {
		t.Fatalf("expected 5 plan items, got %d: %s", len(plan.Items), rec.Body.String())
	}
	for _, item := range plan.Items {
		if !strings.HasPrefix(item.TargetPath, "docs/") {
			t.Errorf("target_path = %q, want it below docs/", item.TargetPath)
		}
	}
}

// TestImportPlan_SpilledUpload_IsRemovedByTheServer pins, over a real server,
// that a plan upload whose zip was spilled to a temp file leaves no temp file
// behind: removed by net/http after a stored plan (which on Windows only
// works because the handler closed the file first), and by the handler
// itself when the "file" part is missing.
func TestImportPlan_SpilledUpload_IsRemovedByTheServer(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)
	srv := httptest.NewServer(httpinternal.Handler(router))
	defer srv.Close()
	sess := loginSession(t, router, "admin", "adminpassword")

	// A stored, not deflated, entry keeps the zip itself above
	// MultipartMaxMemory, so the part is spilled to a temp file.
	var zipBody bytes.Buffer
	zw := zip.NewWriter(&zipBody)
	page, err := zw.Create("page.md")
	if err != nil {
		t.Fatalf("Create page.md: %v", err)
	}
	if _, err := page.Write([]byte("# Page\n")); err != nil {
		t.Fatalf("Write page.md: %v", err)
	}
	pad, err := zw.CreateHeader(&zip.FileHeader{Name: "pad.bin", Method: zip.Store})
	if err != nil {
		t.Fatalf("Create pad.bin: %v", err)
	}
	if _, err := pad.Write(bytes.Repeat([]byte("a"), httpinternal.MultipartMaxMemory+1<<20)); err != nil {
		t.Fatalf("Write pad.bin: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip: %v", err)
	}

	tests := []struct {
		name, field string
		wantCode    int
		wantBody    string
	}{
		{"stored plan", "file", http.StatusOK, ""},
		{"missing file part", "attachment", http.StatusBadRequest, `{"error":{"code":"importer_missing_file","message":"Missing file","template":"missing file"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := test_utils.UseTempDir(t)
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			fw, err := mw.CreateFormFile(tt.field, "padded.zip")
			if err != nil {
				t.Fatalf("CreateFormFile: %v", err)
			}
			if _, err := fw.Write(zipBody.Bytes()); err != nil {
				t.Fatalf("write part: %v", err)
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/import/plan", &body)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-CSRF-Token", sess.csrf)
			for _, c := range sess.cookies {
				req.AddCookie(c)
			}

			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatalf("POST: %v", err)
			}
			got, err := io.ReadAll(resp.Body)
			test_utils.WrapCloseWithErrorCheck(resp.Body.Close, t)
			if err != nil {
				t.Fatalf("read response: %v", err)
			}
			if resp.StatusCode != tt.wantCode || (tt.wantBody != "" && string(got) != tt.wantBody) {
				t.Fatalf("response = %d %s, want %d %s", resp.StatusCode, got, tt.wantCode, tt.wantBody)
			}

			// net/http removes the form after it has sent the response, so wait for it.
			deadline := time.Now().Add(5 * time.Second)
			for {
				names := test_utils.DirEntryNames(t, tempDir)
				if len(names) == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("temp files left behind: %v", names)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// TestImportPlan_RejectedRole_DoesNotReadTheBody pins that a caller who may
// not import is answered before any of the upload is read.
func TestImportPlan_RejectedRole_DoesNotReadTheBody(t *testing.T) {
	w := createWikiTestInstance(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	router := createRouterTestInstance(w, t)
	createUser := authenticatedRequest(t, router, http.MethodPost, "/api/users", strings.NewReader(`{"username": "importviewer", "email": "importviewer@example.com", "password": "viewerpass", "role": "viewer"}`))
	if createUser.Code != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", createUser.Code, createUser.Body.String())
	}
	viewer := loginSession(t, router, "importviewer", "viewerpass")

	tests := []struct {
		name     string
		sess     testSession
		wantCode int
	}{
		{"viewer", viewer, http.StatusForbidden},
		{"anonymous", testSession{csrf: viewer.csrf}, http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var payload bytes.Buffer
			mw := multipart.NewWriter(&payload)
			fw, err := mw.CreateFormFile("file", "plan.zip")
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
			req := httptest.NewRequest(http.MethodPost, "/api/import/plan", body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-CSRF-Token", tt.sess.csrf)
			for _, c := range tt.sess.cookies {
				req.AddCookie(c)
			}
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d; body = %s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if body.n != 0 {
				t.Errorf("%d bytes of the upload read before the %s was rejected, want 0", body.n, tt.name)
			}
		})
	}
}

package http_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

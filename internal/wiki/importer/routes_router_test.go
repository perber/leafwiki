package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	coreshared "github.com/perber/wiki/internal/core/shared"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	coreimporter "github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/test_utils"
)

// Router options for the access modes the route tests use.
var (
	// authDisabled injects the public editor.
	authDisabled = httpinternal.RouterOptions{AuthDisabled: true}
	// noSession has no session and public access off.
	noSession = httpinternal.RouterOptions{}
	// publicRead has no session and public access on.
	publicRead = httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(true)}
)

const csrfToken = "route-test-csrf-token"

// The answers of the gates in front of the importer routes and of the
// importer errors the route tests reach.
const (
	missingToken       = `{"error":"Missing or invalid access token"}`
	missingCSRF        = `{"error":"CSRF token missing"}`
	editorOrAdminOnly  = `{"error":"Editor or Admin role required"}`
	noPlanBody         = `{"error":{"code":"importer_no_plan","message":"No import plan available","template":"no import plan available"}}`
	importerFailedBody = `{"error":{"code":"importer_internal_error","message":"Importer request failed","template":"importer request failed"}}`
)

// importCompletionTimeout is generous because the Windows CI runner can be
// slow; the same value as in internal/http/router_test.go.
const importCompletionTimeout = 30 * time.Second

// importerFixture is the real router over a real importer service and one
// session per role.
type importerFixture struct {
	router      http.Handler
	svc         *coreimporter.ImporterService
	editorToken string
	users       *coreauth.UserService
	auth        *coreauth.AuthService
}

// routerWiki plans against a real, empty tree and creates every page the
// executor asks for. With release set, EnsurePath reports on entered and
// waits until release is closed, so a test can hold an import in the running
// state.
type routerWiki struct {
	emptyTreeWiki
	release chan struct{}
	entered chan struct{}
	// With countChanges set, TreeHash reports how many pages were created,
	// as the real tree hash changes with every new page: a plan made before
	// a run that created pages is then stale.
	countChanges bool
	changes      atomic.Int64
}

func newRouterWiki(t *testing.T) *routerWiki {
	t.Helper()
	return &routerWiki{emptyTreeWiki: newEmptyTreeWiki(t, tree.NewSlugService(httpinternal.ReservedTopLevelSegments()))}
}

// blocking makes the next EnsurePath calls wait until the returned release
// function is called. The release runs at cleanup too.
func (w *routerWiki) blocking(t *testing.T) (release func()) {
	t.Helper()
	w.release = make(chan struct{})
	w.entered = make(chan struct{}, 1)
	released := false
	release = func() {
		if !released {
			released = true
			close(w.release)
		}
	}
	t.Cleanup(release)
	return release
}

// waitEntered fails unless the executor reaches EnsurePath in time.
func (w *routerWiki) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-w.entered:
	case <-time.After(importCompletionTimeout):
		t.Fatal("the import did not reach EnsurePath")
	}
}

func (w *routerWiki) TreeHash() string {
	if !w.countChanges {
		return ""
	}
	return fmt.Sprintf("h%d", w.changes.Load())
}

func (w *routerWiki) EnsurePath(_ string, targetPath, title string, kind *tree.NodeKind) (*tree.Page, error) {
	if w.release != nil {
		select {
		case w.entered <- struct{}{}:
		default:
		}
		<-w.release
	}
	w.changes.Add(1)
	slug := path.Base(targetPath)
	return &tree.Page{PageNode: &tree.PageNode{ID: "page-" + slug, Title: title, Slug: slug, Kind: *kind}}, nil
}

func (w *routerWiki) UpdatePage(_ string, id, title, slug string, _ *string, kind *tree.NodeKind) (*tree.Page, error) {
	return &tree.Page{PageNode: &tree.PageNode{ID: id, Title: title, Slug: slug, Kind: *kind}}, nil
}

func newImporterRouter(t *testing.T, opts httpinternal.RouterOptions, w coreimporter.ImporterWiki) *importerFixture {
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

	svc := newTestImporterService(t, w, tree.NewSlugService(httpinternal.ReservedTopLevelSegments()))
	// Registered after the temp dirs, so it runs before they are removed:
	// Close waits for a background import still writing into them.
	t.Cleanup(svc.Close)

	f := &importerFixture{svc: svc, users: userService, auth: authService}
	f.editorToken = f.signIn(t, coreauth.RoleEditor)

	routes := NewRoutes(RoutesConfig{
		CreatePlan:  NewCreateImportPlanUseCase(svc),
		GetPlan:     NewGetImportPlanUseCase(svc),
		Execute:     NewExecuteImportUseCase(svc),
		ClearPlan:   NewClearImportPlanUseCase(svc),
		AuthService: authService,
		Svc:         svc,
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	opts.DisableRequestLog = true
	// httptest requests are plain HTTP; without this the cookies are never
	// read and every 401 below would mean "HTTPS required", not "no session".
	opts.AllowInsecure = true
	f.router = httpinternal.NewRouter([]httpinternal.RouteRegistrar{routes}, httpinternal.FrontendConfig{}, opts)
	return f
}

// signIn creates a user with role and returns a session of it. Each call
// costs a bcrypt hash and check, so the fixture signs in only the editor and
// a test signs in the other roles it needs.
func (f *importerFixture) signIn(t *testing.T, role string) string {
	t.Helper()
	password := "route-test-password-" + role
	if _, err := f.users.CreateUser(role, role+"@example.com", password, role); err != nil {
		t.Fatalf("CreateUser %q: %v", role, err)
	}
	token, err := f.auth.Login(role, password, "")
	if err != nil {
		t.Fatalf("Login %q: %v", role, err)
	}
	return token.Token
}

// request builds a request with the access token as session cookie unless it
// is empty, and the CSRF token as cookie and header when withCSRF is set.
func (f *importerFixture) request(method, url, token string, body io.Reader, contentType string, withCSRF bool) *httptest.ResponseRecorder {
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
	if req.MultipartForm != nil {
		_ = req.MultipartForm.RemoveAll()
	}
	return rec
}

// send sends a request as the holder of token (none if empty). Writes carry
// the CSRF token as the browser does: the same value as cookie and header.
func (f *importerFixture) send(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, method != http.MethodGet)
}

// sendWithoutCSRF is send without the CSRF cookie and header.
func (f *importerFixture) sendWithoutCSRF(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, false)
}

// createPlanAs uploads a zip of files as the holder of token, with the
// targetBasePath field when targetBase is not empty.
func (f *importerFixture) createPlanAs(t *testing.T, token string, files map[string]string, targetBase string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "import.zip")
	if err != nil {
		t.Fatalf("CreateFormFile() error: %v", err)
	}
	if _, err := io.Copy(fw, buildZipUpload(t, files)); err != nil {
		t.Fatalf("write zip part: %v", err)
	}
	if targetBase != "" {
		if err := mw.WriteField("targetBasePath", targetBase); err != nil {
			t.Fatalf("WriteField() error: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return f.send(http.MethodPost, "/api/import/plan", token, &body, mw.FormDataContentType())
}

// createPlan uploads a zip of files as the editor.
func (f *importerFixture) createPlan(t *testing.T, files map[string]string, targetBase string) *httptest.ResponseRecorder {
	t.Helper()
	return f.createPlanAs(t, f.editorToken, files, targetBase)
}

func (f *importerFixture) getPlan() *httptest.ResponseRecorder {
	return f.send(http.MethodGet, "/api/import/plan", f.editorToken, nil, "")
}

func (f *importerFixture) execute() *httptest.ResponseRecorder {
	return f.send(http.MethodPost, "/api/import/execute", f.editorToken, nil, "")
}

func (f *importerFixture) clearPlan() *httptest.ResponseRecorder {
	return f.send(http.MethodDelete, "/api/import/plan", f.editorToken, nil, "")
}

// waitForExecution polls GET /api/import/plan until the plan reaches
// wantStatus and returns that answer's body.
func waitForExecution(t *testing.T, f *importerFixture, wantStatus string) []byte {
	t.Helper()
	deadline := time.Now().Add(importCompletionTimeout)
	for {
		rec := f.getPlan()
		var state struct {
			ExecutionStatus string `json:"execution_status"`
		}
		if rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &state) == nil && state.ExecutionStatus == wantStatus {
			return rec.Body.Bytes()
		}
		if time.Now().After(deadline) {
			t.Fatalf("plan did not reach %q in time; last answer %d %s", wantStatus, rec.Code, rec.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The values of a plan state that change from run to run.
var (
	planIDValue    = regexp.MustCompile(`"id":"[^"]*"`)
	timestampValue = regexp.MustCompile(`"(started_at|finished_at)":"[^"]*"`)
)

// normalizeState replaces the plan ID and the timestamps of a plan state with
// fixed placeholders, so the rest of the body can be compared byte for byte.
func normalizeState(body []byte) string {
	s := planIDValue.ReplaceAllString(string(body), `"id":"ID"`)
	return timestampValue.ReplaceAllString(s, `"$1":"TIME"`)
}

// assertState fails unless rec has the status and, after normalizeState, the body.
func assertState(t *testing.T, rec *httptest.ResponseRecorder, wantCode int, wantBody string) {
	t.Helper()
	if rec.Code != wantCode {
		t.Errorf("status = %d, want %d; body = %s", rec.Code, wantCode, rec.Body.String())
	}
	if got := normalizeState(rec.Body.Bytes()); got != wantBody {
		t.Errorf("body =\n%s\nwant\n%s", got, wantBody)
	}
}

// The two-page import the route tests plan: a.md and dir/b.md.
var twoPages = map[string]string{"a.md": "# A\n", "dir/b.md": "# B\n"}

// The planned items of twoPages: no page exists yet, the planner set no
// conflicts or notes, which are sent as [].
const (
	twoPagesItems = `"items":[` +
		`{"source_path":"a.md","target_path":"a","title":"A","desired_slug":"a","kind":"page","exists":false,"existing_id":null,"action":"create","conflicts":[],"notes":[]},` +
		`{"source_path":"dir/b.md","target_path":"dir/b","title":"B","desired_slug":"b","kind":"page","exists":false,"existing_id":null,"action":"create","conflicts":[],"notes":[]}],"errors":[]`
	twoPagesPlanned = `{"id":"ID","tree_hash":"",` + twoPagesItems + `,"execution_status":"planned","cancel_requested":false,"processed_items":0,"total_items":0}`
	twoPagesRunning = `{"id":"ID","tree_hash":"",` + twoPagesItems + `,"execution_status":"running","cancel_requested":false,"processed_items":0,"total_items":2,"started_at":"TIME"}`
	// twoPagesInProgress is the plan while the executor is at a.md, with the
	// cancel flag set or not.
	twoPagesInProgress = `{"id":"ID","tree_hash":"",` + twoPagesItems + `,"execution_status":"running","cancel_requested":%t,"execution_result":{"imported_count":0,"updated_count":0,"skipped_count":0,"items":[],"tree_hash":"","tree_hash_before":""},"processed_items":0,"total_items":2,"current_item_source_path":"a.md","started_at":"TIME"}`
	twoPagesResult     = `"execution_result":{"imported_count":2,"updated_count":0,"skipped_count":0,"items":[{"source_path":"a.md","target_path":"a","action":"created","notes":[]},{"source_path":"dir/b.md","target_path":"dir/b","action":"created","notes":[]}],"tree_hash":"","tree_hash_before":""}`
	twoPagesCompleted  = `{"id":"ID","tree_hash":"",` + twoPagesItems + `,"execution_status":"completed","cancel_requested":false,` + twoPagesResult + `,"processed_items":2,"total_items":2,"started_at":"TIME","finished_at":"TIME"}`
)

func TestImporterRouter_CreatePlan(t *testing.T) {
	t.Run("plans the zip in planner order", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		assertState(t, f.createPlan(t, twoPages, ""), http.StatusOK, twoPagesPlanned)
	})

	t.Run("puts the items under the target base path", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		assertState(t, f.createPlan(t, map[string]string{"a.md": "# A\n"}, "docs"), http.StatusOK,
			`{"id":"ID","tree_hash":"","items":[{"source_path":"a.md","target_path":"docs/a","title":"A","desired_slug":"a","kind":"page","exists":false,"existing_id":null,"action":"create","conflicts":[],"notes":[]}],"errors":[],"execution_status":"planned","cancel_requested":false,"processed_items":0,"total_items":0}`)
	})

	t.Run("rejects a target base path the tree cannot create", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		test_utils.AssertResponse(t, f.createPlan(t, map[string]string{"a.md": "# A\n"}, "settings"), http.StatusBadRequest,
			`{"error":{"code":"importer_invalid_target_base_path","message":"Target path segment 'settings' cannot be used for a new page","template":"target path segment %s cannot be used for a new page","args":["settings"]}}`)
	})

	t.Run("answers 500 while an import runs", func(t *testing.T) {
		w := newRouterWiki(t)
		f := newImporterRouter(t, noSession, w)
		w.blocking(t)
		assertState(t, f.createPlan(t, twoPages, ""), http.StatusOK, twoPagesPlanned)
		assertState(t, f.execute(), http.StatusAccepted, twoPagesRunning)
		w.waitEntered(t)

		test_utils.AssertResponse(t, f.createPlan(t, twoPages, ""), http.StatusInternalServerError, importerFailedBody)
	})
}

// TestImporterRouter_CreatePlan_ZipLimits pins the four zip extraction limits
// through the router, each tripped by a small archive under tiny limits.
func TestImporterRouter_CreatePlan_ZipLimits(t *testing.T) {
	tooManyEntries := coreshared.DefaultZipExtractionLimits
	tooManyEntries.MaxEntries = 2
	tests := []struct {
		name     string
		limits   coreshared.ExtractionLimits
		files    map[string]string
		wantBody string
	}{
		{
			"entry too large",
			coreshared.ExtractionLimits{MaxEntryBytes: 100, MaxTotalBytes: 1 << 30, MaxRatio: 1 << 30, RatioFloorBytes: 1 << 30},
			map[string]string{"big.md": string(bytes.Repeat([]byte("A"), 200))},
			`{"error":{"code":"importer_zip_entry_too_large","message":"A file inside the uploaded archive is too large","template":"zip entry exceeds the per-file size limit"}}`,
		},
		{
			"extracted size too large",
			coreshared.ExtractionLimits{MaxEntryBytes: 1 << 30, MaxTotalBytes: 100, MaxRatio: 1 << 30, RatioFloorBytes: 1 << 30},
			map[string]string{"a.md": string(bytes.Repeat([]byte("A"), 60)), "b.md": string(bytes.Repeat([]byte("B"), 60))},
			`{"error":{"code":"importer_zip_extracted_too_large","message":"The uploaded archive is too large once decompressed","template":"decompressed zip contents exceed the total size limit"}}`,
		},
		{
			"ratio too high",
			coreshared.ExtractionLimits{MaxEntryBytes: 1 << 30, MaxTotalBytes: 1 << 30, MaxRatio: 3, RatioFloorBytes: 50},
			map[string]string{"bomb.md": string(bytes.Repeat([]byte("A"), 5000))},
			`{"error":{"code":"importer_zip_ratio_too_high","message":"The uploaded archive looks like a decompression bomb","template":"zip entry's decompression ratio exceeds the allowed maximum"}}`,
		},
		{
			"too many entries",
			tooManyEntries,
			map[string]string{"a.md": "a", "b.md": "b", "c.md": "c"},
			`{"error":{"code":"importer_zip_too_many_entries","message":"The uploaded archive contains too many files","template":"zip archive contains more entries than allowed"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newImporterRouter(t, noSession, newRouterWiki(t))
			f.svc.SetZipExtractionLimits(tt.limits)
			test_utils.AssertResponse(t, f.createPlan(t, tt.files, ""), http.StatusRequestEntityTooLarge, tt.wantBody)
		})
	}
}

// TestImporterRouter_CreatePlan_RejectedUploads pins the upload rejections
// through the router; routes_test.go covers the full list on the handler.
func TestImporterRouter_CreatePlan_RejectedUploads(t *testing.T) {
	otherPart, otherPartType := multipartFile(t, "attachment", "import.zip", []byte("zip"))
	tests := []struct {
		name, body, contentType string
		wantCode                int
		wantBody                string
	}{
		{"missing file", otherPart, otherPartType, http.StatusBadRequest, missingFileBody},
		{"JSON body", `{"file":"x"}`, "application/json", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"empty body", "", "", http.StatusRequestEntityTooLarge, uploadTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newImporterRouter(t, noSession, newRouterWiki(t))
			rec := f.send(http.MethodPost, "/api/import/plan", f.editorToken, bytes.NewBufferString(tt.body), tt.contentType)
			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
		})
	}
}

func TestImporterRouter_GetPlan(t *testing.T) {
	f := newImporterRouter(t, noSession, newRouterWiki(t))
	test_utils.AssertResponse(t, f.getPlan(), http.StatusNotFound, noPlanBody)

	created := f.createPlan(t, twoPages, "")
	assertState(t, created, http.StatusOK, twoPagesPlanned)
	test_utils.AssertResponse(t, f.getPlan(), http.StatusOK, created.Body.String())
}

func TestImporterRouter_Execute(t *testing.T) {
	t.Run("without a plan", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		test_utils.AssertResponse(t, f.execute(), http.StatusNotFound, noPlanBody)
	})

	t.Run("starts the run, then answers the finished plan with 200", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		f.createPlan(t, twoPages, "")

		assertState(t, f.execute(), http.StatusAccepted, twoPagesRunning)
		completed := waitForExecution(t, f, "completed")
		if got := normalizeState(completed); got != twoPagesCompleted {
			t.Errorf("completed plan =\n%s\nwant\n%s", got, twoPagesCompleted)
		}
		test_utils.AssertResponse(t, f.execute(), http.StatusOK, string(completed))
	})

	t.Run("a run without items has no result items", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		assertState(t, f.createPlan(t, map[string]string{"readme.txt": "not markdown"}, ""), http.StatusOK,
			`{"id":"ID","tree_hash":"","items":[],"errors":[],"execution_status":"planned","cancel_requested":false,"processed_items":0,"total_items":0}`)
		f.execute()
		if got := normalizeState(waitForExecution(t, f, "completed")); got != `{"id":"ID","tree_hash":"","items":[],"errors":[],"execution_status":"completed","cancel_requested":false,"execution_result":{"imported_count":0,"updated_count":0,"skipped_count":0,"items":[],"tree_hash":"","tree_hash_before":""},"processed_items":0,"total_items":0,"started_at":"TIME","finished_at":"TIME"}` {
			t.Errorf("completed plan = %s", got)
		}
	})

	t.Run("a canceled import runs again from the first item and fails as stale", func(t *testing.T) {
		w := newRouterWiki(t)
		w.countChanges = true
		f := newImporterRouter(t, noSession, w)
		release := w.blocking(t)
		f.createPlan(t, twoPages, "")
		f.execute()
		w.waitEntered(t)
		f.clearPlan()
		release()
		waitForExecution(t, f, "canceled")

		// The plan was made against h0; the canceled run created a.md (h1).
		assertState(t, f.execute(), http.StatusAccepted, strings.Replace(twoPagesRunning, `"tree_hash":""`, `"tree_hash":"h0"`, 1))
		failed := normalizeState(waitForExecution(t, f, "failed"))
		want := `{"id":"ID","tree_hash":"h0",` + twoPagesItems + `,"execution_status":"failed","cancel_requested":false,` +
			`"execution_error":"plan is stale: expected tree_hash h0 but got h1","processed_items":0,"total_items":2,"started_at":"TIME","finished_at":"TIME"}`
		if failed != want {
			t.Errorf("failed plan =\n%s\nwant\n%s", failed, want)
		}
	})

	t.Run("while running answers 202 with the running plan", func(t *testing.T) {
		w := newRouterWiki(t)
		f := newImporterRouter(t, noSession, w)
		w.blocking(t)
		f.createPlan(t, twoPages, "")
		f.execute()
		w.waitEntered(t)

		assertState(t, f.execute(), http.StatusAccepted, fmt.Sprintf(twoPagesInProgress, false))
	})
}

func TestImporterRouter_ClearPlan(t *testing.T) {
	t.Run("without a plan", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		test_utils.AssertResponse(t, f.clearPlan(), http.StatusOK, "null")
	})

	t.Run("clears a planned plan", func(t *testing.T) {
		f := newImporterRouter(t, noSession, newRouterWiki(t))
		f.createPlan(t, twoPages, "")
		test_utils.AssertResponse(t, f.clearPlan(), http.StatusOK, "null")
		test_utils.AssertResponse(t, f.getPlan(), http.StatusNotFound, noPlanBody)
	})

	t.Run("cancels a running import, then clears it", func(t *testing.T) {
		w := newRouterWiki(t)
		f := newImporterRouter(t, noSession, w)
		release := w.blocking(t)
		f.createPlan(t, twoPages, "")
		f.execute()
		w.waitEntered(t)

		assertState(t, f.clearPlan(), http.StatusAccepted, fmt.Sprintf(twoPagesInProgress, true))

		release()
		canceled := normalizeState(waitForExecution(t, f, "canceled"))
		if want := `{"id":"ID","tree_hash":"",` + twoPagesItems + `,"execution_status":"canceled","cancel_requested":false,` +
			`"execution_result":{"imported_count":1,"updated_count":0,"skipped_count":0,"items":[{"source_path":"a.md","target_path":"a","action":"created","notes":[]}],"tree_hash":"","tree_hash_before":""},` +
			`"processed_items":1,"total_items":2,"started_at":"TIME","finished_at":"TIME"}`; canceled != want {
			t.Errorf("canceled plan =\n%s\nwant\n%s", canceled, want)
		}
		test_utils.AssertResponse(t, f.clearPlan(), http.StatusOK, "null")
		test_utils.AssertResponse(t, f.getPlan(), http.StatusNotFound, noPlanBody)
	})
}

// TestImporterRouter_Access pins who may call the importer routes: editors
// and admins, never anonymous callers or viewers, writes only with the CSRF
// token. The routes run without a plan, so an allowed caller gets the
// answer of an empty importer.
func TestImporterRouter_Access(t *testing.T) {
	type route struct {
		name, method, url string
		write             bool
		// okCode and okBody are the answer of an allowed caller.
		okCode int
		okBody string
	}
	routes := []route{
		{"create plan", http.MethodPost, "/api/import/plan", true, http.StatusRequestEntityTooLarge, uploadTooLargeBody},
		{"get plan", http.MethodGet, "/api/import/plan", false, http.StatusNotFound, noPlanBody},
		{"execute", http.MethodPost, "/api/import/execute", true, http.StatusNotFound, noPlanBody},
		{"clear plan", http.MethodDelete, "/api/import/plan", true, http.StatusOK, "null"},
	}

	type caller struct {
		name    string
		opts    httpinternal.RouterOptions
		session string // "" or a coreauth role
		noCSRF  bool
		// denyCode and denyBody answer every route; zero means allowed.
		denyCode int
		denyBody string
		// writesOnly limits the denial to the writes.
		writesOnly bool
	}
	callers := []caller{
		{"without a session", noSession, "", false, http.StatusUnauthorized, missingToken, false},
		{"without a session and with public access", publicRead, "", false, http.StatusUnauthorized, missingToken, false},
		{"as viewer", noSession, coreauth.RoleViewer, false, http.StatusForbidden, editorOrAdminOnly, false},
		{"as editor without the CSRF token", noSession, coreauth.RoleEditor, true, http.StatusForbidden, missingCSRF, true},
		{"as editor", noSession, coreauth.RoleEditor, false, 0, "", false},
		{"as admin", noSession, coreauth.RoleAdmin, false, 0, "", false},
		{"with authentication disabled", authDisabled, "", false, 0, "", false},
	}
	for _, c := range callers {
		f := newImporterRouter(t, c.opts, newRouterWiki(t))
		token := ""
		switch c.session {
		case coreauth.RoleEditor:
			token = f.editorToken
		case coreauth.RoleAdmin, coreauth.RoleViewer:
			token = f.signIn(t, c.session)
		}
		send := f.send
		if c.noCSRF {
			send = f.sendWithoutCSRF
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				wantCode, wantBody := r.okCode, r.okBody
				if c.denyCode != 0 && (r.write || !c.writesOnly) {
					wantCode, wantBody = c.denyCode, c.denyBody
				}
				test_utils.AssertResponse(t, send(r.method, r.url, token, nil, ""), wantCode, wantBody)
			})
		}
	}
}

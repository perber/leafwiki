package assets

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
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	coreassets "github.com/perber/wiki/internal/core/assets"
	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/test_utils"
)

// Router options for the access modes the route tests use.
var (
	// signedIn injects the public editor, as with authentication disabled.
	signedIn = httpinternal.RouterOptions{AuthDisabled: true}
	// noSession has no session and public access off.
	noSession = httpinternal.RouterOptions{}
	// publicRead has no session and public access on.
	publicRead = httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(true)}
)

const csrfToken = "route-test-csrf-token"

// assetsFixture is the real router over two pages: pageID has existing.txt
// and other.txt on disk, emptyPageID has no asset folder.
type assetsFixture struct {
	router              http.Handler
	dir                 string
	pageID, emptyPageID string
	editorToken         string
	viewerToken         string
}

func newAssetsRouter(t *testing.T, opts httpinternal.RouterOptions) *assetsFixture {
	t.Helper()
	dir := t.TempDir()

	slugs := tree.NewSlugService(nil)
	ts := tree.NewTreeService(dir, slugs)
	if err := ts.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}
	f := &assetsFixture{dir: dir}
	kind := tree.NodeKindPage
	for _, p := range []struct {
		id          *string
		title, slug string
	}{
		{&f.pageID, "Page", "page"},
		{&f.emptyPageID, "Empty", "empty"},
	} {
		id, err := ts.CreateNode("system", nil, p.title, p.slug, &kind)
		if err != nil {
			t.Fatalf("CreateNode %q: %v", p.slug, err)
		}
		*p.id = *id
	}
	assetDir := filepath.Join(dir, "assets", f.pageID)
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for _, name := range []string{"existing.txt", "other.txt"} {
		if err := os.WriteFile(filepath.Join(assetDir, name), []byte("content of "+name), 0o644); err != nil {
			t.Fatalf("WriteFile %q: %v", name, err)
		}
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

	// Real sessions of the two roles: an editor may write, a viewer only reads.
	f.editorToken = createUserAndLogin(t, userService, authService, "editor", coreauth.RoleEditor, "route-test-password-1")
	f.viewerToken = createUserAndLogin(t, userService, authService, "viewer", coreauth.RoleViewer, "route-test-password-2")

	assetService := coreassets.NewAssetService(dir, slugs)
	log := slog.Default()
	// The revision service is nil: recordAssetRevision skips it.
	routes := NewRoutes(RoutesConfig{
		Upload:      NewUploadAssetUseCase(ts, assetService, nil, log),
		List:        NewListAssetsUseCase(ts, assetService),
		Rename:      NewRenameAssetUseCase(ts, assetService, nil, log),
		Delete:      NewDeleteAssetUseCase(ts, assetService, nil, log),
		AuthService: authService,
		AssetsDir:   assetService.GetAssetsDir(),
		Log:         log,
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
func (f *assetsFixture) request(method, url, token string, body io.Reader, contentType string, withCSRF bool) *httptest.ResponseRecorder {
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
func (f *assetsFixture) send(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, method != http.MethodGet)
}

// sendWithoutCSRF is send without the CSRF cookie and header.
func (f *assetsFixture) sendWithoutCSRF(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, contentType, false)
}

func (f *assetsFixture) assetsURL(pageID string) string {
	return "/api/pages/" + pageID + "/assets"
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

// pageNotFoundBody is the 404 of every route for an unknown page ID.
func pageNotFoundBody(id string) string {
	return `{"error":{"code":"asset_page_not_found","message":"Page not found","template":"page %s not found","args":["` + id + `"]}}`
}

// The upload rejections: 413 for a body over the limit or not parseable as
// multipart, 400 for a multipart body without a "file" part.
const (
	fileTooLargeBody = `{"error":{"code":"asset_file_too_large","message":"File too large","template":"file too large"}}`
	missingFileBody  = `{"error":{"code":"asset_missing_file","message":"Missing file","template":"missing file"}}`
)

// assetNotFoundBody is the 404 of delete and rename for an unknown file.
func assetNotFoundBody(name string) string {
	return `{"error":{"code":"asset_not_found","message":"Asset not found","template":"asset %s not found","args":["` + name + `"]}}`
}

// assetURL is the public URL of a file of f.pageID.
func (f *assetsFixture) assetURL(name string) string { return "/assets/" + f.pageID + "/" + name }

// upload sends an upload of one file as the editor.
func (f *assetsFixture) upload(pageID, field, filename, content string) *httptest.ResponseRecorder {
	body, contentType := multipartFile(field, filename, content)
	return f.send(http.MethodPost, f.assetsURL(pageID), f.editorToken, body, contentType)
}

// list returns the files GET …/assets reports for f.pageID.
func (f *assetsFixture) list(t *testing.T) []string {
	t.Helper()
	rec := f.send(http.MethodGet, f.assetsURL(f.pageID), f.editorToken, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: status code = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return body.Files
}

func (f *assetsFixture) onDisk(name string) string {
	return filepath.Join(f.dir, "assets", f.pageID, name)
}

func assertFileExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if got := err == nil; got != want {
		t.Errorf("%s exists = %v, want %v", path, got, want)
	}
}

// TestAssetRoutes_List_WireShape pins GET /api/pages/{id}/assets: the files
// key with the URLs in directory order, [] and never null for a page without
// an asset folder, and the 404 for an unknown page.
func TestAssetRoutes_List_WireShape(t *testing.T) {
	f := newAssetsRouter(t, noSession)

	rec := f.send(http.MethodGet, f.assetsURL(f.pageID), f.editorToken, nil, "")
	test_utils.AssertJSONObjectShape(t, rec.Body.Bytes(), map[string]string{"files": "array"})
	test_utils.AssertResponse(t, rec, http.StatusOK, `{"files":["`+f.assetURL("existing.txt")+`","`+f.assetURL("other.txt")+`"]}`)

	test_utils.AssertResponse(t, f.send(http.MethodGet, f.assetsURL(f.emptyPageID), f.editorToken, nil, ""), http.StatusOK, `{"files":[]}`)
	test_utils.AssertResponse(t, f.send(http.MethodGet, f.assetsURL("unknown"), f.editorToken, nil, ""), http.StatusNotFound, pageNotFoundBody("unknown"))
}

// TestAssetRoutes_Upload pins POST /api/pages/{id}/assets: the 201 with the
// file URL, the file on disk and in the list, and the two handler failures.
func TestAssetRoutes_Upload(t *testing.T) {
	f := newAssetsRouter(t, noSession)

	test_utils.AssertResponse(t, f.upload(f.pageID, "file", "notes.txt", "hello"), http.StatusCreated, `{"file":"`+f.assetURL("notes.txt")+`"}`)
	got, err := os.ReadFile(f.onDisk("notes.txt"))
	if err != nil || string(got) != "hello" {
		t.Errorf("notes.txt on disk = %q (err %v), want hello", got, err)
	}
	if files := f.list(t); !slices.Contains(files, f.assetURL("notes.txt")) {
		t.Errorf("list = %v, want it to contain %s", files, f.assetURL("notes.txt"))
	}

	t.Run("other field name", func(t *testing.T) {
		test_utils.AssertResponse(t, f.upload(f.pageID, "attachment", "x.txt", "x"), http.StatusBadRequest, missingFileBody)
	})
	t.Run("unknown page", func(t *testing.T) {
		test_utils.AssertResponse(t, f.upload("unknown", "file", "x.txt", "x"), http.StatusNotFound, pageNotFoundBody("unknown"))
	})
}

// TestAssetRoutes_Upload_NotMultipart pins that a body that is not valid
// multipart/form-data is answered like an oversize file: the handler maps
// every parse error, not only a body over the limit, to 413.
func TestAssetRoutes_Upload_NotMultipart(t *testing.T) {
	f := newAssetsRouter(t, noSession)

	tests := []struct {
		name, body, contentType string
	}{
		{"JSON body", `{"file":"x"}`, "application/json"},
		{"URL-encoded body", "file=x", "application/x-www-form-urlencoded"},
		{"empty body", "", ""},
		{"multipart/mixed", "--x--\r\n", "multipart/mixed; boundary=x"},
		{"multipart without boundary", "x", "multipart/form-data"},
		{"broken multipart body", "not multipart", "multipart/form-data; boundary=x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.send(http.MethodPost, f.assetsURL(f.pageID), f.editorToken, strings.NewReader(tt.body), tt.contentType)
			test_utils.AssertResponse(t, rec, http.StatusRequestEntityTooLarge, fileTooLargeBody)
		})
	}
}

// TestAssetRoutes_Upload_PartAboveMultipartMaxMemory pins uploads whose file
// part is too large to be kept in memory and is spilled to a temp file: it is
// stored intact, and a rejection answers as for a small part and removes the
// spilled part right away.
func TestAssetRoutes_Upload_PartAboveMultipartMaxMemory(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	content := strings.Repeat("a", httpinternal.MultipartMaxMemory+4<<20)

	tests := []struct {
		name, query, field, filename string
		wantCode                     int
		wantBody                     string
	}{
		{"stored", "", "file", "big.txt", http.StatusCreated, `{"file":"` + f.assetURL("big.txt") + `"}`},
		{"other field name", "", "attachment", "attachment.txt", http.StatusBadRequest, missingFileBody},
		{"malformed query string", "?a=%zz", "file", "query.txt", http.StatusRequestEntityTooLarge, fileTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := test_utils.UseTempDir(t)
			body, contentType := multipartFile(tt.field, tt.filename, content)

			rec := f.send(http.MethodPost, f.assetsURL(f.pageID)+tt.query, f.editorToken, body, contentType)

			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
			if tt.wantCode != http.StatusCreated {
				assertFileExists(t, f.onDisk(tt.filename), false)
				if names := test_utils.DirEntryNames(t, tempDir); len(names) != 0 {
					t.Errorf("temp files left behind: %v", names)
				}
				return
			}
			got, err := os.ReadFile(f.onDisk(tt.filename))
			if err != nil || string(got) != content {
				t.Errorf("%s on disk: %d bytes (err %v), want the %d bytes sent", tt.filename, len(got), err, len(content))
			}
		})
	}
}

// TestAssetRoutes_Upload_SizeLimit pins the upload limit of the router options:
// a file below it is stored, one above it is a 413 asset_file_too_large.
func TestAssetRoutes_Upload_SizeLimit(t *testing.T) {
	f := newAssetsRouter(t, httpinternal.RouterOptions{MaxAssetUploadSizeBytes: 1024})

	test_utils.AssertResponse(t, f.upload(f.pageID, "file", "small.txt", strings.Repeat("a", 100)), http.StatusCreated, `{"file":"`+f.assetURL("small.txt")+`"}`)
	test_utils.AssertResponse(t, f.upload(f.pageID, "file", "big.txt", strings.Repeat("a", 2048)), http.StatusRequestEntityTooLarge, fileTooLargeBody)
	assertFileExists(t, f.onDisk("big.txt"), false)
}

// TestAssetRoutes_Upload_BodyAtTheLimit pins that the limit counts the whole
// request body, multipart framing included: a body of exactly the limit is
// stored in full (so the use case gets a MaxBytes no smaller than the file),
// and one byte more is a 413.
func TestAssetRoutes_Upload_BodyAtTheLimit(t *testing.T) {
	const limit = 1024
	f := newAssetsRouter(t, httpinternal.RouterOptions{MaxAssetUploadSizeBytes: limit})
	// framing is the body size of an upload of an empty file named filename.
	framing := func(filename string) int {
		body, _ := multipartFile("file", filename, "")
		return body.(*bytes.Buffer).Len()
	}

	tests := []struct {
		name, filename string
		fileSize       int
		wantBodySize   int
		wantCode       int
		wantBody       string
	}{
		{"body at the limit", "at.txt", limit - framing("at.txt"), limit, http.StatusCreated, `{"file":"` + f.assetURL("at.txt") + `"}`},
		{"body one byte over the limit", "over.txt", limit - framing("over.txt") + 1, limit + 1, http.StatusRequestEntityTooLarge, fileTooLargeBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := strings.Repeat("a", tt.fileSize)
			body, contentType := multipartFile("file", tt.filename, content)
			if got := body.(*bytes.Buffer).Len(); got != tt.wantBodySize {
				t.Fatalf("body size = %d, want %d", got, tt.wantBodySize)
			}

			rec := f.send(http.MethodPost, f.assetsURL(f.pageID), f.editorToken, body, contentType)

			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
			if tt.wantCode != http.StatusCreated {
				assertFileExists(t, f.onDisk(tt.filename), false)
				return
			}
			if got, err := os.ReadFile(f.onDisk(tt.filename)); err != nil || string(got) != content {
				t.Errorf("%s on disk: %d bytes (err %v), want the %d bytes sent", tt.filename, len(got), err, len(content))
			}
		})
	}
}

// TestAssetRoutes_Upload_MultipartVariants pins that the handler adds no
// Content-Type check of its own on top of ParseUploadedFile: a media type in
// another case is accepted, an empty file is stored, and of two "file" parts
// the first is stored.
func TestAssetRoutes_Upload_MultipartVariants(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	const contentType = "multipart/form-data; boundary=b0undary"
	filePart := func(filename, content string) string {
		return "--b0undary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + filename + "\"\r\n" +
			"Content-Type: application/octet-stream\r\n\r\n" + content + "\r\n"
	}
	const end = "--b0undary--\r\n"
	created := func(name string) string { return `{"file":"` + f.assetURL(name) + `"}` }

	tests := []struct {
		name, body, contentType string
		wantCode                int
		wantBody                string
	}{
		{"upper-case media type", filePart("upper.txt", "x") + end, "Multipart/Form-Data; boundary=b0undary", http.StatusCreated, created("upper.txt")},
		{"empty file", filePart("empty.txt", "") + end, contentType, http.StatusCreated, created("empty.txt")},
		{"two file parts", filePart("first.txt", "1") + filePart("second.txt", "2") + end, contentType, http.StatusCreated, created("first.txt")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.send(http.MethodPost, f.assetsURL(f.pageID), f.editorToken, strings.NewReader(tt.body), tt.contentType)
			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
		})
	}
	assertFileExists(t, f.onDisk("second.txt"), false)
}

// TestAssetRoutes_Upload_SpilledPartRemovedByTheServer pins a stored upload
// over a real server whose part was spilled to a temp file: net/http removes
// the temp file once the handler has returned, which on Windows only succeeds
// because the handler closed the file before.
func TestAssetRoutes_Upload_SpilledPartRemovedByTheServer(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	tempDir := test_utils.UseTempDir(t)
	srv := httptest.NewServer(f.router)
	defer srv.Close()
	content := strings.Repeat("a", httpinternal.MultipartMaxMemory+1<<20)
	body, contentType := multipartFile("file", "served.txt", content)

	req, err := http.NewRequest(http.MethodPost, srv.URL+f.assetsURL(f.pageID), body)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-CSRF-Token", csrfToken)
	req.AddCookie(&http.Cookie{Name: "leafwiki_at", Value: f.editorToken})
	req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	got, err := io.ReadAll(resp.Body)
	test_utils.WrapCloseWithErrorCheck(resp.Body.Close, t)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if want := `{"file":"` + f.assetURL("served.txt") + `"}`; resp.StatusCode != http.StatusCreated || string(got) != want {
		t.Fatalf("response = %d %s, want 201 %s", resp.StatusCode, got, want)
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
}

// TestAssetRoutes_Upload_StoredName pins the name an upload is stored under:
// slugged, numbered when taken, and without any path of the client's file name,
// so nothing is written outside the page's asset folder.
func TestAssetRoutes_Upload_StoredName(t *testing.T) {
	f := newAssetsRouter(t, noSession)

	tests := []struct{ filename, wantName string }{
		{"notes.txt", "notes.txt"},
		{"notes.txt", "notes-1.txt"},
		// mime/multipart's Part.FileName already applies filepath.Base, so the
		// standard library strips the directory part before the app sees the name.
		{"../evil.txt", "evil.txt"},
		{"my file.txt", "my-file.txt"},
	}
	for _, tt := range tests {
		test_utils.AssertResponse(t, f.upload(f.pageID, "file", tt.filename, "x"), http.StatusCreated, `{"file":"`+f.assetURL(tt.wantName)+`"}`)
	}

	assertFileExists(t, filepath.Join(f.dir, "evil.txt"), false)
	assertFileExists(t, filepath.Join(f.dir, "assets", "evil.txt"), false)
	assertFileExists(t, filepath.Join(filepath.Dir(f.dir), "evil.txt"), false)
	entries, err := os.ReadDir(filepath.Join(f.dir, "assets"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != f.pageID {
		t.Errorf("assets folder holds %v, want only %s", entries, f.pageID)
	}
}

// TestAssetRoutes_Rename pins PUT /api/pages/{id}/assets/rename: the 200 with
// the new URL, the file moved, and the exact body of every failure.
func TestAssetRoutes_Rename(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	rename := func(pageID, body string) *httptest.ResponseRecorder {
		return f.send(http.MethodPut, f.assetsURL(pageID)+"/rename", f.editorToken, strings.NewReader(body), "application/json")
	}
	invalidName := func(name string) string {
		return `{"error":{"code":"asset_invalid_name","message":"Invalid asset name","template":"invalid asset name %s","args":["` + name + `"]}}`
	}

	tests := []struct {
		name     string
		pageID   string
		body     string
		wantCode int
		wantBody string
	}{
		{"missing new_filename", f.pageID, `{"old_filename":"existing.txt"}`, http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_payload","message":"Invalid payload","template":"invalid payload"}}`},
		{"invalid JSON", f.pageID, `{`, http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_payload","message":"Invalid payload","template":"invalid payload"}}`},
		{"changed extension", f.pageID, `{"old_filename":"existing.txt","new_filename":"renamed.pdf"}`, http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_extension","message":"Asset extension must not change","template":"asset extension must not change from %s","args":[".txt"]}}`},
		{"new name with a path", f.pageID, `{"old_filename":"existing.txt","new_filename":"../x.txt"}`, http.StatusBadRequest, invalidName("../x.txt")},
		{"old name with a path", f.pageID, `{"old_filename":"../existing.txt","new_filename":"renamed.txt"}`, http.StatusBadRequest, invalidName("../existing.txt")},
		{"unknown old name", f.pageID, `{"old_filename":"nope.txt","new_filename":"renamed.txt"}`, http.StatusNotFound, assetNotFoundBody("nope.txt")},
		{"new name taken", f.pageID, `{"old_filename":"existing.txt","new_filename":"other.txt"}`, http.StatusConflict,
			`{"error":{"code":"asset_already_exists","message":"Asset already exists","template":"asset %s already exists","args":["other.txt"]}}`},
		{"unknown page", "unknown", `{"old_filename":"existing.txt","new_filename":"renamed.txt"}`, http.StatusNotFound, pageNotFoundBody("unknown")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, rename(tt.pageID, tt.body), tt.wantCode, tt.wantBody)
		})
	}
	assertFileExists(t, f.onDisk("existing.txt"), true)

	test_utils.AssertResponse(t, rename(f.pageID, `{"old_filename":"existing.txt","new_filename":"renamed.txt"}`), http.StatusOK, `{"url":"`+f.assetURL("renamed.txt")+`"}`)
	assertFileExists(t, f.onDisk("existing.txt"), false)
	assertFileExists(t, f.onDisk("renamed.txt"), true)
}

// TestAssetRoutes_Delete pins DELETE /api/pages/{id}/assets/{name}: the 200
// message, the file gone from disk and list, and the two 404s.
func TestAssetRoutes_Delete(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	del := func(pageID, name string) *httptest.ResponseRecorder {
		return f.send(http.MethodDelete, f.assetsURL(pageID)+"/"+name, f.editorToken, nil, "")
	}

	test_utils.AssertResponse(t, del("unknown", "existing.txt"), http.StatusNotFound, pageNotFoundBody("unknown"))
	test_utils.AssertResponse(t, del(f.pageID, "nope.txt"), http.StatusNotFound, assetNotFoundBody("nope.txt"))
	test_utils.AssertResponse(t, del(f.emptyPageID, "existing.txt"), http.StatusNotFound, assetNotFoundBody("existing.txt"))

	test_utils.AssertResponse(t, del(f.pageID, "existing.txt"), http.StatusOK, `{"message":"asset deleted"}`)
	assertFileExists(t, f.onDisk("existing.txt"), false)
	if got, want := f.list(t), []string{f.assetURL("other.txt")}; !reflect.DeepEqual(got, want) {
		t.Errorf("list = %v, want %v", got, want)
	}
}

// TestAssetRoutes_Delete_OddNames pins what a name that is empty or a path
// answers today. The router never hands an empty :name to the handler (the core
// would reject it as asset_invalid_name anyway); ".." and a backslash name do
// reach the core and are asset_invalid_name. A slash in the name, encoded or
// not, does not match the route at all.
func TestAssetRoutes_Delete_OddNames(t *testing.T) {
	f := newAssetsRouter(t, noSession)
	const notFound = "404 page not found"

	tests := []struct {
		name     string
		suffix   string
		wantCode int
		wantBody string
	}{
		{"empty name", "/assets/", http.StatusNotFound, notFound},
		{"encoded slash", "/assets/a%2Fb.txt", http.StatusNotFound, notFound},
		{"dot dot", "/assets/..", http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_name","message":"Invalid asset name","template":"invalid asset name %s","args":[".."]}}`},
		{"backslash", "/assets/a%5Cb.txt", http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_name","message":"Invalid asset name","template":"invalid asset name %s","args":["a\\b.txt"]}}`},
		{"encoded dot dot", "/assets/%2E%2E", http.StatusBadRequest,
			`{"error":{"code":"asset_invalid_name","message":"Invalid asset name","template":"invalid asset name %s","args":[".."]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.send(http.MethodDelete, "/api/pages/"+f.pageID+tt.suffix, f.editorToken, nil, "")
			test_utils.AssertResponse(t, rec, tt.wantCode, tt.wantBody)
		})
	}
	assertFileExists(t, f.onDisk("existing.txt"), true)
}

// TestAssetRoutes_Access pins the gate of the four routes: the list is a read
// (public access lets an anonymous caller in), the three writes need an editor
// or admin with a valid CSRF token, and with authentication disabled everyone
// is the public editor. 401, 403 and CSRF bodies are the middleware's flat
// {"error": string}, not the localized envelope.
func TestAssetRoutes_Access(t *testing.T) {
	const (
		missingToken = `{"error":"Missing or invalid access token"}`
		editorOnly   = `{"error":"Editor or Admin role required"}`
		missingCSRF  = `{"error":"CSRF token missing"}`
	)
	type route struct {
		name string
		// call sends the request of the route through send.
		call func(f *assetsFixture, token string, send func(method, url, token string, body io.Reader, contentType string) *httptest.ResponseRecorder) *httptest.ResponseRecorder
		// okCode and okBody are the answer of an allowed caller.
		okCode int
		okBody func(f *assetsFixture) string
	}
	routes := []route{
		{"list", func(f *assetsFixture, token string, send func(string, string, string, io.Reader, string) *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			return send(http.MethodGet, f.assetsURL(f.pageID), token, nil, "")
		}, http.StatusOK, func(f *assetsFixture) string {
			return `{"files":["` + f.assetURL("existing.txt") + `","` + f.assetURL("other.txt") + `"]}`
		}},
		{"upload", func(f *assetsFixture, token string, send func(string, string, string, io.Reader, string) *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			body, contentType := multipartFile("file", "notes.txt", "hello")
			return send(http.MethodPost, f.assetsURL(f.pageID), token, body, contentType)
		}, http.StatusCreated, func(f *assetsFixture) string { return `{"file":"` + f.assetURL("notes.txt") + `"}` }},
		// A body the upload handler rejects: the gate answers first, so a
		// caller without the right gets 401 or 403, never the handler's 413.
		{"upload of a body that is not multipart", func(f *assetsFixture, token string, send func(string, string, string, io.Reader, string) *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			return send(http.MethodPost, f.assetsURL(f.pageID), token, strings.NewReader(`{"file":"x"}`), "application/json")
		}, http.StatusRequestEntityTooLarge, func(*assetsFixture) string { return fileTooLargeBody }},
		{"rename", func(f *assetsFixture, token string, send func(string, string, string, io.Reader, string) *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			return send(http.MethodPut, f.assetsURL(f.pageID)+"/rename", token, strings.NewReader(`{"old_filename":"existing.txt","new_filename":"renamed.txt"}`), "application/json")
		}, http.StatusOK, func(f *assetsFixture) string { return `{"url":"` + f.assetURL("renamed.txt") + `"}` }},
		{"delete", func(f *assetsFixture, token string, send func(string, string, string, io.Reader, string) *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			return send(http.MethodDelete, f.assetsURL(f.pageID)+"/other.txt", token, nil, "")
		}, http.StatusOK, func(*assetsFixture) string { return `{"message":"asset deleted"}` }},
	}

	type caller struct {
		name    string
		opts    httpinternal.RouterOptions
		session string // "", "editor" or "viewer"
		noCSRF  bool
		// want gives the status and body for a route; ok means the route's own answer.
		want func(r route) (code int, body string, ok bool)
	}
	allowed := func(route) (int, string, bool) { return 0, "", true }
	callers := []caller{
		{"without a session", noSession, "", false, func(route) (int, string, bool) { return http.StatusUnauthorized, missingToken, false }},
		{"without a session and with public access", publicRead, "", false, func(r route) (int, string, bool) {
			if r.name == "list" {
				return 0, "", true
			}
			return http.StatusUnauthorized, missingToken, false
		}},
		{"as viewer", noSession, "viewer", false, func(r route) (int, string, bool) {
			if r.name == "list" {
				return 0, "", true
			}
			return http.StatusForbidden, editorOnly, false
		}},
		{"as editor", noSession, "editor", false, allowed},
		{"as editor without the CSRF token", noSession, "editor", true, func(r route) (int, string, bool) {
			if r.name == "list" {
				return 0, "", true
			}
			return http.StatusForbidden, missingCSRF, false
		}},
		{"with authentication disabled", signedIn, "", false, allowed},
	}
	for _, c := range callers {
		f := newAssetsRouter(t, c.opts)
		token := map[string]string{"": "", "editor": f.editorToken, "viewer": f.viewerToken}[c.session]
		send := f.send
		if c.noCSRF {
			send = f.sendWithoutCSRF
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				wantCode, wantBody, ok := c.want(r)
				if ok {
					wantCode, wantBody = r.okCode, r.okBody(f)
				}
				test_utils.AssertResponse(t, r.call(f, token, send), wantCode, wantBody)
			})
		}
	}
}

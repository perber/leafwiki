package http_test

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/core/settings"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	authmw "github.com/perber/wiki/internal/http/middleware/auth"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/restore"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/test_utils"
	"github.com/perber/wiki/internal/wiki"
	_ "modernc.org/sqlite"
)

// shareLinksFixture is a wiki with API keys on and the share links switch on,
// one page, and an editor and a viewer next to the admin.
type shareLinksFixture struct {
	w          *wiki.Wiki
	router     *httpinternal.Router
	shareLinks *settings.Toggle
	storageDir string
	pageID     string
	editor     *coreauth.User
}

func newShareLinksFixture(t *testing.T) *shareLinksFixture {
	t.Helper()
	return newShareLinksFixtureWith(t, func(storageDir string) *settings.Toggle { return switchedOnShareLinks(t, storageDir) })
}

// switchedOnShareLinks is the share links switch in storageDir as an admin
// switched it on, so tests can switch it off again.
func switchedOnShareLinks(t *testing.T, storageDir string) *settings.Toggle {
	t.Helper()
	sw, err := settings.NewToggle(storageDir, "share-links.json")
	if err != nil {
		t.Fatalf("NewToggle: %v", err)
	}
	if err := sw.Set(true); err != nil {
		t.Fatalf("switch share links on: %v", err)
	}
	return sw
}

// newShareLinksFixtureWith is newShareLinksFixture with another switch, e.g.
// one pinned by --enable-share-links.
func newShareLinksFixtureWith(t *testing.T, newSwitch func(storageDir string) *settings.Toggle) *shareLinksFixture {
	t.Helper()
	storageDir := t.TempDir()
	sw := newSwitch(storageDir)
	w, err := wiki.NewWiki(&wiki.WikiOptions{
		StorageDir:             storageDir,
		AdminPassword:          "adminpassword",
		JWTSecret:              "secretkey",
		AccessTokenTimeout:     15 * time.Minute,
		RefreshTokenTimeout:    7 * 24 * time.Hour,
		EnableAPIKeyManagement: true,
		ShareLinks:             sw,
	})
	if err != nil {
		t.Fatalf("NewWiki: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.APIKeyService = w.APIKeyService()
		o.EnableAPIKeyManagement = true
	})
	editor, err := w.UserService().CreateUser("editor", "editor@example.com", "editorpassword", coreauth.RoleEditor)
	if err != nil {
		t.Fatalf("CreateUser editor: %v", err)
	}
	if _, err := w.UserService().CreateUser("viewer", "viewer@example.com", "viewerpassword", coreauth.RoleViewer); err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	page := createPageViaAPI(t, router, "Customer", "customer", nil, nil)
	return &shareLinksFixture{w: w, router: router, shareLinks: sw, storageDir: storageDir, pageID: page.ID, editor: editor}
}

// link creates a link to the fixture page directly through the service.
func (f *shareLinksFixture) link(t *testing.T) (*sharing.ShareLink, string) {
	t.Helper()
	link, token, err := f.w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{
		PageID: f.pageID, CreatedBy: f.editor.ID,
	})
	if err != nil {
		t.Fatalf("Create share link: %v", err)
	}
	return link, token
}

func (f *shareLinksFixture) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *shareLinksFixture) linksURL() string { return "/api/pages/" + f.pageID + "/share-links" }

// storedLinks counts the rows of share_links.db, read beside the running
// store (WAL mode allows a second reader). The "file:" prefix is required:
// modernc.org/sqlite ignores "?mode=ro" on a plain path and would open the
// database read-write.
func (f *shareLinksFixture) storedLinks(t *testing.T) int {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(filepath.Join(f.storageDir, "share_links.db")) + "?mode=ro"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open share_links.db: %v", err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM share_links").Scan(&n); err != nil {
		t.Fatalf("count share links: %v", err)
	}
	return n
}

// shareLinkRoute is one management route; url builds a request target that
// succeeds for an allowed caller. adminOnly routes refuse editors with 403;
// storeFree routes never open share_links.db.
type shareLinkRoute struct {
	method, name string
	body         string
	okStatus     int
	adminOnly    bool
	storeFree    bool
	url          func(t *testing.T, f *shareLinksFixture) string
}

// wantFor is the status route answers an allowed caller, or an editor when
// the route is for admins only.
func (r shareLinkRoute) wantFor(editor bool) int {
	if editor && r.adminOnly {
		return http.StatusForbidden
	}
	return r.okStatus
}

var shareLinkRoutes = []shareLinkRoute{
	{method: http.MethodPost, name: "create", body: `{}`, okStatus: http.StatusCreated,
		url: func(_ *testing.T, f *shareLinksFixture) string { return f.linksURL() }},
	{method: http.MethodGet, name: "list a page's links", okStatus: http.StatusOK,
		url: func(_ *testing.T, f *shareLinksFixture) string { return f.linksURL() }},
	{method: http.MethodDelete, name: "revoke", okStatus: http.StatusNoContent,
		url: func(t *testing.T, f *shareLinksFixture) string {
			link, _ := f.link(t)
			return "/api/share-links/" + link.ID
		}},
	{method: http.MethodGet, name: "list all links", okStatus: http.StatusOK, adminOnly: true,
		url: func(_ *testing.T, _ *shareLinksFixture) string { return "/api/share-links" }},
	{method: http.MethodGet, name: "read the settings", okStatus: http.StatusOK, storeFree: true,
		url: func(_ *testing.T, _ *shareLinksFixture) string { return shareLinksSettingsURL }},
	{method: http.MethodPut, name: "switch share links", body: `{"enabled":true}`, okStatus: http.StatusOK, adminOnly: true, storeFree: true,
		url: func(_ *testing.T, _ *shareLinksFixture) string { return shareLinksSwitchURL }},
}

const (
	shareLinksSwitchURL   = "/api/admin/settings/share-links"
	shareLinksSettingsURL = "/api/share-links/settings"
)

func TestShareLinks_RoutesByRole_AllowEditorsAndAdmins(t *testing.T) {
	f := newShareLinksFixture(t)
	callers := []struct {
		name, username, password string
		wantDenied               int // 0 = allowed
	}{
		{name: "anonymous", wantDenied: http.StatusUnauthorized},
		{name: "viewer", username: "viewer", password: "viewerpassword", wantDenied: http.StatusForbidden},
		{name: "editor", username: "editor", password: "editorpassword"},
		{name: "admin", username: "admin", password: "adminpassword"},
	}
	for _, route := range shareLinkRoutes {
		for _, caller := range callers {
			t.Run(route.name+" as "+caller.name, func(t *testing.T) {
				url := route.url(t, f)
				var rec *httptest.ResponseRecorder
				if caller.username == "" {
					req := httptest.NewRequest(route.method, url, strings.NewReader(route.body))
					req.Header.Set("Content-Type", "application/json")
					rec = f.serve(req)
				} else {
					rec = loginSession(t, f.router, caller.username, caller.password).send(f.router, route.method, url, strings.NewReader(route.body))
				}
				want := cmp.Or(caller.wantDenied, route.wantFor(caller.username == "editor"))
				if rec.Code != want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
				}
			})
		}
	}
}

// Managing share links is browser-session only: an API key, even an admin's,
// is refused, and a write without the CSRF token is refused too.
func TestShareLinks_RoutesWithAPIKeyOrWithoutCSRF_Are403(t *testing.T) {
	f := newShareLinksFixture(t)
	admin, err := f.w.UserService().GetUserByIdentifier("admin")
	if err != nil {
		t.Fatalf("admin: %v", err)
	}
	_, apiKey, err := f.w.APIKeyService().CreateAPIKey(coreauth.CreateAPIKeyParams{
		Name: "k", UserID: admin.ID, Role: coreauth.RoleAdmin, CreatedBy: admin.ID,
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	session := loginSession(t, f.router, "editor", "editorpassword")

	for _, route := range shareLinkRoutes {
		t.Run(route.name+" with an admin API key", func(t *testing.T) {
			if rec := f.serve(bearerJSONRequest(route.method, route.url(t, f), apiKey, route.body)); rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
		if route.method == http.MethodGet {
			continue // CSRF guards writes only
		}
		t.Run(route.name+" in a session without CSRF token", func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.url(t, f), strings.NewReader(route.body))
			req.Header.Set("Content-Type", "application/json")
			for _, c := range session.cookies {
				req.AddCookie(c)
			}
			if rec := f.serve(req); rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
	}
	// Only the links created as targets of the two refused revokes exist.
	if n := f.storedLinks(t); n != 2 {
		t.Errorf("stored links = %d, want the 2 created for the refused revokes", n)
	}
}

func TestShareLinks_RoutesWithShareLinksPinnedOff_Are404(t *testing.T) {
	w := createWikiTestInstance(t)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	router := newTestRouter(w, nil)
	page := createPageViaAPI(t, router, "Customer", "customer", nil, nil)
	session := loginSession(t, router, "admin", "adminpassword")

	for _, target := range []struct{ method, url string }{
		{http.MethodPost, "/api/pages/" + page.ID + "/share-links"},
		{http.MethodGet, "/api/pages/" + page.ID + "/share-links"},
		{http.MethodDelete, "/api/share-links/some-id"},
		{http.MethodGet, "/api/share-links"},
		{http.MethodPut, shareLinksSwitchURL},
		{http.MethodGet, shareLinksSettingsURL},
	} {
		if rec := session.send(router, target.method, target.url, strings.NewReader(`{}`)); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404 with share links pinned off", target.method, target.url, rec.Code)
		}
	}
}

// Switched off, no link can be created; the existing links stay listed and
// revocable, so an admin can clean up before switching back on.
func TestShareLinks_SwitchedOff_RefusesCreateKeepsListAndRevoke(t *testing.T) {
	f := newShareLinksFixture(t)
	link, _ := f.link(t)
	if err := f.shareLinks.Set(false); err != nil {
		t.Fatalf("switch share links off: %v", err)
	}
	session := loginSession(t, f.router, "admin", "adminpassword")

	rec := session.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkDisabled+`"`) {
		t.Fatalf("create = %d %s, want 403 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkDisabled)
	}
	for _, url := range []string{f.linksURL(), "/api/share-links"} {
		if rec := session.send(f.router, http.MethodGet, url, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), link.ID) {
			t.Errorf("GET %s = %d %s, want 200 with %s", url, rec.Code, rec.Body.String(), link.ID)
		}
	}
	if rec := session.send(f.router, http.MethodDelete, "/api/share-links/"+link.ID, nil); rec.Code != http.StatusNoContent {
		t.Errorf("revoke = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if n := f.storedLinks(t); n != 0 {
		t.Errorf("stored links = %d, want none", n)
	}
}

// An admin switches share links off and on again through the API: off, links
// neither open nor can be created; on, the same link opens again. Editors
// read the new state from the settings route right away.
func TestShareLinks_SwitchRoute_TurnsLinksOffAndOn(t *testing.T) {
	f := newShareLinksFixture(t)
	_, token := f.link(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	editor := loginSession(t, f.router, "editor", "editorpassword")
	shared := func() int {
		return f.serve(httptest.NewRequest(http.MethodGet, "/api/shared/"+token+"/page", nil)).Code
	}
	tests := []struct {
		name       string
		enabled    bool
		wantShared int
		wantCreate int
	}{
		{name: "off", enabled: false, wantShared: http.StatusNotFound, wantCreate: http.StatusForbidden},
		{name: "on again", enabled: true, wantShared: http.StatusOK, wantCreate: http.StatusCreated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"enabled":` + strconv.FormatBool(tc.enabled) + `}`
			rec := admin.send(f.router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(body))
			if rec.Code != http.StatusOK || rec.Body.String() != body {
				t.Fatalf("switch = %d %s, want 200 %s", rec.Code, rec.Body.String(), body)
			}
			if f.shareLinks.Enabled() != tc.enabled {
				t.Errorf("switch = %v, want %v", f.shareLinks.Enabled(), tc.enabled)
			}
			if code := shared(); code != tc.wantShared {
				t.Errorf("shared read = %d, want %d", code, tc.wantShared)
			}
			if rec := admin.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`)); rec.Code != tc.wantCreate {
				t.Errorf("create = %d %s, want %d", rec.Code, rec.Body.String(), tc.wantCreate)
			}
			// The editor's settings read follows the switch from one request
			// to the next; nothing caches the earlier answer.
			wantSettings := `{"enabled":` + strconv.FormatBool(tc.enabled) + `,"envManaged":false}`
			if rec := editor.send(f.router, http.MethodGet, shareLinksSettingsURL, nil); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != wantSettings {
				t.Errorf("settings = %d %s, want 200 %s", rec.Code, rec.Body.String(), wantSettings)
			}
		})
	}
}

// Pinned by --enable-share-links, the switch can't be changed: 409, and the
// switch stays as pinned.
func TestShareLinks_SwitchRoute_PinnedIs409(t *testing.T) {
	f := newShareLinksFixtureWith(t, func(string) *settings.Toggle { return settings.NewFixedToggle(true) })
	rec := loginSession(t, f.router, "admin", "adminpassword").send(f.router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(`{"enabled":false}`))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkEnvManaged+`"`) {
		t.Fatalf("switch = %d %s, want 409 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkEnvManaged)
	}
	if !f.shareLinks.Enabled() {
		t.Error("a pinned switch must stay on")
	}
}

// The settings tell an editor whether share links are on and whether
// --enable-share-links pins that, nothing else; they follow the switch.
func TestShareLinks_SettingsRoute_ReportsTheSwitch(t *testing.T) {
	tests := []struct {
		name      string
		newSwitch func(t *testing.T, storageDir string) *settings.Toggle
		want      string
	}{
		{name: "runtime on", newSwitch: switchedOnShareLinks, want: `{"enabled":true,"envManaged":false}`},
		{name: "runtime switched off", newSwitch: func(t *testing.T, storageDir string) *settings.Toggle {
			sw := switchedOnShareLinks(t, storageDir)
			if err := sw.Set(false); err != nil {
				t.Fatalf("switch share links off: %v", err)
			}
			return sw
		}, want: `{"enabled":false,"envManaged":false}`},
		{name: "pinned on", newSwitch: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(true) },
			want: `{"enabled":true,"envManaged":true}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newShareLinksFixtureWith(t, func(storageDir string) *settings.Toggle { return tc.newSwitch(t, storageDir) })
			rec := loginSession(t, f.router, "editor", "editorpassword").send(f.router, http.MethodGet, shareLinksSettingsURL, nil)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tc.want {
				t.Fatalf("settings = %d %s, want 200 %s", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

// /share-links/settings is a static segment beside /share-links/:id: the
// settings read doesn't shadow revoking, and a link ID "settings" is just an
// unknown link.
func TestShareLinks_SettingsRoute_DoesNotShadowRevoke(t *testing.T) {
	f := newShareLinksFixture(t)
	rec := loginSession(t, f.router, "admin", "adminpassword").send(f.router, http.MethodDelete, shareLinksSettingsURL, nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkNotFound+`"`) {
		t.Fatalf("revoke settings = %d %s, want 404 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkNotFound)
	}
}

func TestShareLinks_SwitchRouteInvalidBody_Is400(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	tests := []struct {
		name string
		body string
	}{
		{name: "no body", body: ``},
		{name: "empty object", body: `{}`},
		{name: "enabled null", body: `{"enabled":null}`},
		{name: "enabled as a string", body: `{"enabled":"false"}`},
		{name: "enabled as a number", body: `{"enabled":0}`},
		{name: "JSON array", body: `[]`},
		{name: "malformed JSON", body: `{"enabled":`},
		{name: "JSON null", body: `null`},
		{name: "bare boolean", body: `false`},
		{name: "enabled nested", body: `{"settings":{"enabled":false}}`},
		{name: "key with a trailing space", body: `{"ENABLED ":false}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := admin.send(f.router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(tc.body))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"share_link_invalid_request"`) {
				t.Fatalf("switch = %d %s, want 400 share_link_invalid_request", rec.Code, rec.Body.String())
			}
			if !f.shareLinks.Enabled() {
				t.Fatal("a refused body must not switch share links off")
			}
		})
	}
}

// sortedKeys returns the keys of a JSON object.
func sortedKeys(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// The create answer is the link and its token, nothing but the allow-listed
// fields, and it is never cached.
func TestShareLinks_Create_AnswersTheLinkAndTokenUncached(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "editor", "editorpassword")
	expires := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)

	rec := session.send(f.router, http.MethodPost, f.linksURL(),
		strings.NewReader(`{"includeChildren":true,"confirmSubtree":true,"expiresAt":"`+expires+`"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	if cc, pragma := rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"); cc != "no-store" || pragma != "no-cache" {
		t.Errorf("Cache-Control = %q, Pragma = %q, want no-store and no-cache", cc, pragma)
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sortedKeys(created); got != "link,token" {
		t.Fatalf("create keys = %s, want link,token", got)
	}
	token, _ := created["token"].(string)
	if !strings.HasPrefix(token, "lws_") {
		t.Fatalf("token = %q, want an lws_ token", token)
	}
	link, _ := created["link"].(map[string]any)
	if got := sortedKeys(link); got != "createdAt,createdBy,creatorKind,expiresAt,id,includeChildren,pageId,status" {
		t.Errorf("link keys = %s", got)
	}
	if link["pageId"] != f.pageID || link["includeChildren"] != true || link["status"] != "active" || link["expiresAt"] != expires ||
		link["creatorKind"] != "user" {
		t.Errorf("link = %v", link)
	}
	if creator, _ := link["createdBy"].(map[string]any); creator["id"] != f.editor.ID || creator["username"] != "editor" {
		t.Errorf("createdBy = %v, want the editor's label", link["createdBy"])
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "hash") {
		t.Errorf("create answer mentions a hash: %s", rec.Body.String())
	}

	list := session.send(f.router, http.MethodGet, f.linksURL(), nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), token[len("lws_"):]) || strings.Contains(strings.ToLower(list.Body.String()), "hash") {
		t.Fatalf("list leaks the token or its hash: %s", list.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed) != 1 || sortedKeys(listed[0]) != sortedKeys(link) || listed[0]["id"] != link["id"] {
		t.Errorf("listed = %v, want the created link with the same keys", listed)
	}
}

// A page without links, an unknown or odd page ID and the tree root all
// answer an empty JSON array; a deleted creator is omitted, not an error.
func TestShareLinks_ListEmptyOrUnknownPagesAndDeletedCreator_Is200(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "admin", "adminpassword")

	if rec := session.send(f.router, http.MethodGet, f.linksURL(), nil); rec.Code != http.StatusOK || rec.Body.String() != "[]" {
		t.Fatalf("list without links = %d %s, want 200 []", rec.Code, rec.Body.String())
	}
	f.link(t)
	for _, id := range []string{"missing", "root", "..%5C..", "%C3%BC", strings.Repeat("a", 4000)} {
		rec := session.send(f.router, http.MethodGet, "/api/pages/"+id+"/share-links", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != "[]" {
			t.Errorf("list %.20q = %d %s, want 200 []", id, rec.Code, rec.Body.String())
		}
	}

	if err := f.w.UserService().DeleteUser(f.editor.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	rec := session.send(f.router, http.MethodGet, f.linksURL(), nil)
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("list = %d %s (err %v), want one link", rec.Code, rec.Body.String(), err)
	}
	if _, ok := listed[0]["createdBy"]; ok || listed[0]["creatorKind"] != "deletedUser" {
		t.Errorf("createdBy = %v, creatorKind = %v; want createdBy omitted for a deleted user", listed[0]["createdBy"], listed[0]["creatorKind"])
	}
}

// A link the public editor created while authentication was disabled keeps
// working once authentication is enabled; the list marks its creator so an
// admin can find it.
func TestShareLinks_ListLinkOfThePublicEditor_MarksItsCreator(t *testing.T) {
	f := newShareLinksFixture(t)
	authDisabled := newTestRouter(f.w, func(o *httpinternal.RouterOptions) { o.AuthDisabled = true })
	const addr = "192.0.2.50:1000"
	cookies, csrf := anonymousCSRF(t, authDisabled, addr, nil)
	req := httptest.NewRequest(http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
	req.RemoteAddr = addr
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	created := httptest.NewRecorder()
	authDisabled.ServeHTTP(created, req)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"creatorKind":"publicEditor"`) {
		t.Fatalf("create with auth disabled = %d %s, want 201 by the public editor", created.Code, created.Body.String())
	}

	rec := loginSession(t, f.router, "admin", "adminpassword").send(f.router, http.MethodGet, f.linksURL(), nil)
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("list = %d %s (err %v), want one link", rec.Code, rec.Body.String(), err)
	}
	if _, ok := listed[0]["createdBy"]; ok || listed[0]["creatorKind"] != "publicEditor" {
		t.Errorf("createdBy = %v, creatorKind = %v; want only creatorKind publicEditor", listed[0]["createdBy"], listed[0]["creatorKind"])
	}
}

// A link created through the API opens the page for anyone holding it, and
// stops working as soon as an editor or admin revokes it (AC-L3).
func TestShareLinks_RoundTrip_CreateReadRevoke(t *testing.T) {
	f := newShareLinksFixture(t)
	editor := loginSession(t, f.router, "editor", "editorpassword")
	admin := loginSession(t, f.router, "admin", "adminpassword")

	rec := editor.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
	var created struct {
		Link  struct{ ID string } `json:"link"`
		Token string              `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s (err %v)", rec.Code, rec.Body.String(), err)
	}
	shared := func() int {
		return f.serve(httptest.NewRequest(http.MethodGet, "/api/shared/"+created.Token+"/page", nil)).Code
	}
	if code := shared(); code != http.StatusOK {
		t.Fatalf("shared read = %d, want 200", code)
	}

	// Any editor or admin may revoke any link: the admin revokes the editor's.
	if rec := admin.send(f.router, http.MethodDelete, "/api/share-links/"+created.Link.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if code := shared(); code != http.StatusNotFound {
		t.Fatalf("shared read after revoke = %d, want 404", code)
	}
	if rec := editor.send(f.router, http.MethodGet, f.linksURL(), nil); rec.Body.String() != "[]" {
		t.Errorf("list after revoke = %s, want []", rec.Body.String())
	}
	rec = editor.send(f.router, http.MethodDelete, "/api/share-links/"+created.Link.ID, nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkNotFound+`"`) {
		t.Fatalf("second revoke = %d %s, want 404 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkNotFound)
	}
}

// Revoking an unknown or odd ID is 404, the answer never echoes a token, and
// nothing else is removed.
func TestShareLinks_RevokeUnknownOrOddIDs_Is404(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "editor", "editorpassword")
	kept, keptToken := f.link(t)

	ids := []string{"missing", "%20", "..%5C" + kept.ID, kept.ID + "%00", "%27%20OR%201=1--", strings.Repeat("x", 4000), keptToken}
	for _, id := range ids {
		rec := session.send(f.router, http.MethodDelete, "/api/share-links/"+id, nil)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkNotFound+`"`) {
			t.Errorf("revoke %.20q = %d %s, want 404 %s", id, rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkNotFound)
		}
		if strings.Contains(rec.Body.String(), keptToken) {
			t.Errorf("revoke %.20q echoes the token: %s", id, rec.Body.String())
		}
	}
	if n := f.storedLinks(t); n != 1 {
		t.Errorf("stored links = %d, want only %s", n, kept.ID)
	}
}

func TestShareLinks_CreateInvalidRequest_Is400(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "editor", "editorpassword")
	tests := []struct {
		name     string
		url      string
		body     string
		wantCode int
		wantErr  string
	}{
		{name: "malformed JSON", url: f.linksURL(), body: `{"includeChildren":`, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "malformed expiry", url: f.linksURL(), body: `{"expiresAt":"tomorrow"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry in the past", url: f.linksURL(), body: `{"expiresAt":"2000-01-01T00:00:00Z"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "subpages without confirmation", url: f.linksURL(), body: `{"includeChildren":true}`, wantCode: http.StatusBadRequest, wantErr: "share_link_missing_subtree_confirmation"},
		{name: "unknown page", url: "/api/pages/missing/share-links", body: `{}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidPage},
		{name: "tree root", url: "/api/pages/root/share-links", body: `{}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidPage},
		{name: "no body", url: f.linksURL(), body: ``, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "JSON array", url: f.linksURL(), body: `[]`, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "includeChildren as a string", url: f.linksURL(), body: `{"includeChildren":"true","confirmSubtree":true}`, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "confirmSubtree as a number", url: f.linksURL(), body: `{"includeChildren":true,"confirmSubtree":1}`, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "expiry as a number", url: f.linksURL(), body: `{"expiresAt":4102444800}`, wantCode: http.StatusBadRequest, wantErr: "share_link_invalid_request"},
		{name: "subpages with confirmSubtree false", url: f.linksURL(), body: `{"includeChildren":true,"confirmSubtree":false}`, wantCode: http.StatusBadRequest, wantErr: "share_link_missing_subtree_confirmation"},
		{name: "subpages with confirmSubtree null", url: f.linksURL(), body: `{"includeChildren":true,"confirmSubtree":null}`, wantCode: http.StatusBadRequest, wantErr: "share_link_missing_subtree_confirmation"},
		{name: "date-only expiry", url: f.linksURL(), body: `{"expiresAt":"2099-12-31"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry without a zone", url: f.linksURL(), body: `{"expiresAt":"2099-12-31T23:59:59"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry with a space separator", url: f.linksURL(), body: `{"expiresAt":"2099-12-31 23:59:59Z"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry as a unix timestamp string", url: f.linksURL(), body: `{"expiresAt":"4102444800"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry a second ago with an offset", url: f.linksURL(), body: `{"expiresAt":"` + time.Now().Add(-time.Second).In(time.FixedZone("x", 14*3600)).Format(time.RFC3339) + `"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "expiry now", url: f.linksURL(), body: `{"expiresAt":"` + time.Now().UTC().Format(time.RFC3339) + `"}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidExpiry},
		{name: "page id with dots", url: "/api/pages/..%2E/share-links", body: `{}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidPage},
		{name: "page id with a backslash", url: "/api/pages/..%5C..%5Cetc/share-links", body: `{}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidPage},
		{name: "unicode page id", url: "/api/pages/%C3%BC%E2%9C%93/share-links", body: `{}`, wantCode: http.StatusBadRequest, wantErr: sharing.ErrCodeShareLinkInvalidPage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := session.send(f.router, http.MethodPost, tc.url, strings.NewReader(tc.body))
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantErr+`"`) {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body.String(), tc.wantCode, tc.wantErr)
			}
		})
	}
	if n := f.storedLinks(t); n != 0 {
		t.Errorf("stored links = %d, want none", n)
	}
}

// Bodies that are valid even though they are unusual: the confirmation alone,
// null and blank fields, unknown fields (never trusted for the creator, page or
// token), offset expiries (answered in UTC) and the farthest RFC 3339 year.
func TestShareLinks_CreateUnusualValidBody_Is201(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "editor", "editorpassword")
	tests := []struct {
		name          string
		body          string
		wantChildren  bool
		wantExpiresAt string // "" = omitted
	}{
		{name: "confirmSubtree without includeChildren", body: `{"includeChildren":false,"confirmSubtree":true}`},
		{name: "null fields", body: `{"includeChildren":null,"confirmSubtree":null,"expiresAt":null}`},
		{name: "blank expiry", body: `{"expiresAt":"   "}`},
		{name: "unknown fields are ignored", body: `{"token":"lws_mine","pageId":"other","createdBy":"admin","includeDescendants":true}`},
		{name: "expiry with an offset", body: `{"expiresAt":"2099-06-01T12:00:00+02:00"}`, wantExpiresAt: "2099-06-01T10:00:00Z"},
		{name: "expiry with a negative offset", body: `{"expiresAt":"2099-06-01T12:00:00-05:30"}`, wantExpiresAt: "2099-06-01T17:30:00Z"},
		{name: "expiry in year 9999", body: `{"expiresAt":"9999-12-31T23:59:59Z"}`, wantExpiresAt: "9999-12-31T23:59:59Z"},
		// The share dialog sends Date.toISOString(), with milliseconds (#1252).
		{name: "expiry with milliseconds", body: `{"expiresAt":"2099-06-01T12:00:00.123Z"}`, wantExpiresAt: "2099-06-01T12:00:00Z"},
		{name: "subpages confirmed", body: `{"includeChildren":true,"confirmSubtree":true}`, wantChildren: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := session.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(tc.body))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create = %d %s, want 201", rec.Code, rec.Body.String())
			}
			var created struct {
				Link  map[string]any `json:"link"`
				Token string         `json:"token"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if created.Token == "lws_mine" || created.Link["pageId"] != f.pageID || created.Link["includeChildren"] != tc.wantChildren {
				t.Errorf("link = %v token %q", created.Link, created.Token)
			}
			if creator, _ := created.Link["createdBy"].(map[string]any); creator["id"] != f.editor.ID {
				t.Errorf("createdBy = %v, want the session user, never the body", created.Link["createdBy"])
			}
			got, present := created.Link["expiresAt"]
			if tc.wantExpiresAt == "" && present {
				t.Errorf("expiresAt = %v, want omitted", got)
			}
			if tc.wantExpiresAt != "" && got != tc.wantExpiresAt {
				t.Errorf("expiresAt = %v, want %s", got, tc.wantExpiresAt)
			}
		})
	}
}

// A section and a nested page with Unicode titles can be shared; a deleted
// page cannot get a new link.
func TestShareLinks_CreateForSectionsNestedAndDeletedPages_FollowsTheTree(t *testing.T) {
	f := newShareLinksFixture(t)
	session := loginSession(t, f.router, "editor", "editorpassword")
	sectionKind := tree.NodeKindSection
	section := createPageViaAPI(t, f.router, "Bereich Ü", "bereich-u", nil, &sectionKind)
	child := createPageViaAPI(t, f.router, "日本語 page", "child", &section.ID, pageNodeKind())

	for _, id := range []string{section.ID, child.ID} {
		if rec := session.send(f.router, http.MethodPost, "/api/pages/"+id+"/share-links", strings.NewReader(`{}`)); rec.Code != http.StatusCreated {
			t.Fatalf("create for %s = %d %s, want 201", id, rec.Code, rec.Body.String())
		}
	}

	if rec := session.send(f.router, http.MethodDelete, "/api/pages/"+child.ID+"?version="+child.Version, nil); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("delete page = %d %s", rec.Code, rec.Body.String())
	}
	rec := session.send(f.router, http.MethodPost, "/api/pages/"+child.ID+"/share-links", strings.NewReader(`{}`))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), sharing.ErrCodeShareLinkInvalidPage) {
		t.Fatalf("create for a deleted page = %d %s, want 400 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkInvalidPage)
	}
}

// While a restore swaps the store, each route answers 503 with the store
// code, not 404 or a generic 500; a route without the store keeps working.
func TestShareLinks_RoutesWhileStoreSuspended_Are503(t *testing.T) {
	for _, route := range shareLinkRoutes {
		t.Run(route.name, func(t *testing.T) {
			f := newShareLinksFixture(t)
			session := loginSession(t, f.router, "admin", "adminpassword")
			url := route.url(t, f)
			if err := f.w.ShareLinkService().PauseForSwap(); err != nil {
				t.Fatalf("PauseForSwap: %v", err)
			}
			rec := session.send(f.router, route.method, url, strings.NewReader(route.body))
			if route.storeFree {
				if rec.Code != route.okStatus {
					t.Fatalf("got %d %s, want %d", rec.Code, rec.Body.String(), route.okStatus)
				}
				return
			}
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"`+sharing.ErrCodeShareLinkStoreUnavailable+`"`) {
				t.Fatalf("got %d %s, want 503 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkStoreUnavailable)
			}
		})
	}
}

// While a restore holds the write gate, create is refused before the handler
// runs (503 restore_writes_disabled, as documented) and stores nothing; once
// the gate opens again the same request succeeds.
func TestShareLinks_CreateWhileWriteGateEngaged_Is503AndStoresNothing(t *testing.T) {
	f := newShareLinksFixture(t)
	gate := restore.NewWriteGate()
	router := newTestRouter(f.w, func(o *httpinternal.RouterOptions) { o.WriteGate = gate })
	session := loginSession(t, router, "editor", "editorpassword")

	gate.Engage()
	rec := session.send(router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"restore_writes_disabled"`) {
		t.Fatalf("got %d %s, want 503 restore_writes_disabled", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "lws_") {
		t.Errorf("refusal carries a token: %s", rec.Body.String())
	}
	if n := f.storedLinks(t); n != 0 {
		t.Errorf("stored links = %d, want none while the gate is engaged", n)
	}

	gate.Disengage()
	if rec := session.send(router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`)); rec.Code != http.StatusCreated {
		t.Fatalf("create after the gate opened = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

// While a restore holds the write gate, revoke is refused before the handler
// runs and the link keeps working; once the gate opens it can be revoked.
func TestShareLinks_RevokeWhileWriteGateEngaged_Is503AndKeepsTheLink(t *testing.T) {
	f := newShareLinksFixture(t)
	gate := restore.NewWriteGate()
	router := newTestRouter(f.w, func(o *httpinternal.RouterOptions) { o.WriteGate = gate })
	session := loginSession(t, router, "editor", "editorpassword")
	link, _ := f.link(t)
	url := "/api/share-links/" + link.ID

	gate.Engage()
	rec := session.send(router, http.MethodDelete, url, nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"restore_writes_disabled"`) {
		t.Fatalf("got %d %s, want 503 restore_writes_disabled", rec.Code, rec.Body.String())
	}
	if n := f.storedLinks(t); n != 1 {
		t.Errorf("stored links = %d, want the link kept while the gate is engaged", n)
	}

	gate.Disengage()
	if rec := session.send(router, http.MethodDelete, url, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke after the gate opened = %d %s, want 204", rec.Code, rec.Body.String())
	}
}

// Parallel creates and revokes from two sessions all succeed, no link is
// lost or revoked twice, and every token is distinct.
func TestShareLinks_ConcurrentCreatesAndRevokes_StayConsistent(t *testing.T) {
	f := newShareLinksFixture(t)
	editor := loginSession(t, f.router, "editor", "editorpassword")
	admin := loginSession(t, f.router, "admin", "adminpassword")
	const n = 20
	toRevoke := make([]string, n)
	for i := range toRevoke {
		link, _ := f.link(t)
		toRevoke[i] = link.ID
	}

	var wg sync.WaitGroup
	tokens := make([]string, n)
	createCodes := make([]int, n)
	revokeCodes := make([]int, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(3)
		go func(i int) {
			defer wg.Done()
			sessions := []testSession{editor, admin}
			rec := sessions[i%2].send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
			createCodes[i] = rec.Code
			var created struct{ Token string }
			_ = json.Unmarshal(rec.Body.Bytes(), &created)
			tokens[i] = created.Token
		}(i)
		// Both sessions revoke the same link: exactly one wins.
		go func(i int) {
			defer wg.Done()
			revokeCodes[2*i] = editor.send(f.router, http.MethodDelete, "/api/share-links/"+toRevoke[i], nil).Code
		}(i)
		go func(i int) {
			defer wg.Done()
			revokeCodes[2*i+1] = admin.send(f.router, http.MethodDelete, "/api/share-links/"+toRevoke[i], nil).Code
		}(i)
	}
	wg.Wait()

	seen := map[string]bool{}
	for i, code := range createCodes {
		if code != http.StatusCreated || tokens[i] == "" || seen[tokens[i]] {
			t.Errorf("create %d = %d token %q (duplicate %v)", i, code, tokens[i], seen[tokens[i]])
		}
		seen[tokens[i]] = true
	}
	for i := 0; i < n; i++ {
		a, b := revokeCodes[2*i], revokeCodes[2*i+1]
		if (a != http.StatusNoContent || b != http.StatusNotFound) && (a != http.StatusNotFound || b != http.StatusNoContent) {
			t.Errorf("revokes of %s = %d and %d, want one 204 and one 404", toRevoke[i], a, b)
		}
	}
	if got := f.storedLinks(t); got != n {
		t.Errorf("stored links = %d, want the %d created", got, n)
	}
}

// The admin list shows every link with its page's title and path, the same
// keys as a page's list plus page, and never a token. A link whose page was
// deleted stays listed as dangling, without a page.
func TestShareLinks_ListAll_ShowsPagesAndDanglingLinks(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	sectionKind := tree.NodeKindSection
	section := createPageViaAPI(t, f.router, "Bereich Ü", "bereich-u", nil, &sectionKind)
	child := createPageViaAPI(t, f.router, "日本語 page", "child", &section.ID, pageNodeKind())
	kept, token := f.link(t)
	gone, _, err := f.w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{PageID: child.ID, CreatedBy: f.editor.ID})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if rec := admin.send(f.router, http.MethodDelete, "/api/pages/"+child.ID+"?version="+child.Version, nil); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("delete page = %d %s", rec.Code, rec.Body.String())
	}

	rec := admin.send(f.router, http.MethodGet, "/api/share-links", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list all = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), token[len("lws_"):]) || strings.Contains(strings.ToLower(rec.Body.String()), "hash") {
		t.Fatalf("list leaks the token or its hash: %s", rec.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 2 {
		t.Fatalf("list all = %s (err %v), want two links", rec.Body.String(), err)
	}
	byID := map[string]map[string]any{}
	for _, l := range listed {
		byID[l["id"].(string)] = l
	}
	active := byID[kept.ID]
	if got := sortedKeys(active); got != "createdAt,createdBy,creatorKind,id,includeChildren,lastAccessedAt,page,pageId,status,views" {
		t.Errorf("active link keys = %s", got)
	}
	if active["views"] != float64(0) || active["lastAccessedAt"] != nil {
		t.Errorf("never opened link: views = %v, lastAccessedAt = %v; want 0 and null", active["views"], active["lastAccessedAt"])
	}
	page, _ := active["page"].(map[string]any)
	if active["status"] != "active" || sortedKeys(page) != "path,title" || page["title"] != "Customer" || page["path"] != "customer" {
		t.Errorf("active link = %v, want status active and the page's title and path", active)
	}
	dangling := byID[gone.ID]
	if _, ok := dangling["page"]; ok || dangling["status"] != "dangling" || dangling["pageId"] != child.ID {
		t.Errorf("link of the deleted page = %v, want status dangling, its pageId and no page", dangling)
	}
}

// The admin list shows the stored views of a link, summed over its days, and
// its last access; a page's list and the create answer show neither.
func TestShareLinks_ListAll_ShowsViewsAndLastAccess(t *testing.T) {
	f := newShareLinksFixture(t)
	link, _ := f.link(t)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(f.storageDir, "share_links.db")))
	if err != nil {
		t.Fatalf("open share_links.db: %v", err)
	}
	defer func() { _ = db.Close() }()
	lastAccess := time.Date(2026, 11, 30, 8, 15, 30, 0, time.UTC)
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO share_link_daily_views (link_id, day, views) VALUES (?, '2026-11-29', 3), (?, '2026-11-30', 4)`, []any{link.ID, link.ID}},
		{`INSERT INTO share_link_stats (link_id, last_accessed_at) VALUES (?, ?)`, []any{link.ID, lastAccess}},
	} {
		if _, err := db.Exec(stmt.sql, stmt.args...); err != nil {
			t.Fatalf("store statistics: %v", err)
		}
	}
	admin := loginSession(t, f.router, "admin", "adminpassword")

	var listed []map[string]any
	rec := admin.send(f.router, http.MethodGet, "/api/share-links", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || rec.Code != http.StatusOK || len(listed) != 1 {
		t.Fatalf("list all = %d %s (err %v), want one link", rec.Code, rec.Body.String(), err)
	}
	if listed[0]["views"] != float64(7) || listed[0]["lastAccessedAt"] != "2026-11-30T08:15:30Z" {
		t.Errorf("views = %v, lastAccessedAt = %v; want 7 and 2026-11-30T08:15:30Z", listed[0]["views"], listed[0]["lastAccessedAt"])
	}

	var pageLinks []map[string]any
	rec = admin.send(f.router, http.MethodGet, f.linksURL(), nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &pageLinks); err != nil || len(pageLinks) != 1 {
		t.Fatalf("page list = %d %s (err %v), want one link", rec.Code, rec.Body.String(), err)
	}
	if got := sortedKeys(pageLinks[0]); got != "createdAt,createdBy,creatorKind,id,includeChildren,pageId,status" {
		t.Errorf("page list keys = %s, want no statistics", got)
	}
}

func TestShareLinks_ListAllWithoutLinks_IsAnEmptyArray(t *testing.T) {
	f := newShareLinksFixture(t)
	rec := loginSession(t, f.router, "admin", "adminpassword").send(f.router, http.MethodGet, "/api/share-links", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "[]" {
		t.Fatalf("list all = %d %s, want 200 []", rec.Code, rec.Body.String())
	}
}

// anonymousCSRF fetches a CSRF cookie and token without logging in, as the
// SPA does with --disable-auth.
func anonymousCSRF(t *testing.T, router http.Handler, remoteAddr string, headers map[string]string) ([]*http.Cookie, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()
	token := rec.Header().Get("X-CSRF-Token")
	for _, c := range cookies {
		if token == "" && (c.Name == "leafwiki_csrf" || c.Name == "__Host-leafwiki_csrf") {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatalf("no CSRF token from /api/config")
	}
	return cookies, token
}

// The routes follow the standard guards in every auth mode: the public
// editor of --disable-auth may manage a page's links (with CSRF on writes)
// but not list all links, public read access opens nothing, and a
// reverse-proxy identity counts like a session for editors and admins only,
// and only from a trusted proxy.
func TestShareLinks_RoutesInEveryAuthMode_FollowTheStandardGuards(t *testing.T) {
	const trustedAddr, untrustedAddr = "10.0.0.1:1000", "192.0.2.50:1000"
	proxy := func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
		trusted, err := authmw.ParseTrustedProxies("10.0.0.0/8")
		if err != nil {
			t.Fatalf("ParseTrustedProxies: %v", err)
		}
		o.HTTPRemoteUser = httpinternal.HTTPRemoteUserConfig{
			Enabled: true, HeaderName: "Remote-User", AutoCreate: true,
			DefaultRole: coreauth.RoleViewer, TrustedProxies: trusted, UserService: w.UserService,
		}
	}
	type caller struct {
		name    string
		addr    string
		headers map[string]string
		csrf    bool
		want    map[string]int // route name -> status
	}
	// The public editor and a proxy editor are editors: admin-only routes
	// refuse them (RequireAdmin also refuses every caller with auth disabled).
	asAdmin, asEditor, withoutCSRF := map[string]int{}, map[string]int{}, map[string]int{}
	all := func(code int) map[string]int {
		m := map[string]int{}
		for _, r := range shareLinkRoutes {
			m[r.name] = code
		}
		return m
	}
	for _, r := range shareLinkRoutes {
		asAdmin[r.name] = r.wantFor(false)
		asEditor[r.name] = r.wantFor(true)
		withoutCSRF[r.name] = http.StatusForbidden
		if r.method == http.MethodGet {
			withoutCSRF[r.name] = r.wantFor(true)
		}
	}
	modes := []struct {
		name     string
		override func(*httpinternal.RouterOptions, *wiki.Wiki)
		callers  []caller
	}{
		{name: "auth disabled", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) { o.AuthDisabled = true }, callers: []caller{
			{name: "public editor", addr: untrustedAddr, csrf: true, want: asEditor},
			{name: "public editor without CSRF", addr: untrustedAddr, want: withoutCSRF},
		}},
		{name: "public read access", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) { o.PublicAccess = publicaccess.Fixed(true) }, callers: []caller{
			{name: "anonymous", addr: untrustedAddr, csrf: true, want: all(http.StatusUnauthorized)},
		}},
		{name: "proxy auth", override: proxy, callers: []caller{
			{name: "proxy editor", addr: trustedAddr, headers: map[string]string{"Remote-User": "editor"}, csrf: true, want: asEditor},
			{name: "proxy admin", addr: trustedAddr, headers: map[string]string{"Remote-User": "admin"}, csrf: true, want: asAdmin},
			{name: "proxy viewer", addr: trustedAddr, headers: map[string]string{"Remote-User": "viewer"}, csrf: true, want: all(http.StatusForbidden)},
			{name: "auto-created proxy user", addr: trustedAddr, headers: map[string]string{"Remote-User": "new-person"}, csrf: true, want: all(http.StatusForbidden)},
			{name: "proxy editor header from an untrusted address", addr: untrustedAddr, headers: map[string]string{"Remote-User": "editor"}, csrf: true, want: all(http.StatusUnauthorized)},
		}},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			w, router := newAPIDocsRouterWith(t, func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
				o.DisableRequestLog = true
				mode.override(o, w)
			})
			editor, err := w.UserService().CreateUser("editor", "editor@example.com", "editorpassword", coreauth.RoleEditor)
			if err != nil {
				t.Fatalf("CreateUser editor: %v", err)
			}
			if _, err := w.UserService().CreateUser("viewer", "viewer@example.com", "viewerpassword", coreauth.RoleViewer); err != nil {
				t.Fatalf("CreateUser viewer: %v", err)
			}
			page := createPageViaAPI(t, router, "Customer", "customer", nil, nil)
			f := &shareLinksFixture{w: w, router: router, pageID: page.ID, editor: editor}
			for _, c := range mode.callers {
				for _, route := range shareLinkRoutes {
					t.Run(c.name+" "+route.name, func(t *testing.T) {
						req := httptest.NewRequest(route.method, route.url(t, f), strings.NewReader(route.body))
						req.RemoteAddr = c.addr
						req.Header.Set("Content-Type", "application/json")
						for k, v := range c.headers {
							req.Header.Set(k, v)
						}
						if c.csrf {
							cookies, token := anonymousCSRF(t, router, c.addr, c.headers)
							for _, ck := range cookies {
								req.AddCookie(ck)
							}
							req.Header.Set("X-CSRF-Token", token)
						}
						rec := httptest.NewRecorder()
						router.ServeHTTP(rec, req)
						if want := c.want[route.name]; rec.Code != want {
							t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
						}
					})
				}
			}
		})
	}
}

// creatorKinds lists the links of url as id -> creatorKind, failing on a
// createdBy that does not belong to kind user.
func creatorKinds(t *testing.T, send func(method, url string) *httptest.ResponseRecorder, url string) map[string]string {
	t.Helper()
	rec := send(http.MethodGet, url)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	kinds := map[string]string{}
	for _, l := range listed {
		kind, _ := l["creatorKind"].(string)
		if _, has := l["createdBy"]; has != (kind == "user") {
			t.Errorf("link %v: createdBy present = %v with creatorKind %q", l["id"], has, kind)
		}
		kinds[l["id"].(string)] = kind
	}
	return kinds
}

// The creator kind follows the user store through the real flows: a creator
// deleted through the admin API after the create answer cached its label is
// deletedUser; while the user store is suspended for a restore an uncached
// creator is unknown, not deletedUser, and that answer is not cached once
// the store is back.
func TestShareLinks_ListCreatorKind_FollowsTheUserStore(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	editor := loginSession(t, f.router, "editor", "editorpassword")
	// The public editor of a second router lists without a user lookup of its own.
	authDisabled := newTestRouter(f.w, func(o *httpinternal.RouterOptions) { o.AuthDisabled = true })
	listAsPublicEditor := func(method, url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		authDisabled.ServeHTTP(rec, httptest.NewRequest(method, url, nil))
		return rec
	}
	listAsAdmin := func(method, url string) *httptest.ResponseRecorder { return admin.send(f.router, method, url, nil) }

	rec := editor.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{}`))
	var created struct {
		Link struct {
			ID          string `json:"id"`
			CreatorKind string `json:"creatorKind"`
		} `json:"link"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated || created.Link.CreatorKind != "user" {
		t.Fatalf("create = %d %s, want 201 by a user", rec.Code, rec.Body.String())
	}
	if rec := admin.send(f.router, http.MethodDelete, "/api/users/"+f.editor.ID, nil); rec.Code >= 300 {
		t.Fatalf("delete editor = %d %s", rec.Code, rec.Body.String())
	}
	if got := creatorKinds(t, listAsAdmin, f.linksURL())[created.Link.ID]; got != "deletedUser" {
		t.Fatalf("creatorKind after deleting the creator = %q, want deletedUser", got)
	}

	later, err := f.w.UserService().CreateUser("later", "later@example.com", "laterpassword", coreauth.RoleEditor)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	ids := map[string]string{}
	for name, createdBy := range map[string]string{"uncached user": later.ID, "never a user": "no-such-user"} {
		link, _, err := f.w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{PageID: f.pageID, CreatedBy: createdBy})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		ids[name] = link.ID
	}
	ids["deleted, cached miss"] = created.Link.ID

	if err := f.w.AuthService().PauseUserStoreForSwap(); err != nil {
		t.Fatalf("PauseUserStoreForSwap: %v", err)
	}
	suspended := creatorKinds(t, listAsPublicEditor, f.linksURL())
	if err := f.w.AuthService().ReplaceUserStore(f.storageDir); err != nil {
		t.Fatalf("ReplaceUserStore: %v", err)
	}
	back := creatorKinds(t, listAsPublicEditor, f.linksURL())

	for _, tc := range []struct {
		name                string
		wantSuspended, want string
	}{
		{name: "uncached user", wantSuspended: "unknown", want: "user"},
		{name: "never a user", wantSuspended: "unknown", want: "deletedUser"},
		{name: "deleted, cached miss", wantSuspended: "deletedUser", want: "deletedUser"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := suspended[ids[tc.name]]; got != tc.wantSuspended {
				t.Errorf("creatorKind while the user store is suspended = %q, want %q", got, tc.wantSuspended)
			}
			if got := back[ids[tc.name]]; got != tc.want {
				t.Errorf("creatorKind once the store is back = %q, want %q", got, tc.want)
			}
		})
	}
}

// Revoking through the API closes every shared route at once, each with the
// same answer an unknown token gets there.
func TestShareLinks_RevokeThroughTheAPI_ClosesEverySharedRoute(t *testing.T) {
	f := newShareLinksFixture(t)
	editor := loginSession(t, f.router, "editor", "editorpassword")
	uploadAssetViaAPI(t, f.router, f.pageID, "logo.png", "shared logo")
	rec := editor.send(f.router, http.MethodPost, f.linksURL(), strings.NewReader(`{"includeChildren":true,"confirmSubtree":true}`))
	var created struct {
		Link  struct{ ID string } `json:"link"`
		Token string              `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s (err %v)", rec.Code, rec.Body.String(), err)
	}
	unknown := "lws_" + strings.Repeat("A", 43)
	routes := map[string]func(token string) string{
		"page":       func(tok string) string { return "/api/shared/" + tok + "/page" },
		"page by id": func(tok string) string { return "/api/shared/" + tok + "/pages/" + f.pageID },
		"tree":       func(tok string) string { return "/api/shared/" + tok + "/tree" },
		"asset":      func(tok string) string { return "/api/shared/" + tok + "/assets/" + f.pageID + "/logo.png" },
	}
	client := 0
	get := func(url string) *httptest.ResponseRecorder {
		client++ // its own client address, so the failed-lookup limit stays out of the way
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.RemoteAddr = "198.51.100." + strconv.Itoa(client) + ":1000"
		return f.serve(req)
	}
	for name, url := range routes {
		if rec := get(url(created.Token)); rec.Code != http.StatusOK {
			t.Fatalf("%s before revoke = %d %s, want 200", name, rec.Code, rec.Body.String())
		}
	}

	if rec := editor.send(f.router, http.MethodDelete, "/api/share-links/"+created.Link.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s, want 204", rec.Code, rec.Body.String())
	}
	for name, url := range routes {
		t.Run(name, func(t *testing.T) {
			got, want := get(url(created.Token)), get(url(unknown))
			if got.Code != http.StatusNotFound || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("after revoke = %d %s, want the unknown token's %d %s", got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		})
	}
}

// The admin list follows the stored rows, not the request that created
// them: a renamed and moved page shows its new title and path under the same
// link, the creator kinds and statuses of the per-page list carry over
// (dangling winning over expired), the order is newest first across pages,
// and hostile page IDs from a restored snapshot ("root", empty) are dangling,
// never the tree root.
func TestShareLinks_ListAll_FollowsStoredRowsAndPages(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	sectionKind := tree.NodeKindSection
	docs := createPageViaAPI(t, f.router, "Docs", "docs", nil, &sectionKind)
	archive := createPageViaAPI(t, f.router, "Archive", "archive", nil, &sectionKind)
	setup := createPageViaAPI(t, f.router, "Setup", "setup", &docs.ID, pageNodeKind())

	create := func(pageID, createdBy string) string {
		t.Helper()
		link, _, err := f.w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{PageID: pageID, CreatedBy: createdBy})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return link.ID
	}
	ids := map[string]string{
		"moved page":        create(setup.ID, f.editor.ID),
		"public editor":     create(f.pageID, coreauth.PublicEditorID),
		"never a user":      create(f.pageID, "no-such-user"),
		"expired":           create(f.pageID, f.editor.ID),
		"root page id":      create(f.pageID, f.editor.ID),
		"empty page id":     create(f.pageID, f.editor.ID),
		"dangling, expired": create(f.pageID, f.editor.ID),
	}
	// Rewrite the rows as a hostile or old snapshot would hold them, with
	// creation times that fix the expected order.
	order := []string{"empty page id", "moved page", "root page id", "public editor", "dangling, expired", "never a user", "expired"}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(f.storageDir, "share_links.db")))
	if err != nil {
		t.Fatalf("open share_links.db: %v", err)
	}
	defer func() { _ = db.Close() }()
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	past := base.Add(-time.Hour)
	for i, name := range order {
		if _, err := db.Exec(`UPDATE share_links SET created_at = ? WHERE id = ?`, base.Add(-time.Duration(i)*time.Minute), ids[name]); err != nil {
			t.Fatalf("set created_at of %s: %v", name, err)
		}
	}
	for _, stmt := range []struct {
		name, sql string
		args      []any
	}{
		{"expired", `UPDATE share_links SET expires_at = ? WHERE id = ?`, []any{past, ids["expired"]}},
		{"root page id", `UPDATE share_links SET page_id = 'root' WHERE id = ?`, []any{ids["root page id"]}},
		{"empty page id", `UPDATE share_links SET page_id = '' WHERE id = ?`, []any{ids["empty page id"]}},
		{"dangling, expired", `UPDATE share_links SET page_id = 'deleted-page', expires_at = ? WHERE id = ?`, []any{past, ids["dangling, expired"]}},
	} {
		if _, err := db.Exec(stmt.sql, stmt.args...); err != nil {
			t.Fatalf("rewrite %s: %v", stmt.name, err)
		}
	}

	rename := admin.send(f.router, http.MethodPut, "/api/pages/"+setup.ID,
		strings.NewReader(`{"version":"`+setup.Version+`","title":"Einrichtung & <Setup>","slug":"einrichtung","content":"x"}`))
	var renamed struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rename.Body.Bytes(), &renamed); err != nil || rename.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rename.Code, rename.Body.String())
	}
	if rec := admin.send(f.router, http.MethodPut, "/api/pages/"+setup.ID+"/move",
		strings.NewReader(`{"version":"`+renamed.Version+`","parentId":"`+archive.ID+`"}`)); rec.Code != http.StatusOK {
		t.Fatalf("move = %d %s", rec.Code, rec.Body.String())
	}

	rec := admin.send(f.router, http.MethodGet, "/api/share-links", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list all = %d %s", rec.Code, rec.Body.String())
	}
	var listed []struct {
		ID          string            `json:"id"`
		PageID      string            `json:"pageId"`
		Status      string            `json:"status"`
		CreatorKind string            `json:"creatorKind"`
		Page        map[string]string `json:"page"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	var gotOrder []string
	byID := map[string]int{}
	for i, l := range listed {
		byID[l.ID] = i
		gotOrder = append(gotOrder, l.ID)
	}
	var wantOrder []string
	for _, name := range order {
		wantOrder = append(wantOrder, ids[name])
	}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("order = %v, want newest first %v", gotOrder, wantOrder)
	}

	customer := map[string]string{"title": "Customer", "path": "customer"}
	tests := []struct {
		name, status, creatorKind string
		page                      map[string]string
	}{
		{name: "moved page", status: "active", creatorKind: "user", page: map[string]string{"title": "Einrichtung & <Setup>", "path": "archive/einrichtung"}},
		{name: "public editor", status: "active", creatorKind: "publicEditor", page: customer},
		{name: "never a user", status: "active", creatorKind: "deletedUser", page: customer},
		{name: "expired", status: "expired", creatorKind: "user", page: customer},
		{name: "root page id", status: "dangling", creatorKind: "user"},
		{name: "empty page id", status: "dangling", creatorKind: "user"},
		{name: "dangling, expired", status: "dangling", creatorKind: "user"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			i, ok := byID[ids[tc.name]]
			if !ok {
				t.Fatalf("link %s not listed", ids[tc.name])
			}
			got := listed[i]
			if got.Status != tc.status || got.CreatorKind != tc.creatorKind || len(got.Page) != len(tc.page) {
				t.Fatalf("link = %+v, want status %s, creatorKind %s, page %v", got, tc.status, tc.creatorKind, tc.page)
			}
			for k, v := range tc.page {
				if got.Page[k] != v {
					t.Errorf("page.%s = %q, want %q", k, got.Page[k], v)
				}
			}
		})
	}
}

// While a restore holds the write gate, switching is refused before the
// handler runs and share-links.json is left alone, so the swap can't race a
// write of the file.
func TestShareLinks_SwitchWhileWriteGateEngaged_Is503AndKeepsTheSwitch(t *testing.T) {
	f := newShareLinksFixture(t)
	gate := restore.NewWriteGate()
	router := newTestRouter(f.w, func(o *httpinternal.RouterOptions) { o.WriteGate = gate })
	admin := loginSession(t, router, "admin", "adminpassword")
	path := filepath.Join(f.storageDir, "share-links.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	gate.Engage()
	rec := admin.send(router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(`{"enabled":false}`))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"restore_writes_disabled"`) {
		t.Fatalf("got %d %s, want 503 restore_writes_disabled", rec.Code, rec.Body.String())
	}
	if !f.shareLinks.Enabled() {
		t.Error("switch turned off while the gate is engaged")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Errorf("share-links.json = %q (err %v), want %q kept", after, err, before)
	}

	gate.Disengage()
	if rec := admin.send(router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(`{"enabled":false}`)); rec.Code != http.StatusOK {
		t.Fatalf("switch after the gate opened = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// Parallel switches all succeed and leave the file and the in-memory value
// agreeing, with no temp files left behind (atomic writes on Windows too).
func TestShareLinks_ConcurrentSwitches_LeaveFileAndValueInAgreement(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	const n = 20
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"enabled":` + strconv.FormatBool(i%2 == 0) + `}`
			codes[i] = admin.send(f.router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(body)).Code
		}(i)
	}
	wg.Wait()

	// On Windows a rename onto the file another PUT just replaced can fail
	// with "Access is denied": that PUT answers 500 and changes nothing, so
	// file and value still agree. Elsewhere every PUT must succeed.
	succeeded := 0
	for i, code := range codes {
		switch {
		case code == http.StatusOK:
			succeeded++
		case code == http.StatusInternalServerError && runtime.GOOS == "windows":
		default:
			t.Errorf("switch %d = %d, want 200 (or 500 for a failed write)", i, code)
		}
	}
	if succeeded == 0 {
		t.Error("no switch succeeded")
	}
	data, err := os.ReadFile(filepath.Join(f.storageDir, "share-links.json"))
	if err != nil {
		t.Fatalf("read share-links.json: %v", err)
	}
	var stored struct{ Enabled bool }
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("share-links.json = %q, want valid JSON: %v", data, err)
	}
	if stored.Enabled != f.shareLinks.Enabled() {
		t.Errorf("share-links.json says %v, the switch says %v", stored.Enabled, f.shareLinks.Enabled())
	}
	leftovers, err := filepath.Glob(filepath.Join(f.storageDir, ".tmp-*"))
	if err != nil || len(leftovers) != 0 {
		t.Errorf("temp files left behind: %v (err %v)", leftovers, err)
	}
}

// A switch that can't be saved answers 500 without the cause and keeps its
// value: a directory in place of share-links.json defeats the atomic rename
// on every platform.
func TestShareLinks_SwitchWriteFailure_Is500AndKeepsTheSwitch(t *testing.T) {
	f := newShareLinksFixture(t)
	admin := loginSession(t, f.router, "admin", "adminpassword")
	path := filepath.Join(f.storageDir, "share-links.json")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := os.MkdirAll(filepath.Join(path, "blocker"), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}

	rec := admin.send(f.router, http.MethodPut, shareLinksSwitchURL, strings.NewReader(`{"enabled":false}`))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"share_link_internal_error"`) {
		t.Fatalf("switch = %d %s, want 500 share_link_internal_error", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "share-links.json") || strings.Contains(rec.Body.String(), f.storageDir) {
		t.Errorf("answer leaks the cause: %s", rec.Body.String())
	}
	if !f.shareLinks.Enabled() {
		t.Error("a failed save switched share links off")
	}
}

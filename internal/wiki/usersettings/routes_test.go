package usersettings

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/restore"
	"github.com/perber/wiki/internal/test_utils"
	coreusersettings "github.com/perber/wiki/internal/usersettings"
)

// Router options for the access modes the route tests use.
var (
	// authDisabled injects the public editor, as with --disable-auth.
	authDisabled = httpinternal.RouterOptions{AuthDisabled: true}
	// noSession has no session and public access off.
	noSession = httpinternal.RouterOptions{}
	// publicRead has no session and public access on.
	publicRead = httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(true)}
)

const csrfToken = "route-test-csrf-token"

// The answers that do not depend on the caller.
const (
	invalidPayload = `{"error":{"code":"usersettings_invalid_payload","message":"Invalid payload","template":"invalid payload"}}`
	badLanguage    = `{"error":"validation_error","fields":[{"field":"language","message":"Language must be one of: de, en, es, fr, zh"}]}`
)

// userSettingsFixture is the real router over the user-settings routes with
// real sessions of a viewer and an editor; every role manages its own
// settings.
type userSettingsFixture struct {
	router      http.Handler
	settings    *coreusersettings.UserSettingsService
	keys        *coreauth.APIKeyService
	gate        *restore.WriteGate
	viewerID    string
	editorID    string
	viewerToken string
	editorToken string
}

// newUserSettingsRouter builds the fixture. keyManagement mirrors
// --enable-api-key-management: the router gets the Bearer middleware, as in
// wiki_boot.go. The write gate is always installed, disengaged.
func newUserSettingsRouter(t *testing.T, opts httpinternal.RouterOptions, keyManagement bool) *userSettingsFixture {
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

	f := &userSettingsFixture{gate: restore.NewWriteGate()}
	f.viewerID, f.viewerToken = createUserAndLogin(t, userService, authService, "viewer", coreauth.RoleViewer, "route-test-password-1")
	f.editorID, f.editorToken = createUserAndLogin(t, userService, authService, "editor", coreauth.RoleEditor, "route-test-password-2")

	if keyManagement {
		keyStore, err := coreauth.NewAPIKeyStore(dir)
		if err != nil {
			t.Fatalf("NewAPIKeyStore: %v", err)
		}
		t.Cleanup(func() { _ = keyStore.Close() })
		f.keys = coreauth.NewAPIKeyService(keyStore, authService)
		opts.APIKeyService = f.keys
	}

	store, err := coreusersettings.NewUserSettingsStore(dir, slog.Default())
	if err != nil {
		t.Fatalf("NewUserSettingsStore: %v", err)
	}
	f.settings = coreusersettings.NewUserSettingsService(store)
	t.Cleanup(func() { _ = f.settings.Close() })

	routes := NewRoutes(RoutesConfig{
		GetUserSettings:    NewGetUserSettingsUseCase(f.settings),
		UpdateUserSettings: NewUpdateUserSettingsUseCase(f.settings),
		AuthService:        authService,
	})
	opts.WriteGate = f.gate
	opts.DisableRequestLog = true
	// httptest requests are plain HTTP; without this the cookies are never
	// read and every 401 below would mean "HTTPS required", not "no session".
	opts.AllowInsecure = true
	f.router = httpinternal.NewRouter([]httpinternal.RouteRegistrar{routes}, httpinternal.FrontendConfig{}, opts)
	return f
}

func createUserAndLogin(t *testing.T, users *coreauth.UserService, auth *coreauth.AuthService, name, role, password string) (id, token string) {
	t.Helper()
	user, err := users.CreateUser(name, name+"@example.com", password, role)
	if err != nil {
		t.Fatalf("CreateUser %q: %v", name, err)
	}
	session, err := auth.Login(name, password, "")
	if err != nil {
		t.Fatalf("Login %q: %v", name, err)
	}
	return user.ID, session.Token
}

// csrfMode is how a request carries the CSRF token.
type csrfMode int

const (
	// csrfHeader sends the token as cookie and matching header, as the UI does.
	csrfHeader csrfMode = iota
	// csrfNone sends neither cookie nor header.
	csrfNone
	// csrfMismatch sends the cookie and a header with another value.
	csrfMismatch
	// csrfCookieOnly sends only the cookie; the form field, if any, has to match.
	csrfCookieOnly
)

// request sends a request with the access token as session cookie unless it
// is empty, a JSON body unless it is empty, and the CSRF token as mode says.
func (f *userSettingsFixture) request(method, url, token, body, contentType string, mode csrfMode) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, url, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "leafwiki_at", Value: token})
	}
	switch mode {
	case csrfHeader:
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", csrfToken)
	case csrfMismatch:
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", "another-token")
	case csrfCookieOnly:
		req.AddCookie(&http.Cookie{Name: "leafwiki_csrf", Value: csrfToken})
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// get reads the settings as the holder of token.
func (f *userSettingsFixture) get(token string) *httptest.ResponseRecorder {
	return f.request(http.MethodGet, "/api/user-settings", token, "", "", csrfHeader)
}

// put sends body as JSON with the CSRF token as cookie and header, as the UI does.
func (f *userSettingsFixture) put(token, body string) *httptest.ResponseRecorder {
	return f.request(http.MethodPut, "/api/user-settings", token, body, "application/json", csrfHeader)
}

// sendBearer sends a request with an Authorization: Bearer header and nothing
// else, as a script does.
func (f *userSettingsFixture) sendBearer(method, url, secret, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, url, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// createKey creates an API key acting as userID with role and returns its secret.
func (f *userSettingsFixture) createKey(t *testing.T, userID, role string) string {
	t.Helper()
	_, secret, err := f.keys.CreateAPIKey(coreauth.CreateAPIKeyParams{Name: "route-test", UserID: userID, Role: role, CreatedBy: userID})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	return secret
}

// defaultsJSON is the exact answer for a user who never saved settings: the
// defaults with the zero time as updatedAt.
func defaultsJSON(userID string) string {
	return `{"userId":"` + userID + `","language":"en","autoSave":true,"dateFormat":"locale","timeFormat":"locale","updatedAt":"0001-01-01T00:00:00Z"}`
}

// settingsJSON is the exact JSON of saved settings: the keys in struct order.
func settingsJSON(userID, language string, autoSave bool, dateFormat, timeFormat, updatedAt string) string {
	auto := "false"
	if autoSave {
		auto = "true"
	}
	return `{"userId":"` + userID + `","language":"` + language + `","autoSave":` + auto +
		`,"dateFormat":"` + dateFormat + `","timeFormat":"` + timeFormat + `","updatedAt":"` + updatedAt + `"}`
}

// updatedAt decodes the updatedAt of a settings answer and fails unless it is
// an RFC 3339 time in UTC.
func updatedAt(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		UpdatedAt string `json:"updatedAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if _, err := time.Parse(time.RFC3339Nano, body.UpdatedAt); err != nil || !strings.HasSuffix(body.UpdatedAt, "Z") {
		t.Errorf("updatedAt = %q, want an RFC 3339 time in UTC", body.UpdatedAt)
	}
	return body.UpdatedAt
}

// TestUserSettingsRoutes_Get_AnswersDefaultsUntilSaved pins GET
// /api/user-settings for a user who never saved settings: the defaults, with
// the zero time as updatedAt, and nothing stored by reading.
func TestUserSettingsRoutes_Get_AnswersDefaultsUntilSaved(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)

	rec := f.get(f.viewerToken)
	test_utils.AssertResponse(t, rec, http.StatusOK, defaultsJSON(f.viewerID))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, defaultsJSON(f.viewerID))
}

// TestUserSettingsRoutes_Put_MergesGivenFields pins PUT /api/user-settings:
// only the fields in the body change, the answer is the full settings with a
// fresh updatedAt in UTC, and the next GET answers the same bytes. Unknown
// fields are ignored, field names match case-insensitively, null leaves a
// field as it was, and an empty object or a JSON null only bumps updatedAt.
func TestUserSettingsRoutes_Put_MergesGivenFields(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)

	type settings struct {
		language             string
		autoSave             bool
		dateFormat, timeForm string
	}
	tests := []struct {
		name string
		body string
		want settings
	}{
		{"language", `{"language":"de"}`, settings{"de", true, "locale", "locale"}},
		{"autoSave off", `{"autoSave":false}`, settings{"de", false, "locale", "locale"}},
		{"both formats", `{"dateFormat":"iso","timeFormat":"24h"}`, settings{"de", false, "iso", "24h"}},
		{"every field", `{"language":"fr","autoSave":true,"dateFormat":"dmy_dot","timeFormat":"12h"}`, settings{"fr", true, "dmy_dot", "12h"}},
		{"empty object", `{}`, settings{"fr", true, "dmy_dot", "12h"}},
		{"JSON null", `null`, settings{"fr", true, "dmy_dot", "12h"}},
		{"null fields", `{"language":null,"autoSave":null,"dateFormat":null,"timeFormat":null}`, settings{"fr", true, "dmy_dot", "12h"}},
		{"unknown fields ignored", `{"userId":"someone-else","updatedAt":"2000-01-01T00:00:00Z","theme":"dark","language":"es"}`, settings{"es", true, "dmy_dot", "12h"}},
		{"field names match case-insensitively", `{"LANGUAGE":"zh","AutoSave":false}`, settings{"zh", false, "dmy_dot", "12h"}},
		{"duplicate field, last wins", `{"language":"de","language":"en"}`, settings{"en", false, "dmy_dot", "12h"}},
		{"duplicate field, a valid last value wins over an invalid first", `{"language":"xx","language":"de"}`, settings{"de", false, "dmy_dot", "12h"}},
		{"unknown field of any type ignored", `{"theme":{"a":[1,null]},"language":"en"}`, settings{"en", false, "dmy_dot", "12h"}},
		// The binding decodes one JSON value and ignores what follows it.
		{"data after the object ignored", `{"autoSave":true} trailing`, settings{"en", true, "dmy_dot", "12h"}},
		{"autoSave false again", `{"autoSave":false}`, settings{"en", false, "dmy_dot", "12h"}},
		{"locale formats again", `{"dateFormat":"locale","timeFormat":"locale"}`, settings{"en", false, "locale", "locale"}},
	}
	// The clock may not advance between two requests (Windows), so updatedAt
	// only must not go back.
	var previous time.Time
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.put(f.viewerToken, tt.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status code = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			at := updatedAt(t, rec)
			if parsed, _ := time.Parse(time.RFC3339Nano, at); parsed.Before(previous) {
				t.Errorf("updatedAt = %s, want not before %s", at, previous.Format(time.RFC3339Nano))
			} else {
				previous = parsed
			}
			want := settingsJSON(f.viewerID, tt.want.language, tt.want.autoSave, tt.want.dateFormat, tt.want.timeForm, at)
			test_utils.AssertResponse(t, rec, http.StatusOK, want)
			test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, want)
		})
	}
	test_utils.AssertResponse(t, f.get(f.editorToken), http.StatusOK, defaultsJSON(f.editorID))
}

// TestUserSettingsRoutes_Put_Rejections pins every 400 of PUT
// /api/user-settings with its exact body: the localized envelope for a body
// the handler cannot bind, the validation shape for values the service does
// not accept, one entry per broken field. Nothing is saved.
func TestUserSettingsRoutes_Put_Rejections(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)
	const (
		badDate = `{"field":"dateFormat","message":"Date format must be one of: dmy_dot, dmy_slash, iso, locale, mdy_slash"}`
		badTime = `{"field":"timeFormat","message":"Time format must be one of: 12h, 24h, locale"}`
	)

	tests := []struct {
		name, body, wantBody string
	}{
		{"invalid JSON", `{`, invalidPayload},
		{"empty body", ``, invalidPayload},
		{"JSON array", `[]`, invalidPayload},
		{"JSON string", `"de"`, invalidPayload},
		{"language of the wrong type", `{"language":1}`, invalidPayload},
		{"autoSave as a string", `{"autoSave":"false"}`, invalidPayload},
		{"autoSave as a number", `{"autoSave":0}`, invalidPayload},
		{"dateFormat of the wrong type", `{"dateFormat":1}`, invalidPayload},
		{"timeFormat as an array", `{"timeFormat":["24h"]}`, invalidPayload},
		{"language as an object", `{"language":{"de":true}}`, invalidPayload},
		{"wrong type next to a valid field", `{"language":"de","autoSave":"yes"}`, invalidPayload},
		{"unicode language", `{"language":"日本語"}`, badLanguage},
		{"HTML in the language", `{"language":"<script>"}`, badLanguage},
		{"language with surrounding space", `{"language":" de "}`, badLanguage},
		{"very long language", `{"language":"` + strings.Repeat("x", 1<<20) + `"}`, badLanguage},
		{"duplicate field, an invalid last value wins", `{"language":"de","language":"xx"}`, badLanguage},
		{"unknown language", `{"language":"xx"}`, badLanguage},
		{"empty language", `{"language":""}`, badLanguage},
		{"language in another case", `{"language":"DE"}`, badLanguage},
		{"unknown date format", `{"dateFormat":"ymd"}`, `{"error":"validation_error","fields":[` + badDate + `]}`},
		{"unknown time format", `{"timeFormat":"25h"}`, `{"error":"validation_error","fields":[` + badTime + `]}`},
		{"every field wrong", `{"language":"xx","autoSave":false,"dateFormat":"ymd","timeFormat":"25h"}`,
			`{"error":"validation_error","fields":[{"field":"language","message":"Language must be one of: de, en, es, fr, zh"},` + badDate + `,` + badTime + `]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.put(f.viewerToken, tt.body), http.StatusBadRequest, tt.wantBody)
		})
	}
	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, defaultsJSON(f.viewerID))
}

// TestUserSettingsRoutes_PutWithFormToken_AnswersInvalidPayload pins that
// the csrf_token form field is no way to send a PUT: a URL-encoded body
// passes CSRF, but it is not JSON, so the handler answers 400.
func TestUserSettingsRoutes_PutWithFormToken_AnswersInvalidPayload(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)

	rec := f.request(http.MethodPut, "/api/user-settings", f.viewerToken, "csrf_token="+csrfToken+"&language=de", "application/x-www-form-urlencoded", csrfCookieOnly)
	test_utils.AssertResponse(t, rec, http.StatusBadRequest, invalidPayload)
	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, defaultsJSON(f.viewerID))
}

// TestUserSettingsRoutes_Put_IgnoresContentType pins that PUT reads the body
// as JSON whatever Content-Type the request declares.
func TestUserSettingsRoutes_Put_IgnoresContentType(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)

	for _, tt := range []struct{ name, contentType, language string }{
		{"text/plain", "text/plain", "de"},
		{"none", "", "fr"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.request(http.MethodPut, "/api/user-settings", f.viewerToken, `{"language":"`+tt.language+`"}`, tt.contentType, csrfHeader)
			if rec.Code != http.StatusOK {
				t.Fatalf("status code = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			test_utils.AssertResponse(t, rec, http.StatusOK, settingsJSON(f.viewerID, tt.language, true, "locale", "locale", updatedAt(t, rec)))
		})
	}
}

// TestUserSettingsRoutes_StoreSuspended_AnswersServiceUnavailable pins the
// 503 of both routes while a live restore has the settings store suspended:
// the localized envelope with the store's code. A PUT with a body the
// service rejects still answers 400, since validation comes first.
func TestUserSettingsRoutes_StoreSuspended_AnswersServiceUnavailable(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)
	if err := f.settings.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	const suspended = `{"error":{"code":"usersettings_store_unavailable","message":"The server is restoring from a backup — please try again in a moment","template":"user settings store is suspended for an in-progress restore"}}`

	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusServiceUnavailable, suspended)
	test_utils.AssertResponse(t, f.put(f.viewerToken, `{"language":"de"}`), http.StatusServiceUnavailable, suspended)
	test_utils.AssertResponse(t, f.put(f.viewerToken, `{"language":"xx"}`), http.StatusBadRequest, badLanguage)
}

// TestUserSettingsRoutes_WriteGateEngaged_BlocksOnlyPut pins the write gate of
// a live restore: PUT answers its localized 503 before authentication, GET
// still answers.
func TestUserSettingsRoutes_WriteGateEngaged_BlocksOnlyPut(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, false)
	f.gate.Engage()
	const writesDisabled = `{"error":{"code":"restore_writes_disabled","message":"A restore is in progress; writes are temporarily disabled","template":"a restore is in progress; writes are temporarily disabled"}}`

	test_utils.AssertResponse(t, f.put(f.viewerToken, `{"language":"de"}`), http.StatusServiceUnavailable, writesDisabled)
	test_utils.AssertResponse(t, f.put("", `{"language":"de"}`), http.StatusServiceUnavailable, writesDisabled)
	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, defaultsJSON(f.viewerID))
}

// TestUserSettingsRoutes_Access_EverySignedInCallerManagesOwnSettings pins
// who reaches the handlers: every signed-in role, by cookie session (with the
// CSRF token for PUT) or by API key (no CSRF), and the public editor with
// authentication disabled, each with its own settings. Public access does not
// open the routes. The guards answer with the flat {"error": string}. Every
// request here is one the handler answers deterministically: GET the
// defaults, PUT an unknown language (400).
func TestUserSettingsRoutes_Access_EverySignedInCallerManagesOwnSettings(t *testing.T) {
	const (
		missingToken  = `{"error":"Missing or invalid access token"}`
		invalidToken  = `{"error":"Invalid or expired token"}`
		missingCSRF   = `{"error":"CSRF token missing"}`
		invalidCSRF   = `{"error":"Invalid CSRF token"}`
		invalidKey    = `{"error":"Invalid or expired API key"}`
		unknownSecret = "lw_unknown_not-a-real-key"
	)
	type route struct {
		name, method, body string
		// okCode and okBody are the answer to an allowed caller with userID.
		okCode int
		okBody func(userID string) string
	}
	routes := []route{
		{"get", http.MethodGet, "", http.StatusOK, defaultsJSON},
		{"put", http.MethodPut, `{"language":"xx"}`, http.StatusBadRequest, func(string) string { return badLanguage }},
	}

	type caller struct {
		name          string
		opts          httpinternal.RouterOptions
		keyManagement bool
		// session is "viewer", "editor", "invalid" or "" (none).
		session string
		csrf    csrfMode
		// bearer is "viewer key", "unknown key" or "" (none).
		bearer string
		// userID is the caller's ID, nil if not allowed.
		userID func(f *userSettingsFixture) string
		// wantCode and wantBody are the answer when the caller is not allowed;
		// writesOnly limits that to PUT, GET answering as for an allowed caller.
		wantCode   int
		wantBody   string
		writesOnly bool
	}
	viewer := func(f *userSettingsFixture) string { return f.viewerID }
	editor := func(f *userSettingsFixture) string { return f.editorID }
	// The ID InjectPublicEditor gives the caller with authentication disabled.
	publicEditor := func(*userSettingsFixture) string { return "public-editor" }
	callers := []caller{
		{name: "without a session", opts: noSession, wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "without a session and with public access", opts: publicRead, wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "with an invalid session", opts: noSession, session: "invalid", wantCode: http.StatusUnauthorized, wantBody: invalidToken},
		{name: "as viewer", opts: noSession, session: "viewer", userID: viewer},
		{name: "as editor", opts: noSession, session: "editor", userID: editor},
		{name: "as viewer without the CSRF token", opts: noSession, session: "viewer", csrf: csrfNone, userID: viewer,
			wantCode: http.StatusForbidden, wantBody: missingCSRF, writesOnly: true},
		{name: "as viewer with a mismatching CSRF header", opts: noSession, session: "viewer", csrf: csrfMismatch, userID: viewer,
			wantCode: http.StatusForbidden, wantBody: invalidCSRF, writesOnly: true},
		{name: "with a viewer API key", opts: noSession, keyManagement: true, bearer: "viewer key", userID: viewer},
		{name: "with an unknown API key", opts: noSession, keyManagement: true, bearer: "unknown key", wantCode: http.StatusUnauthorized, wantBody: invalidKey},
		{name: "with a key-shaped token and key management off", opts: noSession, bearer: "unknown key", wantCode: http.StatusUnauthorized, wantBody: missingToken},
		{name: "with authentication disabled", opts: authDisabled, userID: publicEditor},
		{name: "with authentication disabled, without the CSRF token", opts: authDisabled, csrf: csrfNone, userID: publicEditor,
			wantCode: http.StatusForbidden, wantBody: missingCSRF, writesOnly: true},
	}
	for _, c := range callers {
		f := newUserSettingsRouter(t, c.opts, c.keyManagement)
		token := map[string]string{"": "", "viewer": f.viewerToken, "editor": f.editorToken, "invalid": "not-a-token"}[c.session]
		secret := map[string]string{"": "", "unknown key": unknownSecret}[c.bearer]
		if c.bearer == "viewer key" {
			secret = f.createKey(t, f.viewerID, coreauth.RoleViewer)
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				var rec *httptest.ResponseRecorder
				if secret != "" {
					rec = f.sendBearer(r.method, "/api/user-settings", secret, r.body)
				} else {
					contentType := ""
					if r.body != "" {
						contentType = "application/json"
					}
					rec = f.request(r.method, "/api/user-settings", token, r.body, contentType, c.csrf)
				}

				rejected := c.userID == nil || (c.writesOnly && r.method != http.MethodGet)
				if rejected {
					test_utils.AssertResponse(t, rec, c.wantCode, c.wantBody)
					return
				}
				test_utils.AssertResponse(t, rec, r.okCode, r.okBody(c.userID(f)))
			})
		}
	}
}

// TestUserSettingsRoutes_Put_ByAPIKey_SavesTheOwnersSettings pins that a
// write with an API key needs no CSRF token and changes the settings of the
// key's owner, which the owner's session then reads.
func TestUserSettingsRoutes_Put_ByAPIKey_SavesTheOwnersSettings(t *testing.T) {
	f := newUserSettingsRouter(t, noSession, true)
	secret := f.createKey(t, f.editorID, coreauth.RoleViewer)

	rec := f.sendBearer(http.MethodPut, "/api/user-settings", secret, `{"language":"fr"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	want := settingsJSON(f.editorID, "fr", true, "locale", "locale", updatedAt(t, rec))
	test_utils.AssertResponse(t, rec, http.StatusOK, want)
	test_utils.AssertResponse(t, f.get(f.editorToken), http.StatusOK, want)
	test_utils.AssertResponse(t, f.get(f.viewerToken), http.StatusOK, defaultsJSON(f.viewerID))
}

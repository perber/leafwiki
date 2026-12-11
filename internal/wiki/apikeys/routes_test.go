package apikeys

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/publicaccess"
	"github.com/perber/wiki/internal/test_utils"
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

// apiKeysFixture is the real router over the API key routes with two real
// sessions: an admin, who may manage keys, and an editor, who owns the keys
// the tests create.
type apiKeysFixture struct {
	router      http.Handler
	keys        *coreauth.APIKeyService
	adminID     string
	editorID    string
	adminToken  string
	editorToken string
}

// newAPIKeysRouter builds the fixture. keyManagement mirrors
// --enable-api-key-management: without it the use cases get no key service
// and the router no Bearer middleware, as in wiki_boot.go.
func newAPIKeysRouter(t *testing.T, opts httpinternal.RouterOptions, keyManagement bool) *apiKeysFixture {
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

	f := &apiKeysFixture{}
	f.adminID, f.adminToken = createUserAndLogin(t, userService, authService, "admin", coreauth.RoleAdmin, "route-test-password-1")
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

	routes := NewRoutes(RoutesConfig{
		CreateAPIKey: NewCreateAPIKeyUseCase(f.keys),
		ListAPIKeys:  NewListAPIKeysUseCase(f.keys),
		RevokeAPIKey: NewRevokeAPIKeyUseCase(f.keys),
		AuthService:  authService,
	})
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

// request builds a request with the access token as session cookie unless it
// is empty, and the CSRF token as cookie and header when withCSRF is set.
func (f *apiKeysFixture) request(method, url, token, body string, withCSRF bool) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, url, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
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
func (f *apiKeysFixture) send(method, url, token, body string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, method != http.MethodGet)
}

// sendWithoutCSRF is send without the CSRF cookie and header.
func (f *apiKeysFixture) sendWithoutCSRF(method, url, token, body string) *httptest.ResponseRecorder {
	return f.request(method, url, token, body, false)
}

// sendBearer sends a request with an API key and nothing else, as a script does.
func (f *apiKeysFixture) sendBearer(method, url, secret, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// createdKey is the 201 body of POST /api/api-keys, decoded so the tests can
// rebuild the exact bytes from the random ID, prefix, time and secret.
type createdKey struct {
	Key    listedKey `json:"key"`
	Secret string    `json:"secret"`
}

// listedKey is one key as the routes answer it. The optional fields are
// pointers so a test can tell a missing key from an empty value.
type listedKey struct {
	ID         string  `json:"id"`
	Prefix     string  `json:"prefix"`
	CreatedAt  string  `json:"createdAt"`
	ExpiresAt  *string `json:"expiresAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	RevokedAt  *string `json:"revokedAt"`
}

// create creates a key as the admin and fails the test unless it answers 201.
func (f *apiKeysFixture) create(t *testing.T, body string) (createdKey, string) {
	t.Helper()
	rec := f.send(http.MethodPost, "/api/api-keys", f.adminToken, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status code = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var out createdKey
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out, rec.Body.String()
}

// keyJSON is the exact JSON of one key: the keys in alphabetical order, as
// encoding/json writes a map, with the optional ones only when present.
func keyJSON(k listedKey, name, userID, role, createdBy string) string {
	optional := func(key string, v *string) string {
		if v == nil {
			return ""
		}
		return `"` + key + `":"` + *v + `",`
	}
	return `{"createdAt":"` + k.CreatedAt + `","createdBy":"` + createdBy + `",` +
		optional("expiresAt", k.ExpiresAt) +
		`"id":"` + k.ID + `",` +
		optional("lastUsedAt", k.LastUsedAt) +
		`"name":"` + name + `","prefix":"` + k.Prefix + `",` +
		optional("revokedAt", k.RevokedAt) +
		`"role":"` + role + `","userId":"` + userID + `"}`
}

// assertUTCTimestamp fails unless s is an RFC 3339 time in UTC with second
// precision, the format every time of a key is sent in.
func assertUTCTimestamp(t *testing.T, field, s string) {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil || !strings.HasSuffix(s, "Z") || parsed.Format(time.RFC3339) != s {
		t.Errorf("%s = %q, want an RFC 3339 UTC time like 2006-01-02T15:04:05Z", field, s)
	}
}

func ptr(s string) *string { return &s }

// secretPattern is the shape of the plaintext key: lw_, the public prefix, and
// a 64-character hex secret.
var secretPattern = regexp.MustCompile(`^lw_([0-9a-f]{8})_[0-9a-f]{64}$`)

// TestAPIKeyRoutes_Create_WireShape pins the 201 of POST /api/api-keys: the
// key object (role defaults to viewer, expiresAt only when set and always in
// UTC, never a hash) and the plaintext secret next to it.
func TestAPIKeyRoutes_Create_WireShape(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)

	tests := []struct {
		name          string
		body          string
		wantName      string
		wantRole      string
		wantExpiresAt *string
	}{
		{"defaults", `{"name":"ci","userId":"` + f.editorID + `"}`, "ci", "viewer", nil},
		{"role and expiry in another zone", `{"name":"deploy","userId":"` + f.editorID + `","role":"editor","expiresAt":"2099-01-02T05:04:05+02:00"}`,
			"deploy", "editor", ptr("2099-01-02T03:04:05Z")},
		{"blank role and expiry", `{"name":"blank","userId":"` + f.editorID + `","role":"","expiresAt":"  "}`, "blank", "viewer", nil},
		{"null role and expiry", `{"name":"null","userId":"` + f.editorID + `","role":null,"expiresAt":null}`, "null", "viewer", nil},
		{"unknown fields ignored", `{"name":"extra","userId":"` + f.editorID + `","secret":"x","id":"y","createdBy":"z","nested":{"a":[1]}}`, "extra", "viewer", nil},
		{"field names match case-insensitively", `{"NAME":"upper","USERID":"` + f.editorID + `","Role":"editor"}`, "upper", "editor", nil},
		{"duplicate field, last wins", `{"name":"first","name":"last","userId":"` + f.editorID + `"}`, "last", "viewer", nil},
		{"expiry with fractional seconds", `{"name":"frac","userId":"` + f.editorID + `","expiresAt":"2099-01-02T03:04:05.987654321Z"}`, "frac", "viewer", ptr("2099-01-02T03:04:05Z")},
		{"expiry with a negative offset crossing the year", `{"name":"west","userId":"` + f.editorID + `","expiresAt":"2099-12-31T20:30:00-05:30"}`, "west", "viewer", ptr("2100-01-01T02:00:00Z")},
		{"unicode name, escaped in the request", `{"name":"Schl\u00fcssel \u65e5\u672c \ud83d\udd11","userId":"` + f.editorID + `"}`, "Schl\u00fcssel \u65e5\u672c \U0001F511", "viewer", nil},
		{"HTML in the name is escaped", `{"name":"<b>a&b</b>","userId":"` + f.editorID + `"}`, `\u003cb\u003ea\u0026b\u003c/b\u003e`, "viewer", nil},
		{"very long name", `{"name":"` + strings.Repeat("n", 10000) + `","userId":"` + f.editorID + `"}`, strings.Repeat("n", 10000), "viewer", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, raw := f.create(t, tt.body)

			assertUTCTimestamp(t, "createdAt", out.Key.CreatedAt)
			match := secretPattern.FindStringSubmatch(out.Secret)
			if match == nil || match[1] != out.Key.Prefix {
				t.Errorf("secret %q does not have the shape lw_<prefix>_<64 hex> with prefix %q", out.Secret, out.Key.Prefix)
			}
			want := listedKey{ID: out.Key.ID, Prefix: out.Key.Prefix, CreatedAt: out.Key.CreatedAt, ExpiresAt: tt.wantExpiresAt}
			wantBody := `{"key":` + keyJSON(want, tt.wantName, f.editorID, tt.wantRole, f.adminID) + `,"secret":"` + out.Secret + `"}`
			if raw != wantBody {
				t.Errorf("body = %s, want %s", raw, wantBody)
			}
		})
	}
}

// TestAPIKeyRoutes_Create_Rejections pins every 400 of POST /api/api-keys with
// its exact body: the localized envelope for a body the handler cannot use and
// for an unknown owner, the validation shape for rules of the use case.
func TestAPIKeyRoutes_Create_Rejections(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)
	const (
		invalidRequest = `{"error":{"code":"api_key_invalid_request","message":"Invalid request","template":"invalid request"}}`
		invalidExpiry  = `{"error":{"code":"api_key_invalid_expiry","message":"Invalid expiry date","template":"invalid expiry date"}}`
		userNotFound   = `{"error":{"code":"api_key_user_not_found","message":"Owning user not found","template":"owning user not found"}}`
	)
	owner := `"userId":"` + f.editorID + `"`

	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{"invalid JSON", `{`, invalidRequest},
		{"empty object", `{}`, invalidRequest},
		{"missing name", `{` + owner + `}`, invalidRequest},
		{"empty name", `{"name":"",` + owner + `}`, invalidRequest},
		{"missing userId", `{"name":"ci"}`, invalidRequest},
		{"name of the wrong type", `{"name":1,` + owner + `}`, invalidRequest},
		{"expiry without a time", `{"name":"ci",` + owner + `,"expiresAt":"2099-01-02"}`, invalidExpiry},
		{"expiry not a date", `{"name":"ci",` + owner + `,"expiresAt":"tomorrow"}`, invalidExpiry},
		{"blank name", `{"name":"  ",` + owner + `}`, `{"error":"validation_error","fields":[{"field":"name","message":"Name must not be empty"}]}`},
		{"blank userId", `{"name":"ci","userId":"  "}`, `{"error":"validation_error","fields":[{"field":"userId","message":"Owning user is required"}]}`},
		{"unknown role", `{"name":"ci",` + owner + `,"role":"owner"}`, `{"error":"validation_error","fields":[{"field":"role","message":"Invalid role"}]}`},
		{"past expiry", `{"name":"ci",` + owner + `,"expiresAt":"2000-01-01T00:00:00Z"}`, `{"error":"validation_error","fields":[{"field":"expiresAt","message":"Expiry date must be in the future"}]}`},
		{"several rules", `{"name":"  ",` + owner + `,"role":"owner","expiresAt":"2000-01-01T00:00:00Z"}`,
			`{"error":"validation_error","fields":[{"field":"name","message":"Name must not be empty"},{"field":"role","message":"Invalid role"},{"field":"expiresAt","message":"Expiry date must be in the future"}]}`},
		{"unknown owner", `{"name":"ci","userId":"unknown"}`, userNotFound},
		{"null name", `{"name":null,` + owner + `}`, invalidRequest},
		{"JSON null body", `null`, invalidRequest},
		{"JSON array body", `[]`, invalidRequest},
		{"role of the wrong type", `{"name":"ci",` + owner + `,"role":1}`, invalidRequest},
		{"expiry as a Unix time", `{"name":"ci",` + owner + `,"expiresAt":4070908800}`, invalidRequest},
		{"expiry without a zone", `{"name":"ci",` + owner + `,"expiresAt":"2099-01-02T03:04:05"}`, invalidExpiry},
		{"expiry with a space for T", `{"name":"ci",` + owner + `,"expiresAt":"2099-01-02 03:04:05Z"}`, invalidExpiry},
		{"expiry with surrounding spaces", `{"name":"ci",` + owner + `,"expiresAt":" 2099-01-02T03:04:05Z "}`, invalidExpiry},
		{"expiry with lower-case t and z", `{"name":"ci",` + owner + `,"expiresAt":"2099-01-02t03:04:05z"}`, invalidExpiry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.send(http.MethodPost, "/api/api-keys", f.adminToken, tt.body), http.StatusBadRequest, tt.wantBody)
		})
	}
	test_utils.AssertResponse(t, f.send(http.MethodGet, "/api/api-keys", f.adminToken, ""), http.StatusOK, `[]`)
}

// TestAPIKeyRoutes_List_AnswersEveryKeyWithoutSecret pins GET
// /api/api-keys: a bare JSON array, [] and never null without keys, the same
// key object as the create answer, and lastUsedAt and revokedAt once they are
// set. The secret is never listed.
func TestAPIKeyRoutes_List_AnswersEveryKeyWithoutSecret(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)

	test_utils.AssertResponse(t, f.send(http.MethodGet, "/api/api-keys", f.adminToken, ""), http.StatusOK, `[]`)

	plain, _ := f.create(t, `{"name":"plain","userId":"`+f.editorID+`"}`)
	used, _ := f.create(t, `{"name":"used","userId":"`+f.editorID+`","expiresAt":"2099-01-02T03:04:05Z"}`)
	revoked, _ := f.create(t, `{"name":"revoked","userId":"`+f.editorID+`","role":"editor"}`)
	// Any request with the key marks it used, also one the route rejects.
	f.sendBearer(http.MethodGet, "/api/api-keys", used.Secret, "")
	test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/"+revoked.Key.ID, f.adminToken, ""), http.StatusNoContent, "")

	rec := f.send(http.MethodGet, "/api/api-keys", f.adminToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	for _, secret := range []string{plain.Secret, used.Secret, revoked.Secret} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("list contains a secret: %s", rec.Body.String())
		}
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	listed := map[string]listedKey{}
	rawByID := map[string]string{}
	for _, r := range raw {
		var k listedKey
		if err := json.Unmarshal(r, &k); err != nil {
			t.Fatalf("decode %s: %v", r, err)
		}
		listed[k.ID] = k
		rawByID[k.ID] = string(r)
	}
	if len(raw) != 3 {
		t.Fatalf("listed %d keys, want 3: %s", len(raw), rec.Body.String())
	}

	tests := []struct {
		name       string
		created    createdKey
		role       string
		expiresAt  *string
		lastUsed   bool
		revokedSet bool
	}{
		{"plain", plain, "viewer", nil, false, false},
		{"used", used, "viewer", ptr("2099-01-02T03:04:05Z"), true, false},
		{"revoked", revoked, "editor", nil, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := listed[tt.created.Key.ID]
			if !ok {
				t.Fatalf("key %s not listed: %s", tt.created.Key.ID, rec.Body.String())
			}
			if got.CreatedAt != tt.created.Key.CreatedAt {
				t.Errorf("createdAt = %q, want %q as in the create answer", got.CreatedAt, tt.created.Key.CreatedAt)
			}
			if (got.LastUsedAt != nil) != tt.lastUsed || (got.RevokedAt != nil) != tt.revokedSet {
				t.Fatalf("lastUsedAt = %v, revokedAt = %v; want set %v and %v", got.LastUsedAt, got.RevokedAt, tt.lastUsed, tt.revokedSet)
			}
			for field, v := range map[string]*string{"lastUsedAt": got.LastUsedAt, "revokedAt": got.RevokedAt} {
				if v != nil {
					assertUTCTimestamp(t, field, *v)
				}
			}
			want := listedKey{ID: got.ID, Prefix: tt.created.Key.Prefix, CreatedAt: got.CreatedAt, ExpiresAt: tt.expiresAt, LastUsedAt: got.LastUsedAt, RevokedAt: got.RevokedAt}
			if wantJSON := keyJSON(want, tt.name, f.editorID, tt.role, f.adminID); rawByID[got.ID] != wantJSON {
				t.Errorf("key = %s, want %s", rawByID[got.ID], wantJSON)
			}
		})
	}
}

// TestAPIKeyRoutes_Revoke_AnswersNoContentAndIsIdempotent pins DELETE
// /api/api-keys/{id}: 204 without a body, again 204 for a key that is already
// revoked, 404 for an unknown ID, and the revoked key rejected on its next
// request.
func TestAPIKeyRoutes_Revoke_AnswersNoContentAndIsIdempotent(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)
	key, _ := f.create(t, `{"name":"ci","userId":"`+f.editorID+`"}`)

	test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/unknown", f.adminToken, ""), http.StatusNotFound,
		`{"error":{"code":"api_key_not_found","message":"API key not found","template":"api key not found"}}`)
	test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/"+key.Key.ID, f.adminToken, ""), http.StatusNoContent, "")
	test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/"+key.Key.ID, f.adminToken, ""), http.StatusNoContent, "")
	test_utils.AssertResponse(t, f.sendBearer(http.MethodGet, "/api/api-keys", key.Secret, ""), http.StatusUnauthorized, `{"error":"Invalid or expired API key"}`)
}

// TestAPIKeyRoutes_RevokeWithEmptyID_AnswersRouterNotFound pins that DELETE
// without an ID never reaches the handler: the router answers a plain-text 404.
func TestAPIKeyRoutes_RevokeWithEmptyID_AnswersRouterNotFound(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)

	test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/", f.adminToken, ""), http.StatusNotFound, "404 page not found")
}

// TestAPIKeyRoutes_RevokeOddIDs_AnswersNotFound pins DELETE
// /api/api-keys/{id} for IDs no key has: escaped, very long or path-like values
// answer the handler's 404, and an escaped slash makes a path the router does
// not know.
func TestAPIKeyRoutes_RevokeOddIDs_AnswersNotFound(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)
	const notFound = `{"error":{"code":"api_key_not_found","message":"API key not found","template":"api key not found"}}`

	tests := []struct {
		name     string
		id       string
		wantCode int
		wantBody string
	}{
		{"escaped space", "a%20b", http.StatusNotFound, notFound},
		{"escaped unicode", "%E2%9C%93", http.StatusNotFound, notFound},
		{"escaped quote and backslash", "%22%5C", http.StatusNotFound, notFound},
		{"dot segment", "..", http.StatusNotFound, notFound},
		{"SQL-like", "x'%20OR%20'1'='1", http.StatusNotFound, notFound},
		{"very long", strings.Repeat("a", 8192), http.StatusNotFound, notFound},
		{"escaped slash", "a%2Fb", http.StatusNotFound, "404 page not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.send(http.MethodDelete, "/api/api-keys/"+tt.id, f.adminToken, ""), tt.wantCode, tt.wantBody)
		})
	}
	// None of them revoked or created anything.
	test_utils.AssertResponse(t, f.send(http.MethodGet, "/api/api-keys", f.adminToken, ""), http.StatusOK, `[]`)
}

// TestAPIKeyRoutes_StoreSuspended_AnswersServiceUnavailable pins the 503 of
// all three routes while a live restore has the key store suspended: the
// localized envelope with the core store's code.
func TestAPIKeyRoutes_StoreSuspended_AnswersServiceUnavailable(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, true)
	key, _ := f.create(t, `{"name":"ci","userId":"`+f.editorID+`"}`)
	if err := f.keys.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	const suspended = `{"error":{"code":"apikey_store_unavailable","message":"The server is restoring from a backup — please try again in a moment","template":"api key store is suspended for an in-progress restore"}}`

	tests := []struct{ name, method, url, body string }{
		{"list", http.MethodGet, "/api/api-keys", ""},
		{"create", http.MethodPost, "/api/api-keys", `{"name":"ci","userId":"` + f.editorID + `"}`},
		{"revoke", http.MethodDelete, "/api/api-keys/" + key.Key.ID, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test_utils.AssertResponse(t, f.send(tt.method, tt.url, f.adminToken, tt.body), http.StatusServiceUnavailable, suspended)
		})
	}
}

// TestAPIKeyRoutes_Access_OnlyAdminSessionsReachHandlers pins who reaches the
// handlers: only an admin with a cookie session (and, for writes, the CSRF
// token). The guards answer with the
// flat {"error": string}; with key management off the handler answers 403 in
// the localized envelope. Every route here is sent with a request the handler
// answers deterministically: list [], create for an unknown owner (400),
// revoke of an unknown ID (404).
func TestAPIKeyRoutes_Access_OnlyAdminSessionsReachHandlers(t *testing.T) {
	const (
		missingToken = `{"error":"Missing or invalid access token"}`
		adminOnly    = `{"error":"Admin privileges required"}`
		missingCSRF  = `{"error":"CSRF token missing"}`
		sessionOnly  = `{"error":"this endpoint requires a browser session, not an API key"}`
		invalidKey   = `{"error":"Invalid or expired API key"}`
		noAdminOps   = `{"error":"Admin operations are not available when authentication is disabled"}`
		keysDisabled = `{"error":{"code":"api_keys_disabled","message":"API keys are not available when authentication is disabled","template":"api keys are not available when authentication is disabled"}}`
		unknownOwner = `{"error":{"code":"api_key_user_not_found","message":"Owning user not found","template":"owning user not found"}}`
		unknownKey   = `{"error":{"code":"api_key_not_found","message":"API key not found","template":"api key not found"}}`
		// unknownToken has the lw_ prefix, so the Bearer middleware tries to resolve it.
		unknownToken  = "lw_unknown_not-a-real-key"
		unknownUserID = `{"name":"ci","userId":"unknown"}`
	)
	type route struct {
		name, method, url, body string
		// ok is the handler's answer to an admin session with key management on.
		okCode int
		okBody string
	}
	routes := []route{
		{"list", http.MethodGet, "/api/api-keys", "", http.StatusOK, `[]`},
		{"create", http.MethodPost, "/api/api-keys", unknownUserID, http.StatusBadRequest, unknownOwner},
		{"revoke", http.MethodDelete, "/api/api-keys/unknown", "", http.StatusNotFound, unknownKey},
	}

	// A caller signs in with a session cookie (session "admin", "editor" or
	// none) or with an API key (bearer "admin key" or "unknown key").
	type caller struct {
		name          string
		opts          httpinternal.RouterOptions
		keyManagement bool
		session       string
		noCSRF        bool
		bearer        string
		// want gives the status and body for a route; ok means the route's own answer.
		want func(r route) (code int, body string, ok bool)
	}
	allowed := func(route) (int, string, bool) { return 0, "", true }
	always := func(code int, body string) func(route) (int, string, bool) {
		return func(route) (int, string, bool) { return code, body, false }
	}
	// writes answers code and body for POST and DELETE, and get for GET.
	writes := func(code int, body string, get func(route) (int, string, bool)) func(route) (int, string, bool) {
		return func(r route) (int, string, bool) {
			if r.method == http.MethodGet {
				return get(r)
			}
			return code, body, false
		}
	}
	callers := []caller{
		{name: "without a session", opts: noSession, keyManagement: true, want: always(http.StatusUnauthorized, missingToken)},
		{name: "without a session and with public access", opts: publicRead, keyManagement: true, want: always(http.StatusUnauthorized, missingToken)},
		{name: "as editor", opts: noSession, keyManagement: true, session: "editor", want: always(http.StatusForbidden, adminOnly)},
		{name: "as admin", opts: noSession, keyManagement: true, session: "admin", want: allowed},
		{name: "as admin without the CSRF token", opts: noSession, keyManagement: true, session: "admin", noCSRF: true,
			want: writes(http.StatusForbidden, missingCSRF, allowed)},
		{name: "with an admin API key", opts: noSession, keyManagement: true, bearer: "admin key", want: always(http.StatusForbidden, sessionOnly)},
		{name: "with an unknown API key", opts: noSession, keyManagement: true, bearer: "unknown key", want: always(http.StatusUnauthorized, invalidKey)},
		{name: "as admin with key management off", opts: noSession, session: "admin", want: always(http.StatusForbidden, keysDisabled)},
		{name: "with authentication disabled", opts: authDisabled, want: always(http.StatusForbidden, noAdminOps)},
		{name: "with authentication disabled, without the CSRF token", opts: authDisabled, noCSRF: true,
			want: writes(http.StatusForbidden, missingCSRF, always(http.StatusForbidden, noAdminOps))},
	}
	// One fixture per caller: no allowed request creates a key, so the list
	// stays [] for the admin.
	for _, c := range callers {
		f := newAPIKeysRouter(t, c.opts, c.keyManagement)
		token := map[string]string{"": "", "admin": f.adminToken, "editor": f.editorToken}[c.session]
		secret := ""
		switch c.bearer {
		case "admin key":
			key, _ := f.create(t, `{"name":"admin","userId":"`+f.adminID+`","role":"admin"}`)
			secret = key.Secret
		case "unknown key":
			secret = unknownToken
		}
		for _, r := range routes {
			t.Run(r.name+" "+c.name, func(t *testing.T) {
				wantCode, wantBody, ok := c.want(r)
				if ok {
					wantCode, wantBody = r.okCode, r.okBody
				}
				var rec *httptest.ResponseRecorder
				switch {
				case secret != "":
					rec = f.sendBearer(r.method, r.url, secret, r.body)
				case c.noCSRF:
					rec = f.sendWithoutCSRF(r.method, r.url, token, r.body)
				default:
					rec = f.send(r.method, r.url, token, r.body)
				}
				test_utils.AssertResponse(t, rec, wantCode, wantBody)
			})
		}
	}
}

// TestAPIKeyRoutes_KeyManagementOff_BodyCheckedFirst pins that with key
// management off a create with an unusable body answers the handler's 400,
// not the 403 api_keys_disabled: the body is bound before the use case runs.
func TestAPIKeyRoutes_KeyManagementOff_BodyCheckedFirst(t *testing.T) {
	f := newAPIKeysRouter(t, noSession, false)

	test_utils.AssertResponse(t, f.send(http.MethodPost, "/api/api-keys", f.adminToken, `{}`), http.StatusBadRequest,
		`{"error":{"code":"api_key_invalid_request","message":"Invalid request","template":"invalid request"}}`)
}

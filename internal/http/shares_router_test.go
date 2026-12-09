package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/settings"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/wiki"
)

// sharesFixture is a wiki with the share links switch on and this tree:
//
//	customer (section)
//	└── contract
//	internal
type sharesFixture struct {
	w          *wiki.Wiki
	router     *httpinternal.Router
	shareLinks *settings.Toggle
	storageDir string
	customer   string
	contract   string
	internal   string
}

func newSharesFixture(t *testing.T) *sharesFixture {
	t.Helper()
	storageDir := t.TempDir()
	sw := switchedOnShareLinks(t, storageDir)
	w, err := wiki.NewWiki(&wiki.WikiOptions{
		StorageDir:          storageDir,
		AdminPassword:       "adminpassword",
		JWTSecret:           "secretkey",
		AccessTokenTimeout:  15 * time.Minute,
		RefreshTokenTimeout: 7 * 24 * time.Hour,
		ShareLinks:          sw,
	})
	if err != nil {
		t.Fatalf("NewWiki: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	router := newTestRouter(w, nil)

	section := tree.NodeKindSection
	customer := createPageViaAPI(t, router, "Customer", "customer", nil, &section)
	contract := createPageViaAPI(t, router, "Contract", "contract", &customer.ID, nil)
	internal := createPageViaAPI(t, router, "Internal", "internal", nil, nil)
	return &sharesFixture{w: w, router: router, shareLinks: sw, storageDir: storageDir, customer: customer.ID, contract: contract.ID, internal: internal.ID}
}

func (f *sharesFixture) link(t *testing.T, pageID string, includeDescendants bool) string {
	t.Helper()
	_, token, err := f.w.ShareLinkService().Create(context.Background(), sharing.CreateShareLinkInput{
		PageID: pageID, IncludeDescendants: includeDescendants, CreatedBy: "editor-1",
	})
	if err != nil {
		t.Fatalf("Create share link: %v", err)
	}
	return token
}

func (f *sharesFixture) get(url, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, url, nil)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func TestShares_GetSharedPage_ServesTheLinkScope(t *testing.T) {
	f := newSharesFixture(t)
	subtree := f.link(t, f.customer, true)

	tests := []struct {
		name   string
		url    string
		wantID string
	}{
		{name: "the shared page", url: "/api/shared/" + subtree + "/page", wantID: f.customer},
		{name: "the shared page by id", url: "/api/shared/" + subtree + "/pages/" + f.customer, wantID: f.customer},
		{name: "a subpage of a subtree link", url: "/api/shared/" + subtree + "/pages/" + f.contract, wantID: f.contract},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.get(tc.url, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got["id"] != tc.wantID {
				t.Errorf("id = %v, want %s", got["id"], tc.wantID)
			}
			var keys []string
			for k := range got {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if strings.Join(keys, ",") != "content,id,kind,links,title,updatedAt" {
				t.Errorf("response fields = %v, want only the allow-listed page view", keys)
			}
			if rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Error("shared responses must carry Referrer-Policy: no-referrer")
			}
		})
	}
}

// A view is a page read through a link, the shared page or one by ID; tree
// and asset reads, pages outside the link, unknown links, HEAD requests and
// reads while switched off (throttled or not) count nothing (ADR-0028). Closing the service stores the views.
func TestShares_Reads_CountOnlyPageReadsAsViews(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo.png", "customer logo")
	// throttled has used up its failed lookups; a success resets them, so
	// its rows stay in this order.
	const throttled = "203.0.113.7:1000"
	for i := 0; i < 20; i++ {
		f.get("/api/shared/not-a-token/page", throttled)
	}
	tests := []struct {
		name        string
		method      string // "" = GET
		client      string // remote address, "" = the default
		path        func(f *sharesFixture) string
		switchedOff bool
		wantStatus  int
		wantViews   int64
	}{
		{name: "the shared page", path: func(*sharesFixture) string { return "/page" }, wantStatus: http.StatusOK, wantViews: 1},
		{name: "a subpage by id", path: func(f *sharesFixture) string { return "/pages/" + f.contract }, wantStatus: http.StatusOK, wantViews: 1},
		{name: "the tree", path: func(*sharesFixture) string { return "/tree" }, wantStatus: http.StatusOK},
		{name: "an asset", path: func(f *sharesFixture) string { return "/assets/" + f.customer + "/logo.png" }, wantStatus: http.StatusOK},
		{name: "a page outside the link", path: func(f *sharesFixture) string { return "/pages/" + f.internal }, wantStatus: http.StatusNotFound},
		{name: "the shared page while switched off", path: func(*sharesFixture) string { return "/page" }, switchedOff: true, wantStatus: http.StatusNotFound},
		{name: "HEAD of the shared page", method: http.MethodHead, path: func(*sharesFixture) string { return "/page" }, wantStatus: http.StatusNotFound},
		{name: "HEAD of a subpage by id", method: http.MethodHead, path: func(f *sharesFixture) string { return "/pages/" + f.contract }, wantStatus: http.StatusNotFound},
		{name: "the shared page from a throttled client while switched off", client: throttled, path: func(*sharesFixture) string { return "/page" }, switchedOff: true, wantStatus: http.StatusTooManyRequests},
		{name: "the shared page from a throttled client", client: throttled, path: func(*sharesFixture) string { return "/page" }, wantStatus: http.StatusOK, wantViews: 1},
	}
	linkIDs, tokens := make([]string, len(tests)), make([]string, len(tests))
	for i, tc := range tests {
		tokens[i] = f.link(t, f.customer, true)
		grant, err := f.w.ShareLinkService().Resolve(context.Background(), tokens[i])
		if err != nil {
			t.Fatalf("%s: Resolve: %v", tc.name, err)
		}
		linkIDs[i] = grant.ShareID
	}
	// The switch is written only when a row changes it: a burst of atomic
	// renames of share-links.json can fail on Windows ("Access is denied").
	on := true
	for i, tc := range tests {
		if on == tc.switchedOff {
			on = !tc.switchedOff
			if err := f.shareLinks.Set(on); err != nil {
				t.Fatalf("%s: switch: %v", tc.name, err)
			}
		}
		token := tokens[i]
		method := tc.method
		if method == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "/api/shared/"+token+tc.path(f), nil)
		if tc.client != "" {
			req.RemoteAddr = tc.client
		}
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Fatalf("%s: status = %d %s, want %d", tc.name, rec.Code, rec.Body.String(), tc.wantStatus)
		}
	}
	if !on {
		if err := f.shareLinks.Set(true); err != nil {
			t.Fatalf("switch on: %v", err)
		}
	}
	if rec := f.get("/api/shared/lws_"+strings.Repeat("A", 43)+"/page", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown link: status = %d, want 404", rec.Code)
	}
	if err := f.w.ShareLinkService().Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	store, err := sharing.NewShareLinkStore(f.storageDir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	listed, err := store.ListAllWithStats(context.Background())
	if err != nil {
		t.Fatalf("ListAllWithStats: %v", err)
	}
	views, total := map[string]int64{}, int64(0)
	for _, l := range listed {
		views[l.ID] = l.Views
		total += l.Views
	}
	if total != 3 {
		t.Errorf("views over all links = %d, want the 3 page reads", total)
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := views[linkIDs[i]]; got != tc.wantViews {
				t.Errorf("views = %d, want %d", got, tc.wantViews)
			}
		})
	}
}

// Every way of not getting a page answers with the same status and body, so
// a link holder can't tell an unknown link from a page outside the link.
func TestShares_GetSharedPage_AnswersUniformNotFound(t *testing.T) {
	f := newSharesFixture(t)
	single := f.link(t, f.customer, false)
	subtree := f.link(t, f.customer, true)
	revoked := f.link(t, f.customer, true)
	if err := revokeByToken(t, f, revoked); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	urls := map[string]string{
		"unknown token":                  "/api/shared/lws_" + strings.Repeat("A", 43) + "/page",
		"malformed token":                "/api/shared/not-a-token/page",
		"revoked link":                   "/api/shared/" + revoked + "/page",
		"subpage of a single-page link":  "/api/shared/" + single + "/pages/" + f.contract,
		"page outside a subtree link":    "/api/shared/" + subtree + "/pages/" + f.internal,
		"unknown page in a subtree link": "/api/shared/" + subtree + "/pages/does-not-exist",
		"tree root through a link":       "/api/shared/" + subtree + "/pages/root",
	}
	var first string
	for name, url := range urls {
		t.Run(name, func(t *testing.T) {
			rec := f.get(url, "")
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
			}
			if first == "" {
				first = rec.Body.String()
			}
			if rec.Body.String() != first {
				t.Errorf("body %s differs from %s", rec.Body.String(), first)
			}
			if !strings.Contains(rec.Body.String(), sharing.ErrCodeShareLinkNotFound) {
				t.Errorf("body %s lacks %s", rec.Body.String(), sharing.ErrCodeShareLinkNotFound)
			}
		})
	}
}

// revokeByToken resolves token to its link and revokes it.
func revokeByToken(t *testing.T, f *sharesFixture, token string) error {
	t.Helper()
	grant, err := f.w.ShareLinkService().Resolve(context.Background(), token)
	if err != nil {
		return err
	}
	return f.w.ShareLinkService().Revoke(context.Background(), sharing.RevokeShareLinkInput{ID: grant.ShareID, RevokedBy: "admin"})
}

func TestShares_GetSharedPage_StoreUnavailableDuringRestore(t *testing.T) {
	f := newSharesFixture(t)
	token := f.link(t, f.customer, false)
	if err := f.w.ShareLinkService().PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}

	rec := f.get("/api/shared/"+token+"/page", "")

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), sharing.ErrCodeShareLinkStoreUnavailable) {
		t.Fatalf("got %d %s, want 503 %s", rec.Code, rec.Body.String(), sharing.ErrCodeShareLinkStoreUnavailable)
	}
}

// Failed lookups are limited per client; a valid link always works, and other
// clients are unaffected.
func TestShares_GetSharedPage_LimitsFailedLookupsPerClient(t *testing.T) {
	f := newSharesFixture(t)
	valid := f.link(t, f.customer, false)
	const attacker, other = "203.0.113.7:1000", "198.51.100.9:1000"
	bad := "/api/shared/not-a-token/page"

	for i := 0; i < 20; i++ {
		if rec := f.get(bad, attacker); rec.Code != http.StatusNotFound {
			t.Fatalf("failed lookup %d = %d, want 404", i+1, rec.Code)
		}
	}
	rec := f.get(bad, attacker)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "share_link_too_many_attempts") {
		t.Fatalf("21st failed lookup = %d %s, want 429 share_link_too_many_attempts", rec.Code, rec.Body.String())
	}
	if rec := f.get(bad, other); rec.Code != http.StatusNotFound {
		t.Errorf("another client's failed lookup = %d, want 404", rec.Code)
	}
	if rec := f.get("/api/shared/"+valid+"/page", attacker); rec.Code != http.StatusOK {
		t.Errorf("a valid link from the throttled client = %d, want 200", rec.Code)
	}
}

func TestShares_Routes_AbsentWhenShareLinksArePinnedOff(t *testing.T) {
	w := createWikiTestInstance(t)
	t.Cleanup(func() { _ = w.Close() })
	router := newTestRouter(w, nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/shared/lws_"+strings.Repeat("A", 43)+"/page", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 with share links pinned off", rec.Code)
	}
}

// Switched off, a valid link answers every shared read exactly like an
// unknown token: same status, body and headers, so the switch is no oracle
// for which links exist (AC-L5). Switched back on, it works again.
func TestShares_Routes_SwitchedOffAnswerLikeAnUnknownToken(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo.png", "shared logo")
	valid := f.link(t, f.customer, true)
	unknown := "lws_" + strings.Repeat("A", 43)
	paths := map[string]string{
		"root page":    "/page",
		"page by id":   "/pages/" + f.customer,
		"tree":         "/tree",
		"page's asset": "/assets/" + f.customer + "/logo.png",
	}

	if err := f.shareLinks.Set(false); err != nil {
		t.Fatalf("switch share links off: %v", err)
	}
	client := 0
	get := func(token, path string) *httptest.ResponseRecorder {
		client++
		return f.get("/api/shared/"+token+path, fmt.Sprintf("192.0.2.%d:1000", client))
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			got, want := get(valid, path), get(unknown, path)
			if got.Code != http.StatusNotFound || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("switched off = %d %s, want the unknown token's 404 %s", got.Code, got.Body.String(), want.Body.String())
			}
			if !reflect.DeepEqual(got.Header(), want.Header()) {
				t.Errorf("headers = %v, want the unknown token's %v", got.Header(), want.Header())
			}
			assertCapabilityHeaders(t, got)
		})
	}

	if err := f.shareLinks.Set(true); err != nil {
		t.Fatalf("switch share links on: %v", err)
	}
	for name, path := range paths {
		if rec := get(valid, path); rec.Code != http.StatusOK {
			t.Errorf("%s switched back on = %d, want 200: %s", name, rec.Code, rec.Body.String())
		}
	}
}

// version returns the current version of page id for a write.
func (f *sharesFixture) version(t *testing.T, id string) string {
	t.Helper()
	rec := authenticatedRequest(t, f.router, http.MethodGet, "/api/pages/"+id, nil)
	var page apiPage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil {
		t.Fatalf("get page %s: %d %s", id, rec.Code, rec.Body.String())
	}
	return page.Version
}

// move moves page id below parentID through the API.
func (f *sharesFixture) move(t *testing.T, id, parentID string) {
	t.Helper()
	body := `{"version":"` + f.version(t, id) + `","parentId":"` + parentID + `"}`
	if rec := authenticatedRequest(t, f.router, http.MethodPut, "/api/pages/"+id+"/move", strings.NewReader(body)); rec.Code != http.StatusOK {
		t.Fatalf("move %s to %s: %d %s", id, parentID, rec.Code, rec.Body.String())
	}
}

// treeOutline renders a shared tree response as "Customer(Contract)".
func treeOutline(t *testing.T, body []byte) string {
	t.Helper()
	var node struct {
		Title    string            `json:"title"`
		Children []json.RawMessage `json:"children"`
	}
	if err := json.Unmarshal(body, &node); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if node.Children == nil {
		t.Fatalf("children of %s is null, want []", node.Title)
	}
	if len(node.Children) == 0 {
		return node.Title
	}
	parts := make([]string, len(node.Children))
	for i, c := range node.Children {
		parts[i] = treeOutline(t, c)
	}
	return node.Title + "(" + strings.Join(parts, ",") + ")"
}

func TestShares_GetSharedTree_ServesTheLinkScope(t *testing.T) {
	f := newSharesFixture(t)

	tests := []struct {
		name string
		page string
		sub  bool
		want string
	}{
		{name: "subtree link", page: f.customer, sub: true, want: "Customer(Contract)"},
		{name: "single-page link shows no subpages", page: f.customer, want: "Customer"},
		{name: "nothing above a nested shared page", page: f.contract, sub: true, want: "Contract"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.get("/api/shared/"+f.link(t, tc.page, tc.sub)+"/tree", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if got := treeOutline(t, rec.Body.Bytes()); got != tc.want {
				t.Errorf("tree = %s, want %s", got, tc.want)
			}
			if strings.Contains(rec.Body.String(), f.internal) || strings.Contains(rec.Body.String(), "slug") {
				t.Errorf("tree leaks pages or paths outside the allow-list: %s", rec.Body.String())
			}
			if rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("shared responses must carry the capability hardening headers")
			}
		})
	}
}

// The tree follows the tree as it is now: pages created or moved below the
// shared page appear, pages moved out disappear.
func TestShares_GetSharedTree_FollowsMovesAndNewPages(t *testing.T) {
	f := newSharesFixture(t)
	url := "/api/shared/" + f.link(t, f.customer, true) + "/tree"
	readTree := func() string {
		t.Helper()
		rec := f.get(url, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		return treeOutline(t, rec.Body.Bytes())
	}

	createPageViaAPI(t, f.router, "Invoice", "invoice", &f.contract, nil)
	f.move(t, f.internal, f.customer)
	if got := readTree(); got != "Customer(Contract(Invoice),Internal)" {
		t.Fatalf("after create and move in = %s", got)
	}
	f.move(t, f.contract, "root")
	if got := readTree(); got != "Customer(Internal)" {
		t.Errorf("after move out = %s, want Customer(Internal)", got)
	}
}

// The tree route answers like the page routes: one 404 body for every
// failure, and its failed lookups count towards the same per-client limit.
func TestShares_GetSharedTree_SharesNotFoundAndLimit(t *testing.T) {
	f := newSharesFixture(t)
	deleted := f.link(t, f.contract, true)
	deletePageViaAPI(t, f.router, f.contract, f.version(t, f.contract), false)
	page := f.get("/api/shared/not-a-token/page", "")
	for name, url := range map[string]string{
		"unknown token":       "/api/shared/lws_" + strings.Repeat("A", 43) + "/tree",
		"shared page deleted": "/api/shared/" + deleted + "/tree",
	} {
		rec := f.get(url, "")
		if rec.Code != http.StatusNotFound || rec.Body.String() != page.Body.String() {
			t.Errorf("%s: got %d %s, want the page routes' 404 %s", name, rec.Code, rec.Body.String(), page.Body.String())
		}
	}

	const client = "203.0.113.7:1000"
	for i := 0; i < 10; i++ {
		f.get("/api/shared/not-a-token/page", client)
		f.get("/api/shared/not-a-token/tree", client)
	}
	if rec := f.get("/api/shared/not-a-token/tree", client); rec.Code != http.StatusTooManyRequests {
		t.Errorf("21st failed lookup across page and tree = %d, want 429", rec.Code)
	}
}

// The shared page lists the links that lead inside the link's scope, so the
// shared view can follow them; a link to a page outside the scope is not
// listed, and neither is anything that would tell it exists.
func TestShares_GetSharedPage_ListsLinksInsideTheScope(t *testing.T) {
	f := newSharesFixture(t)
	content := "[Contract](contract) [Internal](/internal) [[Contract]] [[Internal]] [[Nowhere]]"
	body := `{"version":"` + f.version(t, f.customer) + `","title":"Customer","slug":"customer","content":` + strconv.Quote(content) + `}`
	if rec := authenticatedRequest(t, f.router, http.MethodPut, "/api/pages/"+f.customer, strings.NewReader(body)); rec.Code != http.StatusOK {
		t.Fatalf("update content: %d %s", rec.Code, rec.Body.String())
	}

	tests := []struct {
		name string
		sub  bool
		want string
	}{
		{name: "subtree link", sub: true, want: `[{"kind":"href","target":"contract","pageId":"` + f.contract + `"},{"kind":"wikilink","target":"Contract","pageId":"` + f.contract + `"}]`},
		{name: "single-page link", want: `[]`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.get("/api/shared/"+f.link(t, f.customer, tc.sub)+"/page", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			var got struct {
				Links json.RawMessage `json:"links"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if string(got.Links) != tc.want {
				t.Errorf("links = %s, want %s", got.Links, tc.want)
			}
			if strings.Contains(string(got.Links), f.internal) {
				t.Errorf("links mention a page outside the link: %s", got.Links)
			}
		})
	}
}

// Assets go through the link's scope: the assets of pages inside it are
// served with the untrusted-file headers, everything else is the uniform 404,
// also for an asset of a page outside the link that a shared page embeds.
func TestShares_GetSharedAsset_ServesOnlyTheLinkScope(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo.png", "customer logo")
	uploadAssetViaAPI(t, f.router, f.contract, "scan.pdf", "contract scan")
	uploadAssetViaAPI(t, f.router, f.internal, "salaries.png", "internal")
	single := f.link(t, f.customer, false)
	subtree := f.link(t, f.customer, true)
	notFound := f.get("/api/shared/not-a-token/page", "").Body.String()

	tests := []struct {
		name string
		url  string
		want string // "" for the uniform 404, "router" for the router's own 404
	}{
		{name: "the shared page's asset", url: "/api/shared/" + single + "/assets/" + f.customer + "/logo.png", want: "customer logo"},
		{name: "a subpage's asset through a subtree link", url: "/api/shared/" + subtree + "/assets/" + f.contract + "/scan.pdf", want: "contract scan"},
		{name: "a subpage's asset through a single-page link", url: "/api/shared/" + single + "/assets/" + f.contract + "/scan.pdf"},
		{name: "an asset of a page outside the link", url: "/api/shared/" + subtree + "/assets/" + f.internal + "/salaries.png"},
		{name: "a missing file", url: "/api/shared/" + subtree + "/assets/" + f.customer + "/nope.png"},
		{name: "a traversal to another page's asset", url: "/api/shared/" + subtree + "/assets/" + f.customer + "/..%2F" + f.internal + "%2Fsalaries.png", want: "router"},
		{name: "the asset folder of the tree root", url: "/api/shared/" + subtree + "/assets/root/logo.png"},
		{name: "an unknown link", url: "/api/shared/lws_" + strings.Repeat("A", 43) + "/assets/" + f.customer + "/logo.png"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.get(tc.url, "")
			if tc.want == "router" {
				// the decoded "/" makes the path match no route at all
				if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "internal") {
					t.Fatalf("got %d %s, want a 404 without content", rec.Code, rec.Body.String())
				}
				return
			}
			if tc.want == "" {
				if rec.Code != http.StatusNotFound || rec.Body.String() != notFound {
					t.Fatalf("got %d %s, want the uniform 404 %s", rec.Code, rec.Body.String(), notFound)
				}
				return
			}
			if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
				t.Fatalf("got %d %q, want 200 %q", rec.Code, rec.Body.String(), tc.want)
			}
			for h, v := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store"} {
				if rec.Header().Get(h) != v {
					t.Errorf("%s = %q, want %q", h, rec.Header().Get(h), v)
				}
			}
		})
	}
}

// A page moved out of the scope takes its assets with it, and a deleted
// page's assets are gone through the link.
func TestShares_GetSharedAsset_FollowsMovesAndDeletes(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.contract, "scan.pdf", "contract scan")
	url := "/api/shared/" + f.link(t, f.customer, true) + "/assets/" + f.contract + "/scan.pdf"
	if rec := f.get(url, ""); rec.Code != http.StatusOK {
		t.Fatalf("before the move = %d, want 200", rec.Code)
	}

	f.move(t, f.contract, "root")
	if rec := f.get(url, ""); rec.Code != http.StatusNotFound {
		t.Errorf("after moving the page out = %d, want 404", rec.Code)
	}
	f.move(t, f.contract, f.customer)
	deletePageViaAPI(t, f.router, f.contract, f.version(t, f.contract), false)
	if rec := f.get(url, ""); rec.Code != http.StatusNotFound {
		t.Errorf("after deleting the page = %d, want 404", rec.Code)
	}
}

// Range requests work, so a browser can stream a video or a large PDF.
func TestShares_GetSharedAsset_SupportsRanges(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "clip.txt", "0123456789")
	req := httptest.NewRequest(http.MethodGet, "/api/shared/"+f.link(t, f.customer, false)+"/assets/"+f.customer+"/clip.txt", nil)
	req.Header.Set("Range", "bytes=2-4")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" {
		t.Fatalf("got %d %q, want 206 \"234\"", rec.Code, rec.Body.String())
	}
}

// Page ids and file names that Windows normalises (trailing dot or space,
// streams, 8.3 names, device names) or that are encoded oddly never reach an
// asset the link does not cover: they are a 404, or at most the link's own file.
func TestShares_GetSharedAsset_AliasedNamesStayInScope(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo-customer.png", "customer logo")
	uploadAssetViaAPI(t, f.router, f.internal, "salaries-2024.png", "internal")
	single := f.link(t, f.customer, false)
	notFound := f.get("/api/shared/not-a-token/page", "").Body.String()
	base := "/api/shared/" + single + "/assets/"

	tests := []struct {
		name string
		url  string
	}{
		{"page id with a trailing dot", base + f.internal + "./salaries-2024.png"},
		{"page id with an encoded trailing dot", base + f.internal + "%2E/salaries-2024.png"},
		{"page id with a trailing space", base + f.internal + "%20/salaries-2024.png"},
		{"page id with a stream", base + f.internal + "::$INDEX_ALLOCATION/salaries-2024.png"},
		{"upper-case page id", base + strings.ToUpper(f.internal) + "/salaries-2024.png"},
		{"page id root", base + "ROOT/salaries-2024.png"},
		{"link page id with a trailing dot", base + f.customer + "./logo-customer.png"},
		{"link page id with a trailing space", base + f.customer + "%20/logo-customer.png"},
		{"encoded dot dot page id", base + "%2E%2E/salaries-2024.png"},
		{"encoded backslash in the name", base + f.customer + "/..%5C" + f.internal + "%5Csalaries-2024.png"},
		{"nul byte in the name", base + f.customer + "/logo-customer.png%00.txt"},
		{"nul byte in the page id", base + f.customer + "%00/logo-customer.png"},
		{"another page's name in this page's folder", base + f.customer + "/salaries-2024.png"},
		{"short 8.3 name", base + f.customer + "/LOGO-C~1.PNG"},
		{"alternate data stream", base + f.customer + "/logo-customer.png:secret"},
		{"device name", base + f.customer + "/CON"},
		{"device name with extension", base + f.customer + "/aux.png"},
		{"very long name", base + f.customer + "/" + strings.Repeat("a", 5000) + ".png"},
		{"unicode name", base + f.customer + "/gehälter-日本.png"},
		{"encoded unicode name", base + f.customer + "/geh%C3%A4lter.png"},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// one client per case: the cases are mostly failed lookups, more
			// than the per-client limit allows from a single address
			rec := f.get(tc.url, fmt.Sprintf("192.0.2.%d:1000", 10+i))
			if strings.Contains(rec.Body.String(), "internal") {
				t.Fatalf("body leaks the internal asset: %q", rec.Body.String())
			}
			switch rec.Code {
			case http.StatusOK:
				if rec.Body.String() != "customer logo" {
					t.Fatalf("got 200 %q, want 404 or the link's own file", rec.Body.String())
				}
			case http.StatusNotFound:
				if b := rec.Body.String(); b != notFound && !strings.Contains(b, "404 page not found") {
					t.Errorf("404 body = %q, want the uniform 404 or the router's", b)
				}
			default:
				t.Fatalf("status = %d, want 404 or the link's own file", rec.Code)
			}
		})
	}
}

// Conditional and HEAD requests do not turn an out-of-scope or missing asset
// into anything but the uniform 404, and do not break an in-scope one.
func TestShares_GetSharedAsset_ConditionalRequests(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "clip.txt", "0123456789")
	uploadAssetViaAPI(t, f.router, f.internal, "salaries.txt", "internal")
	single := f.link(t, f.customer, false)
	notFound := f.get("/api/shared/not-a-token/page", "").Body.String()
	future := time.Now().Add(24 * time.Hour).UTC().Format(http.TimeFormat)
	own := "/api/shared/" + single + "/assets/" + f.customer + "/clip.txt"
	foreign := "/api/shared/" + single + "/assets/" + f.internal + "/salaries.txt"
	missing := "/api/shared/" + single + "/assets/" + f.customer + "/nope.txt"

	tests := []struct {
		name    string
		method  string
		url     string
		headers map[string]string
		want    int
		body    string // checked for a 200
	}{
		{name: "own, If-Modified-Since in the future", method: "GET", url: own, headers: map[string]string{"If-Modified-Since": future}, want: 304},
		{name: "own, If-None-Match star", method: "GET", url: own, headers: map[string]string{"If-None-Match": "*"}, want: 304},
		{name: "own, unmatched If-Range", method: "GET", url: own, headers: map[string]string{"Range": "bytes=0-1", "If-Range": `"x"`}, want: 200, body: "0123456789"},
		{name: "own, multi-range", method: "GET", url: own, headers: map[string]string{"Range": "bytes=0-1,4-5"}, want: 206},
		{name: "own, unsatisfiable range", method: "GET", url: own, headers: map[string]string{"Range": "bytes=50-60"}, want: 416},
		{name: "own, HEAD finds no route", method: "HEAD", url: own, want: 404},
		{name: "foreign, If-Modified-Since in the future", method: "GET", url: foreign, headers: map[string]string{"If-Modified-Since": future}, want: 404},
		{name: "foreign, If-None-Match star", method: "GET", url: foreign, headers: map[string]string{"If-None-Match": "*"}, want: 404},
		{name: "foreign, range", method: "GET", url: foreign, headers: map[string]string{"Range": "bytes=0-3"}, want: 404},
		{name: "foreign, HEAD", method: "HEAD", url: foreign, want: 404},
		{name: "missing, If-Modified-Since in the future", method: "GET", url: missing, headers: map[string]string{"If-Modified-Since": future}, want: 404},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.url, nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %q", rec.Code, tc.want, rec.Body.String())
			}
			// Every answer carries the secret's URL, the 416 of ServeContent too.
			assertCapabilityHeaders(t, rec)
			if tc.want == http.StatusOK && rec.Body.String() != tc.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			if tc.want == http.StatusNotFound && strings.Contains(rec.Body.String(), "internal") {
				t.Errorf("404 leaks content: %q", rec.Body.String())
			}
			if tc.want == http.StatusNotFound && tc.method == "GET" && rec.Body.String() != notFound {
				t.Errorf("404 body = %q, want the uniform 404", rec.Body.String())
			}
		})
	}
}

// Every kind of asset 404 counts towards the per-client limit, and a served
// asset resets it.
func TestShares_GetSharedAsset_FailuresCountTowardsTheLimit(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo.png", "customer logo")
	uploadAssetViaAPI(t, f.router, f.internal, "salaries.png", "internal")
	link := f.link(t, f.customer, false)
	const client = "203.0.113.9:1000"
	base := "/api/shared/" + link + "/assets/"
	failures := []string{
		base + f.customer + "/nope.png",
		base + f.internal + "/salaries.png",
		"/api/shared/not-a-token/assets/" + f.customer + "/logo.png",
	}

	for i := 0; i < 19; i++ {
		f.get(failures[i%len(failures)], client)
	}
	if rec := f.get(base+f.customer+"/logo.png", client); rec.Code != http.StatusOK {
		t.Fatalf("valid asset after 19 failures = %d, want 200", rec.Code)
	}
	for i := 0; i < 20; i++ {
		if rec := f.get(failures[i%len(failures)], client); rec.Code != http.StatusNotFound {
			t.Fatalf("failure %d after the reset = %d, want 404", i+1, rec.Code)
		}
	}
	if rec := f.get(failures[0], client); rec.Code != http.StatusTooManyRequests {
		t.Errorf("21st failure = %d, want 429", rec.Code)
	}
}

// Switched off, no variant of a shared request tells a valid link from an
// unknown one: other methods, trailing slashes, case, conditional and range
// headers and odd asset names all get the unknown token's answer.
func TestShares_RequestVariantsSwitchedOff_AnswerLikeAnUnknownToken(t *testing.T) {
	f := newSharesFixture(t)
	uploadAssetViaAPI(t, f.router, f.customer, "logo.png", "shared logo")
	valid := f.link(t, f.customer, true)
	unknown := "lws_" + strings.Repeat("A", 43)
	if err := f.shareLinks.Set(false); err != nil {
		t.Fatalf("switch share links off: %v", err)
	}
	tests := []struct {
		name   string
		method string
		path   string // after /api/shared/<token>
		header map[string]string
	}{
		{name: "HEAD on the page", method: http.MethodHead, path: "/page"},
		{name: "OPTIONS on the page", method: http.MethodOptions, path: "/page"},
		{name: "POST on the page", method: http.MethodPost, path: "/page"},
		{name: "trailing slash", method: http.MethodGet, path: "/page/"},
		{name: "upper-case route", method: http.MethodGet, path: "/PAGE"},
		{name: "double slash", method: http.MethodGet, path: "//page"},
		{name: "page outside the link", method: http.MethodGet, path: "/pages/" + f.internal},
		{name: "page below the link", method: http.MethodGet, path: "/pages/" + f.contract},
		{name: "asset with a range", method: http.MethodGet, path: "/assets/" + f.customer + "/logo.png", header: map[string]string{"Range": "bytes=0-3"}},
		{name: "asset conditional", method: http.MethodGet, path: "/assets/" + f.customer + "/logo.png", header: map[string]string{"If-Modified-Since": time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)}},
		{name: "asset name with an encoded dot-dot", method: http.MethodGet, path: "/assets/" + f.customer + "/..%2flogo.png"},
		{name: "asset name with a backslash", method: http.MethodGet, path: "/assets/" + f.customer + "/..%5clogo.png"},
		{name: "page with an identity header", method: http.MethodGet, path: "/page", header: map[string]string{"Authorization": "Bearer x", "Remote-User": "admin"}},
	}
	client := 0
	send := func(token string, tc int) *httptest.ResponseRecorder {
		client++
		req := httptest.NewRequest(tests[tc].method, "/api/shared/"+token+tests[tc].path, nil)
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1000", client)
		for k, v := range tests[tc].header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, want := send(valid, i), send(unknown, i)
			if got.Code == http.StatusOK || got.Code == http.StatusPartialContent || got.Code == http.StatusNotModified {
				t.Fatalf("switched off = %d %s, want no success", got.Code, got.Body.String())
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("switched off = %d %q, want the unknown token's %d %q", got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if !reflect.DeepEqual(got.Header(), want.Header()) {
				t.Errorf("headers = %v, want the unknown token's %v", got.Header(), want.Header())
			}
		})
	}
}

// Switched off during a restore, a valid link still answers like an unknown
// one (404, not the store's 503), on every shared route.
func TestShares_SwitchedOffWhileStoreSuspended_AnswerLikeAnUnknownToken(t *testing.T) {
	f := newSharesFixture(t)
	valid := f.link(t, f.customer, true)
	unknown := "lws_" + strings.Repeat("A", 43)
	if err := f.shareLinks.Set(false); err != nil {
		t.Fatalf("switch share links off: %v", err)
	}
	if err := f.w.ShareLinkService().PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	for i, path := range []string{"/page", "/pages/" + f.customer, "/tree", "/assets/" + f.customer + "/logo.png"} {
		got := f.get("/api/shared/"+valid+path, fmt.Sprintf("192.0.2.%d:1000", 2*i+1))
		want := f.get("/api/shared/"+unknown+path, fmt.Sprintf("192.0.2.%d:1000", 2*i+2))
		if got.Code != http.StatusNotFound || got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Errorf("%s = %d %s, want the unknown token's 404 %s", path, got.Code, got.Body.String(), want.Body.String())
		}
	}
}

// Switched off, a valid link counts as a failed lookup like any unknown
// token, so the 429 can't tell them apart either; switched back on, the valid
// link works again for the same client.
func TestShares_FailedLookupLimitSwitchedOff_CountsValidLinksAsFailures(t *testing.T) {
	f := newSharesFixture(t)
	valid := f.link(t, f.customer, false)
	unknown := "lws_" + strings.Repeat("A", 43)
	const holder, guesser = "203.0.113.7:1000", "203.0.113.8:1000"
	if err := f.shareLinks.Set(false); err != nil {
		t.Fatalf("switch share links off: %v", err)
	}
	for i := 0; i < 20; i++ {
		if rec := f.get("/api/shared/"+valid+"/page", holder); rec.Code != http.StatusNotFound {
			t.Fatalf("lookup %d of the valid link = %d, want 404", i+1, rec.Code)
		}
		if rec := f.get("/api/shared/"+unknown+"/page", guesser); rec.Code != http.StatusNotFound {
			t.Fatalf("lookup %d of the unknown token = %d, want 404", i+1, rec.Code)
		}
	}
	got, want := f.get("/api/shared/"+valid+"/page", holder), f.get("/api/shared/"+unknown+"/page", guesser)
	if got.Code != http.StatusTooManyRequests || got.Code != want.Code || got.Body.String() != want.Body.String() {
		t.Fatalf("21st lookup = %d %s, want the unknown token's 429 %s", got.Code, got.Body.String(), want.Body.String())
	}
	if !reflect.DeepEqual(got.Header(), want.Header()) {
		t.Errorf("429 headers = %v, want the unknown token's %v", got.Header(), want.Header())
	}

	if err := f.shareLinks.Set(true); err != nil {
		t.Fatalf("switch share links on: %v", err)
	}
	if rec := f.get("/api/shared/"+valid+"/page", holder); rec.Code != http.StatusOK {
		t.Errorf("valid link switched back on = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// Flipping the switch while reads run never produces anything but the page
// or the unknown token's 404: no 500, no partial answer.
func TestShares_SwitchFlippedDuringReads_AnswersPageOrNotFound(t *testing.T) {
	f := newSharesFixture(t)
	valid := f.link(t, f.customer, true)
	notFound := f.get("/api/shared/lws_"+strings.Repeat("A", 43)+"/tree", "192.0.2.250:1000").Body.String()

	stop := make(chan struct{})
	flipped := make(chan struct{})
	var flips atomic.Int64
	go func() {
		defer close(flipped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// On Windows a rename onto the file just replaced can fail with
			// "Access is denied"; that only skips this flip, the value and
			// the file stay as they were.
			if f.shareLinks.Set(i%2 == 0) == nil {
				flips.Add(1)
			}
			time.Sleep(time.Millisecond)
		}
	}()
	const readers, reads = 8, 25
	unexpected := make(chan string, readers*reads)
	var wg sync.WaitGroup
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			for i := 0; i < reads; i++ {
				// One client per request, so the failed-lookup limit stays out of it.
				rec := f.get("/api/shared/"+valid+"/tree", fmt.Sprintf("198.51.%d.%d:1000", r, i+1))
				switch {
				case rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), f.customer):
				case rec.Code == http.StatusNotFound && rec.Body.String() == notFound:
				default:
					unexpected <- fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
				}
			}
		}(r)
	}
	wg.Wait()
	close(stop)
	<-flipped
	close(unexpected)
	if flips.Load() == 0 {
		t.Error("the switch never flipped, so the reads raced nothing")
	}
	for u := range unexpected {
		t.Errorf("shared read while the switch flips = %s, want 200 or the unknown token's 404", u)
	}
}

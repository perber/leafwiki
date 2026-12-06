package sharing

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/test_utils"
)

var testNow = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

// fakePages knows a fixed set of page IDs; "root" is the tree root, which
// the real TreeService also returns from FindPageByID.
type fakePages map[string]bool

func (p fakePages) FindPageByID(id string) (*tree.PageNode, error) {
	if id == "root" || p[id] {
		return &tree.PageNode{ID: id}, nil
	}
	return nil, tree.ErrPageNotFound
}

// testSwitch is the share links switch; tests flip it like an admin.
type testSwitch struct{ off bool }

func (s *testSwitch) Enabled() bool { return !s.off }

func newTestService(t *testing.T) *ShareLinkService {
	t.Helper()
	svc, _ := newSwitchableTestService(t, nil)
	return svc
}

// newSwitchableTestService is newTestService with the switch, which starts
// on, logging to log (nil = the default logger).
func newSwitchableTestService(t *testing.T, log *slog.Logger) (*ShareLinkService, *testSwitch) {
	t.Helper()
	sw := &testSwitch{}
	store := newTestStore(t)
	views := newViewRecorder(store, nil, func() {}, func() time.Time { return testNow }, log)
	svc := NewShareLinkService(store, fakePages{"page-1": true, "page-2": true}, sw, views, log)
	svc.now = func() time.Time { return testNow }
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(svc.Close, t) })
	return svc, sw
}

func mustCreate(t *testing.T, svc *ShareLinkService, in CreateShareLinkInput) (*ShareLink, string) {
	t.Helper()
	link, token, err := svc.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return link, token
}

func errorCode(err error) string {
	if loc, ok := sharederrors.AsLocalizedError(err); ok {
		return loc.Code
	}
	return ""
}

func TestShareLinkService_Create_ReturnsLinkAndTokenOnce(t *testing.T) {
	svc := newTestService(t)
	expires := testNow.Add(24 * time.Hour)

	link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", IncludeDescendants: true, ExpiresAt: &expires, CreatedBy: "editor-1"})

	if !strings.HasPrefix(token, tokenPrefix) || len(token) != tokenLength {
		t.Errorf("token %q: want prefix %q and length %d", token, tokenPrefix, tokenLength)
	}
	if link.ID == "" || link.PageID != "page-1" || !link.IncludeDescendants || link.CreatedBy != "editor-1" ||
		!link.CreatedAt.Equal(testNow) || link.ExpiresAt == nil || !link.ExpiresAt.Equal(expires) {
		t.Errorf("unexpected link %+v", link)
	}

	// Only the hash is stored, and the returned link carries none.
	if link.tokenHash != "" {
		t.Error("the created link must not carry the token hash")
	}
	if ids := storedLinkIDs(t, svc.store); len(ids) != 1 || ids[0] != link.ID {
		t.Fatalf("stored links = %v, want [%s]", ids, link.ID)
	}
	row, err := svc.store.FindByTokenHash(context.Background(), hashToken(token))
	if err != nil {
		t.Fatalf("FindByTokenHash: %v", err)
	}
	if row.tokenHash == token || strings.Contains(row.tokenHash, token) {
		t.Fatal("the plaintext token must never be stored")
	}
}

func TestShareLinkService_Create_TokensAreUnique(t *testing.T) {
	svc := newTestService(t)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		_, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
		if seen[token] {
			t.Fatalf("duplicate token after %d creates", i)
		}
		seen[token] = true
	}
}

func TestShareLinkService_Create_ValidatesInput(t *testing.T) {
	past := testNow.Add(-time.Minute)
	now := testNow

	tests := []struct {
		name     string
		in       CreateShareLinkInput
		wantCode string
	}{
		{name: "unknown page", in: CreateShareLinkInput{PageID: "missing", CreatedBy: "editor-1"}, wantCode: ErrCodeShareLinkInvalidPage},
		{name: "empty page", in: CreateShareLinkInput{PageID: "", CreatedBy: "editor-1"}, wantCode: ErrCodeShareLinkInvalidPage},
		{name: "tree root", in: CreateShareLinkInput{PageID: "root", IncludeDescendants: true, CreatedBy: "editor-1"}, wantCode: ErrCodeShareLinkInvalidPage},
		{name: "expiry in the past", in: CreateShareLinkInput{PageID: "page-1", ExpiresAt: &past, CreatedBy: "editor-1"}, wantCode: ErrCodeShareLinkInvalidExpiry},
		{name: "expiry now", in: CreateShareLinkInput{PageID: "page-1", ExpiresAt: &now, CreatedBy: "editor-1"}, wantCode: ErrCodeShareLinkInvalidExpiry},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			_, token, err := svc.Create(context.Background(), tc.in)
			if got := errorCode(err); got != tc.wantCode {
				t.Fatalf("error code = %q (err %v), want %q", got, err, tc.wantCode)
			}
			if token != "" {
				t.Error("no token may be returned on error")
			}
			if ids := storedLinkIDs(t, svc.store); len(ids) != 0 {
				t.Errorf("no link may be stored on error, got %v", ids)
			}
		})
	}
}

func TestShareLinkService_Create_RequiresCreator(t *testing.T) {
	svc := newTestService(t)
	if _, _, err := svc.Create(context.Background(), CreateShareLinkInput{PageID: "page-1"}); err == nil {
		t.Fatal("expected an error for a link without a creator")
	}
}

func TestShareLinkService_Resolve_ReturnsGrant(t *testing.T) {
	svc := newTestService(t)
	link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", IncludeDescendants: true, CreatedBy: "editor-1"})

	grant, err := svc.Resolve(context.Background(), token)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := Grant{ShareID: link.ID, PageID: "page-1", IncludeDescendants: true}
	if *grant != want {
		t.Errorf("grant = %+v, want %+v", *grant, want)
	}
}

// Unknown, malformed, expired and revoked tokens must be indistinguishable to
// the caller, so a share-link recipient can't learn which links exist.
func TestShareLinkService_Resolve_RejectsUniformly(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	expires := testNow.Add(time.Hour)
	_, expiring := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})
	revokedLink, revoked := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: revokedLink.ID, RevokedBy: "editor-1"}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	_, valid := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-2", CreatedBy: "editor-1"})

	tests := []struct {
		name  string
		token string
		at    time.Time
	}{
		{name: "empty", token: "", at: testNow},
		{name: "malformed", token: "not-a-token", at: testNow},
		{name: "right prefix, wrong length", token: tokenPrefix + "abc", at: testNow},
		{name: "well-formed but unknown", token: tokenPrefix + strings.Repeat("A", tokenLength-len(tokenPrefix)), at: testNow},
		{name: "valid token with trailing space", token: valid + " ", at: testNow},
		{name: "valid token with leading newline", token: "\n" + valid, at: testNow},
		{name: "valid token with upper-cased prefix", token: strings.ToUpper(tokenPrefix) + valid[len(tokenPrefix):], at: testNow},
		{name: "valid token with base64 padding", token: valid + "=", at: testNow},
		{name: "valid token without prefix", token: valid[len(tokenPrefix):], at: testNow},
		{name: "valid token with standard base64 chars", token: tokenPrefix + strings.Repeat("+", tokenLength-len(tokenPrefix)), at: testNow},
		{name: "valid token with slash", token: tokenPrefix + strings.Repeat("/", tokenLength-len(tokenPrefix)), at: testNow},
		{name: "unicode of the right byte length", token: tokenPrefix + strings.Repeat("é", (tokenLength-len(tokenPrefix))/2) + "A", at: testNow},
		{name: "NUL byte inside", token: valid[:10] + "\x00" + valid[11:], at: testNow},
		{name: "very long", token: tokenPrefix + strings.Repeat("A", 1<<20), at: testNow},
		{name: "revoked", token: revoked, at: testNow},
		{name: "expired exactly at expiry", token: expiring, at: expires},
		{name: "expired after expiry", token: expiring, at: expires.Add(time.Second)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc.now = func() time.Time { return tc.at }
			grant, err := svc.Resolve(ctx, tc.token)
			if !errors.Is(err, ErrShareLinkNotFound) {
				t.Fatalf("err = %v, want ErrShareLinkNotFound", err)
			}
			if errorCode(err) != ErrCodeShareLinkNotFound {
				t.Errorf("error code = %q, want %q", errorCode(err), ErrCodeShareLinkNotFound)
			}
			if grant != nil {
				t.Errorf("grant = %+v, want nil", grant)
			}
		})
	}

	svc.now = func() time.Time { return expires.Add(-time.Second) }
	if _, err := svc.Resolve(ctx, expiring); err != nil {
		t.Fatalf("one second before expiry the link must still resolve: %v", err)
	}
}

// Create never stores a link to the tree root or to no page, but a restored
// share_links.db could contain one. Resolve must not turn it into a grant
// that would expose the whole wiki.
func TestShareLinkService_Resolve_RejectsStoredRootOrEmptyPage(t *testing.T) {
	for _, pageID := range []string{"root", ""} {
		t.Run("page "+pageID, func(t *testing.T) {
			svc := newTestService(t)
			token, err := newToken()
			if err != nil {
				t.Fatalf("newToken: %v", err)
			}
			row := testLink("restored", pageID, hashToken(token))
			row.IncludeDescendants = true
			if err := svc.store.Insert(context.Background(), row); err != nil {
				t.Fatalf("Insert: %v", err)
			}

			if _, err := svc.Resolve(context.Background(), token); !errors.Is(err, ErrShareLinkNotFound) {
				t.Fatalf("err = %v, want ErrShareLinkNotFound", err)
			}
		})
	}
}

func TestShareLinkService_Revoke_UnknownIsNotFound(t *testing.T) {
	svc := newTestService(t)
	if err := svc.Revoke(context.Background(), RevokeShareLinkInput{ID: "missing", RevokedBy: "editor-1"}); errorCode(err) != ErrCodeShareLinkNotFound {
		t.Fatalf("err = %v, want %s", err, ErrCodeShareLinkNotFound)
	}
}

// While a restore swaps the store, every read answers store_unavailable; for
// Resolve that matters most: a restore in progress is not a missing link.
func TestShareLinkService_SuspendedStore_AnswersStoreUnavailable(t *testing.T) {
	tests := []struct {
		name string
		call func(ctx context.Context, svc *ShareLinkService, link *ShareLink, token string) error
	}{
		{name: "resolve", call: func(ctx context.Context, svc *ShareLinkService, _ *ShareLink, token string) error {
			_, err := svc.Resolve(ctx, token)
			return err
		}},
		{name: "list a page's links", call: func(ctx context.Context, svc *ShareLinkService, link *ShareLink, _ string) error {
			_, err := svc.ListByPage(ctx, link.PageID)
			return err
		}},
		{name: "list all links", call: func(ctx context.Context, svc *ShareLinkService, _ *ShareLink, _ string) error {
			_, err := svc.ListAll(ctx)
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
			if err := svc.PauseForSwap(); err != nil {
				t.Fatalf("PauseForSwap: %v", err)
			}

			if err := tc.call(context.Background(), svc, link, token); errorCode(err) != ErrCodeShareLinkStoreUnavailable {
				t.Fatalf("err = %v, want %s", err, ErrCodeShareLinkStoreUnavailable)
			}
		})
	}
}

func TestShareLinkService_Create_ConcurrentCreatesAllPersist(t *testing.T) {
	svc := newTestService(t)
	const n = 20
	var wg sync.WaitGroup
	tokens := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, tokens[i], errs[i] = svc.Create(context.Background(), CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		if _, err := svc.Resolve(context.Background(), tokens[i]); err != nil {
			t.Fatalf("Resolve %d: %v", i, err)
		}
	}
	if ids := storedLinkIDs(t, svc.store); len(ids) != n {
		t.Fatalf("stored %d links, want %d", len(ids), n)
	}
}

// A non-UTC ExpiresAt must be compared as an instant, and survive SQLite.
func TestShareLinkService_Expiry_NonUTCZoneRoundTripsAsSameInstant(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	zone := time.FixedZone("UTC+14", 14*3600)
	// Local clock reads 02:00 next day, but the instant is testNow + 1h.
	expires := testNow.Add(time.Hour).In(zone)
	link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})

	stored, err := svc.store.FindByTokenHash(ctx, hashToken(token))
	if err != nil {
		t.Fatalf("FindByTokenHash: %v", err)
	}
	if stored.ExpiresAt == nil || !stored.ExpiresAt.Equal(expires) {
		t.Errorf("ExpiresAt = %v, want instant %v", stored.ExpiresAt, expires)
	}
	if !stored.CreatedAt.Equal(link.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", stored.CreatedAt, link.CreatedAt)
	}

	svc.now = func() time.Time { return testNow.Add(time.Hour - time.Nanosecond) }
	if _, err := svc.Resolve(ctx, token); err != nil {
		t.Errorf("just before the instant the link must resolve: %v", err)
	}
	svc.now = func() time.Time { return testNow.Add(time.Hour).In(time.FixedZone("UTC-12", -12*3600)) }
	if _, err := svc.Resolve(ctx, token); !errors.Is(err, ErrShareLinkNotFound) {
		t.Errorf("at the instant (other zone) err = %v, want not found", err)
	}

	// A past instant expressed in a far-ahead zone is still in the past.
	past := testNow.Add(-time.Minute).In(zone)
	if _, _, err := svc.Create(ctx, CreateShareLinkInput{PageID: "page-1", ExpiresAt: &past, CreatedBy: "editor-1"}); errorCode(err) != ErrCodeShareLinkInvalidExpiry {
		t.Errorf("past instant in non-UTC zone: err = %v", err)
	}
}

// Revoking twice, resolving after revoke, and the lifecycle after Close and
// PauseForSwap must be safe and uniform.
func TestShareLinkService_Lifecycle_RevokeTwiceAndClosedStore(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})

	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: link.ID, RevokedBy: "editor-1"}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: link.ID, RevokedBy: "editor-1"}); errorCode(err) != ErrCodeShareLinkNotFound {
		t.Errorf("second Revoke err = %v, want not found", err)
	}
	if _, err := svc.Resolve(ctx, token); !errors.Is(err, ErrShareLinkNotFound) {
		t.Errorf("Resolve after Revoke err = %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := svc.PauseForSwap(); err != nil {
			t.Fatalf("PauseForSwap #%d: %v", i+1, err)
		}
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close after PauseForSwap: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, _, err := svc.Create(ctx, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"}); errorCode(err) != ErrCodeShareLinkStoreUnavailable {
		t.Errorf("Create on closed store err = %v", err)
	}
	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: "x", RevokedBy: "editor-1"}); errorCode(err) != ErrCodeShareLinkStoreUnavailable {
		t.Errorf("Revoke on closed store err = %v", err)
	}
}

// Neither log lines nor error messages may ever contain the token.
func TestShareLinkService_NeverLogsOrReportsTheToken(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc, _ := newSwitchableTestService(t, log)
	ctx := context.Background()

	link, token := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	_, _ = svc.Resolve(ctx, token)
	var msgs []string
	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: link.ID, RevokedBy: "editor-1"}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	_, err := svc.Resolve(ctx, token)
	msgs = append(msgs, err.Error())
	_ = svc.PauseForSwap()
	_, err = svc.Resolve(ctx, token)
	msgs = append(msgs, err.Error())

	secret := token[len(tokenPrefix):]
	if strings.Contains(buf.String(), secret) || strings.Contains(buf.String(), hashToken(token)) {
		t.Errorf("log output leaks the token or its hash: %s", buf.String())
	}
	if !strings.Contains(buf.String(), link.ID) || !strings.Contains(buf.String(), "createdBy=editor-1") {
		t.Errorf("expected shareID and createdBy in log: %s", buf.String())
	}
	for _, m := range msgs {
		if strings.Contains(m, secret) {
			t.Errorf("error message leaks the token: %q", m)
		}
	}
}

func TestShareLink_Expired_TrueAtAndAfterTheExpiry(t *testing.T) {
	expires := testNow
	tests := []struct {
		name      string
		expiresAt *time.Time
		now       time.Time
		want      bool
	}{
		{name: "never expires", expiresAt: nil, now: testNow.AddDate(100, 0, 0), want: false},
		{name: "before the expiry", expiresAt: &expires, now: testNow.Add(-time.Nanosecond), want: false},
		{name: "exactly at the expiry", expiresAt: &expires, now: testNow, want: true},
		{name: "after the expiry", expiresAt: &expires, now: testNow.Add(time.Second), want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			link := &ShareLink{ExpiresAt: tc.expiresAt}
			if got := link.Expired(tc.now); got != tc.want {
				t.Errorf("Expired(%v) = %v, want %v", tc.now, got, tc.want)
			}
		})
	}
}

func TestShareLinkService_List_ReturnsLinksNewestFirst(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	first, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	svc.now = func() time.Time { return testNow.Add(time.Minute) }
	second, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", IncludeDescendants: true, CreatedBy: "editor-2"})
	svc.now = func() time.Time { return testNow.Add(2 * time.Minute) }
	other, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-2", CreatedBy: "editor-1"})

	tests := []struct {
		name    string
		list    func() ([]*ShareLink, error)
		wantIDs []string
	}{
		{name: "a page's links", list: func() ([]*ShareLink, error) { return svc.ListByPage(ctx, "page-1") }, wantIDs: []string{second.ID, first.ID}},
		{name: "another page", list: func() ([]*ShareLink, error) { return svc.ListByPage(ctx, "page-2") }, wantIDs: []string{other.ID}},
		{name: "all links", list: func() ([]*ShareLink, error) { return linksOf(svc.ListAll(ctx)) }, wantIDs: []string{other.ID, second.ID, first.ID}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			links, err := tc.list()
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			var ids []string
			for _, l := range links {
				ids = append(ids, l.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tc.wantIDs, ",") {
				t.Fatalf("ids = %v, want %v", ids, tc.wantIDs)
			}
		})
	}

	links, err := svc.ListByPage(ctx, "page-1")
	if err != nil {
		t.Fatalf("ListByPage: %v", err)
	}
	if got := links[0]; got.ID != second.ID || !got.IncludeDescendants || got.CreatedBy != "editor-2" {
		t.Errorf("listed link = %+v, want the second link's fields", got)
	}
}

func TestShareLinkService_Revoke_LogsWhoRevoked(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	svc, _ := newSwitchableTestService(t, log)
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})

	if err := svc.Revoke(context.Background(), RevokeShareLinkInput{ID: link.ID, RevokedBy: "admin-1"}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if !strings.Contains(buf.String(), "share link revoked") || !strings.Contains(buf.String(), "shareID="+link.ID) ||
		!strings.Contains(buf.String(), "revokedBy=admin-1") {
		t.Errorf("expected the link and the revoker in the log: %s", buf.String())
	}
}

// Switched off, a valid token resolves exactly like an unknown one, without
// asking the store (a restore in progress would otherwise tell the two apart);
// switched back on, the link works again.
func TestShareLinkService_Resolve_SwitchedOffAnswersLikeAnUnknownToken(t *testing.T) {
	svc, sw := newSwitchableTestService(t, nil)
	ctx := context.Background()
	_, valid := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	_, unknownErr := svc.Resolve(ctx, tokenPrefix+strings.Repeat("A", tokenLength-len(tokenPrefix)))
	want, _ := sharederrors.AsLocalizedError(unknownErr)
	assertLikeUnknown := func(t *testing.T) {
		t.Helper()
		grant, err := svc.Resolve(ctx, valid)
		if grant != nil || !errors.Is(err, ErrShareLinkNotFound) {
			t.Fatalf("Resolve = %+v, %v; want ErrShareLinkNotFound", grant, err)
		}
		got, _ := sharederrors.AsLocalizedError(err)
		if got == nil || want == nil || got.Code != want.Code || got.Message != want.Message || got.Template != want.Template {
			t.Errorf("error = %+v, want the unknown token's %+v", got, want)
		}
	}

	sw.off = true
	assertLikeUnknown(t)

	sw.off = false
	if _, err := svc.Resolve(ctx, valid); err != nil {
		t.Fatalf("Resolve after switching back on: %v", err)
	}

	sw.off = true
	if err := svc.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	assertLikeUnknown(t) // not share_link_store_unavailable: the store is never asked
}

// Switched off, no link can be created; the links that exist stay listed and
// revocable.
func TestShareLinkService_SwitchedOff_RefusesCreateKeepsListAndRevoke(t *testing.T) {
	svc, sw := newSwitchableTestService(t, nil)
	ctx := context.Background()
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	sw.off = true

	created, token, err := svc.Create(ctx, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	if errorCode(err) != ErrCodeShareLinkDisabled || created != nil || token != "" {
		t.Fatalf("Create = %v, %q, %v; want %s", created, token, err, ErrCodeShareLinkDisabled)
	}
	for name, list := range map[string]func() ([]*ShareLink, error){
		"a page's links": func() ([]*ShareLink, error) { return svc.ListByPage(ctx, "page-1") },
		"all links":      func() ([]*ShareLink, error) { return linksOf(svc.ListAll(ctx)) },
	} {
		if links, err := list(); err != nil || len(links) != 1 || links[0].ID != link.ID {
			t.Errorf("%s = %v, %v; want only %s", name, links, err, link.ID)
		}
	}
	if err := svc.Revoke(ctx, RevokeShareLinkInput{ID: link.ID, RevokedBy: "admin-1"}); err != nil {
		t.Fatalf("Revoke while switched off: %v", err)
	}
	if ids := storedLinkIDs(t, svc.store); len(ids) != 0 {
		t.Errorf("stored links = %v, want none", ids)
	}
}

// A view recorded through the service shows in the admin list once flushed.
func TestShareLinkService_RecordView_ShowsInTheAdminListAfterAFlush(t *testing.T) {
	svc := newTestService(t)
	opened, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	never, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-2", CreatedBy: "editor-1"})

	svc.RecordView(opened.ID)
	svc.RecordView(opened.ID)
	svc.views.flush()

	links, err := svc.ListAll(context.Background())
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	for _, l := range links {
		switch l.ID {
		case opened.ID:
			if l.Views != 2 || l.LastAccessedAt == nil || !l.LastAccessedAt.Equal(testNow) {
				t.Errorf("opened link = %d views, last access %v; want 2, %v", l.Views, l.LastAccessedAt, testNow)
			}
		case never.ID:
			if l.Views != 0 || l.LastAccessedAt != nil {
				t.Errorf("unopened link = %d views, last access %v; want 0, nil", l.Views, l.LastAccessedAt)
			}
		}
	}
}

// Revoking a link forgets its views that are not stored yet.
func TestShareLinkService_Revoke_DropsPendingViews(t *testing.T) {
	svc := newTestService(t)
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	svc.RecordView(link.ID)

	if err := svc.Revoke(context.Background(), RevokeShareLinkInput{ID: link.ID, RevokedBy: "editor-1"}); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if n := len(svc.views.pending); n != 0 {
		t.Errorf("pending views after Revoke = %d links, want none", n)
	}
}

// Around a restore the recorder pauses with the store: views counted for the
// old file are dropped, and after Replace views are stored again.
func TestShareLinkService_PauseForSwapAndReplace_DropPendingViewsThenStoreAgain(t *testing.T) {
	svc := newTestService(t)
	dir := t.TempDir()
	if err := svc.store.Replace(dir); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	svc.RecordView(link.ID)

	if err := svc.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	svc.views.flush() // skipped: the store is closed
	if err := svc.Replace(dir); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	svc.RecordView(link.ID)
	svc.views.flush()

	links, err := svc.ListAll(context.Background())
	if err != nil || len(links) != 1 || links[0].Views != 1 {
		t.Fatalf("ListAll = %+v, %v; want the one view recorded after Replace", links, err)
	}
}

// revokingViewStore revokes a link through svc inside the first flush, as if
// an admin revoked it while the flush ran, and fails that flush; later
// flushes reach the real store.
type revokingViewStore struct {
	store   *ShareLinkStore
	svc     *ShareLinkService
	revoke  string
	flushes int
}

func (s *revokingViewStore) FlushViews(ctx context.Context, views map[string]LinkViews) error {
	s.flushes++
	if s.flushes == 1 {
		if err := s.svc.Revoke(ctx, RevokeShareLinkInput{ID: s.revoke, RevokedBy: "admin"}); err != nil {
			return err
		}
		return errors.New("database is locked")
	}
	return s.store.FlushViews(ctx, views)
}

// A link revoked while a flush of its views fails gets those views back for
// the next try (the flush had taken them before the revoke dropped them),
// and that next flush must still write nothing for it.
func TestShareLinkService_RevokeDuringAFailedFlush_LeavesNoStatistics(t *testing.T) {
	store := newTestStore(t)
	wrapper := &revokingViewStore{store: store}
	views := newViewRecorder(wrapper, nil, func() {}, func() time.Time { return testNow }, nil)
	svc := NewShareLinkService(store, fakePages{"page-1": true}, &testSwitch{}, views, nil)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(svc.Close, t) })
	wrapper.svc = svc
	revoked, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	kept, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	wrapper.revoke = revoked.ID
	svc.RecordView(revoked.ID)
	svc.RecordView(kept.ID)

	views.flush() // revokes, then fails: both links' views go back to pending
	views.flush()

	if got := dailyViewRows(t, store); len(got) != 1 || got[kept.ID+"/2026-10-22"] != 1 {
		t.Errorf("daily rows = %v, want only the kept link's view", got)
	}
	if n := statsRows(t, store); n != 1 {
		t.Errorf("share_link_stats rows = %d, want only the kept link's", n)
	}
}

// Views stored by Close add up with the views of the next run on the same
// data directory; the last access is the later run's.
func TestShareLinkService_Close_ViewsAddUpAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	runs := []struct {
		at    time.Time
		views int
	}{
		{at: testNow, views: 2},
		{at: testNow.Add(36 * time.Hour), views: 3},
	}
	var linkID string
	for i, run := range runs {
		store, err := NewShareLinkStore(dir, nil)
		if err != nil {
			t.Fatalf("run %d: NewShareLinkStore: %v", i, err)
		}
		at := run.at
		svc := NewShareLinkService(store, fakePages{"page-1": true}, &testSwitch{}, newViewRecorder(store, nil, func() {}, func() time.Time { return at }, nil), nil)
		if linkID == "" {
			link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
			linkID = link.ID
		}
		for v := 0; v < run.views; v++ {
			svc.RecordView(linkID)
		}
		if err := svc.Close(); err != nil {
			t.Fatalf("run %d: Close: %v", i, err)
		}
	}

	store, err := NewShareLinkStore(dir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(store.Close, t) })
	l := listedByID(t, store)[linkID]
	if want := runs[1].at; l.Views != 5 || l.LastAccessedAt == nil || !l.LastAccessedAt.Equal(want) {
		t.Errorf("after two runs = %d views, last access %v; want 5, %v", l.Views, l.LastAccessedAt, want)
	}
	if got := dailyViewRows(t, store); len(got) != 2 || got[linkID+"/2026-10-22"] != 2 || got[linkID+"/2026-10-24"] != 3 {
		t.Errorf("daily rows = %v, want 2 on 2026-10-22 and 3 on 2026-10-24", got)
	}
}

// A shutdown during a restore (PauseForSwap, no Replace) closes without
// hanging or failing, and closing again is a no-op.
func TestShareLinkService_CloseDuringARestore_ReturnsAndIsIdempotent(t *testing.T) {
	svc := newTestService(t)
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	if err := svc.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	svc.RecordView(link.ID)

	doneWithin(t, "Close during a restore", func() {
		if err := svc.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if err := svc.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
	})
	svc.RecordView(link.ID) // after Close: ignored, no panic
}

// Views of one link recorded concurrently with flushes and the revoke of
// another link are all stored once; the revoked link leaves no statistics,
// whichever flush its views were in. Meaningful under -race; run with -count.
func TestShareLinkService_ConcurrentViewsFlushesAndRevoke_KeepCountsExact(t *testing.T) {
	svc := newTestService(t)
	kept, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	revoked, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	const workers, perWorker = 4, 100

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				svc.RecordView(kept.ID)
				svc.RecordView(revoked.ID)
			}
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			svc.views.flush()
		}
	}()
	go func() {
		defer wg.Done()
		if err := svc.Revoke(context.Background(), RevokeShareLinkInput{ID: revoked.ID, RevokedBy: "admin"}); err != nil {
			t.Errorf("Revoke: %v", err)
		}
	}()
	wg.Wait()
	svc.views.flush()

	if got := dailyViewRows(t, svc.store); len(got) != 1 || got[kept.ID+"/2026-10-22"] != workers*perWorker {
		t.Errorf("daily rows = %v, want %d views of the kept link only", got, workers*perWorker)
	}
	if n := statsRows(t, svc.store); n != 1 {
		t.Errorf("share_link_stats rows = %d, want only the kept link's", n)
	}
}

// Views counted before an admin switches share links off are still stored:
// they were real reads, and the admin list stays available while off.
func TestShareLinkService_SwitchedOffWithViewsPending_StoresThem(t *testing.T) {
	svc, sw := newSwitchableTestService(t, nil)
	link, _ := mustCreate(t, svc, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	svc.RecordView(link.ID)

	sw.off = true
	svc.views.flush()

	links, err := svc.ListAll(context.Background())
	if err != nil || len(links) != 1 || links[0].Views != 1 {
		t.Fatalf("ListAll while off = %+v, %v; want the link with its view", links, err)
	}
}

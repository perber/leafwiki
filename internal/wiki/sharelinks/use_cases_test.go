package sharelinks

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/settings"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/test_utils"
)

// fakePages knows a fixed set of page IDs; "root" is the tree root, which the
// real TreeService also returns from FindPageByID.
type fakePages map[string]bool

func (p fakePages) FindPageByID(id string) (*tree.PageNode, error) {
	if id == "root" || p[id] {
		return &tree.PageNode{ID: id}, nil
	}
	return nil, tree.ErrPageNotFound
}

// fakeRoutes resolves the routes it holds; a missing ID is a deleted page,
// and failing makes every lookup fail with that error.
type fakeRoutes struct {
	entries map[string]tree.RouteEntry
	failing error
}

func (r *fakeRoutes) RouteByID(id string) (tree.RouteEntry, error) {
	if r.failing != nil {
		return tree.RouteEntry{}, r.failing
	}
	entry, ok := r.entries[id]
	if !ok {
		return tree.RouteEntry{}, tree.ErrPageNotFound
	}
	return entry, nil
}

// countingCreator passes creates on to a real share link service and counts
// the links it stored.
type countingCreator struct {
	links  *sharing.ShareLinkService
	stored int
}

func (c *countingCreator) Create(ctx context.Context, in sharing.CreateShareLinkInput) (*sharing.ShareLink, string, error) {
	link, token, err := c.links.Create(ctx, in)
	if err == nil {
		c.stored++
	}
	return link, token, err
}

// testDeps are the use cases over a real share link store, with pages
// "page-1" and "page-2".
type testDeps struct {
	links  *countingCreator
	create *CreateShareLinkUseCase
	list   *ListPageShareLinksUseCase
	revoke *RevokeShareLinkUseCase
	routes *fakeRoutes
	all    *ListShareLinksUseCase
}

func newTestDeps(t *testing.T) *testDeps {
	t.Helper()
	store, err := sharing.NewShareLinkStore(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	svc := sharing.NewShareLinkService(store, fakePages{"page-1": true, "page-2": true}, settings.NewFixedToggle(true), sharing.NewViewRecorder(store, time.Hour, nil), nil)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(svc.Close, t) })
	links := &countingCreator{links: svc}
	routes := &fakeRoutes{entries: map[string]tree.RouteEntry{
		"page-1": {ID: "page-1", Title: "Page 1", RoutePath: "docs/page-1"},
		"page-2": {ID: "page-2", Title: "Page 2", RoutePath: "page-2"},
	}}
	return &testDeps{
		links:  links,
		create: NewCreateShareLinkUseCase(links),
		list:   NewListPageShareLinksUseCase(svc),
		revoke: NewRevokeShareLinkUseCase(svc),
		routes: routes,
		all:    NewListShareLinksUseCase(svc, routes),
	}
}

func (d *testDeps) mustCreate(t *testing.T, in CreateShareLinkInput) *CreateShareLinkOutput {
	t.Helper()
	out, err := d.create.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return out
}

func errorCode(err error) string {
	if loc, ok := sharederrors.AsLocalizedError(err); ok {
		return loc.Code
	}
	return ""
}

// A link with subpages is only created with an explicit confirmation; the
// confirmation alone changes nothing (AC-L2).
func TestCreateShareLinkUseCase_SubtreeFlags_NeedConfirmation(t *testing.T) {
	tests := []struct {
		name            string
		includeChildren bool
		confirmSubtree  bool
		wantCode        string
		wantSubtree     bool
	}{
		{name: "single page", includeChildren: false, confirmSubtree: false},
		{name: "single page with a needless confirmation", includeChildren: false, confirmSubtree: true},
		{name: "subtree with confirmation", includeChildren: true, confirmSubtree: true, wantSubtree: true},
		{name: "subtree without confirmation", includeChildren: true, confirmSubtree: false, wantCode: ErrCodeShareLinkMissingSubtreeConfirmation},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDeps(t)
			out, err := d.create.Execute(context.Background(), CreateShareLinkInput{
				PageID: "page-1", IncludeChildren: tc.includeChildren, ConfirmSubtree: tc.confirmSubtree, CreatedBy: "editor-1",
			})
			if got := errorCode(err); got != tc.wantCode {
				t.Fatalf("error code = %q (err %v), want %q", got, err, tc.wantCode)
			}
			if tc.wantCode != "" {
				if out != nil {
					t.Errorf("output = %+v, want none on error", out)
				}
				if d.links.stored != 0 {
					t.Errorf("stored links = %d, want none", d.links.stored)
				}
				return
			}
			if out.Token == "" || out.Link.Link.IncludeDescendants != tc.wantSubtree || out.Link.Status != StatusActive {
				t.Errorf("output = %+v (link %+v), want an active link with a token, subtree %v", out, out.Link.Link, tc.wantSubtree)
			}
			if d.links.stored != 1 {
				t.Errorf("stored links = %d, want 1", d.links.stored)
			}
		})
	}
}

func TestCreateShareLinkUseCase_InvalidInput_IsRejected(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	tests := []struct {
		name     string
		in       CreateShareLinkInput
		wantCode string
	}{
		{name: "unknown page", in: CreateShareLinkInput{PageID: "missing", CreatedBy: "editor-1"}, wantCode: sharing.ErrCodeShareLinkInvalidPage},
		{name: "tree root", in: CreateShareLinkInput{PageID: "root", IncludeChildren: true, ConfirmSubtree: true, CreatedBy: "editor-1"}, wantCode: sharing.ErrCodeShareLinkInvalidPage},
		{name: "expiry in the past", in: CreateShareLinkInput{PageID: "page-1", ExpiresAt: &past, CreatedBy: "editor-1"}, wantCode: sharing.ErrCodeShareLinkInvalidExpiry},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDeps(t)
			if _, err := d.create.Execute(context.Background(), tc.in); errorCode(err) != tc.wantCode {
				t.Fatalf("err = %v, want %s", err, tc.wantCode)
			}
			if d.links.stored != 0 {
				t.Errorf("stored links = %d, want none", d.links.stored)
			}
		})
	}
}

func TestCreateShareLinkUseCase_Expiry_IsKept(t *testing.T) {
	d := newTestDeps(t)
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

	out, err := d.create.Execute(context.Background(), CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out.Link.Link.ExpiresAt == nil || !out.Link.Link.ExpiresAt.Equal(expires) || out.Link.Link.CreatedBy != "editor-1" {
		t.Errorf("link = %+v, want expiry %v by editor-1", out.Link.Link, expires)
	}
}

// The status comes from (*sharing.ShareLink).Expired at the use case's clock.
// The service only accepts a future expiry, so "expired" needs a clock that
// has moved past it.
func TestCreateShareLinkUseCase_Status_FollowsTheClock(t *testing.T) {
	expires := time.Now().Add(time.Hour)
	tests := []struct {
		name string
		now  time.Time
		want ShareLinkStatus
	}{
		{name: "before the expiry", now: expires.Add(-time.Second), want: StatusActive},
		{name: "at the expiry", now: expires, want: StatusExpired},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDeps(t)
			d.create.now = func() time.Time { return tc.now }
			out, err := d.create.Execute(context.Background(), CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if out.Link.Status != tc.want {
				t.Errorf("status = %q, want %q", out.Link.Status, tc.want)
			}
		})
	}
}

func TestListPageShareLinksUseCase_Status_FollowsTheClock(t *testing.T) {
	d := newTestDeps(t)
	expires := time.Now().Add(time.Hour)
	expiring := d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})
	permanent := d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	d.mustCreate(t, CreateShareLinkInput{PageID: "page-2", CreatedBy: "editor-1"})

	tests := []struct {
		name string
		now  time.Time
		want map[string]ShareLinkStatus
	}{
		{name: "before the expiry", now: expires.Add(-time.Second), want: map[string]ShareLinkStatus{
			expiring.Link.Link.ID: StatusActive, permanent.Link.Link.ID: StatusActive,
		}},
		{name: "at the expiry", now: expires, want: map[string]ShareLinkStatus{
			expiring.Link.Link.ID: StatusExpired, permanent.Link.Link.ID: StatusActive,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d.list.now = func() time.Time { return tc.now }
			out, err := d.list.Execute(context.Background(), ListPageShareLinksInput{PageID: "page-1"})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			// The order is the store's (newest first), tested there.
			if len(out.Links) != len(tc.want) {
				t.Fatalf("links = %+v, want the %d links of page-1", out.Links, len(tc.want))
			}
			for _, entry := range out.Links {
				if want, ok := tc.want[entry.Link.ID]; !ok || entry.Status != want {
					t.Errorf("status of %s = %q, want %q (listed: %v)", entry.Link.ID, entry.Status, want, ok)
				}
			}
		})
	}
}

func TestListPageShareLinksUseCase_PageWithoutLinks_IsEmptyNotNil(t *testing.T) {
	d := newTestDeps(t)

	out, err := d.list.Execute(context.Background(), ListPageShareLinksInput{PageID: "page-2"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out.Links == nil || len(out.Links) != 0 {
		t.Errorf("links = %#v, want an empty, non-nil list", out.Links)
	}
}

func TestRevokeShareLinkUseCase_KnownLink_StopsItsToken(t *testing.T) {
	d := newTestDeps(t)
	created := d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})

	if err := d.revoke.Execute(context.Background(), RevokeShareLinkInput{ID: created.Link.Link.ID, RevokedBy: "editor-2"}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	out, err := d.list.Execute(context.Background(), ListPageShareLinksInput{PageID: "page-1"})
	if err != nil || len(out.Links) != 0 {
		t.Errorf("links after revoke = %+v (err %v), want none", out, err)
	}
	if _, err := d.links.links.Resolve(context.Background(), created.Token); !errors.Is(err, sharing.ErrShareLinkNotFound) {
		t.Errorf("Resolve after revoke err = %v, want not found", err)
	}
}

func TestRevokeShareLinkUseCase_UnknownLink_IsNotFound(t *testing.T) {
	d := newTestDeps(t)

	err := d.revoke.Execute(context.Background(), RevokeShareLinkInput{ID: "missing", RevokedBy: "editor-1"})
	if errorCode(err) != sharing.ErrCodeShareLinkNotFound {
		t.Fatalf("err = %v, want %s", err, sharing.ErrCodeShareLinkNotFound)
	}
}

// Every link is listed with its page; a link whose page is gone is dangling,
// which wins over expired, and carries no page.
func TestListShareLinksUseCase_Status_FollowsTheClockAndThePage(t *testing.T) {
	d := newTestDeps(t)
	expires := time.Now().Add(time.Hour)
	expiring := d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", ExpiresAt: &expires, CreatedBy: "editor-1"})
	permanent := d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	danglingExpiring := d.mustCreate(t, CreateShareLinkInput{PageID: "page-2", ExpiresAt: &expires, CreatedBy: "editor-1"})
	dangling := d.mustCreate(t, CreateShareLinkInput{PageID: "page-2", CreatedBy: "editor-1"})
	delete(d.routes.entries, "page-2")

	tests := []struct {
		name string
		now  time.Time
		want map[string]ShareLinkStatus
	}{
		{name: "before the expiry", now: expires.Add(-time.Second), want: map[string]ShareLinkStatus{
			expiring.Link.Link.ID: StatusActive, permanent.Link.Link.ID: StatusActive,
			danglingExpiring.Link.Link.ID: StatusDangling, dangling.Link.Link.ID: StatusDangling,
		}},
		{name: "at the expiry", now: expires, want: map[string]ShareLinkStatus{
			expiring.Link.Link.ID: StatusExpired, permanent.Link.Link.ID: StatusActive,
			danglingExpiring.Link.Link.ID: StatusDangling, dangling.Link.Link.ID: StatusDangling,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d.all.now = func() time.Time { return tc.now }
			out, err := d.all.Execute(context.Background(), ListShareLinksInput{})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if len(out.Links) != len(tc.want) {
				t.Fatalf("links = %+v, want all %d links", out.Links, len(tc.want))
			}
			for _, entry := range out.Links {
				if want, ok := tc.want[entry.Link.ID]; !ok || entry.Status != want {
					t.Errorf("status of %s = %q, want %q (listed: %v)", entry.Link.ID, entry.Status, want, ok)
				}
				switch {
				case entry.Status == StatusDangling && entry.Page != nil:
					t.Errorf("dangling link %s has page %+v, want none", entry.Link.ID, entry.Page)
				case entry.Status != StatusDangling && (entry.Page == nil || entry.Page.RoutePath != "docs/page-1" || entry.Page.Title != "Page 1"):
					t.Errorf("page of %s = %+v, want page-1's route", entry.Link.ID, entry.Page)
				}
			}
		})
	}
}

// listedLinks is an admin list as the service returns it.
type listedLinks []sharing.ListedShareLink

func (l listedLinks) ListAll(context.Context) ([]sharing.ListedShareLink, error) { return l, nil }

// Each link keeps its views and last access, whatever its status.
func TestListShareLinksUseCase_Statistics_AreCarriedOver(t *testing.T) {
	lastAccess := time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)
	links := listedLinks{
		{ShareLink: &sharing.ShareLink{ID: "opened", PageID: "page-1"}, Views: 42, LastAccessedAt: &lastAccess},
		{ShareLink: &sharing.ShareLink{ID: "never-opened", PageID: "page-1"}},
		{ShareLink: &sharing.ShareLink{ID: "dangling", PageID: "deleted-page"}, Views: 3, LastAccessedAt: &lastAccess},
	}
	routes := &fakeRoutes{entries: map[string]tree.RouteEntry{"page-1": {ID: "page-1", Title: "Page 1", RoutePath: "page-1"}}}

	out, err := NewListShareLinksUseCase(links, routes).Execute(context.Background(), ListShareLinksInput{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	tests := []struct {
		name      string
		views     int64
		wantLast  *time.Time
		wantState ShareLinkStatus
	}{
		{name: "opened", views: 42, wantLast: &lastAccess, wantState: StatusActive},
		{name: "never-opened", wantState: StatusActive},
		{name: "dangling", views: 3, wantLast: &lastAccess, wantState: StatusDangling},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := out.Links[i]
			if got.Link.ID != tc.name || got.Views != tc.views || got.Status != tc.wantState {
				t.Errorf("entry = %s, %d views, %s; want %s, %d, %s", got.Link.ID, got.Views, got.Status, tc.name, tc.views, tc.wantState)
			}
			if (got.LastAccessedAt == nil) != (tc.wantLast == nil) || (tc.wantLast != nil && !got.LastAccessedAt.Equal(*tc.wantLast)) {
				t.Errorf("last access = %v, want %v", got.LastAccessedAt, tc.wantLast)
			}
		})
	}
}

func TestListShareLinksUseCase_NoLinks_IsEmptyNotNil(t *testing.T) {
	d := newTestDeps(t)

	out, err := d.all.Execute(context.Background(), ListShareLinksInput{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out.Links == nil || len(out.Links) != 0 {
		t.Errorf("links = %#v, want an empty, non-nil list", out.Links)
	}
}

// Only a missing page makes a link dangling; any other tree failure (an
// unloaded tree) fails the list instead of mislabelling every link.
func TestListShareLinksUseCase_TreeFailure_Propagates(t *testing.T) {
	d := newTestDeps(t)
	d.mustCreate(t, CreateShareLinkInput{PageID: "page-1", CreatedBy: "editor-1"})
	d.routes.failing = tree.ErrTreeNotLoaded

	if out, err := d.all.Execute(context.Background(), ListShareLinksInput{}); !errors.Is(err, tree.ErrTreeNotLoaded) || out != nil {
		t.Fatalf("Execute = %+v, %v; want ErrTreeNotLoaded", out, err)
	}
}

// failingSwitch is a share links switch whose file can't be written.
type failingSwitch struct{ err error }

func (s failingSwitch) Set(bool) error   { return s.err }
func (s failingSwitch) Enabled() bool    { return false }
func (s failingSwitch) EnvManaged() bool { return false }

// An admin switches share links on and off; the answer is the new state, and
// the log names it and who changed it.
func TestSetShareLinksEnabledUseCase_RuntimeSwitch_ChangesAndLogs(t *testing.T) {
	sw, err := settings.NewToggle(t.TempDir(), "share-links.json")
	if err != nil {
		t.Fatalf("NewToggle: %v", err)
	}
	var logs bytes.Buffer
	uc := NewSetShareLinksEnabledUseCase(sw, slog.New(slog.NewTextHandler(&logs, nil)))
	tests := []struct {
		name    string
		enabled bool
	}{
		{name: "switch on", enabled: true},
		{name: "switch off", enabled: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			out, err := uc.Execute(context.Background(), SetShareLinksEnabledInput{Enabled: tc.enabled, ActorID: "admin-1"})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if out.Enabled != tc.enabled || sw.Enabled() != tc.enabled {
				t.Errorf("out.Enabled = %v, switch = %v, want %v", out.Enabled, sw.Enabled(), tc.enabled)
			}
			for _, want := range []string{"level=INFO", "enabled=" + strconv.FormatBool(tc.enabled), "actorID=admin-1"} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log lacks %q: %s", want, logs.String())
				}
			}
		})
	}
}

// A switch pinned by --enable-share-links can't be changed in either direction.
func TestSetShareLinksEnabledUseCase_PinnedSwitch_IsEnvManaged(t *testing.T) {
	tests := []struct {
		name   string
		pinned bool
		set    bool
	}{
		{name: "pinned on, switch off", pinned: true, set: false},
		{name: "pinned on, switch on", pinned: true, set: true},
		{name: "pinned off, switch on", pinned: false, set: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sw := settings.NewFixedToggle(tc.pinned)
			out, err := NewSetShareLinksEnabledUseCase(sw, nil).Execute(context.Background(), SetShareLinksEnabledInput{Enabled: tc.set, ActorID: "admin-1"})
			if errorCode(err) != sharing.ErrCodeShareLinkEnvManaged || out != nil {
				t.Fatalf("Execute = %v, %v; want %s", out, err, sharing.ErrCodeShareLinkEnvManaged)
			}
			if sw.Enabled() != tc.pinned {
				t.Errorf("switch = %v, want it pinned at %v", sw.Enabled(), tc.pinned)
			}
		})
	}
}

// A failed write is no domain error: it reaches the handler unlocalized, which
// logs it and answers the generic 500.
func TestSetShareLinksEnabledUseCase_WriteFailure_IsNotLocalized(t *testing.T) {
	cause := errors.New("write share-links.json: disk full")
	_, err := NewSetShareLinksEnabledUseCase(failingSwitch{err: cause}, nil).Execute(context.Background(), SetShareLinksEnabledInput{Enabled: true, ActorID: "admin-1"})
	if !errors.Is(err, cause) || errorCode(err) != "" {
		t.Fatalf("err = %v (code %q), want the unlocalized cause", err, errorCode(err))
	}
}

// The settings answer whether share links are on and whether
// --enable-share-links pins that, for a runtime and a pinned switch.
func TestGetShareLinksSettingsUseCase_ReportsTheSwitch(t *testing.T) {
	runtimeSwitch := func(t *testing.T, enabled bool) shareLinksSwitch {
		t.Helper()
		sw, err := settings.NewToggle(t.TempDir(), "share-links.json")
		if err != nil {
			t.Fatalf("NewToggle: %v", err)
		}
		if err := sw.Set(enabled); err != nil {
			t.Fatalf("Set: %v", err)
		}
		return sw
	}
	pinnedSwitch := func(_ *testing.T, enabled bool) shareLinksSwitch { return settings.NewFixedToggle(enabled) }
	tests := []struct {
		name           string
		newSwitch      func(t *testing.T, enabled bool) shareLinksSwitch
		enabled        bool
		wantEnvManaged bool
	}{
		{name: "runtime on", newSwitch: runtimeSwitch, enabled: true},
		{name: "runtime off", newSwitch: runtimeSwitch, enabled: false},
		{name: "pinned on", newSwitch: pinnedSwitch, enabled: true, wantEnvManaged: true},
		{name: "pinned off", newSwitch: pinnedSwitch, enabled: false, wantEnvManaged: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := NewGetShareLinksSettingsUseCase(tc.newSwitch(t, tc.enabled)).Execute(context.Background(), GetShareLinksSettingsInput{})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			want := GetShareLinksSettingsOutput{Enabled: tc.enabled, EnvManaged: tc.wantEnvManaged}
			if *out != want {
				t.Errorf("Execute = %+v, want %+v", *out, want)
			}
		})
	}
}

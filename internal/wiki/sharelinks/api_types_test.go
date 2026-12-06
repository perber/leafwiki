package sharelinks

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/sharing"
)

// fakeUsers resolves the labels it holds; a nil entry is a cached miss (a
// deleted user), and failing makes every lookup fail with that error.
type fakeUsers struct {
	labels  map[string]*coreauth.UserLabel
	failing error
	calls   int
}

func (f *fakeUsers) ResolveUserLabel(id string) (*coreauth.UserLabel, error) {
	f.calls++
	if f.failing != nil {
		return nil, f.failing
	}
	label, ok := f.labels[id]
	if !ok {
		return nil, coreauth.ErrUserNotFound
	}
	return label, nil
}

func TestCreatorOf_CreatorID_MapsToKindAndLabel(t *testing.T) {
	editor := &coreauth.UserLabel{ID: "editor-1", Username: "editor"}
	tests := []struct {
		name      string
		users     *fakeUsers
		id        string
		wantKind  CreatorKind
		wantLabel string // "" = no createdBy
	}{
		{name: "existing user", users: &fakeUsers{labels: map[string]*coreauth.UserLabel{"editor-1": editor}}, id: "editor-1", wantKind: CreatorUser, wantLabel: "editor"},
		{name: "public editor of --disable-auth", users: &fakeUsers{}, id: coreauth.PublicEditorID, wantKind: CreatorPublicEditor},
		{name: "deleted user, cached miss", users: &fakeUsers{labels: map[string]*coreauth.UserLabel{"gone": nil}}, id: "gone", wantKind: CreatorDeletedUser},
		{name: "deleted user, not found", users: &fakeUsers{}, id: "gone", wantKind: CreatorDeletedUser},
		{name: "lookup failed", users: &fakeUsers{failing: errors.New("user store suspended")}, id: "editor-1", wantKind: CreatorUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			label, kind := creatorOf(tc.users, tc.id)
			if kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", kind, tc.wantKind)
			}
			gotLabel := ""
			if label != nil {
				gotLabel = label.Username
			}
			if gotLabel != tc.wantLabel {
				t.Errorf("createdBy = %+v, want username %q", label, tc.wantLabel)
			}
		})
	}
}

// The public editor is no stored user, so it is recognised without a lookup.
func TestCreatorOf_PublicEditor_SkipsTheLookup(t *testing.T) {
	users := &fakeUsers{failing: errors.New("must not be called")}
	if _, kind := creatorOf(users, coreauth.PublicEditorID); kind != CreatorPublicEditor || users.calls != 0 {
		t.Errorf("kind = %q after %d lookups, want %q without a lookup", kind, users.calls, CreatorPublicEditor)
	}
}

func TestCreatorOf_NoResolver_IsUnknown(t *testing.T) {
	if label, kind := creatorOf(nil, "editor-1"); kind != CreatorUnknown || label != nil {
		t.Errorf("creatorOf(nil) = %+v, %q; want no label, %q", label, kind, CreatorUnknown)
	}
}

// The admin list shows the total views and the last access in UTC RFC 3339,
// null for a link never opened.
func TestToAdminShareLinkResponses_Statistics_AreViewsAndLastAccess(t *testing.T) {
	berlin := time.FixedZone("CET", 3600)
	opened := time.Date(2026, 11, 30, 9, 15, 30, 0, berlin)
	openedSubSecond := time.Date(2026, 11, 30, 23, 59, 59, 999999999, time.UTC)
	tests := []struct {
		name     string
		views    int64
		last     *time.Time
		wantJSON string
	}{
		{name: "never opened", wantJSON: `"lastAccessedAt":null,"views":0`},
		{name: "opened, in UTC", views: 7, last: &opened, wantJSON: `"lastAccessedAt":"2026-11-30T08:15:30Z","views":7`},
		{name: "opened at a fraction of a second, in whole seconds", views: 1 << 40, last: &openedSubSecond, wantJSON: `"lastAccessedAt":"2026-11-30T23:59:59Z","views":1099511627776`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entry := AdminShareLinkEntry{
				ShareLinkEntry: ShareLinkEntry{Link: &sharing.ShareLink{ID: "l", PageID: "p"}, Status: StatusActive},
				Views:          tc.views,
				LastAccessedAt: tc.last,
			}
			resp := toAdminShareLinkResponses([]AdminShareLinkEntry{entry}, nil)
			body, err := json.Marshal(resp[0])
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			got := `"lastAccessedAt":` + string(fields["lastAccessedAt"]) + `,"views":` + string(fields["views"])
			if got != tc.wantJSON || !strings.Contains(string(body), `"lastAccessedAt":`) {
				t.Errorf("statistics = %s, want %s (body %s)", got, tc.wantJSON, body)
			}
		})
	}
}

package sharelinks

import (
	"errors"
	"testing"

	coreauth "github.com/perber/wiki/internal/core/auth"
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

package sharelinks

import (
	"context"
	"testing"
	"time"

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

// testDeps is the create use case over a real share link store, with pages
// "page-1" and "page-2".
type testDeps struct {
	links  *countingCreator
	create *CreateShareLinkUseCase
}

func newTestDeps(t *testing.T) *testDeps {
	t.Helper()
	store, err := sharing.NewShareLinkStore(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(store.Close, t) })
	links := &countingCreator{links: sharing.NewShareLinkService(store, fakePages{"page-1": true, "page-2": true}, nil)}
	return &testDeps{links: links, create: NewCreateShareLinkUseCase(links)}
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

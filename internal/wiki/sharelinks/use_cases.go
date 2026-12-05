package sharelinks

import (
	"context"
	"time"

	"github.com/perber/wiki/internal/sharing"
)

// ShareLinkStatus is what a link does today when someone opens it.
type ShareLinkStatus string

// The statuses of a link.
const (
	StatusActive  ShareLinkStatus = "active"
	StatusExpired ShareLinkStatus = "expired"
)

// ShareLinkEntry is a stored link with its status at the time of the request.
type ShareLinkEntry struct {
	Link   *sharing.ShareLink
	Status ShareLinkStatus
}

// shareLinkCreator stores a new link. *sharing.ShareLinkService implements it.
type shareLinkCreator interface {
	Create(ctx context.Context, in sharing.CreateShareLinkInput) (*sharing.ShareLink, string, error)
}

// pageShareLinkLister lists a page's links. *sharing.ShareLinkService implements it.
type pageShareLinkLister interface {
	ListByPage(ctx context.Context, pageID string) ([]*sharing.ShareLink, error)
}

// shareLinkRevoker deletes a link. *sharing.ShareLinkService implements it.
type shareLinkRevoker interface {
	Revoke(ctx context.Context, in sharing.RevokeShareLinkInput) error
}

// statusAt is the status of link at now.
func statusAt(link *sharing.ShareLink, now time.Time) ShareLinkStatus {
	if link.Expired(now) {
		return StatusExpired
	}
	return StatusActive
}

// ─── CreateShareLinkUseCase ──────────────────────────────────────────────────

// CreateShareLinkInput is the input for CreateShareLinkUseCase.
type CreateShareLinkInput struct {
	PageID          string
	IncludeChildren bool
	// ConfirmSubtree must be set together with IncludeChildren: sharing
	// subpages exposes pages added below the shared page later, too.
	ConfirmSubtree bool
	ExpiresAt      *time.Time // nil = never expires
	CreatedBy      string
}

// CreateShareLinkOutput is the output of CreateShareLinkUseCase. Token is
// returned here and never again.
type CreateShareLinkOutput struct {
	Link  ShareLinkEntry
	Token string
}

// CreateShareLinkUseCase creates a link to a page, or to a page and its
// subpages once the caller has confirmed that (AC-L2).
type CreateShareLinkUseCase struct {
	links shareLinkCreator
	now   func() time.Time
}

// NewCreateShareLinkUseCase constructs a CreateShareLinkUseCase.
func NewCreateShareLinkUseCase(links shareLinkCreator) *CreateShareLinkUseCase {
	return &CreateShareLinkUseCase{links: links, now: time.Now}
}

// Execute creates the link; nothing is stored when a check fails.
func (uc *CreateShareLinkUseCase) Execute(ctx context.Context, in CreateShareLinkInput) (*CreateShareLinkOutput, error) {
	if in.IncludeChildren && !in.ConfirmSubtree {
		return nil, errMissingSubtreeConfirmation()
	}
	link, token, err := uc.links.Create(ctx, sharing.CreateShareLinkInput{
		PageID:             in.PageID,
		IncludeDescendants: in.IncludeChildren,
		ExpiresAt:          in.ExpiresAt,
		CreatedBy:          in.CreatedBy,
	})
	if err != nil {
		return nil, err
	}
	return &CreateShareLinkOutput{Link: ShareLinkEntry{Link: link, Status: statusAt(link, uc.now())}, Token: token}, nil
}

// ─── ListPageShareLinksUseCase ───────────────────────────────────────────────

// ListPageShareLinksInput is the input for ListPageShareLinksUseCase.
type ListPageShareLinksInput struct {
	PageID string
}

// ListPageShareLinksOutput is the output of ListPageShareLinksUseCase.
type ListPageShareLinksOutput struct {
	Links []ShareLinkEntry // newest first; empty, never nil
}

// ListPageShareLinksUseCase lists a page's links, expired ones included.
type ListPageShareLinksUseCase struct {
	links pageShareLinkLister
	now   func() time.Time
}

// NewListPageShareLinksUseCase constructs a ListPageShareLinksUseCase.
func NewListPageShareLinksUseCase(links pageShareLinkLister) *ListPageShareLinksUseCase {
	return &ListPageShareLinksUseCase{links: links, now: time.Now}
}

// Execute lists the links of in.PageID with their status now.
func (uc *ListPageShareLinksUseCase) Execute(ctx context.Context, in ListPageShareLinksInput) (*ListPageShareLinksOutput, error) {
	links, err := uc.links.ListByPage(ctx, in.PageID)
	if err != nil {
		return nil, err
	}
	now := uc.now()
	entries := make([]ShareLinkEntry, 0, len(links))
	for _, link := range links {
		entries = append(entries, ShareLinkEntry{Link: link, Status: statusAt(link, now)})
	}
	return &ListPageShareLinksOutput{Links: entries}, nil
}

// ─── RevokeShareLinkUseCase ──────────────────────────────────────────────────

// RevokeShareLinkInput is the input for RevokeShareLinkUseCase.
type RevokeShareLinkInput struct {
	ID        string
	RevokedBy string
}

// RevokeShareLinkUseCase deletes a link. Roles are global, so any editor or
// admin may revoke any link.
type RevokeShareLinkUseCase struct {
	links shareLinkRevoker
}

// NewRevokeShareLinkUseCase constructs a RevokeShareLinkUseCase.
func NewRevokeShareLinkUseCase(links shareLinkRevoker) *RevokeShareLinkUseCase {
	return &RevokeShareLinkUseCase{links: links}
}

// Execute revokes the link in.ID; its token stops working on the next request.
func (uc *RevokeShareLinkUseCase) Execute(ctx context.Context, in RevokeShareLinkInput) error {
	return uc.links.Revoke(ctx, sharing.RevokeShareLinkInput{ID: in.ID, RevokedBy: in.RevokedBy})
}

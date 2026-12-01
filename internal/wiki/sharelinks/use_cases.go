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

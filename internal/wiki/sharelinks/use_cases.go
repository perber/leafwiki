package sharelinks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/perber/wiki/internal/core/settings"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/sharing"
)

// ShareLinkStatus is what a link does today when someone opens it.
type ShareLinkStatus string

// The statuses of a link. Only the admin list, which looks up each page,
// reports dangling.
const (
	StatusActive   ShareLinkStatus = "active"
	StatusExpired  ShareLinkStatus = "expired"
	StatusDangling ShareLinkStatus = "dangling"
)

// ShareLinkEntry is a stored link with its status at the time of the request.
type ShareLinkEntry struct {
	Link   *sharing.ShareLink
	Status ShareLinkStatus
}

// AdminShareLinkEntry is a link in the admin list with the route of its
// page and its statistics; Page is nil when the link is dangling.
type AdminShareLinkEntry struct {
	ShareLinkEntry
	Page           *tree.RouteEntry
	Views          int64      // page reads through the link, all days
	LastAccessedAt *time.Time // nil = never opened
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

// allShareLinkLister lists every link. *sharing.ShareLinkService implements it.
type allShareLinkLister interface {
	ListAll(ctx context.Context) ([]sharing.ListedShareLink, error)
}

// routeLookup finds a page's route, never the tree root's. *tree.TreeService
// implements it.
type routeLookup interface {
	RouteByID(id string) (tree.RouteEntry, error)
}

// shareLinksSwitch is the "Allow share links" setting; EnvManaged reports a
// switch pinned by --enable-share-links. *settings.Toggle implements it.
type shareLinksSwitch interface {
	Set(enabled bool) error
	Enabled() bool
	EnvManaged() bool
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

// ─── ListShareLinksUseCase ───────────────────────────────────────────────────

// ListShareLinksInput is the input for ListShareLinksUseCase.
type ListShareLinksInput struct{}

// ListShareLinksOutput is the output of ListShareLinksUseCase.
type ListShareLinksOutput struct {
	Links []AdminShareLinkEntry // newest first; empty, never nil
}

// ListShareLinksUseCase lists every link with its page for admins, so they
// can find links to deleted pages (dangling) and expired ones.
type ListShareLinksUseCase struct {
	links  allShareLinkLister
	routes routeLookup
	now    func() time.Time
}

// NewListShareLinksUseCase constructs a ListShareLinksUseCase.
func NewListShareLinksUseCase(links allShareLinkLister, routes routeLookup) *ListShareLinksUseCase {
	return &ListShareLinksUseCase{links: links, routes: routes, now: time.Now}
}

// Execute lists every link with its status now and its statistics. A link
// whose page is gone is dangling; any other tree failure fails the list.
func (uc *ListShareLinksUseCase) Execute(ctx context.Context, _ ListShareLinksInput) (*ListShareLinksOutput, error) {
	links, err := uc.links.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	now := uc.now()
	entries := make([]AdminShareLinkEntry, 0, len(links))
	for _, listed := range links {
		link := listed.ShareLink
		entry := AdminShareLinkEntry{
			ShareLinkEntry: ShareLinkEntry{Link: link, Status: statusAt(link, now)},
			Views:          listed.Views,
			LastAccessedAt: listed.LastAccessedAt,
		}
		route, err := uc.routes.RouteByID(link.PageID)
		switch {
		case errors.Is(err, tree.ErrPageNotFound):
			entry.Status = StatusDangling
		case err != nil:
			return nil, err
		default:
			entry.Page = &route
		}
		entries = append(entries, entry)
	}
	return &ListShareLinksOutput{Links: entries}, nil
}

// ─── SetShareLinksEnabledUseCase ─────────────────────────────────────────────

// SetShareLinksEnabledInput is the input for SetShareLinksEnabledUseCase.
type SetShareLinksEnabledInput struct {
	Enabled bool
	ActorID string // the admin who switches, for the log
}

// SetShareLinksEnabledOutput is the output of SetShareLinksEnabledUseCase.
type SetShareLinksEnabledOutput struct {
	Enabled bool
}

// SetShareLinksEnabledUseCase switches share links on or off for the whole
// instance. Off, links neither open nor can be created; they stay stored,
// listed and revocable.
type SetShareLinksEnabledUseCase struct {
	sw  shareLinksSwitch
	log *slog.Logger
}

// NewSetShareLinksEnabledUseCase constructs a SetShareLinksEnabledUseCase.
func NewSetShareLinksEnabledUseCase(sw shareLinksSwitch, log *slog.Logger) *SetShareLinksEnabledUseCase {
	if log == nil {
		log = slog.Default()
	}
	return &SetShareLinksEnabledUseCase{sw: sw, log: log}
}

// Execute persists in.Enabled; a switch pinned by --enable-share-links
// answers share_link_env_managed.
func (uc *SetShareLinksEnabledUseCase) Execute(_ context.Context, in SetShareLinksEnabledInput) (*SetShareLinksEnabledOutput, error) {
	switch err := uc.sw.Set(in.Enabled); {
	case errors.Is(err, settings.ErrEnvManaged):
		return nil, errShareLinkEnvManaged()
	case err != nil:
		return nil, fmt.Errorf("switch share links: %w", err)
	}
	enabled := uc.sw.Enabled()
	uc.log.Info("share links switched", "enabled", enabled, "actorID", in.ActorID)
	return &SetShareLinksEnabledOutput{Enabled: enabled}, nil
}

// ─── GetShareLinksSettingsUseCase ────────────────────────────────────────────

// GetShareLinksSettingsInput is the input for GetShareLinksSettingsUseCase.
type GetShareLinksSettingsInput struct{}

// GetShareLinksSettingsOutput is whether share links are on and whether
// --enable-share-links pins that.
type GetShareLinksSettingsOutput struct {
	Enabled    bool
	EnvManaged bool
}

// GetShareLinksSettingsUseCase reads the "Allow share links" switch, so the
// UI can tell editors whether links can be created and admins whether they
// may change it.
type GetShareLinksSettingsUseCase struct {
	sw shareLinksSwitch
}

// NewGetShareLinksSettingsUseCase constructs a GetShareLinksSettingsUseCase.
func NewGetShareLinksSettingsUseCase(sw shareLinksSwitch) *GetShareLinksSettingsUseCase {
	return &GetShareLinksSettingsUseCase{sw: sw}
}

// Execute reports the switch as it is now.
func (uc *GetShareLinksSettingsUseCase) Execute(_ context.Context, _ GetShareLinksSettingsInput) (*GetShareLinksSettingsOutput, error) {
	return &GetShareLinksSettingsOutput{Enabled: uc.sw.Enabled(), EnvManaged: uc.sw.EnvManaged()}, nil
}

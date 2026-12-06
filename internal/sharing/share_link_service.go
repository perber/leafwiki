// Package sharing owns share links (#1252): a random token that lets someone
// without an account read one page, or a page and its subtree. This package
// creates, lists, revokes and resolves links. What a resolved link may read is
// decided by internal/scopedread (ADR-0015); the token never leaves this
// package and the HTTP layer above it.
package sharing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/perber/wiki/internal/core/shared"
	"github.com/perber/wiki/internal/core/tree"
)

// treeRootID is the tree's root; sharing it would be public mode, not a link.
const treeRootID = "root"

// SwitchFile is the file in the data directory that holds the switch when no
// flag pins it. The name is part of the snapshot format.
const SwitchFile = "share-links.json"

// ShareLink is a stored share link. Its token is returned once by Create and
// never stored; tokenHash is only set inside this package.
type ShareLink struct {
	ID                 string
	PageID             string
	IncludeDescendants bool
	ExpiresAt          *time.Time // nil = never expires
	CreatedBy          string     // user ID of the editor or admin who created it
	CreatedAt          time.Time

	tokenHash string
}

// Expired reports whether the link has an expiry at or before now.
func (l *ShareLink) Expired(now time.Time) bool {
	return l.ExpiresAt != nil && !now.Before(*l.ExpiresAt)
}

// Grant is what a valid token resolves to; callers turn it into a ReadScope.
type Grant struct {
	ShareID            string
	PageID             string
	IncludeDescendants bool
}

// PageLookup checks that a shared page exists. *tree.TreeService implements it.
type PageLookup interface {
	FindPageByID(id string) (*tree.PageNode, error)
}

// CreateShareLinkInput is the input for ShareLinkService.Create.
type CreateShareLinkInput struct {
	PageID             string
	IncludeDescendants bool
	ExpiresAt          *time.Time // nil = never expires; must be in the future
	CreatedBy          string
}

// RevokeShareLinkInput is the input for ShareLinkService.Revoke.
type RevokeShareLinkInput struct {
	ID        string
	RevokedBy string // user ID of the editor or admin who revokes it, for the log
}

// Switch is the instance-wide "Allow share links" setting. *settings.Toggle
// implements it.
type Switch interface {
	Enabled() bool
}

// ShareLinkService manages share links on top of a ShareLinkStore and owns
// the ViewRecorder that counts their views.
type ShareLinkService struct {
	store   *ShareLinkStore
	pages   PageLookup
	enabled Switch
	views   *ViewRecorder
	log     *slog.Logger
	now     func() time.Time
}

// NewShareLinkService returns a service over store that counts views with
// views and closes it. While enabled is off, links can't be created or
// opened; listing and revoking keep working. enabled and views must not be
// nil: with share links pinned off the composition root builds no service.
func NewShareLinkService(store *ShareLinkStore, pages PageLookup, enabled Switch, views *ViewRecorder, log *slog.Logger) *ShareLinkService {
	if log == nil {
		log = slog.Default()
	}
	return &ShareLinkService{
		store:   store,
		pages:   pages,
		enabled: enabled,
		views:   views,
		log:     log.With("component", "ShareLinkService"),
		now:     time.Now,
	}
}

// Create stores a new link and returns it with its token, the only time it is returned.
func (s *ShareLinkService) Create(ctx context.Context, in CreateShareLinkInput) (*ShareLink, string, error) {
	if !s.enabled.Enabled() {
		return nil, "", errShareLinkDisabled()
	}
	if strings.TrimSpace(in.CreatedBy) == "" {
		return nil, "", errors.New("share link creator is required")
	}
	if in.PageID == "" || in.PageID == treeRootID {
		return nil, "", errShareLinkInvalidPage()
	}
	if _, err := s.pages.FindPageByID(in.PageID); err != nil {
		if errors.Is(err, tree.ErrPageNotFound) {
			return nil, "", errShareLinkInvalidPage()
		}
		return nil, "", err
	}
	now := s.now().UTC()
	if in.ExpiresAt != nil && !in.ExpiresAt.After(now) {
		return nil, "", errShareLinkInvalidExpiry()
	}

	id, err := shared.GenerateUniqueID()
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate share link id: %w", err)
	}
	token, err := newToken()
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate share link token: %w", err)
	}
	link := &ShareLink{
		ID:                 id,
		PageID:             in.PageID,
		IncludeDescendants: in.IncludeDescendants,
		ExpiresAt:          in.ExpiresAt,
		CreatedBy:          in.CreatedBy,
		CreatedAt:          now,
		tokenHash:          hashToken(token),
	}
	if err := s.store.Insert(ctx, link); err != nil {
		return nil, "", err
	}
	link.tokenHash = ""

	s.log.Info("share link created", "shareID", link.ID, "pageID", link.PageID,
		"includeDescendants", link.IncludeDescendants, "createdBy", link.CreatedBy)
	return link, token, nil
}

// ListByPage returns the links of pageID, newest first, expired ones
// included. Tokens are never returned again.
func (s *ShareLinkService) ListByPage(ctx context.Context, pageID string) ([]*ShareLink, error) {
	return s.store.ListByPage(ctx, pageID)
}

// ListAll returns every link with its views and last access, newest first,
// expired ones and links to pages that no longer exist included.
func (s *ShareLinkService) ListAll(ctx context.Context) ([]ListedShareLink, error) {
	return s.store.ListAllWithStats(ctx)
}

// Revoke deletes the link in.ID. The next Resolve of its token fails.
func (s *ShareLinkService) Revoke(ctx context.Context, in RevokeShareLinkInput) error {
	removed, err := s.store.Delete(ctx, in.ID)
	if err != nil {
		return err
	}
	if !removed {
		return errShareLinkNotFound()
	}
	s.views.Drop(in.ID)
	s.log.Info("share link revoked", "shareID", in.ID, "revokedBy", in.RevokedBy)
	return nil
}

// Resolve returns the grant of a valid, unexpired token; anything else is the
// same share_link_not_found. A restore in progress is store_unavailable instead.
// Switched off, every token is share_link_not_found before the store is
// asked, so the switch can't be told apart from an unknown token (AC-L5).
func (s *ShareLinkService) Resolve(ctx context.Context, token string) (*Grant, error) {
	if !s.enabled.Enabled() || !looksLikeToken(token) {
		return nil, errShareLinkNotFound()
	}
	link, err := s.store.FindByTokenHash(ctx, hashToken(token))
	if errors.Is(err, errLinkNotStored) {
		return nil, errShareLinkNotFound()
	}
	if err != nil {
		return nil, err
	}
	if link.Expired(s.now()) || link.PageID == "" || link.PageID == treeRootID { // e.g. from a hostile restored snapshot
		return nil, errShareLinkNotFound()
	}
	return &Grant{ShareID: link.ID, PageID: link.PageID, IncludeDescendants: link.IncludeDescendants}, nil
}

// RecordView counts one view of the link id, after a page was read through
// it. It never performs a database write.
func (s *ShareLinkService) RecordView(id string) { s.views.Record(id) }

// PauseForSwap pauses the view recorder, waiting for a flush in progress,
// then the store (restore.SwappableStore). Views not stored yet are dropped.
func (s *ShareLinkService) PauseForSwap() error {
	s.views.Pause()
	return s.store.PauseForSwap()
}

// Replace reopens the store after a restore, then resumes the view recorder.
func (s *ShareLinkService) Replace(dataDir string) error {
	if err := s.store.Replace(dataDir); err != nil {
		return err
	}
	s.views.Resume()
	return nil
}

// Close stores the pending views, then closes the store.
func (s *ShareLinkService) Close() error {
	s.views.Close()
	return s.store.Close()
}

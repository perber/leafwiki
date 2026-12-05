package sharelinks

import (
	"errors"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/http/dto"
)

// ─── DTO types ───────────────────────────────────────────────────────────────

// CreateShareLinkRequest is the body of POST /api/pages/{id}/share-links.
// Every field is optional; an empty object creates a single-page link that
// never expires.
type CreateShareLinkRequest struct {
	// IncludeChildren shares the page's subpages too, including pages added
	// below it later. Requires ConfirmSubtree.
	IncludeChildren bool `json:"includeChildren,omitempty"`
	// ConfirmSubtree confirms IncludeChildren; without it a subtree link is
	// refused (share_link_missing_subtree_confirmation).
	ConfirmSubtree bool `json:"confirmSubtree,omitempty"`
	// ExpiresAt is an RFC 3339 timestamp in the future; omitted = never expires.
	ExpiresAt string `json:"expiresAt,omitempty" example:"2026-12-31T23:59:59Z"`
}

// ShareLinkResponse is a share link as the management API shows it. It never
// carries the token or its hash.
type ShareLinkResponse struct {
	ID              string `json:"id"`
	PageID          string `json:"pageId"`
	IncludeChildren bool   `json:"includeChildren"`
	// CreatedBy is the creating user; set only when CreatorKind is user.
	CreatedBy *dto.UserLabel `json:"createdBy,omitempty"`
	// CreatorKind says who created the link: a user (see createdBy), the
	// public editor of --disable-auth (the link outlives enabling
	// authentication), a deletedUser, or unknown when the user lookup failed.
	CreatorKind string `json:"creatorKind" enums:"user,publicEditor,deletedUser,unknown"`
	CreatedAt   string `json:"createdAt" example:"2026-11-29T10:00:00Z"`
	// ExpiresAt is omitted for a link that never expires.
	ExpiresAt string `json:"expiresAt,omitempty" example:"2026-12-31T23:59:59Z"`
	// Status is active or expired; an expired link no longer opens the page.
	Status string `json:"status" enums:"active,expired"`
}

// CreatedShareLinkResponse is the answer to creating a link: the link and its
// token, the only time the token is returned.
type CreatedShareLinkResponse struct {
	Link ShareLinkResponse `json:"link"`
	// Token opens the link (the reads under /api/shared/{token}). It is not
	// stored and cannot be read again.
	Token string `json:"token"`
}

// CreatorKind is who created a link, as far as the user store knows.
type CreatorKind string

// The kinds of creator.
const (
	CreatorUser         CreatorKind = "user"
	CreatorPublicEditor CreatorKind = "publicEditor"
	CreatorDeletedUser  CreatorKind = "deletedUser"
	CreatorUnknown      CreatorKind = "unknown"
)

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// userLabelResolver looks up a user's label. *coreauth.UserResolver
// implements it; it answers (nil, nil) or ErrUserNotFound for a deleted user.
type userLabelResolver interface {
	ResolveUserLabel(userID string) (*coreauth.UserLabel, error)
}

// creatorOf returns the label and kind of the creator id. Like
// dto.ResolveUserLabel it never fails the response, but it tells a deleted
// user apart from a failed lookup.
func creatorOf(users userLabelResolver, id string) (*dto.UserLabel, CreatorKind) {
	if id == coreauth.PublicEditorID {
		return nil, CreatorPublicEditor
	}
	if users == nil {
		return nil, CreatorUnknown
	}
	label, err := users.ResolveUserLabel(id)
	if err != nil && !errors.Is(err, coreauth.ErrUserNotFound) {
		return nil, CreatorUnknown
	}
	if label == nil {
		return nil, CreatorDeletedUser
	}
	return &dto.UserLabel{ID: label.ID, Username: label.Username}, CreatorUser
}

// toShareLinkResponse maps entry to its allow-listed JSON shape.
func toShareLinkResponse(entry ShareLinkEntry, users userLabelResolver) ShareLinkResponse {
	link := entry.Link
	resp := ShareLinkResponse{
		ID:              link.ID,
		PageID:          link.PageID,
		IncludeChildren: link.IncludeDescendants,
		CreatedAt:       link.CreatedAt.UTC().Format(time.RFC3339),
		Status:          string(entry.Status),
	}
	createdBy, kind := creatorOf(users, link.CreatedBy)
	resp.CreatedBy, resp.CreatorKind = createdBy, string(kind)
	if link.ExpiresAt != nil {
		resp.ExpiresAt = link.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return resp
}

// toShareLinkResponses maps entries; an empty list stays an empty JSON array.
func toShareLinkResponses(entries []ShareLinkEntry, users userLabelResolver) []ShareLinkResponse {
	resp := make([]ShareLinkResponse, 0, len(entries))
	for _, entry := range entries {
		resp = append(resp, toShareLinkResponse(entry, users))
	}
	return resp
}

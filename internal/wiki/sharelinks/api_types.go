package sharelinks

import (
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
	// CreatedBy is omitted when the creating user no longer exists.
	CreatedBy *dto.UserLabel `json:"createdBy,omitempty"`
	CreatedAt string         `json:"createdAt" example:"2026-11-29T10:00:00Z"`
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

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// toShareLinkResponse maps entry to its allow-listed JSON shape.
func toShareLinkResponse(entry ShareLinkEntry, users *coreauth.UserResolver) ShareLinkResponse {
	link := entry.Link
	resp := ShareLinkResponse{
		ID:              link.ID,
		PageID:          link.PageID,
		IncludeChildren: link.IncludeDescendants,
		CreatedBy:       dto.ResolveUserLabel(users, link.CreatedBy),
		CreatedAt:       link.CreatedAt.UTC().Format(time.RFC3339),
		Status:          string(entry.Status),
	}
	if link.ExpiresAt != nil {
		resp.ExpiresAt = link.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return resp
}

// toShareLinkResponses maps entries; an empty list stays an empty JSON array.
func toShareLinkResponses(entries []ShareLinkEntry, users *coreauth.UserResolver) []ShareLinkResponse {
	resp := make([]ShareLinkResponse, 0, len(entries))
	for _, entry := range entries {
		resp = append(resp, toShareLinkResponse(entry, users))
	}
	return resp
}

package sharelinks

import (
	"errors"
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
	"github.com/perber/wiki/internal/http/dto"
	"github.com/perber/wiki/internal/sharing"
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

// shareLinkFields are the fields every management answer shows of a link.
// They never include the token or its hash.
type shareLinkFields struct {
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
}

// ShareLinkResponse is a share link as the management API shows it.
type ShareLinkResponse struct {
	shareLinkFields
	// Status is active or expired; an expired link no longer opens the page.
	Status string `json:"status" enums:"active,expired"`
}

// AdminShareLinkResponse is a link in the admin list of all links, with the
// page it opens; page is omitted for a dangling link.
type AdminShareLinkResponse struct {
	shareLinkFields
	// Status is active, expired, or dangling when the page no longer exists
	// (dangling wins over expired). Neither expired nor dangling links open
	// anything.
	Status string         `json:"status" enums:"active,expired,dangling"`
	Page   *ShareLinkPage `json:"page,omitempty"`
	// Views counts the page reads through the link, the shared page and its
	// subpages; tree and asset reads don't count. Views are stored about once
	// a minute, so the newest may be missing.
	Views int64 `json:"views" example:"42"`
	// LastAccessedAt is the last page read through the link (UTC, RFC 3339),
	// null when it was never opened.
	LastAccessedAt *string `json:"lastAccessedAt" extensions:"x-nullable" example:"2026-11-30T08:15:30Z"`
}

// ShareLinkPage is the page a link opens, as the admin list shows it.
type ShareLinkPage struct {
	Title string `json:"title"`
	// Path is the page's route path without a leading slash.
	Path string `json:"path" example:"docs/setup"`
}

// CreatedShareLinkResponse is the answer to creating a link: the link and its
// token, the only time the token is returned.
type CreatedShareLinkResponse struct {
	Link ShareLinkResponse `json:"link"`
	// Token opens the link (the reads under /api/shared/{token}). It is not
	// stored and cannot be read again.
	Token string `json:"token"`
}

// ShareLinksSwitchRequest is the body of PUT /api/admin/settings/share-links.
type ShareLinksSwitchRequest struct {
	// Enabled switches share links on or off; it must be a boolean.
	Enabled *bool `json:"enabled"`
}

// ShareLinksSwitchResponse is whether share links are on after the change.
type ShareLinksSwitchResponse struct {
	Enabled bool `json:"enabled"`
}

// ShareLinksSettingsResponse is the answer to GET /api/share-links/settings.
type ShareLinksSettingsResponse struct {
	// Enabled is whether share links are on: links open and can be created.
	Enabled bool `json:"enabled"`
	// EnvManaged is whether --enable-share-links pins Enabled, so admins
	// can't switch it here.
	EnvManaged bool `json:"envManaged"`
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

// toShareLinkFields maps link to its allow-listed fields.
func toShareLinkFields(link *sharing.ShareLink, users userLabelResolver) shareLinkFields {
	fields := shareLinkFields{
		ID:              link.ID,
		PageID:          link.PageID,
		IncludeChildren: link.IncludeDescendants,
		CreatedAt:       link.CreatedAt.UTC().Format(time.RFC3339),
	}
	createdBy, kind := creatorOf(users, link.CreatedBy)
	fields.CreatedBy, fields.CreatorKind = createdBy, string(kind)
	if link.ExpiresAt != nil {
		fields.ExpiresAt = link.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return fields
}

// toShareLinkResponse maps entry to its allow-listed JSON shape.
func toShareLinkResponse(entry ShareLinkEntry, users userLabelResolver) ShareLinkResponse {
	return ShareLinkResponse{shareLinkFields: toShareLinkFields(entry.Link, users), Status: string(entry.Status)}
}

// toShareLinkResponses maps entries; an empty list stays an empty JSON array.
func toShareLinkResponses(entries []ShareLinkEntry, users userLabelResolver) []ShareLinkResponse {
	resp := make([]ShareLinkResponse, 0, len(entries))
	for _, entry := range entries {
		resp = append(resp, toShareLinkResponse(entry, users))
	}
	return resp
}

// toAdminShareLinkResponses maps the entries of the admin list; an empty
// list stays an empty JSON array.
func toAdminShareLinkResponses(entries []AdminShareLinkEntry, users userLabelResolver) []AdminShareLinkResponse {
	resp := make([]AdminShareLinkResponse, 0, len(entries))
	for _, entry := range entries {
		item := AdminShareLinkResponse{shareLinkFields: toShareLinkFields(entry.Link, users), Status: string(entry.Status), Views: entry.Views}
		if entry.LastAccessedAt != nil {
			last := entry.LastAccessedAt.UTC().Format(time.RFC3339)
			item.LastAccessedAt = &last
		}
		if entry.Page != nil {
			item.Page = &ShareLinkPage{Title: entry.Page.Title, Path: entry.Page.RoutePath}
		}
		resp = append(resp, item)
	}
	return resp
}

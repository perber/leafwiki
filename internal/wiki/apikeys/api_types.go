package apikeys

import (
	"time"

	coreauth "github.com/perber/wiki/internal/core/auth"
)

// ─── DTO types ───────────────────────────────────────────────────────────────

// CreateAPIKeyRequest is the body of POST /api/api-keys.
type CreateAPIKeyRequest struct {
	// Name labels the key in the list; it must not be blank.
	Name string `json:"name" binding:"required"`
	// UserID is the ID of the user the key acts as.
	UserID string `json:"userId" binding:"required"`
	// Role narrows the owner's role: admin, editor or viewer. Empty or
	// omitted means viewer.
	Role string `json:"role,omitempty"`
	// ExpiresAt is an RFC 3339 date-time in the future, for example
	// 2030-01-02T15:04:05Z. Empty or omitted means the key never expires.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// APIKeyResponse is one API key as the routes answer it. It never carries the
// secret or its hash. Times are RFC 3339 in UTC with second precision.
//
// The fields are in alphabetical order of their JSON names: the handlers
// answered with a gin.H before, and encoding/json writes map keys sorted, so
// this order keeps the bytes on the wire unchanged.
type APIKeyResponse struct {
	// CreatedAt is when the key was created.
	CreatedAt string `json:"createdAt"`
	// CreatedBy is the ID of the admin who created the key.
	CreatedBy string `json:"createdBy"`
	// ExpiresAt is when the key stops working; omitted when it never expires.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// ID identifies the key, for example in DELETE /api/api-keys/{id}.
	ID string `json:"id"`
	// LastUsedAt is when the key last authenticated a request, updated at
	// most every five minutes; omitted when it was never used.
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	// Name labels the key.
	Name string `json:"name"`
	// Prefix is the public part of the key, after "lw_", that tells keys apart.
	Prefix string `json:"prefix"`
	// RevokedAt is when the key was revoked; omitted while it is not.
	RevokedAt string `json:"revokedAt,omitempty"`
	// Role is the key's own role: admin, editor or viewer. A request with the
	// key acts with the lesser of this role and the owner's current role.
	Role string `json:"role"`
	// UserID is the ID of the user the key acts as.
	UserID string `json:"userId"`
}

// CreateAPIKeyResponse is the body of POST /api/api-keys.
type CreateAPIKeyResponse struct {
	// Key is the stored key.
	Key APIKeyResponse `json:"key"`
	// Secret is the plaintext key "lw_<prefix>_<secret>", sent in this
	// response only. The server keeps just a hash and cannot show it again.
	Secret string `json:"secret"`
}

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// apiKeyResponse maps a domain APIKey to its public JSON shape. KeyHash is
// deliberately never included: the store's raw struct must never reach a
// response body directly.
func apiKeyResponse(key *coreauth.APIKey) APIKeyResponse {
	return APIKeyResponse{
		CreatedAt:  key.CreatedAt.UTC().Format(time.RFC3339),
		CreatedBy:  key.CreatedBy,
		ExpiresAt:  formatOptionalTime(key.ExpiresAt),
		ID:         key.ID,
		LastUsedAt: formatOptionalTime(key.LastUsedAt),
		Name:       key.Name,
		Prefix:     key.Prefix,
		RevokedAt:  formatOptionalTime(key.RevokedAt),
		Role:       key.Role,
		UserID:     key.UserID,
	}
}

// apiKeyListResponse maps the keys of GET /api/api-keys; no keys is an empty
// slice, so the answer is [] and never null.
func apiKeyListResponse(keys []*coreauth.APIKey) []APIKeyResponse {
	out := make([]APIKeyResponse, len(keys))
	for i, k := range keys {
		out[i] = apiKeyResponse(k)
	}
	return out
}

// formatOptionalTime formats t like the required times, or returns "" for
// nil, which omitempty drops from the JSON.
func formatOptionalTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

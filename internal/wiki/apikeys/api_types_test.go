package apikeys

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	coreauth "github.com/perber/wiki/internal/core/auth"
)

// legacyAPIKeyResponse is the gin.H the handlers answered with before the
// named models, kept here as the reference for the bytes on the wire.
func legacyAPIKeyResponse(key *coreauth.APIKey) gin.H {
	resp := gin.H{
		"id":        key.ID,
		"name":      key.Name,
		"userId":    key.UserID,
		"prefix":    key.Prefix,
		"role":      key.Role,
		"createdBy": key.CreatedBy,
		"createdAt": key.CreatedAt.UTC().Format(time.RFC3339),
	}
	if key.ExpiresAt != nil {
		resp["expiresAt"] = key.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if key.LastUsedAt != nil {
		resp["lastUsedAt"] = key.LastUsedAt.UTC().Format(time.RFC3339)
	}
	if key.RevokedAt != nil {
		resp["revokedAt"] = key.RevokedAt.UTC().Format(time.RFC3339)
	}
	return resp
}

// TestAPIKeyAPITypes_Marshal_MatchesGinH proves each named model marshals to
// the same bytes as the gin.H the handler answered with before. A map is
// written with its keys sorted, so this also pins the field order of the
// structs.
func TestAPIKeyAPITypes_Marshal_MatchesGinH(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*60*60)
	created := time.Date(2026, 1, 2, 5, 4, 5, 0, zone)
	expires := time.Date(2099, 1, 2, 3, 4, 5, 999, time.UTC)
	used := time.Date(2026, 3, 4, 5, 6, 7, 0, zone)
	revoked := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	minimal := &coreauth.APIKey{
		ID: "key-1", Name: "ci", UserID: "user-1", Prefix: "prefix1", KeyHash: "never-sent",
		Role: coreauth.RoleViewer, CreatedBy: "admin-1", CreatedAt: created,
	}
	full := *minimal
	full.ExpiresAt, full.LastUsedAt, full.RevokedAt = &expires, &used, &revoked
	empty := &coreauth.APIKey{}
	// A placeholder, not the shape of a real key.
	const secret = "example-secret"

	tests := []struct {
		name   string
		named  any
		legacy any
	}{
		{"key without optional times", apiKeyResponse(minimal), legacyAPIKeyResponse(minimal)},
		{"key with every time", apiKeyResponse(&full), legacyAPIKeyResponse(&full)},
		{"key with empty strings", apiKeyResponse(empty), legacyAPIKeyResponse(empty)},
		{"create", CreateAPIKeyResponse{Key: apiKeyResponse(&full), Secret: secret}, gin.H{"key": legacyAPIKeyResponse(&full), "secret": secret}},
		{"list, no keys", apiKeyListResponse(nil), make([]gin.H, 0)},
		{"list, two keys", apiKeyListResponse([]*coreauth.APIKey{minimal, &full}), []gin.H{legacyAPIKeyResponse(minimal), legacyAPIKeyResponse(&full)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.named)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			legacy, err := json.Marshal(tt.legacy)
			if err != nil {
				t.Fatalf("Marshal legacy map: %v", err)
			}
			if !bytes.Equal(got, legacy) {
				t.Errorf("named model = %s, differs from legacy map %s", got, legacy)
			}
		})
	}
}

// TestCreateAPIKeyRequest_Unmarshal_KeepsWireNames keeps the wire names of the
// request body the anonymous struct in handleCreateAPIKey used before.
func TestCreateAPIKeyRequest_Unmarshal_KeepsWireNames(t *testing.T) {
	var req CreateAPIKeyRequest
	body := `{"name":"ci","userId":"user-1","role":"editor","expiresAt":"2099-01-02T03:04:05Z"}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	want := CreateAPIKeyRequest{Name: "ci", UserID: "user-1", Role: "editor", ExpiresAt: "2099-01-02T03:04:05Z"}
	if req != want {
		t.Errorf("got %+v, want %+v", req, want)
	}
}

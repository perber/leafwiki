package assets

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestAssetAPITypes_Marshal_MatchesGinH proves each named model marshals to
// the same bytes as the gin.H the handler answered with before (single-key
// maps, so key order cannot differ).
func TestAssetAPITypes_Marshal_MatchesGinH(t *testing.T) {
	tests := []struct {
		name   string
		named  any
		legacy gin.H
	}{
		{"list, no files", AssetListResponse{Files: []string{}}, gin.H{"files": []string{}}},
		{"list, two files", AssetListResponse{Files: []string{"/assets/p1/a.png", "/assets/p1/b.png"}}, gin.H{"files": []string{"/assets/p1/a.png", "/assets/p1/b.png"}}},
		{"upload", UploadAssetResponse{File: "/assets/p1/a.png"}, gin.H{"file": "/assets/p1/a.png"}},
		{"rename", RenameAssetResponse{URL: "/assets/p1/b.png"}, gin.H{"url": "/assets/p1/b.png"}},
		{"delete", DeleteAssetResponse{Message: assetDeletedMessage}, gin.H{"message": "asset deleted"}},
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

// TestRenameAssetRequest_Unmarshal keeps the wire names of the request body
// the anonymous struct in handleRename used before.
func TestRenameAssetRequest_Unmarshal(t *testing.T) {
	var req RenameAssetRequest
	if err := json.Unmarshal([]byte(`{"old_filename":"a.png","new_filename":"b.png"}`), &req); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if req.OldFilename != "a.png" || req.NewFilename != "b.png" {
		t.Errorf("got %+v, want old a.png, new b.png", req)
	}
}

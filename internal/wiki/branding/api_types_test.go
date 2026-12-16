package branding

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/gin-gonic/gin"
	corebanding "github.com/perber/wiki/internal/branding"
)

func marshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// brandingConfigCases are the configs the mapper tests run on. nilExts marks
// the row whose extension slices are nil, which the domain type would send as
// null and the named model sends as [].
func brandingConfigCases() []struct {
	name    string
	cfg     *corebanding.BrandingConfigResponse
	nilExts bool
} {
	return []struct {
		name    string
		cfg     *corebanding.BrandingConfigResponse
		nilExts bool
	}{
		{
			name: "default config",
			cfg:  corebanding.DefaultBrandingConfig().ToResponse(),
		},
		{
			name: "logo, favicon and contact set",
			cfg: &corebanding.BrandingConfigResponse{
				SiteName:        "My Wiki",
				LogoFile:        "logo.png",
				FaviconFile:     "favicon.ico",
				NotFoundContact: "admin@example.com",
				BrandingConstraints: corebanding.BrandingConstraintsResponse{
					LogoExts:                 []string{".png"},
					FaviconExts:              []string{".ico", ".png"},
					MaxLogoSize:              2048,
					MaxFaviconSize:           512,
					MaxSiteNameLength:        50,
					MaxNotFoundContactLength: 80,
				},
			},
		},
		{
			name:    "nil extension slices",
			cfg:     &corebanding.BrandingConfigResponse{SiteName: "x"},
			nilExts: true,
		},
	}
}

// TestBrandingAPITypes_Marshal_MatchesLegacy proves the named models marshal
// to the same bytes as the domain type and the gin.H the handlers answered
// with before. A map is written with its keys sorted, so this also pins the
// field order of the structs.
func TestBrandingAPITypes_Marshal_MatchesLegacy(t *testing.T) {
	for _, tc := range brandingConfigCases() {
		t.Run(tc.name, func(t *testing.T) {
			legacy := marshalJSON(t, tc.cfg)
			if tc.nilExts {
				legacy = bytes.ReplaceAll(legacy, []byte(`"logoExts":null`), []byte(`"logoExts":[]`))
				legacy = bytes.ReplaceAll(legacy, []byte(`"faviconExts":null`), []byte(`"faviconExts":[]`))
			}

			got := newBrandingResponse(tc.cfg)
			if b := marshalJSON(t, got); !bytes.Equal(b, legacy) {
				t.Errorf("BrandingResponse\n got: %s\nwant: %s", b, legacy)
			}

			wantUpload := marshalJSON(t, gin.H{"path": "logo.png", "branding": json.RawMessage(legacy)})
			gotUpload := marshalJSON(t, UploadBrandingFileResponse{Branding: got, Path: "logo.png"})
			if !bytes.Equal(gotUpload, wantUpload) {
				t.Errorf("UploadBrandingFileResponse\n got: %s\nwant: %s", gotUpload, wantUpload)
			}

			wantDelete := marshalJSON(t, gin.H{"branding": json.RawMessage(legacy)})
			gotDelete := marshalJSON(t, DeleteBrandingFileResponse{Branding: got})
			if !bytes.Equal(gotDelete, wantDelete) {
				t.Errorf("DeleteBrandingFileResponse\n got: %s\nwant: %s", gotDelete, wantDelete)
			}
		})
	}
}

func TestUpdateBrandingRequest_Unmarshal(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantSite    string
		wantContact string
	}{
		{"site name only", `{"siteName":"x"}`, "x", ""},
		{"site name and contact", `{"siteName":"x","notFoundContact":"y"}`, "x", "y"},
		{"null contact", `{"siteName":"x","notFoundContact":null}`, "x", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req UpdateBrandingRequest
			if err := json.Unmarshal([]byte(tt.body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if req.SiteName != tt.wantSite || req.NotFoundContact != tt.wantContact {
				t.Errorf("got %+v, want siteName=%q notFoundContact=%q", req, tt.wantSite, tt.wantContact)
			}
		})
	}
}

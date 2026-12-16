package branding

import (
	corebanding "github.com/perber/wiki/internal/branding"
)

// ─── DTO types ───────────────────────────────────────────────────────────────

// UpdateBrandingRequest is the body of PUT /api/branding.
type UpdateBrandingRequest struct {
	// SiteName is the name shown in the header and the browser title. The
	// server rejects a blank name and one over the maximum site name length.
	SiteName string `json:"siteName"`
	// NotFoundContact is the contact line shown on the "page not found" page.
	// Empty or omitted means no contact line.
	NotFoundContact string `json:"notFoundContact,omitempty"`
}

// BrandingResponse is the branding configuration as the routes answer it.
type BrandingResponse struct {
	// SiteName is the name shown in the header and the browser title.
	SiteName string `json:"siteName"`
	// LogoFile is the file name of the logo, served from /branding/{filename};
	// empty when no logo is set.
	LogoFile string `json:"logoFile"`
	// FaviconFile is the file name of the favicon, served from
	// /branding/{filename}; empty when no favicon is set.
	FaviconFile string `json:"faviconFile"`
	// NotFoundContact is the contact line shown on the "page not found" page;
	// empty when none is set. Always sent.
	NotFoundContact string `json:"notFoundContact"`
	// BrandingConstraints lists the limits the server enforces, for
	// validation in the client.
	BrandingConstraints BrandingConstraintsResponse `json:"brandingConstraints"`
}

// BrandingConstraintsResponse lists the limits for branding values and files.
type BrandingConstraintsResponse struct {
	// LogoExts are the allowed logo file extensions, sorted, with the dot.
	LogoExts []string `json:"logoExts"`
	// FaviconExts are the allowed favicon file extensions, sorted, with the dot.
	FaviconExts []string `json:"faviconExts"`
	// MaxLogoSize is the largest logo upload in bytes.
	MaxLogoSize int64 `json:"maxLogoSize"`
	// MaxFaviconSize is the largest favicon upload in bytes.
	MaxFaviconSize int64 `json:"maxFaviconSize"`
	// MaxSiteNameLength is the longest site name, in characters.
	MaxSiteNameLength int `json:"maxSiteNameLength"`
	// MaxNotFoundContactLength is the longest contact line, in characters.
	MaxNotFoundContactLength int `json:"maxNotFoundContactLength"`
}

// UploadBrandingFileResponse is the body of POST /api/branding/logo and
// POST /api/branding/favicon.
//
// The fields are in alphabetical order of their JSON names: the handlers
// answered with a gin.H before, and encoding/json writes map keys sorted, so
// this order keeps the bytes on the wire unchanged.
type UploadBrandingFileResponse struct {
	// Branding is the configuration after the upload.
	Branding BrandingResponse `json:"branding"`
	// Path is the stored file's name, for example logo.png; the file is
	// served from /branding/{filename}.
	Path string `json:"path"`
}

// DeleteBrandingFileResponse is the body of DELETE /api/branding/logo and
// DELETE /api/branding/favicon.
type DeleteBrandingFileResponse struct {
	// Branding is the configuration after the delete.
	Branding BrandingResponse `json:"branding"`
}

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// newBrandingResponse maps the domain configuration to its public JSON shape.
// The extension lists are never nil, so they are sent as [] and never null.
func newBrandingResponse(cfg *corebanding.BrandingConfigResponse) BrandingResponse {
	c := cfg.BrandingConstraints
	return BrandingResponse{
		SiteName:        cfg.SiteName,
		LogoFile:        cfg.LogoFile,
		FaviconFile:     cfg.FaviconFile,
		NotFoundContact: cfg.NotFoundContact,
		BrandingConstraints: BrandingConstraintsResponse{
			LogoExts:                 nonNilStrings(c.LogoExts),
			FaviconExts:              nonNilStrings(c.FaviconExts),
			MaxLogoSize:              c.MaxLogoSize,
			MaxFaviconSize:           c.MaxFaviconSize,
			MaxSiteNameLength:        c.MaxSiteNameLength,
			MaxNotFoundContactLength: c.MaxNotFoundContactLength,
		},
	}
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

package branding

import (
	corebanding "github.com/perber/wiki/internal/branding"
)

// ─── DTO types ───────────────────────────────────────────────────────────────

// UpdateBrandingRequest is the body of PUT /api/branding.
//
// NotFoundContact carries omitempty only for the spec: swag runs with
// --requiredByDefault, so the tag is what marks the field optional there.
// Decoding treats an omitted field as empty either way.
type UpdateBrandingRequest struct {
	// SiteName is the name shown in the header and the browser title. The
	// server rejects a blank name, one over the maximum site name length, and
	// control characters other than tab, newline and carriage return.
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
	BrandingConstraints BrandingLimitsResponse `json:"brandingConstraints"`
}

// BrandingLimitsResponse lists the limits for branding values and files.
//
// It is not called BrandingConstraintsResponse like the core type it is
// mapped from: swag names a definition after its package and type name, and
// internal/branding is a package of the same name, so the clash would give
// this definition a long import-path name.
type BrandingLimitsResponse struct {
	// LogoExts are the allowed logo file extensions, sorted, with the dot.
	LogoExts []string `json:"logoExts"`
	// FaviconExts are the allowed favicon file extensions, sorted, with the dot.
	FaviconExts []string `json:"faviconExts"`
	// MaxLogoSize is the size limit of a logo upload in bytes. It counts the
	// whole multipart request body, framing included, so the file itself must
	// be slightly smaller.
	MaxLogoSize int64 `json:"maxLogoSize"`
	// MaxFaviconSize is the size limit of a favicon upload in bytes. It counts
	// the whole multipart request body, framing included, so the file itself
	// must be slightly smaller.
	MaxFaviconSize int64 `json:"maxFaviconSize"`
	// MaxSiteNameLength is the longest site name, in bytes.
	MaxSiteNameLength int `json:"maxSiteNameLength"`
	// MaxNotFoundContactLength is the longest contact line, in bytes.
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
		BrandingConstraints: BrandingLimitsResponse{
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

package assets

// ─── DTO types ───────────────────────────────────────────────────────────────

// assetDeletedMessage is the message of a successful delete. The text is part
// of the wire format, so it is a constant the handler and tests share.
const assetDeletedMessage = "asset deleted"

// AssetListResponse is the body of GET /api/pages/{id}/assets. Files is never
// nil: the use case returns an empty slice, so an empty list is [] on the
// wire, never null.
type AssetListResponse struct {
	// Files are the URLs of the page's assets.
	Files []string `json:"files"`
}

// UploadAssetResponse is the body of POST /api/pages/{id}/assets.
type UploadAssetResponse struct {
	// File is the URL of the stored asset.
	File string `json:"file"`
}

// RenameAssetRequest is the body of PUT /api/pages/{id}/assets/rename.
type RenameAssetRequest struct {
	// OldFilename is the current file name of the asset, without a path.
	OldFilename string `json:"old_filename" binding:"required"`
	// NewFilename is the new file name; its extension must equal the old one.
	NewFilename string `json:"new_filename" binding:"required"`
}

// RenameAssetResponse is the body of PUT /api/pages/{id}/assets/rename.
type RenameAssetResponse struct {
	// URL is the URL of the renamed asset.
	URL string `json:"url"`
}

// DeleteAssetResponse is the body of DELETE /api/pages/{id}/assets/{name}.
type DeleteAssetResponse struct {
	// Message confirms the deletion.
	Message string `json:"message"`
}

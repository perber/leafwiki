package http

import (
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/gin-gonic/gin"
)

// MultipartMaxMemory bounds how much of a multipart upload ParseMultipartForm
// may buffer in memory before mime/multipart spills the rest to a temp file
// on disk. It is deliberately independent of each endpoint's total upload
// cap: passing a large cap here would let every concurrent request hold a
// near-max-size upload in RAM, which on a resource-constrained deployment
// (e.g. a Raspberry Pi, an explicit LeafWiki deployment target) risks OOM.
const MultipartMaxMemory = 32 << 20 // 32 MiB, matching net/http's own default

// ErrUploadTooLarge is returned by ParseUploadedFile when the request body
// cannot be parsed: it went past maxSize, it is not multipart/form-data, or
// it is malformed. The cause is wrapped; use IsUploadBodyTooLarge to tell a
// body over maxSize from the other cases.
var ErrUploadTooLarge = errors.New("upload too large")

// ErrUploadMissingFile is returned by ParseUploadedFile when the named
// multipart field is absent from the request.
var ErrUploadMissingFile = errors.New("missing uploaded file")

// IsUploadBodyTooLarge reports whether err from ParseUploadedFile means the
// request body went past maxSize, as opposed to a body that could not be
// parsed as multipart/form-data.
func IsUploadBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// ParseUploadedFile wraps the request body in http.MaxBytesReader(maxSize)
// and extracts the uploaded file at fieldName from a multipart/form-data
// request. A body that is not multipart/form-data is rejected before it is
// read. File parts are kept in memory up to MultipartMaxMemory in total; the
// rest is spilled to temp files, which are removed again when the upload is
// rejected.
//
// On success the parsed form stays on c.Request: MultipartForm and PostForm
// are filled, and net/http removes the temp files after the handler returns
// (a caller may call MultipartForm.RemoveAll earlier, after closing the
// file). Callers own closing the returned multipart.File. Shared by every
// domain that accepts a single-file upload (branding logo/favicon, avatars,
// ...) so the MaxBytesReader + ParseMultipartForm + FormFile boilerplate
// lives in one place.
func ParseUploadedFile(c *gin.Context, maxSize int64, fieldName string) (multipart.File, *multipart.FileHeader, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSize)

	// The same check ParseMultipartForm makes, done first so that a body of
	// another type is rejected without ParseForm reading it.
	mediaType, _, err := mime.ParseMediaType(c.Request.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return nil, nil, fmt.Errorf("%w: %w", ErrUploadTooLarge, http.ErrNotMultipart)
	}

	if err := c.Request.ParseMultipartForm(MultipartMaxMemory); err != nil {
		// A form error after the multipart body was read (a malformed query
		// string) leaves the parsed form, spilled parts included, behind.
		removeMultipartForm(c.Request)
		return nil, nil, fmt.Errorf("%w: %w", ErrUploadTooLarge, err)
	}

	file, header, err := c.Request.FormFile(fieldName)
	if err != nil {
		removeMultipartForm(c.Request)
		return nil, nil, ErrUploadMissingFile
	}

	return file, header, nil
}

// removeMultipartForm removes the temp files of a parsed multipart form, if
// there is one. No part may be open, since Windows cannot remove open files.
func removeMultipartForm(r *http.Request) {
	if r.MultipartForm != nil {
		_ = r.MultipartForm.RemoveAll()
	}
}

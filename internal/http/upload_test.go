package http_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
)

// newUploadContext returns a gin context for a POST of body to target. It
// removes whatever form ParseUploadedFile leaves on the request when the test
// ends; registered first, that cleanup runs after any Close a test registers
// later, so no temp file is removed while it is still open (Windows).
func newUploadContext(t *testing.T, target, contentType string, body io.Reader) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, target, body)
	if contentType != "" {
		c.Request.Header.Set("Content-Type", contentType)
	}
	t.Cleanup(func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
	})
	return c
}

// uploadForm builds a multipart/form-data body with one file part of size
// bytes under field and a small "note" value. Each test sends at most one
// large part: mime/multipart combines several spilled parts into one temp
// file, and then Open no longer returns an *os.File.
func uploadForm(t *testing.T, field string, size int) (body *bytes.Buffer, contentType string, content []byte) {
	t.Helper()
	content = make([]byte, size)
	for i := range content {
		content[i] = byte(i % 251)
	}
	body = &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	if err := mw.WriteField("note", "hello"); err != nil {
		t.Fatalf("WriteField: %v", err)
	}
	part, err := mw.CreateFormFile(field, "big.bin")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("part.Write: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart Close: %v", err)
	}
	return body, mw.FormDataContentType(), content
}

func TestParseUploadedFile_UnparseableBody_ReturnsErrUploadTooLargeWithCause(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		// wantCause is the parse error the result must wrap; nil when the
		// cause is a multipart read error without a sentinel.
		wantCause error
	}{
		{name: "urlencoded form", contentType: "application/x-www-form-urlencoded", body: "a=b", wantCause: http.ErrNotMultipart},
		{name: "no content type", contentType: "", body: "a=b", wantCause: http.ErrNotMultipart},
		{name: "malformed media type", contentType: "not a media type", body: "a=b", wantCause: http.ErrNotMultipart},
		{name: "multipart/mixed", contentType: "multipart/mixed; boundary=x", body: "--x--\r\n", wantCause: http.ErrNotMultipart},
		{name: "multipart without boundary", contentType: "multipart/form-data", body: "--x--\r\n", wantCause: http.ErrMissingBoundary},
		{name: "broken multipart body", contentType: "multipart/form-data; boundary=x", body: "not multipart", wantCause: nil},
		{name: "media type with an invalid parameter", contentType: "multipart/form-data; boundary", body: "--x--\r\n", wantCause: http.ErrNotMultipart},
		{name: "multipart/form-data as a parameter only", contentType: "text/plain; type=multipart/form-data", body: "a=b", wantCause: http.ErrNotMultipart},
		{name: "empty multipart body", contentType: "multipart/form-data; boundary=x", body: "", wantCause: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newUploadContext(t, "/upload", tc.contentType, strings.NewReader(tc.body))

			_, _, err := httpinternal.ParseUploadedFile(c, 1<<20, "file")

			if !errors.Is(err, httpinternal.ErrUploadTooLarge) {
				t.Errorf("err = %v, want ErrUploadTooLarge", err)
			}
			if httpinternal.IsUploadBodyTooLarge(err) {
				t.Errorf("IsUploadBodyTooLarge(%v) = true, want false", err)
			}
			if tc.wantCause != nil && !errors.Is(err, tc.wantCause) {
				t.Errorf("err = %v, want it to wrap %v", err, tc.wantCause)
			}
		})
	}
}

func TestParseUploadedFile_MultipartFormDataVariants_AreAccepted(t *testing.T) {
	const fileBody = "--x\r\n" +
		"Content-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"hello\r\n" +
		"--x--\r\n"
	tests := []struct {
		name        string
		contentType string
	}{
		{name: "lower case", contentType: "multipart/form-data; boundary=x"},
		{name: "mixed case media type", contentType: "Multipart/Form-Data; boundary=x"},
		{name: "extra charset parameter", contentType: "multipart/form-data; charset=utf-8; boundary=x"},
		{name: "quoted boundary and spacing", contentType: `multipart/form-data ;  boundary="x"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newUploadContext(t, "/upload", tc.contentType, strings.NewReader(fileBody))

			file, header, err := httpinternal.ParseUploadedFile(c, 1<<20, "file")
			if err != nil {
				t.Fatalf("ParseUploadedFile: %v", err)
			}
			t.Cleanup(func() { _ = file.Close() })

			if header.Filename != "a.txt" {
				t.Errorf("header.Filename = %q, want %q", header.Filename, "a.txt")
			}
			got, err := io.ReadAll(file)
			if err != nil {
				t.Fatalf("read file: %v", err)
			}
			if string(got) != "hello" {
				t.Errorf("file content = %q, want %q", got, "hello")
			}
		})
	}
}

func TestParseUploadedFile_BodySizeAroundMaxSize_FailsOnlyAboveMaxSize(t *testing.T) {
	body, contentType, content := uploadForm(t, "file", 64<<10)
	raw := body.Bytes()
	headerEnd := int64(bytes.Index(raw, []byte("\r\n\r\n")))
	contentStart := int64(bytes.Index(raw, content[:64]))
	if headerEnd <= 0 || contentStart <= 0 {
		t.Fatal("could not locate the part headers and content in the form")
	}
	size := int64(len(raw))

	tests := []struct {
		name    string
		maxSize int64
		wantErr bool
	}{
		{name: "max size above the body", maxSize: size + 1, wantErr: false},
		{name: "max size exactly the body", maxSize: size, wantErr: false},
		{name: "max size one below the body", maxSize: size - 1, wantErr: true},
		{name: "max size cuts the file content", maxSize: contentStart + int64(len(content))/2, wantErr: true},
		{name: "max size cuts the first part headers", maxSize: headerEnd - 5, wantErr: true},
		{name: "max size zero", maxSize: 0, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newUploadContext(t, "/upload", contentType, bytes.NewReader(raw))

			file, _, err := httpinternal.ParseUploadedFile(c, tc.maxSize, "file")

			if !tc.wantErr {
				if err != nil {
					t.Fatalf("ParseUploadedFile: %v", err)
				}
				t.Cleanup(func() { _ = file.Close() })
				got, err := io.ReadAll(file)
				if err != nil {
					t.Fatalf("read file: %v", err)
				}
				if !bytes.Equal(got, content) {
					t.Errorf("file content differs from the upload (got %d bytes, want %d)", len(got), len(content))
				}
				return
			}
			if !errors.Is(err, httpinternal.ErrUploadTooLarge) {
				t.Errorf("err = %v, want ErrUploadTooLarge", err)
			}
			if !httpinternal.IsUploadBodyTooLarge(err) {
				t.Errorf("IsUploadBodyTooLarge(%v) = false, want true", err)
			}
		})
	}
}

func TestParseUploadedFile_PartSizeAtMultipartMaxMemory_SpillsOnlyAbove(t *testing.T) {
	tests := []struct {
		name       string
		size       int
		wantOnDisk bool
	}{
		{name: "part exactly MultipartMaxMemory stays in memory", size: httpinternal.MultipartMaxMemory, wantOnDisk: false},
		{name: "part one byte above MultipartMaxMemory spills to disk", size: httpinternal.MultipartMaxMemory + 1, wantOnDisk: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, contentType, content := uploadForm(t, "file", tc.size)
			c := newUploadContext(t, "/upload", contentType, body)

			file, header, err := httpinternal.ParseUploadedFile(c, httpinternal.MultipartMaxMemory+1<<20, "file")
			if err != nil {
				t.Fatalf("ParseUploadedFile: %v", err)
			}
			t.Cleanup(func() { _ = file.Close() })

			if _, onDisk := file.(*os.File); onDisk != tc.wantOnDisk {
				t.Errorf("file is %T, on disk = %v, want %v", file, onDisk, tc.wantOnDisk)
			}
			if header.Size != int64(len(content)) {
				t.Errorf("header.Size = %d, want %d", header.Size, len(content))
			}
			got, err := io.ReadAll(file)
			if err != nil {
				t.Fatalf("read file: %v", err)
			}
			if !bytes.Equal(got, content) {
				t.Errorf("file content differs from the upload (got %d bytes, want %d)", len(got), len(content))
			}
			if note := c.Request.PostForm.Get("note"); note != "hello" {
				t.Errorf(`PostForm["note"] = %q, want "hello"`, note)
			}
		})
	}
}

func TestParseUploadedFile_NoFilePartUnderField_ReturnsErrUploadMissingFile(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "form with no parts", body: "--x--\r\n"},
		{name: "plain value under the field", body: "--x\r\nContent-Disposition: form-data; name=\"file\"\r\n\r\nnot a file\r\n--x--\r\n"},
		{name: "file under the field name in another case", body: "--x\r\nContent-Disposition: form-data; name=\"File\"; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n"},
		{name: "part without a name", body: "--x\r\nContent-Disposition: form-data; filename=\"a.txt\"\r\n\r\nhello\r\n--x--\r\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newUploadContext(t, "/upload", "multipart/form-data; boundary=x", strings.NewReader(tc.body))

			file, _, err := httpinternal.ParseUploadedFile(c, 1<<20, "file")

			if file != nil {
				_ = file.Close()
				t.Errorf("file = %T, want nil", file)
			}
			if !errors.Is(err, httpinternal.ErrUploadMissingFile) {
				t.Errorf("err = %v, want ErrUploadMissingFile", err)
			}
			if errors.Is(err, httpinternal.ErrUploadTooLarge) {
				t.Errorf("err = %v, must not be ErrUploadTooLarge", err)
			}
		})
	}
}

func TestIsUploadBodyTooLarge_Errors_TrueOnlyForMaxBytesError(t *testing.T) {
	maxBytes := &http.MaxBytesError{Limit: 10}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "ErrUploadTooLarge alone", err: httpinternal.ErrUploadTooLarge, want: false},
		{name: "ErrUploadMissingFile", err: httpinternal.ErrUploadMissingFile, want: false},
		{name: "ErrUploadTooLarge wrapping ErrNotMultipart", err: fmt.Errorf("%w: %w", httpinternal.ErrUploadTooLarge, http.ErrNotMultipart), want: false},
		{name: "unrelated error", err: io.ErrUnexpectedEOF, want: false},
		{name: "bare MaxBytesError", err: maxBytes, want: true},
		{name: "ErrUploadTooLarge wrapping MaxBytesError", err: fmt.Errorf("%w: %w", httpinternal.ErrUploadTooLarge, maxBytes), want: true},
		{name: "MaxBytesError wrapped twice", err: fmt.Errorf("outer: %w", fmt.Errorf("multipart: NextPart: %w", maxBytes)), want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := httpinternal.IsUploadBodyTooLarge(tc.err); got != tc.want {
				t.Errorf("IsUploadBodyTooLarge(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// useTempDir points os.TempDir, where mime/multipart spills large parts, at a
// fresh directory and returns it.
func useTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	if got := os.TempDir(); got != dir {
		t.Fatalf("os.TempDir() = %q, want %q", got, dir)
	}
	return dir
}

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestParseUploadedFile_TempFiles_AreGoneAfterRejectionOrRemoveAll(t *testing.T) {
	const maxSize = httpinternal.MultipartMaxMemory + 8<<20
	tests := []struct {
		name     string
		target   string
		field    string
		partSize int
		// abortAfter, when above zero, makes the body fail with
		// io.ErrUnexpectedEOF after that many bytes, as when the client
		// goes away mid-upload.
		abortAfter       int64
		wantErr          error
		wantBodyTooLarge bool
	}{
		{name: "accepted upload, file closed, then RemoveAll", target: "/upload", field: "file", partSize: httpinternal.MultipartMaxMemory + 4<<20, wantErr: nil},
		{name: "file under another field", target: "/upload", field: "other", partSize: httpinternal.MultipartMaxMemory + 4<<20, wantErr: httpinternal.ErrUploadMissingFile},
		{name: "malformed query string", target: "/upload?a=%zz", field: "file", partSize: httpinternal.MultipartMaxMemory + 4<<20, wantErr: httpinternal.ErrUploadTooLarge},
		{name: "body over max size while spilling", target: "/upload", field: "file", partSize: httpinternal.MultipartMaxMemory + 16<<20, wantErr: httpinternal.ErrUploadTooLarge, wantBodyTooLarge: true},
		{name: "client aborts while spilling", target: "/upload", field: "file", partSize: httpinternal.MultipartMaxMemory + 4<<20, abortAfter: httpinternal.MultipartMaxMemory + 2<<20, wantErr: httpinternal.ErrUploadTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := useTempDir(t)
			form, contentType, _ := uploadForm(t, tc.field, tc.partSize)
			var body io.Reader = form
			if tc.abortAfter > 0 {
				body = io.MultiReader(io.LimitReader(form, tc.abortAfter), iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			c := newUploadContext(t, tc.target, contentType, body)

			file, _, err := httpinternal.ParseUploadedFile(c, maxSize, "file")

			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ParseUploadedFile: %v", err)
				}
				if names := tempFiles(t, dir); len(names) == 0 {
					t.Fatal("no temp file while the upload is open, want the part spilled into the temp dir")
				}
				if err := file.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if err := c.Request.MultipartForm.RemoveAll(); err != nil {
					t.Fatalf("RemoveAll after Close: %v", err)
				}
			} else {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if got := httpinternal.IsUploadBodyTooLarge(err); got != tc.wantBodyTooLarge {
					t.Errorf("IsUploadBodyTooLarge(%v) = %v, want %v", err, got, tc.wantBodyTooLarge)
				}
			}
			if names := tempFiles(t, dir); len(names) != 0 {
				t.Errorf("temp files left behind: %v", names)
			}
		})
	}
}

// countingReader counts the bytes read from it.
type countingReader struct {
	r io.Reader
	n int
}

func (cr *countingReader) Read(p []byte) (int, error) {
	n, err := cr.r.Read(p)
	cr.n += n
	return n, err
}

func TestParseUploadedFile_NonMultipartBody_IsRejectedBeforeReading(t *testing.T) {
	body := &countingReader{r: strings.NewReader("a=b")}
	c := newUploadContext(t, "/upload", "application/x-www-form-urlencoded", body)

	_, _, err := httpinternal.ParseUploadedFile(c, 1<<20, "file")

	if !errors.Is(err, httpinternal.ErrUploadTooLarge) {
		t.Errorf("err = %v, want ErrUploadTooLarge", err)
	}
	if body.n != 0 {
		t.Errorf("read %d bytes of the body, want 0", body.n)
	}
	if c.Request.PostForm != nil {
		t.Errorf("PostForm = %v, want nil (body not parsed)", c.Request.PostForm)
	}
}

func TestParseUploadedFile_Rejection_RemovesSpilledParts(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		field   string
		wantErr error
	}{
		{name: "file under another field", target: "/upload", field: "other", wantErr: httpinternal.ErrUploadMissingFile},
		{name: "malformed query string", target: "/upload?a=%zz", field: "file", wantErr: httpinternal.ErrUploadTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const maxSize = httpinternal.MultipartMaxMemory + 8<<20
			body, contentType, _ := uploadForm(t, tc.field, httpinternal.MultipartMaxMemory+4<<20)
			c := newUploadContext(t, tc.target, contentType, body)

			_, _, err := httpinternal.ParseUploadedFile(c, maxSize, "file")

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if c.Request.MultipartForm == nil {
				t.Fatal("MultipartForm = nil, want the parsed form left on the request")
			}
			parts := c.Request.MultipartForm.File[tc.field]
			if len(parts) != 1 {
				t.Fatalf("got %d parts named %q, want 1", len(parts), tc.field)
			}
			if f, err := parts[0].Open(); err == nil {
				_ = f.Close()
				t.Errorf("part %q still opens (%T) after the rejection, want it removed", tc.field, f)
			}
		})
	}
}

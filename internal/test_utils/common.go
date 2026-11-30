package test_utils

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CreateMultipartFile simulates a real file upload using multipart encoding
func CreateMultipartFile(filename string, content []byte) (multipart.File, string, error) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(content); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}

	reader := multipart.NewReader(body, writer.Boundary())
	form, err := reader.ReadForm(10 << 20)
	if err != nil {
		return nil, "", err
	}

	files := form.File["file"]
	if len(files) == 0 {
		return nil, "", fmt.Errorf("no file found in form")
	}

	f, err := files[0].Open()
	return f, files[0].Filename, err
}

func WriteFile(t *testing.T, base, rel, content string) string {
	t.Helper()
	abs := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return abs
}

func FixturePath(t *testing.T, rel string, candidates ...string) string {
	t.Helper()

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	for _, candidate := range candidates {
		abs := filepath.Join(wd, candidate, rel)
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs
		}
	}

	t.Fatalf("fixture path not found for %q from working directory %q", rel, wd)
	return ""
}

func WrapCloseWithErrorCheck(closer func() error, t *testing.T) {
	t.Helper()
	err := closer()
	if err != nil {
		t.Fatalf("failed to close resource: %v", err)
	}
}

// FileURL returns a file:// URL for the absolute directory dir that go-git
// accepts on every OS. A Windows path has no leading slash ("C:\x" becomes
// "C:/x"), so it needs a third slash to keep the authority empty (#1698).
func FileURL(dir string) string {
	p := filepath.ToSlash(dir)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

// UseTempDir points os.TempDir, where mime/multipart spills large upload
// parts, at a fresh directory and returns it. It sets the environment, so
// the calling test must not run in parallel.
func UseTempDir(t *testing.T) string {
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

// DirEntryNames returns the names of the entries in dir.
func DirEntryNames(t *testing.T, dir string) []string {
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

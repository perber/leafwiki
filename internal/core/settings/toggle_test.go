package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

const testToggleFile = "toggle.json"

func newTestToggle(t *testing.T, dir string) *Toggle {
	t.Helper()
	tg, err := NewToggle(dir, testToggleFile)
	if err != nil {
		t.Fatalf("NewToggle err: %v", err)
	}
	return tg
}

func TestToggle_NewMissingFile_IsOffAndNotEnvManaged(t *testing.T) {
	tg := newTestToggle(t, t.TempDir())

	if tg.Enabled() {
		t.Fatal("Enabled() = true, want false when the file is absent")
	}
	if tg.EnvManaged() {
		t.Fatal("EnvManaged() = true, want false for a file-backed toggle")
	}
}

func TestToggle_Set_PersistsAcrossReconstruction(t *testing.T) {
	tests := []struct {
		name  string
		steps []bool
	}{
		{name: "switched on", steps: []bool{true}},
		{name: "switched on then off", steps: []bool{true, false}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tg := newTestToggle(t, dir)
			want := false
			for _, v := range tc.steps {
				if err := tg.Set(v); err != nil {
					t.Fatalf("Set(%v) err: %v", v, err)
				}
				if got := tg.Enabled(); got != v {
					t.Fatalf("Enabled() right after Set(%v) = %v", v, got)
				}
				want = v
			}

			if got := newTestToggle(t, dir).Enabled(); got != want {
				t.Fatalf("Enabled() after reopen = %v, want %v", got, want)
			}
		})
	}
}

func TestToggle_Set_WritesEnabledJSONWithModeSixHundred(t *testing.T) {
	dir := t.TempDir()
	tg := newTestToggle(t, dir)
	if err := tg.Set(true); err != nil {
		t.Fatalf("Set(true) err: %v", err)
	}

	path := filepath.Join(dir, testToggleFile)
	// Windows has no Unix permission bits (#1698).
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat err: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("file perm = %o, want 0600", perm)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile err: %v", err)
	}
	if got, want := string(raw), "{\n  \"enabled\": true\n}"; got != want {
		t.Fatalf("file content = %q, want %q", got, want)
	}
}

func TestToggle_Reload_PicksUpExternalFileChange(t *testing.T) {
	dir := t.TempDir()
	tg := newTestToggle(t, dir)

	if err := os.WriteFile(filepath.Join(dir, testToggleFile), []byte(`{"enabled": true}`), 0o600); err != nil {
		t.Fatalf("write external file: %v", err)
	}
	if tg.Enabled() {
		t.Fatal("Enabled() = true before Reload, want the cached false")
	}
	if err := tg.Reload(); err != nil {
		t.Fatalf("Reload err: %v", err)
	}
	if !tg.Enabled() {
		t.Fatal("Enabled() = false after Reload, want true from the new file")
	}
}

func TestToggle_NewCorruptFile_ReturnsError(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "not json", content: "not json"},
		{name: "empty file", content: ""},
		{name: "string instead of bool", content: `{"enabled":"yes"}`},
		{name: "number instead of bool", content: `{"enabled":1}`},
		{name: "array instead of object", content: `[true]`},
		{name: "UTF-8 byte order mark", content: "\xef\xbb\xbf{\"enabled\":true}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, testToggleFile), []byte(tc.content), 0o600); err != nil {
				t.Fatalf("write corrupt file: %v", err)
			}
			if _, err := NewToggle(dir, testToggleFile); err == nil {
				t.Fatal("NewToggle err = nil, want a parse error for an unparseable file")
			}
		})
	}
}

func TestToggle_NewParseableFile_ReadsEnabled(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{name: "explicit false", content: `{"enabled":false}`, want: false},
		{name: "JSON null", content: `null`, want: false},
		{name: "empty object", content: `{}`, want: false},
		{name: "unknown field ignored", content: `{"enabled":true,"extra":1}`, want: true},
		{name: "key matched case-insensitively", content: `{"Enabled":true}`, want: true},
		{name: "surrounding whitespace", content: "  {\"enabled\": true}  \n", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, testToggleFile), []byte(tc.content), 0o600); err != nil {
				t.Fatalf("write file: %v", err)
			}
			if got := newTestToggle(t, dir).Enabled(); got != tc.want {
				t.Fatalf("Enabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToggle_ReloadMissingFile_KeepsCachedValue(t *testing.T) {
	dir := t.TempDir()
	tg := newTestToggle(t, dir)
	if err := tg.Set(true); err != nil {
		t.Fatalf("Set(true) err: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, testToggleFile)); err != nil {
		t.Fatalf("remove file: %v", err)
	}

	// A restore leaves items absent from the snapshot untouched, so a missing
	// file on Reload is not a reason to switch off.
	if err := tg.Reload(); err != nil {
		t.Fatalf("Reload err = %v, want nil for a missing file", err)
	}
	if !tg.Enabled() {
		t.Fatal("Enabled() = false after Reload of a removed file, want the cached true")
	}
}

func TestToggle_SetWriteFails_ReturnsErrorAndKeepsValue(t *testing.T) {
	tests := []struct {
		name string
		// setup returns the toggle and the value it holds before the failing Set.
		setup func(t *testing.T) (*Toggle, bool)
	}{
		{
			name: "file path is a directory",
			setup: func(t *testing.T) (*Toggle, bool) {
				dir := t.TempDir()
				tg := newTestToggle(t, dir)
				if err := tg.Set(true); err != nil {
					t.Fatalf("Set(true) err: %v", err)
				}
				path := filepath.Join(dir, testToggleFile)
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove file: %v", err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatalf("mkdir at file path: %v", err)
				}
				return tg, true
			},
		},
		{
			name: "storage directory missing",
			setup: func(t *testing.T) (*Toggle, bool) {
				return newTestToggle(t, filepath.Join(t.TempDir(), "missing", "deeper")), false
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tg, before := tc.setup(t)

			err := tg.Set(!before)
			if err == nil {
				t.Fatalf("Set(%v) err = nil, want a write error", !before)
			}
			if errors.Is(err, ErrEnvManaged) {
				t.Fatalf("Set(%v) err = %v, want a write error, not ErrEnvManaged", !before, err)
			}
			if got := tg.Enabled(); got != before {
				t.Fatalf("Enabled() after a failed Set = %v, want the unchanged %v", got, before)
			}
		})
	}
}

func TestToggle_ConcurrentSetEnabledReload_EndsConsistentWithFile(t *testing.T) {
	dir := t.TempDir()
	tg := newTestToggle(t, dir)

	var wg sync.WaitGroup
	errs := make(chan error, 60)
	for i := 0; i < 20; i++ {
		wg.Add(3)
		go func(v bool) {
			defer wg.Done()
			if err := tg.Set(v); err != nil {
				errs <- fmt.Errorf("Set(%v): %w", v, err)
			}
		}(i%2 == 0)
		go func() { defer wg.Done(); _ = tg.Enabled() }()
		go func() {
			defer wg.Done()
			if err := tg.Reload(); err != nil {
				errs <- fmt.Errorf("Reload: %w", err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		// An atomic write must never expose a partial file to a reader.
		t.Errorf("concurrent call failed: %v", err)
	}

	if got, want := tg.Enabled(), newTestToggle(t, dir).Enabled(); got != want {
		t.Fatalf("Enabled() = %v after concurrent use, but the file holds %v", got, want)
	}
}

func TestToggle_ReloadCorruptFile_ReturnsErrorAndKeepsValue(t *testing.T) {
	dir := t.TempDir()
	tg := newTestToggle(t, dir)
	if err := tg.Set(true); err != nil {
		t.Fatalf("Set(true) err: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, testToggleFile), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	if err := tg.Reload(); err == nil {
		t.Fatal("Reload err = nil, want a parse error for an unparseable file")
	}
	if !tg.Enabled() {
		t.Fatal("Enabled() = false after a failed Reload, want the cached true")
	}
}

func TestFixedToggle_Set_ReturnsErrEnvManagedAndKeepsValue(t *testing.T) {
	tests := []struct {
		name   string
		pinned bool
	}{
		{name: "pinned on", pinned: true},
		{name: "pinned off", pinned: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pinned := tc.pinned
			tg := NewFixedToggle(pinned)

			if !tg.EnvManaged() {
				t.Fatal("EnvManaged() = false, want true for a fixed toggle")
			}
			if err := tg.Set(!pinned); !errors.Is(err, ErrEnvManaged) {
				t.Fatalf("Set(%v) err = %v, want ErrEnvManaged", !pinned, err)
			}
			if err := tg.Reload(); err != nil {
				t.Fatalf("Reload err = %v, want nil", err)
			}
			if got := tg.Enabled(); got != pinned {
				t.Fatalf("Enabled() = %v, want the pinned %v", got, pinned)
			}
		})
	}
}

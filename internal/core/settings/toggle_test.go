package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, testToggleFile), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if _, err := NewToggle(dir, testToggleFile); err == nil {
		t.Fatal("NewToggle err = nil, want a parse error for an unparseable file")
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

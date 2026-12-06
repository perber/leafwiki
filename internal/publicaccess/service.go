// Package publicaccess owns the "public mode" flag: whether unauthenticated
// visitors may read every page.
//
// It has two modes, chosen once at construction, mirroring the env- vs
// settings-managed split internal/backup uses for git backup. Both are
// carried as a single settings.Toggle:
//
//   - env-managed (NewEnvManaged): a fixed toggle pinned by
//     --public-access / LEAFWIKI_PUBLIC_ACCESS, or forced true by
//     --disable-auth. Enabled() returns that fixed value, SetEnabled always
//     fails with ErrCodeEnvManaged, and no file is ever touched. The Settings
//     UI shows a status-only view for these instances.
//   - settings-managed (NewSettingsManaged): a file-backed toggle living in
//     <storageDir>/public-access.json ({"enabled": …}, mode 0600) that an
//     admin can toggle at runtime with no restart. A missing file means
//     disabled.
package publicaccess

import (
	"errors"
	"fmt"

	"github.com/perber/wiki/internal/core/settings"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
)

// configFile is the public-access file in the data directory. The name is
// part of the snapshot format, so it must not change.
const configFile = "public-access.json"

// Service is the process-wide holder of the current public-access flag. All
// methods are safe for concurrent use — settings.Toggle provides the locking.
// Service only adds the localized errors the HTTP layer maps.
type Service struct {
	toggle *settings.Toggle
}

// NewEnvManaged returns a Service pinned to enabled; SetEnabled/Reload are
// inert. Used when --public-access / LEAFWIKI_PUBLIC_ACCESS is set or
// --disable-auth forces public mode on.
func NewEnvManaged(enabled bool) *Service {
	return &Service{toggle: settings.NewFixedToggle(enabled)}
}

// NewSettingsManaged returns a Service whose flag is read from (and written
// back to) <storageDir>/public-access.json. The initial value is whatever the
// file currently holds; a missing file means disabled.
func NewSettingsManaged(storageDir string) (*Service, error) {
	toggle, err := settings.NewToggle(storageDir, configFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read public-access config: %w", err)
	}
	return &Service{toggle: toggle}, nil
}

// Enabled reports whether anonymous read access is currently allowed.
func (s *Service) Enabled() bool {
	return s.toggle.Enabled()
}

// EnvManaged reports whether the flag is pinned by environment configuration
// (and therefore read-only in the Settings UI). Immutable after construction.
func (s *Service) EnvManaged() bool {
	return s.toggle.EnvManaged()
}

// SetEnabled persists a new value and updates the in-memory cache. It returns
// a *LocalizedError with code ErrCodeEnvManaged on an env-managed instance.
func (s *Service) SetEnabled(enabled bool) error {
	switch err := s.toggle.Set(enabled); {
	case errors.Is(err, settings.ErrEnvManaged):
		return errEnvManaged()
	case err != nil:
		return sharederrors.NewLocalizedError(
			"public_access_update_failed",
			"Failed to update public access mode",
			"failed to persist public-access config",
			err,
		)
	}
	return nil
}

// Reload re-reads public-access.json into the in-memory cache. Called after a
// restore swaps in a different data dir. A no-op (nil) for env-managed
// instances, which have no file.
func (s *Service) Reload() error {
	if err := s.toggle.Reload(); err != nil {
		return fmt.Errorf("failed to reload public-access config: %w", err)
	}
	return nil
}

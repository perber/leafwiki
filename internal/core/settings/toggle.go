package settings

// toggleFile is the on-disk shape of every toggle file. One field per file
// keeps each runtime switch independently restorable and lets a new switch
// get its own file instead of growing a shared one.
type toggleFile struct {
	Enabled bool `json:"enabled"`
}

// toggleFilePerm is the mode of every toggle file. A switch carries no
// secret, but keeping every switch file owner-only means no toggle is ever
// more readable than the most sensitive one.
const toggleFilePerm = 0o600

// Toggle is a boolean instance switch that is either changeable at runtime
// (persisted as {"enabled": …} in a JSON file in the data directory) or pinned by a flag / env var. It bundles the env- vs
// settings-managed split so each on/off feature doesn't rebuild it on top of
// Value. All methods are safe for concurrent use.
type Toggle struct {
	val Value[toggleFile]
}

var _ Reloadable = (*Toggle)(nil)

// NewToggle returns a file-backed Toggle for <dir>/<filename>, loaded from
// the current file. A file missing at start means off; an unparseable one is
// an error, so a corrupt switch never silently falls back to a default. A
// file that goes missing later (e.g. a restored snapshot without it) keeps
// the current value on Reload, as Store does.
func NewToggle(dir, filename string) (*Toggle, error) {
	st, err := New(dir, filename, toggleFilePerm, toggleFile{}, nil)
	if err != nil {
		return nil, err
	}
	return &Toggle{val: Managed[toggleFile]{Store: st}}, nil
}

// NewFixedToggle returns a Toggle pinned to enabled. It has no file: Set
// fails with ErrEnvManaged and Reload is a no-op.
func NewFixedToggle(enabled bool) *Toggle {
	return &Toggle{val: NewFixed(toggleFile{Enabled: enabled})}
}

// Enabled reports whether the switch is on.
func (t *Toggle) Enabled() bool {
	return t.val.Get().Enabled
}

// EnvManaged reports whether the switch is pinned by a flag / env var.
func (t *Toggle) EnvManaged() bool {
	return t.val.EnvManaged()
}

// Set persists enabled. It returns ErrEnvManaged, unwrapped, for a pinned
// toggle so the caller can map it to its own domain error with errors.Is.
func (t *Toggle) Set(enabled bool) error {
	return t.val.Put(toggleFile{Enabled: enabled})
}

// Reload re-reads the file after a restore swapped it in place; a no-op for
// a pinned toggle.
func (t *Toggle) Reload() error {
	return t.val.Reload()
}

package pagedisplay

import "encoding/json"

// Settings holds every instance-wide page display setting. The JSON tags are
// the field names GET /api/config exposes (see ConfigFields), so a new
// setting added here reaches the frontend without touching the HTTP layer.
type Settings struct {
	// AlwaysShowToc reports whether the TOC should always be shown,
	// regardless of heading count.
	AlwaysShowToc bool `json:"alwaysShowToc"`
	// ContentWidth is the page reading-column width, one of ContentWidths().
	ContentWidth string `json:"contentWidth"`
	// ShowSubpageCount reports whether the tree and the section overview
	// show how many direct subpages a section has. The frontend counts the
	// children of its own (already visibility-filtered) tree.
	ShowSubpageCount bool `json:"showSubpageCount"`
	// ShowPanelHighlights and ShowPanelAttachments report whether the page
	// side panel (and its dropdown) list the page's highlights and its
	// attachments. Both are shown unless an admin hid them.
	ShowPanelHighlights  bool `json:"showPanelHighlights"`
	ShowPanelAttachments bool `json:"showPanelAttachments"`
}

// Defaults returns the settings of an instance nobody has changed yet.
func Defaults() Settings {
	return Settings{
		ContentWidth:         ContentWidthDefault,
		ShowPanelHighlights:  true,
		ShowPanelAttachments: true,
	}
}

// ConfigFields returns the settings as the flat key/value pairs that
// GET /api/config merges into its response, keyed by the JSON tags above.
func (s Settings) ConfigFields() map[string]any {
	// Settings holds only plain bool/string fields, so neither call can fail.
	data, _ := json.Marshal(s)
	fields := map[string]any{}
	_ = json.Unmarshal(data, &fields)
	return fields
}

// Provider is the read-only view of the page display settings that the HTTP
// layer depends on. *Service implements it; so does the value returned by
// Fixed. It is a ConfigFieldsProvider of the router, so GET /api/config
// carries the current settings.
type Provider interface {
	// Settings returns the current page display settings.
	Settings() Settings
	// ConfigFields returns Settings().ConfigFields().
	ConfigFields() map[string]any
}

// Fixed returns a Provider pinned to a compile-time value, for the router's
// default (no Service configured) and for tests.
func Fixed(s Settings) Provider { return fixedProvider(s) }

type fixedProvider Settings

func (f fixedProvider) Settings() Settings { return Settings(f) }

func (f fixedProvider) ConfigFields() map[string]any { return f.Settings().ConfigFields() }

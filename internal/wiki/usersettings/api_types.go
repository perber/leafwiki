package usersettings

import (
	"time"

	coreusersettings "github.com/perber/wiki/internal/usersettings"
)

// ─── DTO types ───────────────────────────────────────────────────────────────

// UpdateUserSettingsRequest is the body of PUT /api/user-settings. Every
// field is optional: an omitted or null field keeps its current value.
//
// The enums tags list the values the service accepts; a test keeps them equal
// to the allowed lists of internal/usersettings.
type UpdateUserSettingsRequest struct {
	// Language is the UI language.
	Language *string `json:"language,omitempty" enums:"de,en,es,fr,zh"`
	// AutoSave turns saving while editing on or off.
	AutoSave *bool `json:"autoSave,omitempty"`
	// DateFormat is how dates are shown; locale follows the UI language.
	DateFormat *string `json:"dateFormat,omitempty" enums:"dmy_dot,dmy_slash,iso,locale,mdy_slash"`
	// TimeFormat is how times are shown; locale follows the UI language.
	TimeFormat *string `json:"timeFormat,omitempty" enums:"12h,24h,locale"`
}

// UserSettingsResponse is the body of GET and PUT /api/user-settings: the
// caller's settings. It keeps the store model of internal/usersettings out of
// the public contract. The fields are in the order of that UserSettings, which
// the handlers answered with before, so the bytes on the wire are unchanged.
type UserSettingsResponse struct {
	// UserID is the ID of the caller the settings belong to.
	UserID string `json:"userId"`
	// Language is the UI language, en until the user saves another one.
	Language string `json:"language"`
	// AutoSave is whether saving while editing is on, true until the user
	// turns it off.
	AutoSave bool `json:"autoSave"`
	// DateFormat is how dates are shown, locale (follow the UI language)
	// until the user saves another one.
	DateFormat string `json:"dateFormat"`
	// TimeFormat is how times are shown, locale (follow the UI language)
	// until the user saves another one.
	TimeFormat string `json:"timeFormat"`
	// UpdatedAt is when the settings were last saved, RFC 3339 in UTC with
	// fractional seconds; 0001-01-01T00:00:00Z while they never were.
	UpdatedAt time.Time `json:"updatedAt"`
}

// ─── DTO mapper functions ─────────────────────────────────────────────────────

// userSettingsResponse maps the stored settings to their public JSON shape.
func userSettingsResponse(s *coreusersettings.UserSettings) UserSettingsResponse {
	return UserSettingsResponse{
		UserID:     s.UserID,
		Language:   s.Language,
		AutoSave:   s.AutoSave,
		DateFormat: s.DateFormat,
		TimeFormat: s.TimeFormat,
		UpdatedAt:  s.UpdatedAt,
	}
}

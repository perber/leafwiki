package usersettings

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	coreusersettings "github.com/perber/wiki/internal/usersettings"
)

// TestUserSettingsResponse_Marshal_MatchesStoredSettings proves the named model
// marshals to the same bytes as the UserSettings of internal/usersettings the
// handlers answered with before.
func TestUserSettingsResponse_Marshal_MatchesStoredSettings(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*60*60)

	tests := []struct {
		name     string
		settings *coreusersettings.UserSettings
	}{
		{"defaults", coreusersettings.DefaultUserSettings("user-1")},
		{"saved in UTC with nanoseconds", &coreusersettings.UserSettings{
			UserID: "user-1", Language: "de", AutoSave: false, DateFormat: "iso", TimeFormat: "24h",
			UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC),
		}},
		{"time in another zone", &coreusersettings.UserSettings{
			UserID: "user-2", Language: "fr", AutoSave: true, DateFormat: "dmy_dot", TimeFormat: "12h",
			UpdatedAt: time.Date(2026, 1, 2, 5, 4, 5, 0, zone),
		}},
		{"HTML-special and unicode values", &coreusersettings.UserSettings{
			UserID: "<b>&ü", Language: "日本", DateFormat: `"`, TimeFormat: `\`,
		}},
		{"empty", &coreusersettings.UserSettings{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(userSettingsResponse(tt.settings))
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			legacy, err := json.Marshal(tt.settings)
			if err != nil {
				t.Fatalf("Marshal stored settings: %v", err)
			}
			if !bytes.Equal(got, legacy) {
				t.Errorf("named model = %s, differs from stored settings %s", got, legacy)
			}
		})
	}
}

// TestUpdateUserSettingsRequest_Unmarshal_KeepsWireNames keeps the wire names
// of the anonymous struct handleUpdateUserSettings bound before, and that an
// omitted or null field stays nil.
func TestUpdateUserSettingsRequest_Unmarshal_KeepsWireNames(t *testing.T) {
	str := func(s string) *string { return &s }
	off := false

	tests := []struct {
		name, body string
		want       UpdateUserSettingsRequest
	}{
		{"every field", `{"language":"de","autoSave":false,"dateFormat":"iso","timeFormat":"24h"}`,
			UpdateUserSettingsRequest{Language: str("de"), AutoSave: &off, DateFormat: str("iso"), TimeFormat: str("24h")}},
		{"omitted fields", `{"language":"fr"}`, UpdateUserSettingsRequest{Language: str("fr")}},
		{"null fields", `{"language":null,"autoSave":null,"dateFormat":null,"timeFormat":null}`, UpdateUserSettingsRequest{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got UpdateUserSettingsRequest
			if err := json.Unmarshal([]byte(tt.body), &got); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestUpdateUserSettingsRequest_Enums_MatchAllowedValues keeps the enums the
// API docs list equal to the values the service accepts. It fails fast,
// without regenerating the spec; TestAPIDocs_UserSettings_DescribeOperations
// in internal/http ties the published spec itself to the service.
func TestUpdateUserSettingsRequest_Enums_MatchAllowedValues(t *testing.T) {
	typ := reflect.TypeFor[UpdateUserSettingsRequest]()

	tests := []struct {
		field string
		want  []string
	}{
		{"Language", coreusersettings.AllowedLanguages()},
		{"DateFormat", coreusersettings.AllowedDateFormats()},
		{"TimeFormat", coreusersettings.AllowedTimeFormats()},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			f, ok := typ.FieldByName(tt.field)
			if !ok {
				t.Fatalf("no field %s", tt.field)
			}
			if got, want := f.Tag.Get("enums"), strings.Join(tt.want, ","); got != want {
				t.Errorf("enums = %q, want %q", got, want)
			}
		})
	}
}

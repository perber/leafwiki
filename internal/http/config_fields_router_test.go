package http_test

import (
	"testing"

	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/test_utils"
)

// staticConfigFields is a ConfigFieldsProvider with fixed fields.
type staticConfigFields map[string]any

func (s staticConfigFields) ConfigFields() map[string]any { return s }

// Every registered ConfigFieldsProvider reaches /api/config next to the
// built-in fields, so a feature adds its fields without touching the handler.
func TestConfigEndpoint_MergesEveryConfigFieldsProvider(t *testing.T) {
	w := createWikiTestInstance(t)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
		o.ConfigFields = []httpinternal.ConfigFieldsProvider{
			staticConfigFields{"featureA": "a", "publicAccess": true},
			staticConfigFields{"featureB": true},
		}
	})

	cfg := readConfigJSON(t, router)
	tests := []struct {
		name string
		key  string
		want any
	}{
		{name: "first provider", key: "featureA", want: "a"},
		{name: "second provider", key: "featureB", want: true},
		{name: "built-in field wins over a provider", key: "publicAccess", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfg[tc.key]; got != tc.want {
				t.Fatalf("/api/config[%s] = %v, want %v", tc.key, got, tc.want)
			}
		})
	}
}

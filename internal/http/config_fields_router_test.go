package http_test

import (
	"reflect"
	"testing"

	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/iframeembed"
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

// The frontend reads the iframe host allowlist from /api/config; an empty
// list arrives as [] so the client never has to tell null from empty.
func TestConfigEndpoint_IframeAllowedHosts_AreSentAsJSONArray(t *testing.T) {
	w := createWikiTestInstance(t)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	tests := []struct {
		name  string
		hosts []string
		want  []any
	}{
		{name: "empty allowlist", hosts: nil, want: []any{}},
		{name: "configured hosts", hosts: []string{"www.youtube-nocookie.com", "player.vimeo.com"}, want: []any{"www.youtube-nocookie.com", "player.vimeo.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			router := newTestRouter(w, func(o *httpinternal.RouterOptions) {
				o.ConfigFields = []httpinternal.ConfigFieldsProvider{iframeembed.Fixed(tc.hosts)}
			})
			if got := readConfigJSON(t, router)["iframeAllowedHosts"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("/api/config[iframeAllowedHosts] = %#v, want %#v", got, tc.want)
			}
		})
	}
}

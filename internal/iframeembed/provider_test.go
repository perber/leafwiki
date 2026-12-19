package iframeembed

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestFixed_AllowedHosts_ReturnsACopy(t *testing.T) {
	hosts := []string{"player.vimeo.com"}
	p := Fixed(hosts)
	hosts[0] = "changed.example"
	got := p.AllowedHosts()
	if !slices.Equal(got, []string{"player.vimeo.com"}) {
		t.Fatalf("AllowedHosts() = %q after the caller changed its slice", got)
	}
	got[0] = "changed.example"
	if again := p.AllowedHosts(); !slices.Equal(again, []string{"player.vimeo.com"}) {
		t.Fatalf("AllowedHosts() = %q after a caller changed the returned slice", again)
	}
}

// The frontend reads iframeAllowedHosts from /api/config as a JSON array; an
// empty allowlist must be [] rather than null.
func TestFixed_ConfigFields_ExposeHostsAsJSONArray(t *testing.T) {
	tests := []struct {
		name  string
		hosts []string
		want  string
	}{
		{name: "nil allowlist", hosts: nil, want: `{"iframeAllowedHosts":[]}`},
		{name: "empty allowlist", hosts: []string{}, want: `{"iframeAllowedHosts":[]}`},
		{name: "two hosts", hosts: []string{"player.vimeo.com", "www.youtube-nocookie.com"}, want: `{"iframeAllowedHosts":["player.vimeo.com","www.youtube-nocookie.com"]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(Fixed(tc.hosts).ConfigFields())
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(data) != tc.want {
				t.Fatalf("ConfigFields() = %s, want %s", data, tc.want)
			}
		})
	}
}

// The shell's frame-src lists every allowed host over https only.
func TestFixed_FrameSources_AreHTTPSOrigins(t *testing.T) {
	tests := []struct {
		name  string
		hosts []string
		want  []string
	}{
		{name: "no hosts", hosts: nil, want: []string{}},
		{name: "two hosts", hosts: []string{"player.vimeo.com", "www.youtube-nocookie.com"}, want: []string{"https://player.vimeo.com", "https://www.youtube-nocookie.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Fixed(tc.hosts).FrameSources(); !slices.Equal(got, tc.want) {
				t.Fatalf("FrameSources() = %q, want %q", got, tc.want)
			}
		})
	}
}

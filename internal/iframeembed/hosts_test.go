package iframeembed

import (
	"slices"
	"strings"
	"testing"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
)

func TestParseHosts_ValidLists_ReturnNormalizedHosts(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "empty means no hosts", raw: "", want: []string{}},
		{name: "only separators means no hosts", raw: " , ,", want: []string{}},
		{name: "single host", raw: "www.youtube-nocookie.com", want: []string{"www.youtube-nocookie.com"}},
		{name: "comma separated with spaces", raw: " player.vimeo.com , www.youtube-nocookie.com ", want: []string{"player.vimeo.com", "www.youtube-nocookie.com"}},
		{name: "uppercase is lowercased", raw: "Player.Vimeo.COM", want: []string{"player.vimeo.com"}},
		{name: "trailing dot is stripped", raw: "player.vimeo.com.", want: []string{"player.vimeo.com"}},
		{name: "duplicates collapse, first order kept", raw: "b.example,a.example,B.example.", want: []string{"b.example", "a.example"}},
		{name: "punycode label", raw: "xn--bcher-kva.example", want: []string{"xn--bcher-kva.example"}},
		{name: "single label intranet host", raw: "intranet", want: []string{"intranet"}},
		{name: "hyphen inside a label", raw: "my-embeds.example-host.org", want: []string{"my-embeds.example-host.org"}},
		{name: "63-character label", raw: strings.Repeat("a", 63) + ".example", want: []string{strings.Repeat("a", 63) + ".example"}},
		{name: "253-character name", raw: name253(), want: []string{name253()}},
		{name: "tabs and newlines around entries", raw: "\ta.example\n,\r\nb.example\t", want: []string{"a.example", "b.example"}},
		{name: "duplicates beyond the limit collapse before counting", raw: manyHosts(MaxHosts) + "," + manyHosts(MaxHosts), want: strings.Split(manyHosts(MaxHosts), ",")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseHosts(tc.raw)
			if err != nil {
				t.Fatalf("ParseHosts(%q) error = %v", tc.raw, err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ParseHosts(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestParseHosts_InvalidEntries_FailWithInvalidHostCode(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "scheme", raw: "https://www.youtube.com"},
		{name: "path", raw: "www.youtube.com/embed"},
		{name: "port", raw: "www.youtube.com:443"},
		{name: "wildcard", raw: "*.youtube.com"},
		{name: "userinfo", raw: "user@www.youtube.com"},
		{name: "query", raw: "www.youtube.com?x=1"},
		{name: "fragment", raw: "www.youtube.com#x"},
		{name: "space inside", raw: "www.you tube.com"},
		{name: "underscore", raw: "my_host.example"},
		{name: "non-ASCII", raw: "bücher.example"},
		{name: "non-ASCII that lowercases to ASCII", raw: "\u212Aelvin.example"},
		{name: "punycode that does not decode", raw: "xn--a.example"},
		{name: "punycode with invalid digits", raw: "xn--zz.example"},
		{name: "empty punycode label", raw: "xn--.example"},
		{name: "invalid punycode in the last label", raw: "xn--bcher-kva.xn--a"},
		{name: "leading hyphen in a label", raw: "-bad.example"},
		{name: "trailing hyphen in a label", raw: "bad-.example"},
		{name: "empty label", raw: "a..example"},
		{name: "leading dot", raw: ".example.com"},
		{name: "only a dot", raw: "."},
		{name: "64-character label", raw: strings.Repeat("a", 64) + ".example"},
		{name: "254-character name", raw: "a" + name253()},
		{name: "IPv4 address", raw: "192.168.0.1"},
		{name: "numeric last label", raw: "host.123"},
		{name: "IPv6 address", raw: "[::1]"},
		{name: "IPv6 address without brackets", raw: "::1"},
		{name: "hex IPv4 address", raw: "0x7f"},
		{name: "hex last label read as IPv4", raw: "foo.0x7f"},
		{name: "bare hex prefix read as IPv4", raw: "0x"},
		{name: "CRLF header injection", raw: "a.example\r\nX-Injected: 1"},
		{name: "CSP directive injection", raw: "a.example; script-src *"},
		{name: "CSP wildcard source", raw: "*"},
		{name: "CSP scheme source", raw: "https:"},
		{name: "CSP keyword source", raw: "'self'"},
		{name: "tab inside", raw: "a.\texample"},
		{name: "NUL byte", raw: "a.example\x00"},
		{name: "percent-encoded dot", raw: "a%2eexample"},
		{name: "backslash", raw: "a.example\\evil"},
		{name: "full-width dot", raw: "a\u3002example"},
		{name: "one bad entry fails the list", raw: "www.youtube-nocookie.com,bad_host"},
		{name: "51 entries", raw: manyHosts(51)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseHosts(tc.raw)
			if err == nil {
				t.Fatalf("ParseHosts(%q) = %q, want an error", tc.raw, got)
			}
			localized, ok := sharederrors.AsLocalizedError(err)
			if !ok || localized.Code != ErrCodeInvalidHost {
				t.Fatalf("ParseHosts(%q) error = %v, want LocalizedError %s", tc.raw, err, ErrCodeInvalidHost)
			}
		})
	}
}

func TestParseHosts_FiftyEntries_AreAllowed(t *testing.T) {
	got, err := ParseHosts(manyHosts(MaxHosts))
	if err != nil {
		t.Fatalf("ParseHosts(%d hosts) error = %v", MaxHosts, err)
	}
	if len(got) != MaxHosts {
		t.Fatalf("ParseHosts(%d hosts) returned %d hosts", MaxHosts, len(got))
	}
}

// name253 is a valid host name of exactly 253 characters.
func name253() string {
	label := strings.Repeat("a", 62)
	// 4 labels of 62 + 3 dots = 251, plus ".b" = 253.
	return strings.Join([]string{label, label, label, label}, ".") + ".b"
}

func manyHosts(n int) string {
	hosts := make([]string, n)
	for i := range hosts {
		hosts[i] = "h" + strings.Repeat("x", i) + ".example"
	}
	return strings.Join(hosts, ",")
}

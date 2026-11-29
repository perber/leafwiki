package http_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	wikihttp "github.com/perber/wiki/internal/http"
)

// frameSources is a FrameSourceProvider with fixed sources.
type frameSources []string

func (f frameSources) FrameSources() []string { return f }

func TestShellCSP_Options_BuildsDocumentPolicy(t *testing.T) {
	const base = "object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"
	const withScript = "script-src 'self'; frame-src 'self'; " + base
	video := frameSources{"https://www.youtube-nocookie.com", "https://player.vimeo.com"}

	for _, tc := range []struct {
		name string
		opts wikihttp.RouterOptions
		want string
	}{
		{"default", wikihttp.RouterOptions{}, withScript},
		{"base path does not change the policy", wikihttp.RouterOptions{BasePath: "/wiki"}, withScript},
		{"frame sources are allowed next to the wiki itself", wikihttp.RouterOptions{FrameSources: []wikihttp.FrameSourceProvider{video}}, "script-src 'self'; frame-src 'self' https://www.youtube-nocookie.com https://player.vimeo.com; " + base},
		{"sources of every provider in order", wikihttp.RouterOptions{FrameSources: []wikihttp.FrameSourceProvider{frameSources{"https://a.example"}, frameSources{}, frameSources{"https://b.example"}}}, "script-src 'self'; frame-src 'self' https://a.example https://b.example; " + base},
		{"a source that would end the directive is dropped", wikihttp.RouterOptions{FrameSources: []wikihttp.FrameSourceProvider{frameSources{"https://a.example; script-src *", "https://b.example,https://c.example", "https://d.example *", "", "https://e.example"}}}, "script-src 'self'; frame-src 'self' https://e.example; " + base},
		{"passive header code keeps the script restriction, frames are unrestricted", wikihttp.RouterOptions{InjectCodeInHeader: `<meta name="google-site-verification" content="x">`, FrameSources: []wikihttp.FrameSourceProvider{video}}, "script-src 'self'; " + base},
		{"active header code drops the script and frame restrictions", wikihttp.RouterOptions{InjectCodeInHeader: "<script>x()</script>", FrameSources: []wikihttp.FrameSourceProvider{video}}, base},
		{"whitespace-only header code counts as none", wikihttp.RouterOptions{InjectCodeInHeader: "  \n"}, withScript},
		{"headers disabled", wikihttp.RouterOptions{DisableSecurityHeaders: true}, ""},
		{"headers disabled with header code", wikihttp.RouterOptions{DisableSecurityHeaders: true, InjectCodeInHeader: "<script>x()</script>"}, ""},
		{"headers disabled with frame sources", wikihttp.RouterOptions{DisableSecurityHeaders: true, FrameSources: []wikihttp.FrameSourceProvider{video}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := wikihttp.ShellCSP(tc.opts); got != tc.want {
				t.Errorf("ShellCSP() = %q, want %q", got, tc.want)
			}
		})
	}
}

// Frame sources are https origins of plain host names only; anything else a
// provider returns is dropped, so no provider can widen frame-src.
func TestShellCSP_FrameSources_KeepsOnlyHTTPSHostOrigins(t *testing.T) {
	tests := []struct {
		name   string
		source string
		kept   bool
	}{
		{name: "https host", source: "https://player.vimeo.com", kept: true},
		{name: "single-label host", source: "https://intranet", kept: true},
		{name: "punycode host", source: "https://xn--bcher-kva.example", kept: true},
		{name: "wildcard host", source: "https://*.example.com"},
		{name: "bare wildcard", source: "*"},
		{name: "scheme only", source: "https:"},
		{name: "data scheme", source: "data:"},
		{name: "blob scheme", source: "blob:"},
		{name: "keyword", source: "'unsafe-inline'"},
		{name: "self keyword", source: "'self'"},
		{name: "nonce", source: "'nonce-abc'"},
		{name: "http origin", source: "http://player.vimeo.com"},
		{name: "host without scheme", source: "player.vimeo.com"},
		{name: "port", source: "https://player.vimeo.com:8443"},
		{name: "wildcard port", source: "https://player.vimeo.com:*"},
		{name: "path", source: "https://player.vimeo.com/video"},
		{name: "trailing slash", source: "https://player.vimeo.com/"},
		{name: "userinfo", source: "https://user@player.vimeo.com"},
		{name: "upper case", source: "https://Player.Vimeo.com"},
		{name: "leading hyphen in a label", source: "https://-bad.example"},
		{name: "empty label", source: "https://a..example"},
		{name: "directive break", source: "https://a.example;script-src"},
		{name: "empty", source: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := wikihttp.ShellCSP(wikihttp.RouterOptions{FrameSources: []wikihttp.FrameSourceProvider{frameSources{tc.source}}})
			want := "frame-src 'self';"
			if tc.kept {
				want = "frame-src 'self' " + tc.source + ";"
			}
			if !strings.Contains(got, want) {
				t.Fatalf("ShellCSP() = %q, want it to contain %q", got, want)
			}
		})
	}
}

func TestContainsActiveScript_HeaderCode_DetectsScript(t *testing.T) {
	for _, tc := range []struct {
		code string
		want bool
	}{
		{"", false},
		{"   ", false},
		{`<meta name="google-site-verification" content="abc">`, false},
		{`<link rel="stylesheet" href="https://fonts.example/css">`, false},
		{`<style>body{color:red}</style>`, false},
		{`<!-- analytics script goes here later -->`, false},
		{`<meta name="description" content="online documentation">`, false}, // "on" inside a word, no handler
		{`<script src="https://stats.example/a.js"></script>`, true},
		{`<SCRIPT>track()</SCRIPT>`, true},
		{"<script\n  async src=x></script>", true},
		{`<link rel="preload" href="/f.css" as="style" onload="this.rel='stylesheet'">`, true},
		{`<link rel=preload as=style ONLOAD = "x()">`, true},
		{`<img/onerror=alert(1) src=x>`, true},
		{`<a href="javascript:void(0)">x</a>`, true},
		{`<a href="JavaScript:x()">x</a>`, true},
		{"<img src=x\nonerror=alert(1)>", true},
		{"<script\tsrc=x></script>", true},
		{`<svg onload=alert(1)>`, true},
		{`<svg><animate onbegin=alert(1) attributeName=x>`, true},
		{`<div data-on-x="1" data-onclick="y">`, false},
		{`<noscript><img src="/pixel.gif"></noscript>`, false},
		{`<meta http-equiv="refresh" content="0;url=javascript:x()">`, true},
		{`<img src="x"onerror="f()">`, true},                     // no whitespace after the quote; browsers still create the attribute
		{`<script type="application/ld+json">{}</script>`, true}, // never executed, but errs toward true
		{`<a href="java&#x09;script:x()">x</a>`, false},          // known miss: entity-encoded; fails closed (the snippet is blocked visibly)
	} {
		if got := wikihttp.ContainsActiveScript(tc.code); got != tc.want {
			t.Errorf("ContainsActiveScript(%q) = %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestShellHandler_HeaderCodeWithScript_WarnsAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     wikihttp.RouterOptions
		wantWarn bool
	}{
		{"script in header code", wikihttp.RouterOptions{InjectCodeInHeader: "<script>x()</script>"}, true},
		{"meta-only header code", wikihttp.RouterOptions{InjectCodeInHeader: `<meta name="x" content="y">`}, false},
		{"no header code", wikihttp.RouterOptions{}, false},
		{"headers disabled", wikihttp.RouterOptions{DisableSecurityHeaders: true, InjectCodeInHeader: "<script>x()</script>"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			defer slog.SetDefault(previous)

			wikihttp.RenderShell(shellTestTemplate, wikihttp.FrontendConfig{}, tc.opts, "", "/")

			if got := strings.Contains(buf.String(), "inject-code-in-header contains script"); got != tc.wantWarn {
				t.Errorf("warning logged = %v, want %v; log: %s", got, tc.wantWarn, buf.String())
			}
		})
	}
}

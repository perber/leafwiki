package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/perber/wiki/internal/core/auth"
	httpmetrics "github.com/perber/wiki/internal/http/metrics"
	"github.com/perber/wiki/internal/sharing"
)

// runRootCommand parses args through the real command tree and hands the
// resolved config to inspect, instead of running the server.
func runRootCommand(t *testing.T, args []string, inspect func(cfg *serverConfig)) {
	t.Helper()

	cfg := &serverConfig{}
	cmd := newRootCommandWithConfig(cfg)
	cmd.Writer = io.Discard
	cmd.ErrWriter = io.Discard
	cmd.Action = func(_ context.Context, _ *cli.Command) error {
		inspect(cfg)
		return nil
	}

	if err := cmd.Run(context.Background(), append([]string{"leafwiki"}, args...)); err != nil {
		t.Fatalf("cmd.Run(%q) error = %v", args, err)
	}
}

func TestRootCommandHelp_DocumentsFlagsAndEnvVars(t *testing.T) {
	var buf bytes.Buffer

	cmd := newRootCommand()
	cmd.Writer = &buf
	cmd.ErrWriter = &buf
	if err := cmd.Run(context.Background(), []string{"leafwiki", "--help"}); err != nil {
		t.Fatalf("cmd.Run(--help) error = %v", err)
	}

	output := buf.String()
	for _, expected := range []string{
		"--jwt-secret",
		"--admin-password",
		"--admin-username",
		"--admin-email",
		"--allow-insecure",
		"--enable-metrics",
		"--metrics-host",
		"--metrics-port",
		"--data-dir",
		"--unix-socket",
		"--log-format",
		"LEAFWIKI_UNIX_SOCKET",
		"LEAFWIKI_LOG_FORMAT",
		"LEAFWIKI_ADMIN_USERNAME",
		"LEAFWIKI_ADMIN_EMAIL",
		"LEAFWIKI_ENABLE_METRICS",
		"LEAFWIKI_METRICS_HOST",
		"LEAFWIKI_METRICS_PORT",
		"reset-admin-password",
		"restore-snapshot",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected usage output to contain %q, got %q", expected, output)
		}
	}
}

func TestRootCommand_AcceptsSingleDashLongFlags(t *testing.T) {
	runRootCommand(t, []string{
		"-jwt-secret=test-secret",
		"-admin-password=test-password",
		"-admin-username=test-admin",
		"-admin-email=test-admin@example.com",
		"-allow-insecure=true",
		"-enable-metrics=true",
		"-metrics-host=127.0.0.2",
		"-metrics-port=9100",
		"-unix-socket=/tmp/leafwiki.sock",
	}, func(cfg *serverConfig) {
		for _, tc := range []struct {
			flag string
			got  string
			want string
		}{
			{"jwt-secret", cfg.auth.jwtSecret, "test-secret"},
			{"admin-password", cfg.auth.adminPassword, "test-password"},
			{"admin-username", cfg.auth.adminUsername, "test-admin"},
			{"admin-email", cfg.auth.adminEmail, "test-admin@example.com"},
			{"metrics-host", cfg.metrics.metricsHost, "127.0.0.2"},
			{"metrics-port", cfg.metrics.metricsPort, "9100"},
			{"unix-socket", cfg.server.unixSocket, "/tmp/leafwiki.sock"},
		} {
			if tc.got != tc.want {
				t.Fatalf("expected --%s %q, got %q", tc.flag, tc.want, tc.got)
			}
		}
		if !cfg.server.allowInsecure {
			t.Fatal("expected --allow-insecure to be true")
		}
		if !cfg.metrics.enableMetrics {
			t.Fatal("expected --enable-metrics to be true")
		}
	})
}

func TestValidateHTTPRemoteUserConfig(t *testing.T) {
	tests := []struct {
		name            string
		enabled         bool
		trustedProxyIPs string
		wantErr         bool
	}{
		{"disabled, no IPs", false, "", false},
		{"disabled, with IPs", false, "127.0.0.1", false},
		{"enabled, with IPs", true, "127.0.0.1", false},
		{"enabled, multiple IPs", true, "127.0.0.1,172.18.0.0/16", false},
		{"enabled, no IPs", true, "", true},
		{"enabled, whitespace only", true, "   ", true},
		{"enabled, commas only", true, ",,,", true},
		{"enabled, commas and whitespace", true, " , , ", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHTTPRemoteUserConfig(tc.enabled, tc.trustedProxyIPs)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateHTTPRemoteUserConfig(%v, %q) error = %v, wantErr %v", tc.enabled, tc.trustedProxyIPs, err, tc.wantErr)
			}
		})
	}
}

func TestValidateHTTPRemoteUserAutoCreateConfig(t *testing.T) {
	tests := []struct {
		name              string
		autoCreateEnabled bool
		remoteUserEnabled bool
		defaultRole       string
		wantErr           bool
	}{
		{"auto-create disabled, everything else irrelevant", false, false, "", false},
		{"auto-create enabled, remote-user disabled", true, false, "viewer", true},
		{"auto-create enabled, remote-user enabled, valid role", true, true, "viewer", false},
		{"auto-create enabled, remote-user enabled, editor role", true, true, "editor", false},
		{"auto-create enabled, remote-user enabled, admin role forbidden", true, true, "admin", true},
		{"auto-create enabled, remote-user enabled, invalid role", true, true, "superuser", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHTTPRemoteUserAutoCreateConfig(tc.autoCreateEnabled, tc.remoteUserEnabled, tc.defaultRole)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateHTTPRemoteUserAutoCreateConfig(%v, %v, %q) error = %v, wantErr %v", tc.autoCreateEnabled, tc.remoteUserEnabled, tc.defaultRole, err, tc.wantErr)
			}
		})
	}
}

// The messages are pinned: operators grep logs for them.
func TestValidateSMTPConfig_FlagCombinations_ReturnPinnedErrors(t *testing.T) {
	tests := []struct {
		name      string
		host      string
		from      string
		publicURL string
		security  string
		wantErr   string
	}{
		{name: "smtp off ignores everything else", publicURL: "not a url", security: "bogus"},
		{name: "smtp off with a valid public url", publicURL: "https://wiki.example.com"},
		{name: "complete https config", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://wiki.example.com", security: "starttls"},
		{name: "http public url with path", host: "smtp.example.com", from: "wiki@example.com", publicURL: "http://wiki.example.com/wiki", security: "none"},
		{name: "tls security", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://wiki.example.com", security: "tls"},
		{name: "missing from", host: "smtp.example.com", publicURL: "https://wiki.example.com", security: "starttls", wantErr: "--smtp-from is required when --smtp-host is set"},
		{name: "missing public url", host: "smtp.example.com", from: "wiki@example.com", security: "starttls", wantErr: "--public-url is required when --smtp-host is set"},
		{name: "relative public url", host: "smtp.example.com", from: "wiki@example.com", publicURL: "/wiki", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "/wiki"`},
		{name: "ftp public url", host: "smtp.example.com", from: "wiki@example.com", publicURL: "ftp://wiki.example.com", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "ftp://wiki.example.com"`},
		{name: "public url without host", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "https://"`},
		{name: "unparseable public url", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://wiki.example.com/%zz", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "https://wiki.example.com/%zz"`},
		{name: "unknown security", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://wiki.example.com", security: "ssl", wantErr: `--smtp-security must be one of none, starttls, tls, got "ssl"`},
		{name: "password in an invalid public url is redacted", host: "smtp.example.com", from: "wiki@example.com", publicURL: "ftp://user:secret@wiki.example.com", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "ftp://user:xxxxx@wiki.example.com"`},
		{name: "password in an unparseable public url is redacted", host: "smtp.example.com", from: "wiki@example.com", publicURL: "https://user:secret@wiki.example.com/%zz", security: "starttls", wantErr: `--public-url must be an absolute http(s):// URL, got "https://user:xxxxx@wiki.example.com/%zz"`},
		{name: "from is checked before public url", host: "smtp.example.com", security: "bogus", wantErr: "--smtp-from is required when --smtp-host is set"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSMTPConfig(tc.host, tc.from, tc.publicURL, tc.security)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.wantErr {
				t.Fatalf("validateSMTPConfig(%q, %q, %q, %q) error = %q, want %q", tc.host, tc.from, tc.publicURL, tc.security, got, tc.wantErr)
			}
		})
	}
}

// --public-url feeds canonical links too, so it is checked without SMTP; an
// invalid value is only fatal where email links depend on it.
func TestValidatePublicURL_FlagCombinations_ResolveWarnOrFail(t *testing.T) {
	tests := []struct {
		name        string
		publicURL   string
		basePath    string
		smtp        bool
		want        string
		wantWarning string
		wantErr     string
	}{
		{name: "unset", want: ""},
		{name: "unset with smtp is left to validateSMTPConfig", smtp: true, want: ""},
		{name: "origin without base path", publicURL: "https://wiki.example.com", want: "https://wiki.example.com"},
		{name: "trailing slash matches empty base path", publicURL: "https://wiki.example.com/", want: "https://wiki.example.com/"},
		{name: "path matches base path", publicURL: "https://wiki.example.com/wiki", basePath: "/wiki", want: "https://wiki.example.com/wiki"},
		{name: "path with trailing slash matches base path", publicURL: "http://wiki.example.com:8080/wiki/", basePath: "/wiki", want: "http://wiki.example.com:8080/wiki/"},
		{
			name: "path differs from base path", publicURL: "https://wiki.example.com", basePath: "/wiki", want: "https://wiki.example.com",
			wantWarning: `--public-url path "" does not match --base-path "/wiki"; canonical links use --base-path, email links use --public-url as given`,
		},
		{
			name: "path without base path", publicURL: "https://wiki.example.com/docs", want: "https://wiki.example.com/docs",
			wantWarning: `--public-url path "/docs" does not match --base-path ""; canonical links use --base-path, email links use --public-url as given`,
		},
		{
			name: "invalid without smtp is ignored", publicURL: "wiki.example.com", want: "",
			wantWarning: `--public-url must be an absolute http(s):// URL, got "wiki.example.com"; ignoring it`,
		},
		{
			name: "unparseable without smtp is ignored", publicURL: "https://wiki.example.com/%zz", want: "",
			wantWarning: `--public-url must be an absolute http(s):// URL, got "https://wiki.example.com/%zz"; ignoring it`,
		},
		{
			name: "password in an ignored public url is redacted", publicURL: "wiki://user:secret@wiki.example.com", want: "",
			wantWarning: `--public-url must be an absolute http(s):// URL, got "wiki://user:xxxxx@wiki.example.com"; ignoring it`,
		},
		{name: "invalid with smtp fails", publicURL: "ftp://wiki.example.com", smtp: true, wantErr: `--public-url must be an absolute http(s):// URL, got "ftp://wiki.example.com"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, warning, err := validatePublicURL(tc.publicURL, tc.basePath, tc.smtp)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != tc.want || warning != tc.wantWarning || gotErr != tc.wantErr {
				t.Fatalf("validatePublicURL(%q, %q, %v) = %q, %q, %q\nwant %q, %q, %q",
					tc.publicURL, tc.basePath, tc.smtp, got, warning, gotErr, tc.want, tc.wantWarning, tc.wantErr)
			}
		})
	}
}

func TestValidateRedirectURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"empty", "", false},
		{"http", "http://idp.example.com/login", false},
		{"https", "https://idp.example.com/login", false},
		{"uppercase scheme", "HTTPS://idp.example.com/login", false},
		{"mixed-case scheme", "Https://idp.example.com/login", false},
		{"javascript scheme", "javascript:alert(1)", true},
		{"relative path", "/login", true},
		{"data scheme", "data:text/html,<script>alert(1)</script>", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRedirectURL("login-url", tc.url)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateRedirectURL(%q) error = %v, wantErr %v", tc.url, err, tc.wantErr)
			}
		})
	}
}

// TestValidateRedirectURL_UserManagementURL confirms --user-management-url is
// validated the same way as --login-url/--logout-url (http(s) only, no relative
// paths or dangerous schemes) — it's rendered as a plain <a href>, but an
// unsafe scheme there is still attacker-controlled markup.
func TestValidateRedirectURL_UserManagementURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"empty", "", false},
		{"https", "https://idp.example.com/users", false},
		{"javascript scheme", "javascript:alert(1)", true},
		{"relative path", "/users", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRedirectURL("user-management-url", tc.url)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateRedirectURL(%q) error = %v, wantErr %v", tc.url, err, tc.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "user-management-url") {
				t.Fatalf("validateRedirectURL(%q) error = %v, want it to mention the flag name", tc.url, err)
			}
		})
	}
}

func TestResolveLogoutURL(t *testing.T) {
	tests := []struct {
		name               string
		logoutURL          string
		deprecatedFlagVal  string
		wantResolved       string
		wantUsedDeprecated bool
	}{
		{
			name:         "new flag set, deprecated ignored",
			logoutURL:    "https://idp.example.com/logout",
			wantResolved: "https://idp.example.com/logout",
		},
		{
			name:               "only deprecated flag set",
			deprecatedFlagVal:  "https://idp.example.com/logout",
			wantResolved:       "https://idp.example.com/logout",
			wantUsedDeprecated: true,
		},
		{
			name:         "neither set",
			wantResolved: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolved, usedDeprecated := resolveLogoutURL(tc.logoutURL, tc.deprecatedFlagVal)
			if resolved != tc.wantResolved {
				t.Fatalf("resolveLogoutURL() resolved = %q, want %q", resolved, tc.wantResolved)
			}
			if usedDeprecated != tc.wantUsedDeprecated {
				t.Fatalf("resolveLogoutURL() usedDeprecated = %v, want %v", usedDeprecated, tc.wantUsedDeprecated)
			}
		})
	}
}

func TestRootCommand_TrimsStringFlagValue(t *testing.T) {
	runRootCommand(t, []string{"--login-url= https://idp.example.com/login "}, func(cfg *serverConfig) {
		if got, want := cfg.proxy.loginURL, "https://idp.example.com/login"; got != want {
			t.Fatalf("login-url = %q, want %q", got, want)
		}
	})
}

// --public-url is a server option: email links use it today, canonical links
// will later (GitHub #1292).
func TestRootCommand_PublicURLResolvesIntoServerOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
		args []string
	}{
		{name: "flag", args: []string{"--public-url= https://wiki.example.com "}},
		{name: "environment variable", env: " https://wiki.example.com "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("LEAFWIKI_PUBLIC_URL", tc.env)
			}
			runRootCommand(t, tc.args, func(cfg *serverConfig) {
				if got, want := cfg.server.publicURL, "https://wiki.example.com"; got != want {
					t.Fatalf("public-url = %q, want %q", got, want)
				}
			})
		})
	}
}

func TestRootCommand_ResolutionPrecedence(t *testing.T) {
	t.Run("environment variable overrides the default", func(t *testing.T) {
		t.Setenv("LEAFWIKI_HOST", "0.0.0.0")
		runRootCommand(t, nil, func(cfg *serverConfig) {
			if got, want := cfg.server.host, "0.0.0.0"; got != want {
				t.Fatalf("host = %q, want %q", got, want)
			}
		})
	})

	t.Run("flag overrides the environment variable", func(t *testing.T) {
		t.Setenv("LEAFWIKI_HOST", "0.0.0.0")
		runRootCommand(t, []string{"--host=192.168.0.1"}, func(cfg *serverConfig) {
			if got, want := cfg.server.host, "192.168.0.1"; got != want {
				t.Fatalf("host = %q, want %q", got, want)
			}
		})
	})

	t.Run("environment variable values are trimmed", func(t *testing.T) {
		t.Setenv("LEAFWIKI_DATA_DIR", "  /srv/leafwiki  ")
		runRootCommand(t, nil, func(cfg *serverConfig) {
			if got, want := cfg.server.dataDir, "/srv/leafwiki"; got != want {
				t.Fatalf("data-dir = %q, want %q", got, want)
			}
		})
	})
}

func TestRootCommand_DisableSecurityHeaders_ResolvesFlagAndEnv(t *testing.T) {
	t.Run("headers are on by default", func(t *testing.T) {
		runRootCommand(t, nil, func(cfg *serverConfig) {
			if cfg.server.disableSecurityHeaders {
				t.Fatal("disable-security-headers = true by default, want false")
			}
		})
	})

	t.Run("flag", func(t *testing.T) {
		runRootCommand(t, []string{"--disable-security-headers"}, func(cfg *serverConfig) {
			if !cfg.server.disableSecurityHeaders {
				t.Fatal("disable-security-headers = false, want true")
			}
		})
	})

	t.Run("environment variable", func(t *testing.T) {
		t.Setenv("LEAFWIKI_DISABLE_SECURITY_HEADERS", "true")
		runRootCommand(t, nil, func(cfg *serverConfig) {
			if !cfg.server.disableSecurityHeaders {
				t.Fatal("disable-security-headers = false, want true")
			}
		})
	})
}

// An environment variable that is declared without a value must not override a
// default: compose and .env files do that routinely, and taking an empty
// LEAFWIKI_HOST literally would bind the server to every interface.
func TestRootCommand_EmptyEnvVarIsUnset(t *testing.T) {
	t.Setenv("LEAFWIKI_HOST", "")
	t.Setenv("LEAFWIKI_PORT", "   ")
	t.Setenv("LEAFWIKI_SNAPSHOT", "")

	runRootCommand(t, nil, func(cfg *serverConfig) {
		if got, want := cfg.server.host, "127.0.0.1"; got != want {
			t.Fatalf("host = %q, want %q", got, want)
		}
		if got, want := cfg.server.port, "8080"; got != want {
			t.Fatalf("port = %q, want %q", got, want)
		}
		if !cfg.backup.snapshot {
			t.Fatal("snapshot = false, want the default true")
		}
	})
}

// setServiceLink sets the variables the kubelet writes for a Service whose
// name upper-cases to prefix.
func setServiceLink(t *testing.T, prefix, proto, host, port string) {
	t.Helper()
	t.Setenv(prefix+"_SERVICE_HOST", host)
	t.Setenv(prefix+"_SERVICE_PORT", port)
	t.Setenv(prefix+"_PORT", proto+"://"+net.JoinHostPort(host, port))
}

// A Kubernetes service link value names the Service's port, not the one the
// server should listen on, so it counts as unset instead of failing startup.
// Services named leafwiki, leafwiki-metrics and leafwiki-smtp set the three.
func TestRootCommand_KubernetesServiceLinkPortIsUnset(t *testing.T) {
	for _, tc := range []struct{ proto, host string }{
		{"tcp", "10.96.165.88"},
		{"udp", "10.96.165.88"},
		{"sctp", "fd00::1"},
	} {
		t.Run(tc.proto+" "+tc.host, func(t *testing.T) {
			for _, prefix := range []string{"LEAFWIKI", "LEAFWIKI_METRICS", "LEAFWIKI_SMTP"} {
				setServiceLink(t, prefix, tc.proto, tc.host, "80")
			}
			runRootCommand(t, nil, func(cfg *serverConfig) {
				if got, want := cfg.server.port, "8080"; got != want {
					t.Errorf("port = %q, want %q", got, want)
				}
				if got, want := cfg.metrics.metricsPort, "9091"; got != want {
					t.Errorf("metrics-port = %q, want %q", got, want)
				}
				if got, want := cfg.email.smtpPort, 587; got != want {
					t.Errorf("smtp-port = %d, want %d", got, want)
				}
			})
		})
	}
}

// Only the exact value the kubelet writes is skipped; anything else that
// merely looks like one is a configuration mistake and stops startup.
func TestRootCommand_PortResemblingServiceLinkFailsFast(t *testing.T) {
	for _, tc := range []struct{ name, host, port, value string }{
		{"no service host", "", "", "tcp://10.96.0.10:80"},
		{"other host", "10.96.0.10", "80", "tcp://10.96.0.11:80"},
		{"other port", "10.96.0.10", "80", "tcp://10.96.0.10:81"},
		{"other protocol", "10.96.0.10", "80", "http://10.96.0.10:80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LEAFWIKI_SERVICE_HOST", tc.host)
			t.Setenv("LEAFWIKI_SERVICE_PORT", tc.port)
			t.Setenv("LEAFWIKI_PORT", tc.value)

			cmd := newRootCommand()
			cmd.Writer = io.Discard
			cmd.ErrWriter = io.Discard
			cmd.Action = func(_ context.Context, _ *cli.Command) error {
				t.Fatalf("expected LEAFWIKI_PORT=%q to be rejected before the action runs", tc.value)
				return nil
			}
			if err := cmd.Run(context.Background(), []string{"leafwiki"}); err == nil {
				t.Fatalf("expected an error for LEAFWIKI_PORT=%q, got nil", tc.value)
			}
		})
	}
}

func TestIgnoredServiceLinkVars_ListsSkippedPortVarsNotSetOnCommandLine(t *testing.T) {
	setServiceLink(t, "LEAFWIKI", "tcp", "10.96.165.88", "80")
	setServiceLink(t, "LEAFWIKI_METRICS", "tcp", "10.96.165.89", "9100")
	t.Setenv("LEAFWIKI_SMTP_PORT", "2525")

	isSet := func(name string) bool { return name == "metrics-port" }
	got := ignoredServiceLinkVars((&serverConfig{}).flags(), isSet)
	if want := []string{"LEAFWIKI_PORT"}; !slices.Equal(got, want) {
		t.Errorf("ignoredServiceLinkVars = %v, want %v", got, want)
	}
}

// kubeletVarPatterns match every variable the kubelet writes for a Service S:
// S_SERVICE_HOST, S_SERVICE_PORT[_<name>], S_PORT and
// S_PORT_<n>_<PROTO>[_ADDR|_PORT|_PROTO]. A Service whose name starts with
// leafwiki writes them into the LEAFWIKI_ namespace.
var kubeletVarPatterns = []*regexp.Regexp{
	regexp.MustCompile(`_SERVICE_HOST$`),
	regexp.MustCompile(`_SERVICE_PORT(_|$)`),
	regexp.MustCompile(`_PORT$`),
	regexp.MustCompile(`_PORT_[0-9]+_(TCP|UDP|SCTP)(_|$)`),
}

// TestServerFlags_KubeletCanOnlyShadowPortVarsThatSkipServiceLinks keeps new
// collisions out: a flag variable the kubelet can write must be a port read
// through envPortVars, every other flag needs a name outside the patterns.
func TestServerFlags_KubeletCanOnlyShadowPortVarsThatSkipServiceLinks(t *testing.T) {
	for _, flag := range (&serverConfig{}).flags() {
		envFlag, ok := flag.(cli.DocGenerationFlag)
		if !ok {
			continue
		}
		for _, key := range envFlag.GetEnvVars() {
			shadowable := slices.ContainsFunc(kubeletVarPatterns, func(re *regexp.Regexp) bool { return re.MatchString(key) })
			if !shadowable {
				continue
			}
			if !strings.HasSuffix(key, "_PORT") {
				t.Errorf("%s can be written by the kubelet for a Service; rename flag --%s", key, flag.Names()[0])
				continue
			}
			if !skipsServiceLinks(flag, key) {
				t.Errorf("%s can be written by the kubelet for a Service; read it with envPortVars", key)
			}
		}
	}
}

// skipsServiceLinks reports whether flag reads key through envPortVars. The
// flag types share no accessor for their sources, hence the reflection.
func skipsServiceLinks(flag cli.Flag, key string) bool {
	sources := reflect.ValueOf(flag).Elem().FieldByName("Sources")
	if !sources.IsValid() {
		return false
	}
	chain, ok := sources.Interface().(cli.ValueSourceChain)
	if !ok {
		return false
	}
	for _, src := range chain.Chain {
		if env, ok := src.(*envVarSource); ok && env.key == key && env.skipServiceLink {
			return true
		}
	}
	return false
}

func TestRootCommand_BoolEnvVarSpellings(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want bool
	}{
		{"true", true},
		{"1", true},
		{"yes", true},
		{"ON", true},
		{"y", true},
		{"false", false},
		{"0", false},
		{"no", false},
		{"off", false},
		{"n", false},
	} {
		t.Run(tc.env, func(t *testing.T) {
			t.Setenv("LEAFWIKI_PUBLIC_ACCESS", tc.env)
			runRootCommand(t, nil, func(cfg *serverConfig) {
				if got := cfg.auth.publicAccess; got != tc.want {
					t.Fatalf("public-access with LEAFWIKI_PUBLIC_ACCESS=%q = %v, want %v", tc.env, got, tc.want)
				}
			})
		})
	}
}

func TestRootCommand_InvalidEnvVarValueFailsFast(t *testing.T) {
	for _, tc := range []struct{ envVar, value string }{
		{"LEAFWIKI_PUBLIC_ACCESS", "maybe"},
		{"LEAFWIKI_SNAPSHOT_RETENTION", "many"},
		{"LEAFWIKI_SNAPSHOT_INTERVAL", "sometimes"},
		{"LEAFWIKI_LOG_FORMAT", "yaml"},
		{"LEAFWIKI_MAX_ASSET_UPLOAD_SIZE", "50 bananas"},
		{"LEAFWIKI_RESTORE_UPLOAD_MAX_SIZE", "0"},
		{"LEAFWIKI_LOGIN_URL", "javascript:alert(1)"},
		{"LEAFWIKI_TOTP_ENCRYPTION_KEY", "too-short"},
		{"LEAFWIKI_PORT", "abc"},
		{"LEAFWIKI_PORT", "0"},
		{"LEAFWIKI_PORT", "65536"},
		{"LEAFWIKI_PORT", "tcp://10.96.0.10:80"},
		{"LEAFWIKI_METRICS_PORT", "abc"},
		{"LEAFWIKI_METRICS_PORT", "-1"},
		{"LEAFWIKI_SMTP_PORT", "0"},
		{"LEAFWIKI_SMTP_PORT", "65536"},
	} {
		t.Run(tc.envVar+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.envVar, tc.value)

			cmd := newRootCommand()
			cmd.Writer = io.Discard
			cmd.ErrWriter = io.Discard
			cmd.Action = func(_ context.Context, _ *cli.Command) error {
				t.Fatalf("expected %s=%q to be rejected before the action runs", tc.envVar, tc.value)
				return nil
			}

			if err := cmd.Run(context.Background(), []string{"leafwiki"}); err == nil {
				t.Fatalf("expected an error for %s=%q, got nil", tc.envVar, tc.value)
			}
		})
	}
}

// The port flags are checked when the command line is parsed, so a bad value
// stops startup with the flag named instead of a listen error later on.
func TestRootCommand_InvalidPortFlagFailsFast(t *testing.T) {
	for _, arg := range []string{"--port=abc", "--port=99999", "--metrics-port=http", "--smtp-port=0"} {
		t.Run(arg, func(t *testing.T) {
			cmd := newRootCommand()
			cmd.Writer = io.Discard
			cmd.ErrWriter = io.Discard
			cmd.Action = func(_ context.Context, _ *cli.Command) error {
				t.Fatalf("expected %s to be rejected before the action runs", arg)
				return nil
			}
			if err := cmd.Run(context.Background(), []string{"leafwiki", arg}); err == nil {
				t.Fatalf("expected an error for %s, got nil", arg)
			}
		})
	}
}

func TestValidatePortValue(t *testing.T) {
	for _, v := range []string{"1", "8080", "65535"} {
		if err := validatePortValue(v); err != nil {
			t.Errorf("validatePortValue(%q) = %v, want nil", v, err)
		}
	}
	err := validatePortValue("tcp://10.96.0.10:80")
	if err == nil || !strings.Contains(err.Error(), "enableServiceLinks") {
		t.Errorf("validatePortValue(tcp://…) = %v, want a hint at enableServiceLinks", err)
	}
}

func TestRootCommand_UsageErrorIsReportedOnce(t *testing.T) {
	var out bytes.Buffer

	cmd := newRootCommand()
	cmd.Writer = &out
	cmd.ErrWriter = &out

	err := cmd.Run(context.Background(), []string{"leafwiki", "--hosts=1.2.3.4"})
	if !errors.Is(err, errReported) {
		t.Fatalf("cmd.Run() error = %v, want errReported so main stays quiet", err)
	}
	if got := strings.Count(out.String(), "not defined"); got != 1 {
		t.Fatalf("expected the usage error to be printed exactly once, got %d times in %q", got, out.String())
	}
	if !strings.Contains(out.String(), `Did you mean "--host"?`) {
		t.Fatalf("expected a suggestion for the mistyped flag, got %q", out.String())
	}
}

func TestRootCommand_UnknownCommandIsRejected(t *testing.T) {
	var out bytes.Buffer

	cmd := newRootCommand()
	cmd.Writer = &out
	cmd.ErrWriter = &out
	// The default handler for a cli.ExitCoder calls os.Exit, which would take
	// the test binary down with it.
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}

	err := cmd.Run(context.Background(), []string{"leafwiki", "reset-admin-passwort"})
	if err == nil {
		t.Fatal("expected an error for an unknown command, got nil")
	}
	var exitErr cli.ExitCoder
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected a cli.ExitCoder, got %T: %v", err, err)
	}
	if exitErr.ExitCode() != 1 {
		t.Fatalf("exit code = %d, want 1", exitErr.ExitCode())
	}
	if !strings.Contains(err.Error(), "reset-admin-passwort") {
		t.Fatalf("expected the error to name the unknown command, got %q", err.Error())
	}
}

func TestParseLogFormat_Precedence(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		envVal   string
		wantForm string
	}{
		{
			name:     "neither set falls back to default",
			wantForm: "text",
		},
		{
			name:     "env var sets json",
			envVal:   "json",
			wantForm: "json",
		},
		{
			name:     "env var is case-insensitive",
			envVal:   "JSON",
			wantForm: "json",
		},
		{
			name:     "cli flag overrides env var",
			args:     []string{"--log-format=text"},
			envVal:   "json",
			wantForm: "text",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LEAFWIKI_LOG_FORMAT", tc.envVal)
			runRootCommand(t, tc.args, func(cfg *serverConfig) {
				got, ok := parseLogFormat(cfg.server.logFormat)
				if !ok {
					t.Fatalf("parseLogFormat(%q) reported an invalid format", cfg.server.logFormat)
				}
				if got != tc.wantForm {
					t.Fatalf("parseLogFormat() = %q, want %q", got, tc.wantForm)
				}
			})
		})
	}
}

func TestSetupLogger_SelectsHandlerByFormat(t *testing.T) {
	t.Run("text format writes non-JSON output", func(t *testing.T) {
		var buf bytes.Buffer
		setupLogger(&buf, "text")
		slog.Default().Info("hello")

		if json.Valid(buf.Bytes()) {
			t.Fatalf("expected non-JSON text output, got %q", buf.String())
		}
		if !strings.Contains(buf.String(), "msg=hello") {
			t.Fatalf("expected text output to contain msg=hello, got %q", buf.String())
		}
	})

	t.Run("json format writes valid JSON output", func(t *testing.T) {
		var buf bytes.Buffer
		setupLogger(&buf, "json")
		slog.Default().Info("hello")

		if !json.Valid(buf.Bytes()) {
			t.Fatalf("expected valid JSON output, got %q", buf.String())
		}
	})
}

func TestRunRestoreSnapshotCommand_MissingArg_ReturnsUsageError(t *testing.T) {
	err := runRestoreSnapshotCommand(t.TempDir(), "")
	if !errors.Is(err, errRestoreSnapshotUsage) {
		t.Fatalf("runRestoreSnapshotCommand() error = %v, want errRestoreSnapshotUsage", err)
	}
}

func TestRunRestoreSnapshotCommand_InvalidZipPath_PropagatesError(t *testing.T) {
	dataDir := t.TempDir()
	zipPath := filepath.Join(dataDir, "does-not-exist.zip")

	err := runRestoreSnapshotCommand(dataDir, zipPath)
	if err == nil {
		t.Fatal("runRestoreSnapshotCommand() expected an error for a non-existent snapshot zip, got nil")
	}
	if errors.Is(err, errRestoreSnapshotUsage) {
		t.Fatalf("runRestoreSnapshotCommand() error = %v, want a restore error, not the usage error", err)
	}
}

func TestValidateGitBackupRemote(t *testing.T) {
	const (
		sshKey   = "-----BEGIN OPENSSH PRIVATE KEY-----\n...\n"
		keyPath  = "/etc/leafwiki/id_ed25519"
		user     = "jochumdev"
		password = "github_pat_secret"
	)
	tests := []struct {
		name         string
		remote       string
		sshKey       string
		sshKeyPath   string
		httpUsername string
		httpPassword string
		wantErr      bool
	}{
		{name: "no remote is local-only and needs no credentials"},

		{name: "ssh remote with inline key", remote: "git@github.com:user/repo.git", sshKey: sshKey},
		{name: "ssh remote with key path", remote: "git@github.com:user/repo.git", sshKeyPath: keyPath},
		{name: "ssh url with key", remote: "ssh://git@github.com/user/repo.git", sshKey: sshKey},
		{name: "ssh remote without key", remote: "git@github.com:user/repo.git", wantErr: true},
		{name: "ssh remote with only http credentials", remote: "git@github.com:user/repo.git", httpUsername: user, httpPassword: password, wantErr: true},

		{name: "https remote with username and password", remote: "https://github.com/user/repo.git", httpUsername: user, httpPassword: password},
		{name: "http remote with username and password", remote: "http://gitea.internal/user/repo.git", httpUsername: user, httpPassword: password},
		{name: "uppercase https scheme", remote: "HTTPS://github.com/user/repo.git", httpUsername: user, httpPassword: password},
		{name: "https remote with credentials embedded in the URL", remote: "https://jochumdev:github_pat_secret@github.com/user/repo.git"},
		{name: "https remote without any credentials", remote: "https://github.com/user/repo.git", wantErr: true},
		{name: "https remote with username only", remote: "https://github.com/user/repo.git", httpUsername: user, wantErr: true},
		{name: "https remote with password only", remote: "https://github.com/user/repo.git", httpPassword: password, wantErr: true},
		// An SSH key is not a substitute for HTTP credentials.
		{name: "https remote with only an ssh key", remote: "https://github.com/user/repo.git", sshKey: sshKey, wantErr: true},

		{name: "file remote is not supported", remote: "file:///srv/backup.git", sshKey: sshKey, wantErr: true},
		{name: "bare path is not supported", remote: "/srv/backup.git", sshKey: sshKey, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateGitBackupRemote(tc.remote, tc.sshKey, tc.sshKeyPath, tc.httpUsername, tc.httpPassword)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateGitBackupRemote(%q, ...) error = %v, wantErr %v", tc.remote, err, tc.wantErr)
			}
		})
	}
}

func TestValidateListenConfig(t *testing.T) {
	tests := []struct {
		name       string
		unixSocket string
		hostSet    bool
		portSet    bool
		wantErr    bool
	}{
		{
			name:       "tcp only is allowed",
			unixSocket: "",
			hostSet:    true,
			portSet:    true,
			wantErr:    false,
		},
		{
			name:       "unix socket only is allowed",
			unixSocket: "/tmp/leafwiki.sock",

			wantErr: false,
		},
		{
			name:       "unix socket with host is rejected",
			unixSocket: "/tmp/leafwiki.sock",
			hostSet:    true,
			wantErr:    true,
		},
		{
			name:       "unix socket with port is rejected",
			unixSocket: "/tmp/leafwiki.sock",
			portSet:    true,
			wantErr:    true,
		},
		{
			name:       "unix socket with host and port is rejected",
			unixSocket: "/tmp/leafwiki.sock",
			hostSet:    true,
			portSet:    true,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateListenConfig(tc.unixSocket, tc.hostSet, tc.portSet)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateListenConfig(%q, host=%v, port=%v) error = %v, wantErr %v", tc.unixSocket, tc.hostSet, tc.portSet, err, tc.wantErr)
			}
		})
	}
}

func TestRootCommand_AcceptsDoubleDashLongFlags(t *testing.T) {
	runRootCommand(t, []string{
		"--jwt-secret=test-secret",
		"--admin-password=test-password",
		"--admin-username=test-admin",
		"--admin-email=test-admin@example.com",
		"--allow-insecure=true",
		"--enable-metrics=true",
		"--metrics-host=127.0.0.2",
		"--metrics-port=9100",
		"--unix-socket=/tmp/leafwiki.sock",
	}, func(cfg *serverConfig) {
		for _, tc := range []struct {
			flag string
			got  string
			want string
		}{
			{"jwt-secret", cfg.auth.jwtSecret, "test-secret"},
			{"admin-password", cfg.auth.adminPassword, "test-password"},
			{"admin-username", cfg.auth.adminUsername, "test-admin"},
			{"admin-email", cfg.auth.adminEmail, "test-admin@example.com"},
			{"metrics-host", cfg.metrics.metricsHost, "127.0.0.2"},
			{"metrics-port", cfg.metrics.metricsPort, "9100"},
			{"unix-socket", cfg.server.unixSocket, "/tmp/leafwiki.sock"},
		} {
			if tc.got != tc.want {
				t.Fatalf("expected --%s %q, got %q", tc.flag, tc.want, tc.got)
			}
		}
		if !cfg.server.allowInsecure {
			t.Fatal("expected --allow-insecure to be true")
		}
		if !cfg.metrics.enableMetrics {
			t.Fatal("expected --enable-metrics to be true")
		}
	})
}

func TestStartMetricsServer_ServesOnlyMetricsEndpoint(t *testing.T) {
	metrics := httpmetrics.NewHTTPMetrics("test")
	stopServer, addr, err := startMetricsServer(metrics, "127.0.0.1", "0")
	if err != nil {
		t.Fatalf("startMetricsServer() error = %v", err)
	}
	defer stopServer()

	resp, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics failed: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /metrics, got %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading /metrics response failed: %v", err)
	}
	if !strings.Contains(string(body), "leafwiki_http_requests_in_flight") {
		t.Fatalf("expected metrics output, got %q", string(body))
	}

	notFoundResp, err := http.Get("http://" + addr + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health failed: %v", err)
	}
	defer func() {
		_ = notFoundResp.Body.Close()
	}()

	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from non-metrics path, got %d", notFoundResp.StatusCode)
	}
}

func TestRemoveStaleUnixSocket_RemovesExistingSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets are not supported on windows")
	}
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "leafwiki.sock")
	if len(socketPath) >= 100 {
		t.Skipf("socket path too long (%d chars) for this platform", len(socketPath))
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(socketPath)
	}()

	if err := removeStaleUnixSocket(socketPath); err != nil {
		t.Fatalf("removeStaleUnixSocket() error = %v", err)
	}
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket to be removed, stat err = %v", err)
	}
}

func TestRemoveStaleUnixSocket_RejectsNonSocketPath(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "leafwiki.sock")
	if err := os.WriteFile(socketPath, []byte("not a socket"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	err := removeStaleUnixSocket(socketPath)
	if err == nil {
		t.Fatalf("expected error for non-socket path")
	}
	if !strings.Contains(err.Error(), "is not a socket") {
		t.Fatalf("expected non-socket error, got %v", err)
	}
}

func TestListenOnUnixSocket_CreatesSocketWithExpectedPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets are not supported on windows")
	}
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "leafwiki.sock")
	if len(socketPath) >= 100 {
		t.Skipf("socket path too long (%d chars) for this platform", len(socketPath))
	}
	listener, err := listenOnUnixSocket(socketPath)
	if err != nil {
		t.Fatalf("listenOnUnixSocket() error = %v", err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(socketPath)
	}()

	info, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected %s to be a socket, mode = %v", socketPath, info.Mode())
	}
	if got := info.Mode().Perm(); got != 0660 {
		t.Fatalf("expected socket permissions 0660, got %#o", got)
	}
}

func TestListenOnUnixSocket_WindowsReturnsHelpfulError(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-specific behavior")
	}
	_, err := listenOnUnixSocket(`C:\leafwiki.sock`)
	if err == nil {
		t.Fatalf("expected error on windows")
	}
	if !strings.Contains(err.Error(), "not supported on windows") {
		t.Fatalf("expected windows support error, got %v", err)
	}
}

type testSignal string

func (s testSignal) String() string { return string(s) }
func (testSignal) Signal()          {}

func TestServeWithLifecycle_GracefulShutdownWaitsForInFlightRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	reloadSignals := make(chan os.Signal)
	shutdownSignals := make(chan os.Signal, 1)

	runErr := make(chan error, 1)
	go func() {
		runErr <- serveWithLifecycle(server, listener, nil, func() {}, reloadSignals, shutdownSignals)
	}()

	respCh := make(chan *http.Response, 1)
	reqErrCh := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			reqErrCh <- err
			return
		}
		respCh <- resp
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	shutdownSignals <- testSignal("shutdown")

	select {
	case err := <-runErr:
		t.Fatalf("server exited before request completed: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(release)

	var resp *http.Response
	select {
	case err := <-reqErrCh:
		t.Fatalf("request failed: %v", err)
	case resp = <-respCh:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not complete")
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("closing response body failed: %v", err)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading response failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if string(body) != "ok" {
		t.Fatalf("expected body ok, got %q", string(body))
	}

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("expected clean shutdown, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not exit after request completed")
	}
}

func TestServeWithLifecycle_ReloadSignalTriggersCallbackWithoutStoppingServer(t *testing.T) {
	var reloadCalls atomic.Int32

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	reloadDone := make(chan struct{}, 1)
	reloadSignals := make(chan os.Signal, 1)
	shutdownSignals := make(chan os.Signal, 1)

	runErr := make(chan error, 1)
	go func() {
		runErr <- serveWithLifecycle(server, listener, nil, func() {
			reloadCalls.Add(1)
			reloadDone <- struct{}{}
		}, reloadSignals, shutdownSignals)
	}()

	reloadSignals <- testSignal("reload")

	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reload callback was not triggered")
	}

	resp, err := http.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatalf("request after reload failed: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("closing response body failed: %v", err)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", resp.StatusCode)
	}

	if reloadCalls.Load() != 1 {
		t.Fatalf("expected one reload call, got %d", reloadCalls.Load())
	}

	shutdownSignals <- testSignal("shutdown")

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("expected clean shutdown, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop after shutdown signal")
	}
}

func TestServeWithLifecycle_ShutdownTimeoutStillRunsCleanup(t *testing.T) {
	previousTimeout := gracefulShutdownTimeout
	gracefulShutdownTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		gracefulShutdownTimeout = previousTimeout
	})

	started := make(chan struct{})
	handlerCanceled := make(chan struct{}, 1)
	cleanupCalled := make(chan struct{}, 1)

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
			handlerCanceled <- struct{}{}
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	reloadSignals := make(chan os.Signal)
	shutdownSignals := make(chan os.Signal, 1)
	runErr := make(chan error, 1)
	go func() {
		runErr <- serveWithLifecycle(server, listener, func() {
			select {
			case cleanupCalled <- struct{}{}:
			default:
			}
		}, func() {}, reloadSignals, shutdownSignals)
	}()

	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil && resp != nil {
			_ = resp.Body.Close()
		}
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	shutdownSignals <- testSignal("shutdown")

	select {
	case err := <-runErr:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context deadline exceeded, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not exit after shutdown timeout")
	}

	select {
	case <-cleanupCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup was not called on shutdown timeout")
	}

	select {
	case <-handlerCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not canceled after shutdown timeout")
	}
}

func TestServeWithLifecycle_ShutdownDoesNotWaitForInFlightReload(t *testing.T) {
	reloadStarted := make(chan struct{})
	releaseReload := make(chan struct{})
	reloadFinished := make(chan struct{})

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	reloadSignals := make(chan os.Signal, 1)
	shutdownSignals := make(chan os.Signal, 1)
	runErr := make(chan error, 1)
	go func() {
		runErr <- serveWithLifecycle(server, listener, nil, func() {
			close(reloadStarted)
			go func() {
				<-releaseReload
				close(reloadFinished)
			}()
		}, reloadSignals, shutdownSignals)
	}()

	reloadSignals <- testSignal("reload")

	select {
	case <-reloadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not start")
	}

	shutdownSignals <- testSignal("shutdown")

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("expected clean shutdown, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop while reload was still running")
	}

	close(releaseReload)

	select {
	case <-reloadFinished:
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not finish after release")
	}
}

// goBuildLdflagsLine extracts the `go build ... -ldflags="..."` line from a
// Dockerfile so tests can assert on exactly what gets baked into the binary.
func goBuildLdflagsLine(t *testing.T, dockerfilePath string) string {
	t.Helper()

	content, err := os.ReadFile(dockerfilePath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", dockerfilePath, err)
	}

	for _, line := range strings.Split(string(content), "\n") {
		if strings.Contains(line, "-ldflags=") {
			return line
		}
	}

	t.Fatalf("no -ldflags line found in %s", dockerfilePath)
	return ""
}

// TestDockerfile_GoBuildLdflags_InjectsAppVersion pins the bug where
// Dockerfile declared ARG APP_VERSION and threaded it into the frontend
// build, but never into the Go binary's -ldflags — so every release image
// silently shipped main.Version's "dev" default (e.g. into the
// leafwiki_build_info metric).
func TestDockerfile_GoBuildLdflags_InjectsAppVersion(t *testing.T) {
	line := goBuildLdflagsLine(t, filepath.Join("..", "..", "Dockerfile"))

	if !strings.Contains(line, "-X main.Version=${APP_VERSION}") {
		t.Fatalf("expected Dockerfile go build ldflags to inject main.Version from APP_VERSION, got: %s", line)
	}
}

// TestDockerfileBuilder_GoBuildLdflags_InjectsAppVersion is the same
// regression check for Dockerfile.builder, used by `make release` to
// produce the binaries attached to GitHub Releases.
func TestDockerfileBuilder_GoBuildLdflags_InjectsAppVersion(t *testing.T) {
	line := goBuildLdflagsLine(t, filepath.Join("..", "..", "Dockerfile.builder"))

	if !strings.Contains(line, "-X main.Version=${APP_VERSION}") {
		t.Fatalf("expected Dockerfile.builder go build ldflags to inject main.Version from APP_VERSION, got: %s", line)
	}
}

// dockerBuildStageDeclaresArg checks that the multi-stage Docker build
// stage containing marker (e.g. the `go build` line) is preceded by its own
// `ARG argName` declaration *within that stage*. Docker scopes ARG per
// build stage: an ARG declared in an earlier stage does not carry into a
// later one, even though `${argName}` still substitutes silently as an
// empty string there instead of failing the build.
func dockerBuildStageDeclaresArg(t *testing.T, dockerfilePath, marker, argName string) bool {
	t.Helper()

	content, err := os.ReadFile(dockerfilePath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", dockerfilePath, err)
	}

	lines := strings.Split(string(content), "\n")

	markerIdx := -1
	for i, line := range lines {
		if strings.Contains(line, marker) {
			markerIdx = i
			break
		}
	}
	if markerIdx == -1 {
		t.Fatalf("no line containing %q found in %s", marker, dockerfilePath)
	}

	stageStart := 0
	for i := markerIdx; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "FROM ") {
			stageStart = i
			break
		}
	}

	for _, line := range lines[stageStart:markerIdx] {
		if strings.TrimSpace(line) == "ARG "+argName {
			return true
		}
	}
	return false
}

// TestDockerfile_GoBuildStage_DeclaresAppVersionArg pins the bug where
// Dockerfile's backend-build stage used ${APP_VERSION} in its go build
// -ldflags without re-declaring `ARG APP_VERSION` in that stage (it was
// only declared in the earlier frontend-build stage). Docker scopes ARG per
// stage, so the ldflags line silently baked in an empty version string
// instead of failing the build — every v0.12.x release image/binary shipped
// main.Version="" (visible in the leafwiki_build_info metric and in the
// snapshot/restore version-mismatch check, which silently no-ops when
// WikiVersion is empty).
func TestDockerfile_GoBuildStage_DeclaresAppVersionArg(t *testing.T) {
	if !dockerBuildStageDeclaresArg(t, filepath.Join("..", "..", "Dockerfile"), "go build", "APP_VERSION") {
		t.Fatal("Dockerfile's go build stage uses ${APP_VERSION} without declaring ARG APP_VERSION in that stage")
	}
}

// TestDockerfileBuilder_GoBuildStage_DeclaresAppVersionArg is the same
// regression check for Dockerfile.builder's builder stage.
func TestDockerfileBuilder_GoBuildStage_DeclaresAppVersionArg(t *testing.T) {
	if !dockerBuildStageDeclaresArg(t, filepath.Join("..", "..", "Dockerfile.builder"), "go build", "APP_VERSION") {
		t.Fatal("Dockerfile.builder's builder stage uses ${APP_VERSION} without declaring ARG APP_VERSION in that stage")
	}
}

// TestResolveVersionScript_AppVersionEnvOverride_ReturnsEnvValue exercises
// the deterministic branch of scripts/resolve-version.sh (the shared
// algorithm used by both `make build`/`make run` and vite.config.ts). The
// git-describe fallback branch is intentionally not tested here since its
// output depends on the local repo's tag state and CI checkout depth.
func TestResolveVersionScript_AppVersionEnvOverride_ReturnsEnvValue(t *testing.T) {
	scriptPath := filepath.Join("..", "..", "scripts", "resolve-version.sh")

	// Windows can't execute a shell script directly, and no shell can be
	// assumed there: bash on PATH may be the WSL launcher, and sh is only
	// there with Git for Windows. The script is a Unix build tool (make, vite),
	// so run it where its shebang works. Not through sh elsewhere either: the
	// script uses `set -o pipefail`, which dash rejects.
	if runtime.GOOS == "windows" {
		t.Skip("resolve-version.sh is a Unix build script; Windows can't execute it directly")
	}

	cmd := exec.Command(scriptPath)
	cmd.Env = append(os.Environ(), "APP_VERSION=v9.9.9-test")

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("resolve-version.sh failed: %v", err)
	}

	if got := strings.TrimSpace(string(out)); got != "v9.9.9-test" {
		t.Fatalf("expected resolve-version.sh to echo APP_VERSION override, got: %q", got)
	}
}

// TestMakefile_BuildAndRunTargets_InjectVersionLdflags pins that the local
// `make build`/`make run` targets inject main.Version the same way the
// release/Docker targets do, instead of leaving local builds on the "dev"
// default silently.
func TestMakefile_BuildAndRunTargets_InjectVersionLdflags(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatalf("failed to read Makefile: %v", err)
	}
	content := string(raw)

	for _, target := range []string{"build:", "run:"} {
		idx := strings.Index(content, target)
		if idx == -1 {
			t.Fatalf("Makefile target %q not found", target)
		}

		recipeEnd := strings.Index(content[idx:], "\n\n")
		if recipeEnd == -1 {
			recipeEnd = len(content) - idx
		}
		recipe := content[idx : idx+recipeEnd]

		if !strings.Contains(resolveMakeVars(content, recipe), "-X main.Version=$(VERSION)") {
			t.Fatalf("expected Makefile %q recipe to inject main.Version from $(VERSION), got: %s", target, recipe)
		}
	}
}

var makeVarAssignment = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)\s*(?::=|\?=|=)\s*(.*)$`)

// resolveMakeVars expands $(NAME) references in s using NAME's assignment
// elsewhere in the Makefile, so the check above still works when a recipe
// builds its ldflags from a variable (e.g. $(LDFLAGS)) instead of a literal
// string. $(VERSION) itself is left unresolved since the test asserts on
// that exact reference.
func resolveMakeVars(content, s string) string {
	assignments := map[string]string{}
	for _, m := range makeVarAssignment.FindAllStringSubmatch(content, -1) {
		assignments[m[1]] = m[2]
	}
	delete(assignments, "VERSION")

	for changed := true; changed; {
		changed = false
		for name, value := range assignments {
			token := "$(" + name + ")"
			if strings.Contains(s, token) {
				s = strings.ReplaceAll(s, token, value)
				changed = true
			}
		}
	}
	return s
}

// TestViteConfig_ResolvesVersionViaSharedScript pins that the frontend
// build resolves its version through the same scripts/resolve-version.sh
// used by the Go build, rather than a second, independently-drifting
// git-describe implementation in JS.
func TestViteConfig_ResolvesVersionViaSharedScript(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "ui", "leafwiki-ui", "vite.config.ts"))
	if err != nil {
		t.Fatalf("failed to read vite.config.ts: %v", err)
	}

	if !strings.Contains(string(content), "scripts/resolve-version.sh") {
		t.Fatalf("expected vite.config.ts to resolve its version via scripts/resolve-version.sh, got:\n%s", content)
	}
}

func TestRootCommandUsage_AdminPasswordIsOptional(t *testing.T) {
	var buf bytes.Buffer

	cmd := newRootCommand()
	cmd.Writer = &buf
	cmd.ErrWriter = &buf
	if err := cmd.Run(context.Background(), []string{"leafwiki", "--help"}); err != nil {
		t.Fatalf("cmd.Run(--help) error = %v", err)
	}

	if !strings.Contains(buf.String(), "[--admin-password <PASSWORD>]") {
		t.Fatalf("expected usage to mark --admin-password as optional, got:\n%s", buf.String())
	}
}

func TestAdminPasswordRequiredMessage(t *testing.T) {
	t.Run("maps a wrapped ErrAdminPasswordRequired to the startup message", func(t *testing.T) {
		err := fmt.Errorf("init auth: %w", auth.ErrAdminPasswordRequired)
		msg, ok := adminPasswordRequiredMessage(err)
		if !ok || !strings.Contains(msg, "LEAFWIKI_ADMIN_PASSWORD") {
			t.Fatalf("adminPasswordRequiredMessage() = %q, %v, want the admin password message", msg, ok)
		}
	})

	t.Run("ignores other errors", func(t *testing.T) {
		if msg, ok := adminPasswordRequiredMessage(auth.ErrPasswordTooShort); ok {
			t.Fatalf("adminPasswordRequiredMessage(ErrPasswordTooShort) = %q, true, want false", msg)
		}
	})
}

// --enable-share-links / LEAFWIKI_ENABLE_SHARE_LINKS, when set either way,
// pins share links; unset, an admin switches them in share-links.json, which
// is written at startup (off) when missing so every snapshot carries it.
func TestBuildShareLinksToggle_FlagSetOrUnset_PinsOrLeavesItToAdmins(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		env            string // LEAFWIKI_ENABLE_SHARE_LINKS; "" = unset
		file           string // share-links.json before startup; "" = missing
		wantEnabled    bool
		wantEnvManaged bool
		wantFile       string // share-links.json after startup; "" = missing
		wantErr        bool
	}{
		{name: "unset, no file", wantFile: "{\n  \"enabled\": false\n}"},
		{name: "unset, switched on before", file: `{"enabled":true}`, wantEnabled: true, wantFile: `{"enabled":true}`},
		{name: "flag on", args: []string{"--enable-share-links"}, wantEnabled: true, wantEnvManaged: true},
		{name: "flag off", args: []string{"--enable-share-links=false"}, wantEnvManaged: true},
		{name: "env on", env: "true", wantEnabled: true, wantEnvManaged: true},
		{name: "env off over a switched-on file", env: "false", file: `{"enabled":true}`, wantEnvManaged: true, wantFile: `{"enabled":true}`},
		{name: "env blank counts as unset", env: "  ", file: `{"enabled":true}`, wantEnabled: true, wantFile: `{"enabled":true}`},
		{name: "env 0 pins off", env: "0", file: `{"enabled":true}`, wantEnvManaged: true, wantFile: `{"enabled":true}`},
		{name: "env yes pins on", env: "yes", wantEnabled: true, wantEnvManaged: true},
		{name: "flag off wins over env on", args: []string{"--enable-share-links=false"}, env: "true", wantEnvManaged: true},
		{name: "unset, switched off before", file: `{"enabled":false}`, wantFile: `{"enabled":false}`},
		{name: "unset, corrupt file is an error", file: `{"enabled":`, wantErr: true, wantFile: `{"enabled":`},
		{name: "unset, wrong type is an error", file: `{"enabled":"true"}`, wantErr: true, wantFile: `{"enabled":"true"}`},
		{name: "flag over a corrupt file ignores it", args: []string{"--enable-share-links"}, file: `{"enabled":`, wantEnabled: true, wantEnvManaged: true, wantFile: `{"enabled":`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			path := filepath.Join(dataDir, sharing.SwitchFile)
			if tc.file != "" {
				if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			// t.Setenv restores the developer's own value afterwards; unsetting
			// keeps an exported LEAFWIKI_ENABLE_SHARE_LINKS out of the unset rows.
			t.Setenv("LEAFWIKI_ENABLE_SHARE_LINKS", tc.env)
			if tc.env == "" {
				if err := os.Unsetenv("LEAFWIKI_ENABLE_SHARE_LINKS"); err != nil {
					t.Fatalf("unset LEAFWIKI_ENABLE_SHARE_LINKS: %v", err)
				}
			}
			cfg := &serverConfig{}
			cmd := newRootCommandWithConfig(cfg)
			cmd.Writer, cmd.ErrWriter = io.Discard, io.Discard
			cmd.Action = func(_ context.Context, cmd *cli.Command) error {
				toggle, err := buildShareLinksToggle(cmd, cfg)
				if tc.wantErr {
					if err == nil {
						t.Errorf("buildShareLinksToggle succeeded, want an error")
					}
					return nil
				}
				if err != nil {
					t.Fatalf("buildShareLinksToggle: %v", err)
				}
				if toggle.Enabled() != tc.wantEnabled || toggle.EnvManaged() != tc.wantEnvManaged {
					t.Errorf("Enabled = %v, EnvManaged = %v; want %v, %v", toggle.Enabled(), toggle.EnvManaged(), tc.wantEnabled, tc.wantEnvManaged)
				}
				return nil
			}
			if err := cmd.Run(context.Background(), append([]string{"leafwiki", "--data-dir", dataDir}, tc.args...)); err != nil {
				t.Fatalf("cmd.Run: %v", err)
			}
			data, err := os.ReadFile(path)
			if got := strings.TrimSpace(string(data)); (err == nil) != (tc.wantFile != "") || got != tc.wantFile {
				t.Errorf("share-links.json = %q (err %v), want %q", got, err, tc.wantFile)
			}
		})
	}
}

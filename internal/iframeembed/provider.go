// Package iframeembed owns the instance-wide allowlist of hosts whose pages a
// raw <iframe> in page content may show (ADR-0028). The frontend decides per
// iframe whether its src is on the list; this package only holds and
// validates the list and hands it to the router.
//
// Like internal/publicaccess, the list is read through a Provider. Today only
// Fixed exists, pinned by --iframe-allowed-hosts /
// LEAFWIKI_IFRAME_ALLOWED_HOSTS at startup: the shell's Content-Security-Policy
// is built once from the list, so a runtime-managed implementation needs a
// per-request policy first.
package iframeembed

import "slices"

// configFieldName is the GET /api/config field that carries the allowlist.
const configFieldName = "iframeAllowedHosts"

// Provider is the read-only view of the iframe host allowlist that the HTTP
// layer depends on. The value returned by Fixed implements it.
type Provider interface {
	// AllowedHosts returns the normalized host names (see ParseHosts) whose
	// pages may be framed. The caller may modify the returned slice.
	AllowedHosts() []string
	// ConfigFields returns the GET /api/config fields of the allowlist.
	ConfigFields() map[string]any
	// FrameSources returns the allowed hosts as https origins for the
	// shell's Content-Security-Policy frame-src.
	FrameSources() []string
}

// Fixed returns a Provider pinned to hosts, which must already be normalized
// by ParseHosts. nil means no host is allowed.
func Fixed(hosts []string) Provider {
	return fixedProvider{hosts: slices.Clone(hosts)}
}

type fixedProvider struct {
	hosts []string
}

func (f fixedProvider) AllowedHosts() []string {
	if f.hosts == nil {
		return []string{}
	}
	return slices.Clone(f.hosts)
}

func (f fixedProvider) ConfigFields() map[string]any {
	return map[string]any{configFieldName: f.AllowedHosts()}
}

func (f fixedProvider) FrameSources() []string {
	sources := make([]string, 0, len(f.hosts))
	for _, host := range f.hosts {
		sources = append(sources, "https://"+host)
	}
	return sources
}

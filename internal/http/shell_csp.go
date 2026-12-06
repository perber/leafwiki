package http

import (
	"regexp"
	"strings"
)

// FrameSourceProvider adds CSP source expressions (e.g.
// "https://player.vimeo.com") to the shell's frame-src, next to 'self'. The
// providers in RouterOptions.FrameSources are read once, when the router is
// built; a provider whose sources change at runtime needs a per-request policy
// first (ADR-0028). Only https origins of plain lowercase host names are kept
// (frameSourcePattern); keywords, schemes, wildcards, ports and paths are
// dropped, so no provider can widen frame-src or end the directive.
type FrameSourceProvider interface {
	// FrameSources returns the sources to allow in frame-src.
	FrameSources() []string
}

// shellCSP returns the Content-Security-Policy of the SPA shell document, or
// "" when security headers are disabled. See ADR-0024 for why it has no
// default-src and no style-, img-, font-, media- or connect-src: each would
// block legitimate wiki content or admin CSS. The directives below do not fall
// back to default-src, so they hold without it.
//
// frame-ancestors 'none': nothing frames the app, not even the wiki itself.
// Assets keep X-Frame-Options SAMEORIGIN for the PDF embed; a framed shell
// would only ever be an embed whose src led back into the app.
//
// script-src 'self' is left out while InjectCodeInHeader contains active
// script: the built index.html has no inline script, so the admin's header
// code is the only source the restriction would block. frame-src is left out
// while InjectCodeInHeader is set at all: header code (chat or analytics
// widgets) often frames its own origin, which the policy cannot know.
func shellCSP(opts RouterOptions) string {
	if opts.DisableSecurityHeaders {
		return ""
	}
	const policy = "object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
	var directives []string
	if !containsActiveScript(opts.InjectCodeInHeader) {
		directives = append(directives, "script-src 'self'")
	}
	if strings.TrimSpace(opts.InjectCodeInHeader) == "" {
		directives = append(directives, frameSrc(opts.FrameSources))
	}
	return strings.Join(append(directives, policy), "; ")
}

// frameSrc builds the frame-src directive: the wiki itself (the PDF embed
// frames its own assets) and every provider's sources, in order.
func frameSrc(providers []FrameSourceProvider) string {
	sources := []string{"'self'"}
	for _, provider := range providers {
		for _, source := range provider.FrameSources() {
			if !frameSourcePattern.MatchString(source) {
				continue
			}
			sources = append(sources, source)
		}
	}
	return "frame-src " + strings.Join(sources, " ")
}

// frameSourcePattern is an https origin whose host is lowercase LDH labels:
// no port, path, wildcard or trailing dot.
var frameSourcePattern = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// inlineHandlerAttr matches an on…= event handler attribute after whitespace,
// a slash or a closing quote (<img/onerror=…>, <img src="x"onerror=…>).
var inlineHandlerAttr = regexp.MustCompile(`[\s/"']on[a-z]+\s*=`)

// containsActiveScript reports whether admin header code would run script:
// a <script> element, a javascript: URL or an inline event handler. It errs
// toward true: a false positive only costs the script restriction for an
// install that set header code, a false negative breaks that code visibly.
func containsActiveScript(code string) bool {
	lower := strings.ToLower(code)
	return strings.Contains(lower, "<script") ||
		strings.Contains(lower, "javascript:") ||
		inlineHandlerAttr.MatchString(lower)
}

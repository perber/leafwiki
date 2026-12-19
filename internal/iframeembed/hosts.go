package iframeembed

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// MaxHosts is the longest allowlist ParseHosts accepts. Every host ends up in
// the shell's Content-Security-Policy header, so the list stays short.
const MaxHosts = 50

const (
	maxHostLength  = 253
	maxLabelLength = 63
)

// hostLabel is one lowercase ASCII letter-digit-hyphen label: no leading or
// trailing hyphen. Non-ASCII names are written in punycode (xn--…).
var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// numericLabel matches a last label that makes the WHATWG URL parser treat
// the whole host as an IPv4 address ("ends in a number"): decimal digits, or
// 0x followed by hex digits (also a bare 0x). Such a host never comes back
// from URL.hostname as written.
var numericLabel = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)

// ParseHosts parses the comma-separated allowlist of --iframe-allowed-hosts
// into normalized host names: trimmed, lowercased, without a trailing dot,
// duplicates dropped, order kept. Empty entries are skipped, so "" is the
// empty list. An entry that is not a plain DNS host name (scheme, port,
// path, wildcard, IP address, non-ASCII) or more than MaxHosts entries fail
// with ErrCodeInvalidHost.
func ParseHosts(raw string) ([]string, error) {
	hosts := []string{}
	seen := map[string]bool{}
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		host, err := normalizeHost(entry)
		if err != nil {
			return nil, err
		}
		if seen[host] {
			continue
		}
		seen[host] = true
		hosts = append(hosts, host)
	}
	if len(hosts) > MaxHosts {
		return nil, errTooManyHosts(len(hosts))
	}
	return hosts, nil
}

// normalizeHost lowercases entry, strips one trailing dot and checks that
// what is left is a DNS host name the browser's URL parser keeps unchanged,
// so an exact comparison with URL.hostname matches.
func normalizeHost(entry string) (string, error) {
	// ASCII check before lowercasing: strings.ToLower maps some non-ASCII
	// letters (the Kelvin sign) to ASCII ones.
	if !isASCII(entry) {
		return "", errInvalidHost(entry)
	}
	host := strings.TrimSuffix(strings.ToLower(entry), ".")
	if host == "" || len(host) > maxHostLength {
		return "", errInvalidHost(entry)
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) > maxLabelLength || !hostLabel.MatchString(label) {
			return "", errInvalidHost(entry)
		}
	}
	if numericLabel.MatchString(labels[len(labels)-1]) {
		return "", errInvalidHost(entry)
	}
	// Punycode labels (xn--…) must decode: the browser's URL parser rejects
	// one that doesn't, or re-encodes it differently, so it would never match.
	if strings.Contains(host, "xn--") {
		if ascii, err := idna.Lookup.ToASCII(host); err != nil || ascii != host {
			return "", errInvalidHost(entry)
		}
	}
	return host, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

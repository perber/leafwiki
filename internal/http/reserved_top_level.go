package http

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// The top-level URL namespace: every first path segment that a page directly
// under the root must not take as its slug, because a route answers /<segment>
// before the page could (ADR-0027). This file is the one place that declares
// it; the composition root hands ReservedTopLevelSegments to the tree, which
// enforces it. internal/http/reserved_slugs_test.go checks it against the
// registered routes, and the SPA test reservedTopLevelRoutes.test.ts checks
// the SPA list against router.tsx.

// serverTopLevelSegments are the first segments of routes the server answers
// itself (API, assets, embedded frontend, branding, avatars). A slice that registers a
// new top-level route adds its segment here. The shell never answers them
// (shellReservedPrefixes).
var serverTopLevelSegments = []string{"api", "assets", "static", "branding", "avatars"}

// legacyReservedTopLevel have no route, but stay reserved. The asymmetry is
// deliberate: removing a reservation later is free, adding one later hits the
// top-level pages created in between.
var legacyReservedTopLevel = []string{"edit", "user"}

// spaTopLevelRoutesJSON is the contract with the SPA: the first segment of
// every top-level route in ui/leafwiki-ui/src/features/router/router.tsx. The
// UI reads the file only in its tests; the Docker frontend stage copies only
// ui/leafwiki-ui, so the app bundle must not import it.
//
//go:embed reserved_top_level_spa_routes.json
var spaTopLevelRoutesJSON []byte

// spaTopLevelSegments is parsed once at init. The file is embedded at build
// time, so a broken one panics with the parse error at init: every test binary
// of this package and of its importers fails, and so does the server at
// startup. TestParseSPATopLevelSegments_RejectsBrokenFiles covers the parse
// rules.
var spaTopLevelSegments = mustParseSPATopLevelSegments(spaTopLevelRoutesJSON)

var reservedTopLevelSegments = unionSorted(serverTopLevelSegments, spaTopLevelSegments, legacyReservedTopLevel)

// topLevelSegmentPattern is a lower-case slug: the tree compares reserved
// names case-insensitively, a segment with a slash or a parameter is no name.
var topLevelSegmentPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ReservedTopLevelSegments returns the server segments, the SPA route segments
// and the legacy reservations, sorted, without duplicates, in a new slice.
func ReservedTopLevelSegments() []string {
	return slices.Clone(reservedTopLevelSegments)
}

func mustParseSPATopLevelSegments(data []byte) []string {
	segments, err := parseSPATopLevelSegments(data)
	if err != nil {
		panic(fmt.Sprintf("embedded reserved_top_level_spa_routes.json: %v", err))
	}
	return segments
}

func parseSPATopLevelSegments(data []byte) ([]string, error) {
	var doc struct {
		Segments []string `json:"segments"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if len(doc.Segments) == 0 {
		return nil, errors.New("lists no segments")
	}
	for _, segment := range doc.Segments {
		if !topLevelSegmentPattern.MatchString(segment) {
			return nil, fmt.Errorf("segment %q is not a lower-case slug", segment)
		}
	}
	return doc.Segments, nil
}

func unionSorted(lists ...[]string) []string {
	var all []string
	for _, list := range lists {
		all = append(all, list...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

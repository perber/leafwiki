package http

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

func TestReservedTopLevelSegments_UnionOfDeclarations_SortedAndDistinct(t *testing.T) {
	got := ReservedTopLevelSegments()
	if !slices.IsSorted(got) {
		t.Errorf("ReservedTopLevelSegments() = %v, want sorted", got)
	}
	if len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Errorf("ReservedTopLevelSegments() = %v, want no duplicates", got)
	}

	sources := []struct {
		name     string
		segments []string
	}{
		{name: "server segment", segments: serverTopLevelSegments},
		{name: "SPA route segment", segments: spaTopLevelSegments},
		{name: "legacy segment", segments: legacyReservedTopLevel},
	}
	for _, source := range sources {
		if len(source.segments) == 0 {
			t.Errorf("no %s declared", source.name)
		}
		for _, segment := range source.segments {
			if !slices.Contains(got, segment) {
				t.Errorf("%s %q missing from ReservedTopLevelSegments() = %v", source.name, segment, got)
			}
		}
	}
}

// ReservedTopLevelSegments returns a copy, so a caller cannot change what the
// next caller gets.
func TestReservedTopLevelSegments_ReturnsCopy(t *testing.T) {
	first := ReservedTopLevelSegments()
	first[0] = "changed"
	if second := ReservedTopLevelSegments(); second[0] == "changed" {
		t.Fatalf("ReservedTopLevelSegments() shares its backing array: %v", second)
	}
}

// The embedded SPA contract is parsed at package init, so a broken file already
// fails this test binary (and those of its importers) at init with the parse
// error; this test pins that the checked-in file parses to what the package
// holds. The parse rules are covered by
// TestParseSPATopLevelSegments_RejectsBrokenFiles.
func TestReservedTopLevelSPARoutes_EmbeddedFile_IsValid(t *testing.T) {
	data, err := os.ReadFile("reserved_top_level_spa_routes.json")
	if err != nil {
		t.Fatalf("read reserved_top_level_spa_routes.json: %v", err)
	}
	segments, err := parseSPATopLevelSegments(data)
	if err != nil {
		t.Fatalf("parseSPATopLevelSegments: %v", err)
	}
	if !slices.Equal(segments, spaTopLevelSegments) {
		t.Errorf("parsed %v, package holds %v", segments, spaTopLevelSegments)
	}
}

func TestParseSPATopLevelSegments_RejectsBrokenFiles(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{name: "not JSON", data: `{`},
		{name: "no segments", data: `{"segments": []}`},
		{name: "empty segment", data: `{"segments": ["login", ""]}`},
		{name: "segment with a slash", data: `{"segments": ["p/x"]}`},
		{name: "upper-case segment", data: `{"segments": ["Login"]}`},
		// An editor that writes a BOM breaks the file; it must fail here,
		// not only as a panic at startup.
		{name: "UTF-8 BOM", data: "\ufeff" + `{"segments": ["login"]}`},
		{name: "segment with a dot", data: `{"segments": ["favicon.svg"]}`},
		{name: "segment with surrounding space", data: `{"segments": [" login"]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := parseSPATopLevelSegments([]byte(tc.data)); err == nil {
				t.Fatalf("parseSPATopLevelSegments(%s) = %v, want an error", tc.data, got)
			}
		})
	}
}

// A Windows checkout with core.autocrlf=true embeds the file with CRLF line
// endings; the reserved segments must not change.
func TestParseSPATopLevelSegments_CRLF_SameSegments(t *testing.T) {
	data, err := os.ReadFile("reserved_top_level_spa_routes.json")
	if err != nil {
		t.Fatalf("read reserved_top_level_spa_routes.json: %v", err)
	}
	got, err := parseSPATopLevelSegments(bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")))
	if err != nil {
		t.Fatalf("parseSPATopLevelSegments(CRLF): %v", err)
	}
	if !slices.Equal(got, spaTopLevelSegments) {
		t.Errorf("parseSPATopLevelSegments(CRLF) = %v, want %v", got, spaTopLevelSegments)
	}
}

// The shell never answers a server segment, so its prefixes are exactly
// serverTopLevelSegments.
func TestShellReservedPrefixes_AreServerSegments(t *testing.T) {
	var want []string
	for _, segment := range serverTopLevelSegments {
		want = append(want, "/"+segment)
	}
	if !slices.Equal(shellReservedPrefixes, want) {
		t.Fatalf("shellReservedPrefixes = %v, want %v", shellReservedPrefixes, want)
	}
}

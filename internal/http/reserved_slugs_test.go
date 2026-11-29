package http_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/wiki"
)

// A page directly under the root has the URL /<slug>, so every first segment
// of a server or SPA route has to be reserved there, or a page with that slug
// is unreachable. These tests fail when a route is added without reserving its
// name, and when a reservation outlives its route.

// legacyRootReservedSlugs have no route, but stay reserved: dropping a
// reservation and adding it again later would hit pages created in between.
var legacyRootReservedSlugs = map[string]bool{
	"edit": true,
	"user": true,
}

// unreservedTopLevelRoutes are known gaps: routes whose name a top-level page
// can still take, which shadows it. Each entry is not reserved yet; tracked as
// a follow-up issue (reserve avatars, behaviour change).
var unreservedTopLevelRoutes = map[string]bool{
	"avatars": true, // /avatars/:userId, internal/wiki/avatar/routes.go
}

// spaTopLevelRoutes reads the SPA's top-level route segments, which
// ui/leafwiki-ui/src/features/router/reservedTopLevelRoutes.test.ts keeps in
// sync with router.tsx.
func spaTopLevelRoutes(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate reserved_slugs_test.go")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "ui", "leafwiki-ui", "src", "features", "router", "reservedTopLevelRoutes.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read SPA route list: %v", err)
	}
	var doc struct {
		Segments []string `json:"segments"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if len(doc.Segments) == 0 {
		t.Fatalf("%s lists no segments", path)
	}
	return doc.Segments
}

// backendFirstSegments returns the distinct first path segment of every route
// of a fully registered router. Besides the API docs fixture's options it
// turns on what NewRouter registers only by configuration: the embedded
// frontend (/static, /favicon.svg) and a custom stylesheet (/custom.css);
// /assets comes with the wiki's assets directory.
func backendFirstSegments(t *testing.T) []string {
	t.Helper()
	old := httpinternal.EmbedFrontend
	httpinternal.EmbedFrontend = "true"
	t.Cleanup(func() { httpinternal.EmbedFrontend = old })
	_, router := newAPIDocsRouterWith(t, func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.CustomStylesheet = "custom.css"
	})

	var segments []string
	for _, route := range router.Routes() {
		first, _, _ := strings.Cut(strings.TrimPrefix(route.Path, "/"), "/")
		if !slices.Contains(segments, first) {
			segments = append(segments, first)
		}
	}
	return segments
}

// backendTopLevelRoutes is backendFirstSegments without file names
// (favicon.svg, custom.css) and parameters: a slug has no dot, and a
// parameter is no fixed name.
func backendTopLevelRoutes(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, segment := range backendFirstSegments(t) {
		if segment == "" || strings.Contains(segment, ".") || segment[0] == ':' || segment[0] == '*' {
			continue
		}
		names = append(names, segment)
	}
	return names
}

func TestReservedSlugs_RouterFixture_RegistersConditionalRoutes(t *testing.T) {
	segments := backendFirstSegments(t)
	for _, want := range []string{"api", "assets", "static", "favicon.svg", "custom.css", "branding", "avatars"} {
		if !slices.Contains(segments, want) {
			t.Errorf("router fixture registers no /%s route; enable its option in backendFirstSegments", want)
		}
	}
}

func TestReservedSlugs_TopLevelRoutes_AreReservedAtRoot(t *testing.T) {
	sources := []struct {
		name     string
		segments []string
	}{
		{name: "backend route", segments: backendTopLevelRoutes(t)},
		{name: "SPA route (reservedTopLevelRoutes.json)", segments: spaTopLevelRoutes(t)},
	}
	for name := range unreservedTopLevelRoutes {
		if !slices.Contains(sources[0].segments, name) && !slices.Contains(sources[1].segments, name) {
			t.Errorf("unreservedTopLevelRoutes has %q, but no backend or SPA route starts with it; remove it", name)
		}
	}
	for _, source := range sources {
		for _, segment := range source.segments {
			t.Run(segment, func(t *testing.T) {
				reserved := tree.IsReservedAtRoot(segment)
				switch {
				case unreservedTopLevelRoutes[segment] && reserved:
					t.Errorf("/%s is reserved now; remove it from unreservedTopLevelRoutes", segment)
				case !unreservedTopLevelRoutes[segment] && !reserved:
					t.Errorf("%s /%s is not reserved at the root; add %q to rootReservedSlugs in internal/core/tree/slug_service.go", source.name, segment, segment)
				}
			})
		}
	}
}

func TestReservedSlugs_RootReservedSlugs_HaveARoute(t *testing.T) {
	routes := append(backendTopLevelRoutes(t), spaTopLevelRoutes(t)...)
	for _, slug := range tree.RootReservedSlugs() {
		t.Run(slug, func(t *testing.T) {
			hasRoute := slices.Contains(routes, slug)
			switch {
			case hasRoute && legacyRootReservedSlugs[slug]:
				t.Errorf("%q has a route now; remove it from legacyRootReservedSlugs", slug)
			case !hasRoute && !legacyRootReservedSlugs[slug]:
				t.Errorf("rootReservedSlugs in internal/core/tree/slug_service.go has %q, but no backend or SPA route starts with it; "+
					"remove it, or keep it as a reviewed entry in legacyRootReservedSlugs", slug)
			}
		})
	}
}

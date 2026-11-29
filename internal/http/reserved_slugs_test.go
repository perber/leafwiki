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
	"github.com/perber/wiki/internal/restore"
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

// routeOptionSets are the router configurations backendFirstSegments merges,
// so a route registered only under one option still counts. Each set starts
// from the API docs fixture (revision, link refactor, API keys, backup,
// snapshot, restore, shares on) plus a custom stylesheet (/custom.css) and the
// embedded frontend (/static, /favicon.svg); /assets comes with the wiki's
// assets directory. Options that gate route or middleware registration in
// NewRouter or a slice's RegisterRoutes: AuthDisabled, EnableRevision,
// EnableLinkRefactor, HTTPRemoteUser, WriteGate, APIKeyService. A new
// route-gating option must be added here.
var routeOptionSets = []struct {
	name     string
	override func(*httpinternal.RouterOptions, *wiki.Wiki)
}{
	{name: "fixture"},
	{name: "auth disabled", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.AuthDisabled = true
	}},
	{name: "proxy auth", override: func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
		o.HTTPRemoteUser = httpinternal.HTTPRemoteUserConfig{Enabled: true, HeaderName: "X-Remote-User", UserService: w.UserService}
	}},
	{name: "write gate", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.WriteGate = restore.NewWriteGate()
	}},
	{name: "features off", override: func(o *httpinternal.RouterOptions, _ *wiki.Wiki) {
		o.EnableRevision = false
		o.EnableLinkRefactor = false
		o.EnableAPIKeyManagement = false
		o.APIKeyService = nil
	}},
}

// backendFirstSegments returns the distinct first path segment of every route
// of the routers built from routeOptionSets.
func backendFirstSegments(t *testing.T) []string {
	t.Helper()
	old := httpinternal.EmbedFrontend
	httpinternal.EmbedFrontend = "true"
	t.Cleanup(func() { httpinternal.EmbedFrontend = old })

	var segments []string
	for _, set := range routeOptionSets {
		_, router := newAPIDocsRouterWith(t, func(o *httpinternal.RouterOptions, w *wiki.Wiki) {
			o.CustomStylesheet = "custom.css"
			if set.override != nil {
				set.override(o, w)
			}
		})
		for _, route := range router.Routes() {
			first, _, _ := strings.Cut(strings.TrimPrefix(route.Path, "/"), "/")
			if !slices.Contains(segments, first) {
				segments = append(segments, first)
			}
		}
	}
	return segments
}

// topLevelNames drops file names (favicon.svg, custom.css) and parameters
// from first segments: a slug has no dot, and a parameter is no fixed name.
func topLevelNames(segments []string) []string {
	var names []string
	for _, segment := range segments {
		if segment == "" || strings.Contains(segment, ".") || segment[0] == ':' || segment[0] == '*' {
			continue
		}
		names = append(names, segment)
	}
	return names
}

// The routers are built once (one per routeOptionSets entry) and shared by
// the checks below.
func TestReservedSlugs_TopLevelNames_MatchRoutes(t *testing.T) {
	segments := backendFirstSegments(t)
	backend := topLevelNames(segments)
	spa := spaTopLevelRoutes(t)

	t.Run("router fixture registers conditional routes", func(t *testing.T) {
		for _, want := range []string{"api", "assets", "static", "favicon.svg", "custom.css", "branding", "avatars"} {
			if !slices.Contains(segments, want) {
				t.Errorf("router fixture registers no /%s route; enable its option in routeOptionSets", want)
			}
		}
	})

	t.Run("top-level routes are reserved at the root", func(t *testing.T) {
		for name := range unreservedTopLevelRoutes {
			if !slices.Contains(backend, name) && !slices.Contains(spa, name) {
				t.Errorf("unreservedTopLevelRoutes has %q, but no backend or SPA route starts with it; remove it", name)
			}
		}
		sources := []struct {
			name     string
			segments []string
		}{
			{name: "backend route", segments: backend},
			{name: "SPA route (reservedTopLevelRoutes.json)", segments: spa},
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
	})

	t.Run("root-reserved slugs have a route", func(t *testing.T) {
		routes := append(slices.Clone(backend), spa...)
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
	})
}

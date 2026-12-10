package tree

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestTreeService_FirstRootChildPath_FollowsDisplayOrder(t *testing.T) {
	tests := []struct {
		name  string
		order func(ids map[string]string) []string
		want  string
	}{
		{name: "section created first is first", want: "docs"},
		{
			name:  "after SortPages",
			order: func(ids map[string]string) []string { return []string{ids["other"], ids["docs"]} },
			want:  "other",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, ids := subtreeFixture(t)
			if tc.order != nil {
				if err := svc.SortPages("root", tc.order(ids)); err != nil {
					t.Fatalf("SortPages failed: %v", err)
				}
			}

			got, err := svc.FirstRootChildPath()
			if err != nil {
				t.Fatalf("FirstRootChildPath failed: %v", err)
			}
			if got != tc.want {
				t.Errorf("FirstRootChildPath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTreeService_FirstRootChildPath_WithoutNodes_ReturnsError(t *testing.T) {
	tests := []struct {
		name    string
		svc     func(t *testing.T) *TreeService
		wantErr error
	}{
		{name: "tree not loaded", svc: func(t *testing.T) *TreeService { return NewTreeService(t.TempDir(), NewSlugService(nil)) }, wantErr: ErrTreeNotLoaded},
		{
			name: "empty tree",
			svc: func(t *testing.T) *TreeService {
				svc, _ := newLoadedService(t)
				return svc
			},
			wantErr: ErrPageNotFound,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.svc(t).FirstRootChildPath()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != "" {
				t.Errorf("path = %q, want empty", got)
			}
		})
	}
}

// Run with -race: the read must hold the tree lock while SortPages and
// CreateNode rewrite the root's children.
func TestTreeService_FirstRootChildPath_ConcurrentWithMutations(t *testing.T) {
	svc, ids := subtreeFixture(t)
	orders := [][]string{{ids["other"], ids["docs"]}, {ids["docs"], ids["other"]}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			if err := svc.SortPages("root", orders[i%2]); err != nil {
				t.Errorf("SortPages failed: %v", err)
				return
			}
		}
	}()
	for i := 0; i < 200; i++ {
		got, err := svc.FirstRootChildPath()
		if err != nil {
			t.Fatalf("FirstRootChildPath failed: %v", err)
		}
		if got != "docs" && got != "other" {
			t.Fatalf("FirstRootChildPath() = %q, want docs or other", got)
		}
	}
	<-done
}

func TestTreeService_PageRoutes_ListsNodesInNavigationOrder(t *testing.T) {
	svc, ids := subtreeFixture(t)
	if err := svc.SortPages("root", []string{ids["other"], ids["docs"]}); err != nil {
		t.Fatalf("SortPages failed: %v", err)
	}
	all := []string{"other", "docs", "docs/guide", "docs/guide/intro", "docs/faq"}

	tests := []struct {
		name          string
		limit         int
		want          []string
		wantTruncated bool
	}{
		{name: "no limit", limit: 0, want: all},
		{name: "limit equals the node count", limit: len(all), want: all},
		{name: "limit above the node count", limit: 100, want: all},
		{name: "limit below the node count", limit: 3, want: all[:3], wantTruncated: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, truncated, err := svc.PageRoutes(tc.limit)
			if err != nil {
				t.Fatalf("PageRoutes failed: %v", err)
			}
			got := make([]string, len(entries))
			for i, e := range entries {
				got[i] = e.RoutePath
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("route paths = %v, want %v", got, tc.want)
			}
			if truncated != tc.wantTruncated {
				t.Errorf("truncated = %v, want %v", truncated, tc.wantTruncated)
			}
		})
	}
}

func TestTreeService_PageRoutes_CopiesNodeFields(t *testing.T) {
	svc, ids := subtreeFixture(t)

	entries, _, err := svc.PageRoutes(0)
	if err != nil {
		t.Fatalf("PageRoutes failed: %v", err)
	}
	byPath := map[string]RouteEntry{}
	for _, e := range entries {
		byPath[e.RoutePath] = e
	}
	docs, intro := byPath["docs"], byPath["docs/guide/intro"]
	if docs.ID != ids["docs"] || docs.Title != "docs" || docs.Kind != NodeKindSection {
		t.Errorf("docs entry = %+v, want id %s, title docs, kind section", docs, ids["docs"])
	}
	if intro.ID != ids["intro"] || intro.Kind != NodeKindPage {
		t.Errorf("intro entry = %+v, want id %s, kind page", intro, ids["intro"])
	}
	node := svc.GetTree().Children[0].Children[0].Children[0]
	if !intro.UpdatedAt.Equal(node.Metadata.UpdatedAt) || intro.UpdatedAt.IsZero() {
		t.Errorf("intro UpdatedAt = %v, want the node's %v", intro.UpdatedAt, node.Metadata.UpdatedAt)
	}
}

func TestTreeService_PageRoutes_WithoutNodes(t *testing.T) {
	t.Run("tree not loaded", func(t *testing.T) {
		entries, truncated, err := NewTreeService(t.TempDir(), NewSlugService(nil)).PageRoutes(0)
		if !errors.Is(err, ErrTreeNotLoaded) {
			t.Fatalf("err = %v, want ErrTreeNotLoaded", err)
		}
		if entries != nil || truncated {
			t.Errorf("entries = %v, truncated = %v, want nil, false", entries, truncated)
		}
	})
	t.Run("empty tree", func(t *testing.T) {
		svc, _ := newLoadedService(t)
		entries, truncated, err := svc.PageRoutes(0)
		if err != nil {
			t.Fatalf("PageRoutes failed: %v", err)
		}
		if len(entries) != 0 || truncated {
			t.Errorf("entries = %v, truncated = %v, want none", entries, truncated)
		}
	})
}

// Run with -race: the walk must hold the tree lock while SortPages rewrites
// the root's children.
func TestTreeService_PageRoutes_ConcurrentWithMutations(t *testing.T) {
	svc, ids := subtreeFixture(t)
	orders := [][]string{{ids["other"], ids["docs"]}, {ids["docs"], ids["other"]}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			if err := svc.SortPages("root", orders[i%2]); err != nil {
				t.Errorf("SortPages failed: %v", err)
				return
			}
		}
	}()
	for i := 0; i < 100; i++ {
		entries, _, err := svc.PageRoutes(0)
		if err != nil {
			t.Fatalf("PageRoutes failed: %v", err)
		}
		if len(entries) != 5 {
			t.Fatalf("got %d entries, want 5", len(entries))
		}
	}
	<-done
}

// The route lookups by title and by path return route paths computed under
// the read lock, without reading page files.
func TestTreeService_RouteLookups_ReturnRouteEntries(t *testing.T) {
	svc, ids := subtreeFixture(t)
	if _, err := svc.CreateNode("user", nil, "Intro", "intro", nil); err != nil {
		t.Fatalf("CreateNode failed: %v", err)
	}

	tests := []struct {
		name string
		find func() ([]RouteEntry, error)
		want []string
	}{
		{name: "title, one match", find: func() ([]RouteEntry, error) { return svc.RoutesByTitle("faq") }, want: []string{"docs/faq"}},
		{name: "title, other case and spaces", find: func() ([]RouteEntry, error) { return svc.RoutesByTitle("  FAQ ") }, want: []string{"docs/faq"}},
		{name: "title, two matches", find: func() ([]RouteEntry, error) { return svc.RoutesByTitle("intro") }, want: []string{"docs/guide/intro", "intro"}},
		{name: "title, none", find: func() ([]RouteEntry, error) { return svc.RoutesByTitle("missing") }, want: []string{}},
		{name: "title, blank", find: func() ([]RouteEntry, error) { return svc.RoutesByTitle(" ") }, want: []string{}},
		{name: "path", find: func() ([]RouteEntry, error) {
			e, err := svc.RouteByPath("docs/guide/intro")
			return []RouteEntry{e}, err
		}, want: []string{"docs/guide/intro"}},
		{name: "id", find: func() ([]RouteEntry, error) {
			e, err := svc.RouteByID(ids["intro"])
			return []RouteEntry{e}, err
		}, want: []string{"docs/guide/intro"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := tc.find()
			if err != nil {
				t.Fatalf("lookup failed: %v", err)
			}
			got := make([]string, len(entries))
			for i, e := range entries {
				got[i] = e.RoutePath
			}
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("route paths = %v, want %v", got, tc.want)
			}
		})
	}
	if e, _ := svc.RouteByPath("docs/guide"); e.ID != ids["guide"] || e.Title != "guide" {
		t.Errorf("RouteByPath entry = %+v, want guide's ID and title", e)
	}
	if e, _ := svc.RouteByID(ids["guide"]); e.ID != ids["guide"] || e.Title != "guide" || e.ParentID != ids["docs"] {
		t.Errorf("RouteByID entry = %+v, want guide's ID, title and parent", e)
	}
}

func TestTreeService_RouteLookups_Errors(t *testing.T) {
	loaded, _ := subtreeFixture(t)
	notLoaded := NewTreeService(t.TempDir(), NewSlugService(nil))
	tests := []struct {
		name string
		svc  *TreeService
		path string
		want error
	}{
		{name: "tree not loaded", svc: notLoaded, path: "docs", want: ErrTreeNotLoaded},
		{name: "unknown path", svc: loaded, path: "docs/missing", want: ErrPageNotFound},
		{name: "empty segment", svc: loaded, path: "docs//faq", want: ErrPageNotFound},
		{name: "empty path", svc: loaded, path: "", want: ErrPageNotFound},
		{name: "slug case differs", svc: loaded, path: "DOCS", want: ErrPageNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.svc.RouteByPath(tc.path); !errors.Is(err, tc.want) {
				t.Fatalf("RouteByPath(%q) err = %v, want %v", tc.path, err, tc.want)
			}
		})
	}
	if _, err := notLoaded.RoutesByTitle("docs"); !errors.Is(err, ErrTreeNotLoaded) {
		t.Errorf("RoutesByTitle on an unloaded tree: err = %v, want ErrTreeNotLoaded", err)
	}
}

// RouteByID never resolves the tree root: getNodeByIDLocked maps "root" to
// it, but the root has no route.
func TestTreeService_RouteByID_Errors(t *testing.T) {
	loaded, _ := subtreeFixture(t)
	notLoaded := NewTreeService(t.TempDir(), NewSlugService(nil))
	tests := []struct {
		name string
		svc  *TreeService
		id   string
		want error
	}{
		{name: "tree not loaded", svc: notLoaded, id: "docs", want: ErrTreeNotLoaded},
		{name: "unknown id", svc: loaded, id: "missing", want: ErrPageNotFound},
		{name: "tree root", svc: loaded, id: "root", want: ErrPageNotFound},
		{name: "empty id", svc: loaded, id: "", want: ErrPageNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if entry, err := tc.svc.RouteByID(tc.id); !errors.Is(err, tc.want) {
				t.Fatalf("RouteByID(%q) = %+v, %v; want %v", tc.id, entry, err, tc.want)
			}
		})
	}
}

// Run with -race: the lookups compute route paths while MoveNode rewrites
// parents and slugs.
func TestTreeService_RouteLookups_ConcurrentWithMoves(t *testing.T) {
	svc, ids := subtreeFixture(t)
	parents := []string{ids["other"], ids["docs"]}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			if err := svc.MoveNode("user", ids["faq"], parents[i%2], VersionUnchecked); err != nil {
				t.Errorf("MoveNode failed: %v", err)
				return
			}
		}
	}()
	for i := 0; i < 200; i++ {
		entries, err := svc.RoutesByTitle("faq")
		if err != nil || len(entries) != 1 {
			t.Fatalf("RoutesByTitle = %v, %v, want one entry", entries, err)
		}
		_, _ = svc.RouteByPath("docs/faq")
		if e, err := svc.RouteByID(ids["faq"]); err != nil || (e.RoutePath != "docs/faq" && e.RoutePath != "other/faq") {
			t.Fatalf("RouteByID = %+v, %v; want faq below docs or other", e, err)
		}
	}
	<-done
}

func TestTreeService_ChildRoutes_ListsDirectChildrenInNavigationOrder(t *testing.T) {
	svc, ids := subtreeFixture(t)
	if err := svc.SortPages(ids["docs"], []string{ids["faq"], ids["guide"]}); err != nil {
		t.Fatalf("SortPages failed: %v", err)
	}

	tests := []struct {
		name string
		id   string
		want []string
	}{
		{name: "section", id: ids["docs"], want: []string{"docs/faq", "docs/guide"}},
		{name: "nested page", id: ids["guide"], want: []string{"docs/guide/intro"}},
		{name: "leaf page", id: ids["intro"], want: []string{}},
		{name: "root", id: "root", want: []string{"docs", "other"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := svc.ChildRoutes(tc.id)
			if err != nil {
				t.Fatalf("ChildRoutes failed: %v", err)
			}
			got := make([]string, len(entries))
			for i, e := range entries {
				got[i] = e.RoutePath
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("route paths = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTreeService_ChildRoutes_CopiesNodeFields(t *testing.T) {
	svc, ids := subtreeFixture(t)

	entries, err := svc.ChildRoutes(ids["guide"])
	if err != nil || len(entries) != 1 {
		t.Fatalf("ChildRoutes = %v, %v, want one entry", entries, err)
	}
	node := svc.GetTree().Children[0].Children[0].Children[0]
	want := RouteEntry{ID: ids["intro"], ParentID: ids["guide"], Title: "intro", RoutePath: "docs/guide/intro", Kind: NodeKindPage, UpdatedAt: node.Metadata.UpdatedAt}
	if entries[0] != want || want.UpdatedAt.IsZero() {
		t.Errorf("entry = %+v, want %+v", entries[0], want)
	}
}

func TestTreeService_ChildRoutes_Errors(t *testing.T) {
	loaded, _ := subtreeFixture(t)
	tests := []struct {
		name string
		svc  *TreeService
		id   string
		want error
	}{
		{name: "tree not loaded", svc: NewTreeService(t.TempDir(), NewSlugService(nil)), id: "root", want: ErrTreeNotLoaded},
		{name: "unknown id", svc: loaded, id: "missing", want: ErrPageNotFound},
		{name: "empty id", svc: loaded, id: "", want: ErrPageNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := tc.svc.ChildRoutes(tc.id)
			if !errors.Is(err, tc.want) || entries != nil {
				t.Fatalf("ChildRoutes = %v, %v, want nil, %v", entries, err, tc.want)
			}
		})
	}
}

func TestTreeService_SubtreeRoutes_ListsTheNodeAndItsDescendants(t *testing.T) {
	svc, ids := subtreeFixture(t)
	if err := svc.SortPages(ids["docs"], []string{ids["faq"], ids["guide"]}); err != nil {
		t.Fatalf("SortPages failed: %v", err)
	}

	tests := []struct {
		name string
		id   string
		want []string
	}{
		{name: "section", id: ids["docs"], want: []string{"docs", "docs/faq", "docs/guide", "docs/guide/intro"}},
		{name: "nested page", id: ids["guide"], want: []string{"docs/guide", "docs/guide/intro"}},
		{name: "leaf page", id: ids["intro"], want: []string{"docs/guide/intro"}},
		{name: "top-level page", id: ids["other"], want: []string{"other"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := svc.SubtreeRoutes(tc.id)
			if err != nil {
				t.Fatalf("SubtreeRoutes failed: %v", err)
			}
			got := make([]string, len(entries))
			for i, e := range entries {
				got[i] = e.RoutePath
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("route paths = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTreeService_SubtreeRoutes_SetsParentIDs(t *testing.T) {
	svc, ids := subtreeFixture(t)

	entries, err := svc.SubtreeRoutes(ids["docs"])
	if err != nil {
		t.Fatalf("SubtreeRoutes failed: %v", err)
	}
	want := map[string]string{ids["docs"]: "root", ids["guide"]: ids["docs"], ids["intro"]: ids["guide"], ids["faq"]: ids["docs"]}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d", len(entries), len(want))
	}
	for _, e := range entries {
		if e.ParentID != want[e.ID] {
			t.Errorf("%s: ParentID = %q, want %q", e.RoutePath, e.ParentID, want[e.ID])
		}
	}
}

func TestTreeService_SubtreeRoutes_Errors(t *testing.T) {
	loaded, _ := subtreeFixture(t)
	tests := []struct {
		name string
		svc  *TreeService
		id   string
		want error
	}{
		{name: "tree not loaded", svc: NewTreeService(t.TempDir(), NewSlugService(nil)), id: "a", want: ErrTreeNotLoaded},
		{name: "unknown id", svc: loaded, id: "missing", want: ErrPageNotFound},
		{name: "empty id", svc: loaded, id: "", want: ErrPageNotFound},
		{name: "tree root", svc: loaded, id: "root", want: ErrPageNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := tc.svc.SubtreeRoutes(tc.id)
			if !errors.Is(err, tc.want) || entries != nil {
				t.Fatalf("SubtreeRoutes = %v, %v, want nil, %v", entries, err, tc.want)
			}
		})
	}
}

// Run with -race: the walk must hold the tree lock while a move rewrites
// Parent and Children. Every read sees faq either inside docs or outside it,
// never half-moved.
func TestTreeService_SubtreeRoutes_ConcurrentWithMoves(t *testing.T) {
	svc, ids := subtreeFixture(t)
	targets := []string{"root", ids["docs"]}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			if err := svc.MoveNode("user", ids["faq"], targets[i%2], VersionUnchecked); err != nil {
				t.Errorf("MoveNode failed: %v", err)
				return
			}
		}
	}()
	for i := 0; i < 100; i++ {
		entries, err := svc.SubtreeRoutes(ids["docs"])
		if err != nil {
			t.Fatalf("SubtreeRoutes failed: %v", err)
		}
		if len(entries) != 3 && len(entries) != 4 {
			t.Fatalf("got %d entries, want 3 or 4", len(entries))
		}
		seen := map[string]bool{}
		for j, e := range entries {
			if j > 0 && !seen[e.ParentID] {
				t.Fatalf("entry %s listed before its parent %s", e.ID, e.ParentID)
			}
			seen[e.ID] = true
		}
	}
	<-done
}

// LookupPagePath names the first missing segment it cannot create and why, so
// callers report it without repeating the slug rules: the root rule for the
// first segment under the root, the structural and pattern rules everywhere.
// Existing segments, such as a top-level page that predates a reservation,
// never block.
func TestTreeService_LookupPagePath_ReportsBlockedSegment(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		wantBlocked string // "" means the path can be created
		wantRule    string // the slug rule the block breaks: "root", "structural" or "" (pattern)
	}{
		{name: "route name at the root", path: "settings/x", wantBlocked: "settings", wantRule: "root"},
		{name: "route name in another case", path: "Settings", wantBlocked: "Settings", wantRule: "root"},
		{name: "structural name at the root", path: "assets", wantBlocked: "assets", wantRule: "structural"},
		{name: "structural name below a missing segment", path: "new/index", wantBlocked: "index", wantRule: "structural"},
		{name: "structural name below an existing section", path: "docs/index", wantBlocked: "index", wantRule: "structural"},
		{name: "invalid slug", path: "docs/My Page", wantBlocked: "My Page"},
		{name: "route name below the root", path: "docs/settings"},
		{name: "new top-level path", path: "new/page"},
		{name: "below a legacy route name section", path: "history/x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, dir := newLoadedService(t)
			if _, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection)); err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "root", "history"), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "root", "history", "index.md"), []byte("# History\n"), 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			if err := svc.ReconstructTreeFromFS(); err != nil {
				t.Fatalf("ReconstructTreeFromFS: %v", err)
			}

			lookup, err := svc.LookupPagePath(tc.path)
			if err != nil {
				t.Fatalf("LookupPagePath(%q): %v", tc.path, err)
			}
			if tc.wantBlocked == "" {
				if !lookup.CanCreate || lookup.Blocked != nil {
					t.Fatalf("CanCreate = %v, Blocked = %+v; want creatable", lookup.CanCreate, lookup.Blocked)
				}
				return
			}
			if lookup.CanCreate || lookup.Blocked == nil || lookup.Blocked.Slug != tc.wantBlocked || lookup.Blocked.Err == nil {
				t.Fatalf("CanCreate = %v, Blocked = %+v; want blocked on %q", lookup.CanCreate, lookup.Blocked, tc.wantBlocked)
			}
			gotRule := ""
			switch {
			case errors.Is(lookup.Blocked.Err, ErrSlugStructural):
				gotRule = "structural"
			case errors.Is(lookup.Blocked.Err, ErrSlugReserved):
				gotRule = "root"
			}
			if gotRule != tc.wantRule {
				t.Fatalf("Blocked.Err = %v breaks rule %q, want %q", lookup.Blocked.Err, gotRule, tc.wantRule)
			}
			raw, err := json.Marshal(lookup)
			if err != nil {
				t.Fatalf("marshal lookup: %v", err)
			}
			if strings.Contains(strings.ToLower(string(raw)), "blocked") {
				t.Fatalf("lookup JSON %s exposes the blocked segment", raw)
			}
		})
	}
}

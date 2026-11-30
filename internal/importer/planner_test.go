package importer

import (
	"errors"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/perber/wiki/internal/core/ignore"
	"github.com/perber/wiki/internal/core/markdown"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/test_utils"
)

type fakeWiki struct {
	treeHash string

	// planner part
	lookups   map[string]*tree.PathLookup
	lookupErr error

	// executor part
	ensureCalls        int
	updateCalls        int
	lastUpdatedContent *string

	ensureFn      func(userID, targetPath, title string, kind *tree.NodeKind) (*tree.Page, error)
	ensureErr     error
	ensureNilPage bool
	updateErr     error
}

func (f *fakeWiki) TreeHash() string { return f.treeHash }

func (f *fakeWiki) LookupPagePath(p string) (*tree.PathLookup, error) {
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	if v, ok := f.lookups[p]; ok {
		return v, nil
	}
	// Like the tree for a missing path with valid slugs.
	return &tree.PathLookup{Path: p, Exists: false, CanCreate: true, Segments: []tree.PathSegment{}}, nil
}

func (f *fakeWiki) EnsurePath(userID string, targetPath string, title string, kind *tree.NodeKind) (*tree.Page, error) {
	f.ensureCalls++
	if f.ensureFn != nil {
		return f.ensureFn(userID, targetPath, title, kind)
	}
	if f.ensureErr != nil {
		return nil, f.ensureErr
	}
	if f.ensureNilPage {
		return nil, nil
	}
	k := tree.NodeKindPage
	if kind != nil {
		k = *kind
	}
	// create minimal page object
	return &tree.Page{PageNode: &tree.PageNode{
		ID:    "p1",
		Title: title,
		Slug:  "slug",
		Kind:  k,
	}}, nil
}

func (f *fakeWiki) UpdatePage(userID string, id, title, slug string, content *string, kind *tree.NodeKind) (*tree.Page, error) {
	f.updateCalls++
	f.lastUpdatedContent = content
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	// simulate tree change after update
	f.treeHash += "-changed"
	k := tree.NodeKindPage
	if kind != nil {
		k = *kind
	}
	return &tree.Page{PageNode: &tree.PageNode{
		ID:    id,
		Title: title,
		Slug:  slug,
		Kind:  k,
	}}, nil
}

func (f *fakeWiki) UploadAsset(userID, pageID string, file multipart.File, filename string, maxBytes int64) (string, error) {
	return "/assets/" + pageID + "/" + filename, nil
}

// testRootReserved stands in for httpinternal.ReservedTopLevelSegments, which
// the importer does not import: the composition root injects the real list.
// It holds the route names the tests use.
var testRootReserved = []string{"api", "history", "settings"}

func newTestSlugService() *tree.SlugService {
	return tree.NewSlugService(testRootReserved)
}

func newPlannerWithFake(w *fakeWiki) *Planner {
	return NewPlanner(w, newTestSlugService(), "")
}

func TestPlanner_CreatePlan_CreateNewPage_NonIndex(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "My Page.md", "# Hello\n\nbody")

	wiki := &fakeWiki{
		treeHash: "h1",
		lookups:  map[string]*tree.PathLookup{},
	}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "My Page.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "/docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if res.TreeHash != "h1" {
		t.Fatalf("TreeHash = %q", res.TreeHash)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Items len = %d", len(res.Items))
	}

	it := res.Items[0]
	if it.Action != PlanActionCreate {
		t.Fatalf("Action = %q", it.Action)
	}
	if it.Kind != tree.NodeKindPage {
		t.Fatalf("Kind = %v", it.Kind)
	}
	if it.Title != "Hello" {
		t.Fatalf("Title = %q", it.Title)
	}
	if it.TargetPath != "docs/my-page" {
		t.Fatalf("TargetPath = %q (want docs/my-page)", it.TargetPath)
	}
	if it.DesiredSlug != "my-page" {
		t.Fatalf("DesiredSlug = %q (want my-page)", it.DesiredSlug)
	}
}

func TestPlanner_CreatePlan_CreateNewSection_IndexMd(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "Guides/index.md", "---\ntitle: Guides\n---\n\n# Ignored")

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "Guides/index.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	it := res.Items[0]

	if it.Kind != tree.NodeKindSection {
		t.Fatalf("Kind = %v", it.Kind)
	}
	if it.Action != PlanActionCreate {
		t.Fatalf("Action = %q", it.Action)
	}
	if it.TargetPath != "docs/guides" {
		t.Fatalf("TargetPath = %q (want docs/guides)", it.TargetPath)
	}
	if it.DesiredSlug != "guides" {
		t.Fatalf("DesiredSlug = %q (want guides)", it.DesiredSlug)
	}
	if it.Title != "Guides" {
		t.Fatalf("Title = %q", it.Title)
	}
}

func TestPlanner_CreatePlan_PrefersLeafWikiTitleOverTitle(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "Guide.md", "---\nleafwiki_title: Preferred Title\ntitle: Fallback Title\n---\n\n# Heading")

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "Guide.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Items len = %d", len(res.Items))
	}

	if got := res.Items[0].Title; got != "Preferred Title" {
		t.Fatalf("Title = %q (want Preferred Title)", got)
	}
}

func TestPlanner_CreatePlan_TitleFallbackPriority_WindowsPathFilenameFallback(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "frontmatter wins",
			content: "---\nleafwiki_title: Frontmatter Title\n---\n\n# Heading Title",
			want:    "Frontmatter Title",
		},
		{
			name:    "first heading wins when frontmatter missing",
			content: "Intro text\n\n# Heading Title\nBody",
			want:    "Heading Title",
		},
		{
			name:    "filename fallback strips windows path",
			content: "Body without title markers",
			want:    "1999-07-23 - Memo to Staff",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mdFile, err := markdown.NewMarkdownFileFromRaw(`C:\Users\johnjkr\AppData\Local\Temp\import-1280817455\1999-07-23 - Memo to Staff.md`, tt.content)
			if err != nil {
				t.Fatalf("err: %v", err)
			}

			title, err := mdFile.GetTitle()
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if title != tt.want {
				t.Fatalf("title = %q (want %q)", title, tt.want)
			}
		})
	}
}

func TestPlanner_CreatePlan_SkipExisting_UsesLookupLastSegment(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "a.md", "# A")

	existingID := "id123"
	existingKind := tree.NodeKindPage
	existingTitle := "Existing A"

	wiki := &fakeWiki{
		treeHash: "h",
		lookups: map[string]*tree.PathLookup{
			"docs/a": {
				Path:   "docs/a",
				Exists: true,
				Segments: []tree.PathSegment{
					{Slug: "docs", Exists: true},
					{Slug: "a", Exists: true, ID: &existingID, Kind: &existingKind, Title: &existingTitle},
				},
			},
		},
	}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "a.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}

	it := res.Items[0]
	if it.Action != PlanActionSkip {
		t.Fatalf("Action = %q", it.Action)
	}
	if !it.Exists {
		t.Fatalf("Exists = false")
	}
	if it.ExistingID == nil || *it.ExistingID != existingID {
		t.Fatalf("ExistingID = %#v (want %q)", it.ExistingID, existingID)
	}
	if it.DesiredSlug != "a" {
		t.Fatalf("DesiredSlug = %q (want a)", it.DesiredSlug)
	}
}

func TestPlanner_CreatePlan_Error_SourceMissing_IsCollected(t *testing.T) {
	tmp := t.TempDir()
	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "missing.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Items len = %d (want 0)", len(res.Items))
	}
	if len(res.Errors) != 1 {
		t.Fatalf("Errors len = %d (want 1)", len(res.Errors))
	}
}

func TestPlanner_CreatePlan_Error_SourceIsDirectory_IsCollected(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "dir"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "dir"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Items len = %d (want 0)", len(res.Items))
	}
	if len(res.Errors) != 1 {
		t.Fatalf("Errors len = %d (want 1)", len(res.Errors))
	}
}

func TestPlanner_CreatePlan_Error_ExistingZeroSegments_IsCollected(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "x.md", "# X")

	wiki := &fakeWiki{
		treeHash: "h",
		lookups: map[string]*tree.PathLookup{
			"docs/x": {Path: "docs/x", Exists: true, Segments: []tree.PathSegment{}},
		},
	}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "x.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Items len = %d (want 0)", len(res.Items))
	}
	if len(res.Errors) != 1 {
		t.Fatalf("Errors len = %d (want 1)", len(res.Errors))
	}
}

// ---- Title extraction -------------------------------------------------------

// malformedFrontmatterMarkdown makes markdown.LoadMarkdownFile fail while the
// file itself stays readable.
const malformedFrontmatterMarkdown = "---\ntitle: [unclosed\n---\n# Title"

func TestPlanner_CreatePlan_TitleExtractionError_AddsNote(t *testing.T) {
	tmp := t.TempDir()
	// Malformed frontmatter makes the markdown load fail on every OS; chmod
	// would only work on Unix and not as root (#1698).
	test_utils.WriteFile(t, tmp, "unreadable.md", malformedFrontmatterMarkdown)

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "unreadable.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Items len = %d (want 1)", len(res.Items))
	}

	it := res.Items[0]
	if len(it.Notes) != 1 {
		t.Fatalf("Notes len = %d (want 1)", len(it.Notes))
	}
	if !strings.Contains(it.Notes[0], "Failed to load markdown file for title extraction") {
		t.Fatalf("Note = %q (should contain 'Failed to load markdown file for title extraction')", it.Notes[0])
	}
	// Title should still be set (fallback to filename)
	if it.Title != "unreadable" {
		t.Fatalf("Title = %q (want unreadable)", it.Title)
	}
}

// Source path segments become slugs through the SlugService. Route names
// (settings, api, …) are reserved only directly under the root, so the planner
// suffixes them only where the page lands at the top level; index and assets
// get a suffix at every level.
func TestPlanner_analyzeEntry_NormalizesPathSegmentsToSlugs(t *testing.T) {
	tests := []struct {
		name       string
		sourcePath string
		targetBase string
		wantPath   string
		wantSlug   string
	}{
		{name: "folder names are slugged", sourcePath: "My Guides/Intro.md", targetBase: "docs", wantPath: "docs/my-guides/intro", wantSlug: "intro"},
		{name: "reserved page name gets a suffix", sourcePath: "Reference/Assets.md", targetBase: "docs", wantPath: "docs/reference/assets-1", wantSlug: "assets-1"},
		{name: "top-level folder", sourcePath: "Settings/X.md", wantPath: "settings-1/x", wantSlug: "x"},
		{name: "top-level page", sourcePath: "Settings.md", wantPath: "settings-1", wantSlug: "settings-1"},
		{name: "top-level section", sourcePath: "Settings/index.md", wantPath: "settings-1", wantSlug: "settings-1"},
		{name: "nested page", sourcePath: "Docs/Settings.md", wantPath: "docs/settings", wantSlug: "settings"},
		{name: "nested api page", sourcePath: "Reference/API.md", wantPath: "reference/api", wantSlug: "api"},
		{name: "folder below a target base", sourcePath: "Settings/X.md", targetBase: "docs", wantPath: "docs/settings/x", wantSlug: "x"},
		{name: "page below a target base", sourcePath: "Settings.md", targetBase: "docs", wantPath: "docs/settings", wantSlug: "settings"},
		// A target base that cleans to the root puts the page at the top level.
		{name: "target base dot", sourcePath: "Settings.md", targetBase: ".", wantPath: "settings-1", wantSlug: "settings-1"},
		{name: "target base that climbs back to the root", sourcePath: "Settings/X.md", targetBase: "a/..", wantPath: "settings-1/x", wantSlug: "x"},
		{name: "target base slash", sourcePath: "Settings.md", targetBase: "/", wantPath: "settings-1", wantSlug: "settings-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			test_utils.WriteFile(t, tmp, tc.sourcePath, "# Page")
			p := newPlannerWithFake(&fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}})

			res, err := p.CreatePlan([]ImportMDFile{{SourcePath: tc.sourcePath}}, PlanOptions{
				SourceBasePath: tmp,
				TargetBasePath: tc.targetBase,
			})
			if err != nil {
				t.Fatalf("CreatePlan err: %v", err)
			}
			if len(res.Errors) != 0 || len(res.Items) != 1 {
				t.Fatalf("Items = %#v, Errors = %#v; want one item", res.Items, res.Errors)
			}
			if got := res.Items[0].TargetPath; got != tc.wantPath {
				t.Fatalf("TargetPath = %q, want %q", got, tc.wantPath)
			}
			if got := res.Items[0].DesiredSlug; got != tc.wantSlug {
				t.Fatalf("DesiredSlug = %q, want %q", got, tc.wantSlug)
			}
		})
	}
}

// The planner normalizes the target base path once and asks the tree whether
// it can be created (PathLookup.CanCreate), instead of planning items that the
// executor's EnsurePath then fails. The tree names the segment it refuses
// (PathLookup.Blocked); the slug rules themselves are tested in core/tree and
// against the real tree in importer_integration_test.go.
func TestPlanner_CreatePlan_TargetBasePath(t *testing.T) {
	settingsBlocked := map[string]*tree.PathLookup{
		"settings": {Path: "settings", Segments: []tree.PathSegment{{Slug: "settings"}},
			Blocked: &tree.BlockedSegment{Slug: "settings", Err: tree.ErrSlugReserved}},
	}
	legacyID := "legacy-settings"
	legacySettings := map[string]*tree.PathLookup{
		"settings/x": {Path: "settings/x", Segments: []tree.PathSegment{
			{Slug: "settings", Exists: true, ID: &legacyID},
			{Slug: "x"},
		}, CanCreate: true},
	}
	tests := []struct {
		name        string
		targetBase  string
		lookups     map[string]*tree.PathLookup
		wantSegment string // "" means the plan is created
	}{
		{name: "segment the tree refuses", targetBase: "settings", lookups: settingsBlocked, wantSegment: "settings"},
		{name: "refused segment reached by climbing back", targetBase: "a/../settings", lookups: settingsBlocked, wantSegment: "settings"},
		{name: "refused segment behind a leading parent segment", targetBase: "../settings/", lookups: settingsBlocked, wantSegment: "settings"},
		{
			name:        "not creatable without a named segment",
			targetBase:  "docs/x",
			lookups:     map[string]*tree.PathLookup{"docs/x": {Path: "docs/x"}},
			wantSegment: "docs/x",
		},
		{name: "empty base", targetBase: ""},
		{name: "root base", targetBase: "/"},
		{name: "base that climbs above the root", targetBase: "a/../.."},
		{name: "creatable base", targetBase: "docs/settings"},
		{name: "existing legacy section with a route name", targetBase: "settings/x", lookups: legacySettings},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			test_utils.WriteFile(t, tmp, "page.md", "# Page")
			p := newPlannerWithFake(&fakeWiki{treeHash: "h", lookups: tc.lookups})

			res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "page.md"}}, PlanOptions{
				SourceBasePath: tmp,
				TargetBasePath: tc.targetBase,
			})
			if tc.wantSegment == "" {
				if err != nil {
					t.Fatalf("CreatePlan err: %v", err)
				}
				if len(res.Errors) != 0 || len(res.Items) != 1 {
					t.Fatalf("Items = %#v, Errors = %#v; want one item", res.Items, res.Errors)
				}
				return
			}
			var baseErr *TargetBasePathError
			if !errors.As(err, &baseErr) {
				t.Fatalf("CreatePlan = %v, %v; want a TargetBasePathError", res, err)
			}
			if baseErr.Segment != tc.wantSegment {
				t.Fatalf("Segment = %q, want %q", baseErr.Segment, tc.wantSegment)
			}
		})
	}
}

func TestPlanner_analyzeEntry_InvalidSourceDirSegment_ReturnsError(t *testing.T) {
	// Import path normalization still rejects segments that collapse to an empty slug.
	// A segment like "!!!" normalizes to "", so planning should report an error.
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "!!!/a.md", "# A")

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "!!!/a.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Items len = %d (want 0)", len(res.Items))
	}
	if len(res.Errors) != 1 {
		t.Fatalf("Errors len = %d (want 1)", len(res.Errors))
	}
	// optional: grobe Assertion, dass es ein Validate-Fehler ist
	if res.Errors[0] == "" {
		t.Fatalf("unexpected error: %v", res.Errors[0])
	}
}

func TestPlanner_CreatePlan_RootIndexMd_EmptyWikiPath_UsesFallbackTitle(t *testing.T) {
	// Test case for root-level index.md with empty TargetBasePath and markdown loading failure
	// When wikiPath is empty, path.Base("") returns ".", which is not meaningful.
	// The fix should use filename without extension as fallback.
	tmp := t.TempDir()
	// Malformed frontmatter triggers the markdown loading failure on every OS.
	test_utils.WriteFile(t, tmp, "index.md", malformedFrontmatterMarkdown)

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "index.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "", // empty target base path
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Items len = %d (want 1)", len(res.Items))
	}

	it := res.Items[0]
	if it.TargetPath != "" {
		t.Fatalf("TargetPath = %q (want empty)", it.TargetPath)
	}
	if it.Kind != tree.NodeKindSection {
		t.Fatalf("Kind = %v (want Section)", it.Kind)
	}
	// The title should fallback to "index" (filename without .md), not "." from path.Base("")
	if it.Title != "index" {
		t.Fatalf("Title = %q (want index as fallback when wikiPath is empty and markdown fails)", it.Title)
	}
	// Should have a note about failed markdown loading
	if len(it.Notes) == 0 {
		t.Fatalf("Expected notes about failed markdown loading")
	}
	if !strings.Contains(it.Notes[0], "Failed to load markdown file for title extraction") {
		t.Fatalf("Note = %q (should contain 'Failed to load markdown file for title extraction')", it.Notes[0])
	}
}

func TestPlanner_CreatePlan_FolderIndexAndSiblingPage_MapToSectionAndNestedPage(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "Ordner/index.md", `---
title: Ordner
---

# Ordner`)
	test_utils.WriteFile(t, tmp, "Ordner/Ordner.md", "# Unterseite")

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{
		{SourcePath: "Ordner/index.md"},
		{SourcePath: "Ordner/Ordner.md"},
	}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}
	if len(res.Items) != 2 {
		t.Fatalf("Items len = %d (want 2)", len(res.Items))
	}

	section := res.Items[0]
	page := res.Items[1]

	if section.SourcePath != "Ordner/index.md" || section.Kind != tree.NodeKindSection || section.TargetPath != "ordner" {
		t.Fatalf("unexpected section item: %#v", section)
	}
	if page.SourcePath != "Ordner/Ordner.md" || page.Kind != tree.NodeKindPage || page.TargetPath != "ordner/ordner" {
		t.Fatalf("unexpected nested page item: %#v", page)
	}
}

func TestPlanner_CreatePlan_FolderMarkdownWithoutIndex_RemainsNestedPage(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "Ordner/Ordner.md", "# Unterseite")

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "Ordner/Ordner.md"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "wiki",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("Errors = %#v", res.Errors)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Items len = %d (want 1)", len(res.Items))
	}

	it := res.Items[0]
	if it.Kind != tree.NodeKindPage {
		t.Fatalf("Kind = %v (want Page)", it.Kind)
	}
	if it.TargetPath != "wiki/ordner/ordner" {
		t.Fatalf("TargetPath = %q (want wiki/ordner/ordner)", it.TargetPath)
	}
}

func TestPlanner_CreatePlan_CreateNewSection_IndexUppercaseMD(t *testing.T) {
	tmp := t.TempDir()
	test_utils.WriteFile(t, tmp, "Guides/index.MD", `---
title: Guides
---

# Ignored`)

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := newPlannerWithFake(wiki)

	res, err := p.CreatePlan([]ImportMDFile{{SourcePath: "Guides/index.MD"}}, PlanOptions{
		SourceBasePath: tmp,
		TargetBasePath: "docs",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	it := res.Items[0]
	if it.Kind != tree.NodeKindSection {
		t.Fatalf("Kind = %v", it.Kind)
	}
	if it.TargetPath != "docs/guides" {
		t.Fatalf("TargetPath = %q (want docs/guides)", it.TargetPath)
	}
}

func TestPlanner_CreatePlan_SkipsIgnoredPaths(t *testing.T) {
	tmp := t.TempDir()
	// Create source files under root/ to match production structure
	if err := os.MkdirAll(filepath.Join(tmp, "root", "drafts"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	test_utils.WriteFile(t, tmp, "root/readme.md", "# Readme")
	test_utils.WriteFile(t, tmp, "root/drafts/note.md", "# Draft Note")

	// Create .leafwikiignore inside root/
	mustWriteLeafwikiIgnore(t, filepath.Join(tmp, "root"), "drafts/")
	cache := ignore.NewCache(filepath.Join(tmp, "root"))

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := NewPlanner(wiki, newTestSlugService(), tmp)
	p.SetIgnoreCache(cache)

	res, err := p.CreatePlan([]ImportMDFile{
		{SourcePath: "readme.md"},
		{SourcePath: "drafts/note.md"},
	}, PlanOptions{
		SourceBasePath: filepath.Join(tmp, "root"),
		TargetBasePath: "",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}

	if len(res.Items) != 1 {
		t.Fatalf("expected 1 plan item, got %d", len(res.Items))
	}
	if res.Items[0].TargetPath != "readme" {
		t.Fatalf("expected only readme, got %q", res.Items[0].TargetPath)
	}
}

func TestPlanner_CreatePlan_IncludesNonIgnoredPaths(t *testing.T) {
	tmp := t.TempDir()
	// Create source files under root/ to match production structure
	if err := os.MkdirAll(filepath.Join(tmp, "root", "notes"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	test_utils.WriteFile(t, tmp, "root/readme.md", "# Readme")
	test_utils.WriteFile(t, tmp, "root/notes/note.md", "# Note")

	// Create .leafwikiignore that doesn't match any of our files
	mustWriteLeafwikiIgnore(t, filepath.Join(tmp, "root"), "*.log")
	cache := ignore.NewCache(filepath.Join(tmp, "root"))

	wiki := &fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}
	p := NewPlanner(wiki, newTestSlugService(), tmp)
	p.SetIgnoreCache(cache)

	res, err := p.CreatePlan([]ImportMDFile{
		{SourcePath: "readme.md"},
		{SourcePath: "notes/note.md"},
	}, PlanOptions{
		SourceBasePath: filepath.Join(tmp, "root"),
		TargetBasePath: "",
	})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}

	if len(res.Items) != 2 {
		t.Fatalf("expected 2 plan items, got %d", len(res.Items))
	}
}

// mustWriteLeafwikiIgnore writes a .leafwikiignore file to dir with the given content.
func mustWriteLeafwikiIgnore(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".leafwikiignore"), []byte(content), 0o644); err != nil {
		t.Fatalf("write .leafwikiignore: %v", err)
	}
}

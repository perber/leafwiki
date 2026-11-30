package tree

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/perber/wiki/internal/core/markdown"
)

func TestSlugService_GenerateUniqueChildSlug(t *testing.T) {
	root := &PageNode{ID: "root"}
	section := &PageNode{ID: "docs", Parent: root}
	withChildren := func(slugs ...string) *PageNode {
		parent := &PageNode{ID: "parent", Children: []*PageNode{}}
		for i, slug := range slugs {
			parent.Children = append(parent.Children, &PageNode{ID: "id" + string(rune('1'+i)), Slug: slug})
		}
		return parent
	}

	tests := []struct {
		name      string
		parent    *PageNode
		currentID string
		title     string
		want      string
	}{
		{name: "no conflict", parent: withChildren(), title: "My Page", want: "my-page"},
		{name: "conflict gets a suffix", parent: withChildren("my-page"), currentID: "new-id-same-parent", title: "My Page", want: "my-page-1"},
		{name: "several conflicts take the next free suffix", parent: withChildren("my-page", "my-page-1", "my-page-2"), currentID: "new-id", title: "My Page", want: "my-page-3"},
		{name: "the page's own slug is no conflict", parent: withChildren("my-page"), currentID: "id1", title: "My Page", want: "my-page"},
		{name: "special characters are transliterated", parent: &PageNode{}, title: "Äpfel & Bäume!", want: "apfel-and-baume"},
		{name: "symbol-only title falls back: emoji", parent: withChildren(), title: "\U0001F3E0", want: "page"},
		{name: "symbol-only title falls back: empty", parent: withChildren(), title: "", want: "page"},
		{name: "symbol-only title falls back: spaces", parent: withChildren(), title: "   ", want: "page"},
		{name: "symbol-only title falls back: arrow", parent: withChildren(), title: "→", want: "page"},
		{name: "symbol-only title falls back: stars", parent: withChildren(), title: "★ ☆", want: "page"},
		{name: "symbol-only title fallback with conflicts", parent: withChildren("page", "page-1"), currentID: "other", title: "\U0001F3E0", want: "page-2"},
		{name: "static at root", parent: root, title: "Static", want: "static-1"},
		{name: "static below root", parent: section, title: "Static", want: "static"},
		{name: "settings at root", parent: root, title: "Settings", want: "settings-1"},
		{name: "settings below root", parent: section, title: "Settings", want: "settings"},
		{name: "forgot-password at root", parent: root, title: "Forgot password", want: "forgot-password-1"},
		{name: "index stays reserved below root", parent: section, title: "Index", want: "index-1"},
		{name: "route name and its first suffix both taken at root", parent: &PageNode{ID: "root", Children: []*PageNode{{ID: "a", Slug: "settings-1"}}}, currentID: "new", title: "Settings", want: "settings-2"},
		// Documents current behaviour: a legacy top-level page named settings is
		// not suggested its own slug back. The edit dialog then treats the slug
		// as hand-picked and keeps it (SlugInputWithSuggestion).
		{name: "legacy top-level page is not suggested its own route name", parent: &PageNode{ID: "root", Children: []*PageNode{{ID: "legacy", Slug: "settings"}}}, currentID: "legacy", title: "Settings", want: "settings-1"},
		{name: "unicode title transliterates into a route name at root", parent: root, title: "Séttings", want: "settings-1"},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.GenerateUniqueChildSlug(tc.parent, tc.currentID, tc.title); got != tc.want {
				t.Fatalf("GenerateUniqueChildSlug(%q) = %q, want %q", tc.title, got, tc.want)
			}
		})
	}
}

func TestSlugService_NormalizePath(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "extension becomes part of the slug", input: "folder/subfolder/page.md", want: "folder/subfolder/page-md"},
		{name: "spaces become dashes", input: "My Folder/Another Folder/Page Title.md", want: "my-folder/another-folder/page-title-md"},
		{name: "umlauts are transliterated", input: "Äpfel & Bäume/Über uns.md", want: "apfel-and-baume/uber-uns-md"},
		{name: "empty segments are dropped", input: "folder//subfolder///page.md", want: "folder/subfolder/page-md"},
		{name: "leading slash is dropped", input: "/leading/slash/page.md", want: "leading/slash/page-md"},
		{name: "single file", input: "only-file.md", want: "only-file-md"},
		{name: "underscores are kept", input: "MediaWiki/Main_Page", want: "mediawiki/main_page"},
	}
	s := NewSlugService(nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.NormalizePath(tc.input, true)
			if err != nil {
				t.Fatalf("NormalizePath(%q): %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizePath(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSlugService_IsValidSlug(t *testing.T) {
	tests := []struct {
		name    string
		slug    string
		wantErr bool
	}{
		{name: "uppercase is allowed", slug: "ABCD-efg"},
		{name: "underscore is allowed", slug: "Main_Page-2"},
		{name: "space is invalid", slug: "main page", wantErr: true},
		{name: "index is reserved", slug: "index", wantErr: true},
		{name: "index is reserved in any case", slug: "Index", wantErr: true},
		{name: "assets is reserved", slug: "assets", wantErr: true},
		{name: "settings is a route name, checked only at the root", slug: "settings"},
		{name: "login is a route name, checked only at the root", slug: "login"},
		{name: "e is a route name, checked only at the root", slug: "e"},
		{name: "static is a route name, checked only at the root", slug: "static"},
		{name: "p is a route name, checked only at the root", slug: "p"},
	}
	s := NewSlugService(nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.IsValidSlug(tc.slug); (err != nil) != tc.wantErr {
				t.Fatalf("IsValidSlug(%q) = %v, wantErr %v", tc.slug, err, tc.wantErr)
			}
		})
	}
}

func TestSlugService_GenerateValidSlug(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "underscores are kept", input: "Main_Page", want: "main_page"},
		{name: "underscores are kept next to punctuation", input: "Foo_Bar (Baz)", want: "foo_bar-baz"},
		{name: "leading and trailing underscores are trimmed by gosimple/slug", input: "_x_", want: "x"},
		{name: "reserved slug gets a suffix", input: "assets", want: "assets-1"},
		// Route names are reserved only at the top level, GenerateValidSlug has no parent.
		{name: "route name stays", input: "api", want: "api"},
	}
	s := NewSlugService(nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.GenerateValidSlug(tc.input); got != tc.want {
				t.Fatalf("GenerateValidSlug(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSlugService_GenerateValidSlugAt_AppliesRootReservationOnlyAtRoot(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		atRoot bool
		want   string
	}{
		{name: "route name at root gets a suffix", input: "Settings", atRoot: true, want: "settings-1"},
		{name: "route name below root stays", input: "Settings", atRoot: false, want: "settings"},
		{name: "permalink prefix at root gets a suffix", input: "P", atRoot: true, want: "p-1"},
		{name: "ordinary slug at root stays", input: "Docs", atRoot: true, want: "docs"},
		{name: "index below root gets a suffix", input: "Index", atRoot: false, want: "index-1"},
		{name: "assets at root gets a suffix", input: "Assets", atRoot: true, want: "assets-1"},
		{name: "symbols only give an empty slug", input: "!!!", atRoot: true, want: ""},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.GenerateValidSlugAt(tc.input, tc.atRoot); got != tc.want {
				t.Fatalf("GenerateValidSlugAt(%q, %v) = %q, want %q", tc.input, tc.atRoot, got, tc.want)
			}
		})
	}
}

func TestSlugService_NormalizePathToValidSlugs(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		atRoot bool
		want   string
	}{
		{name: "reserved segment gets a suffix", input: "Reference/Assets", atRoot: false, want: "reference/assets-1"},
		{name: "route name as first segment at root", input: "Settings/X", atRoot: true, want: "settings-1/x"},
		{name: "route name after a leading slash", input: "/Settings/X", atRoot: true, want: "settings-1/x"},
		{name: "route name as second segment", input: "Docs/Settings", atRoot: true, want: "docs/settings"},
		{name: "route name as first segment below root", input: "Settings/X", atRoot: false, want: "settings/x"},
		{name: "route name below root", input: "Reference/API", atRoot: false, want: "reference/api"},
		{name: "index deeper down", input: "Docs/Index/X", atRoot: true, want: "docs/index-1/x"},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.NormalizePathToValidSlugs(tc.input, tc.atRoot)
			if err != nil {
				t.Fatalf("NormalizePathToValidSlugs(%q): %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizePathToValidSlugs(%q, %v) = %q, want %q", tc.input, tc.atRoot, got, tc.want)
			}
		})
	}
}

func TestSlugService_NormalizeFilenameToValidSlug(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		atRoot bool
		want   string
	}{
		{name: "reserved slug gets a suffix", input: "Assets.md", atRoot: false, want: "assets-1.md"},
		{name: "underscores are kept", input: "CODE_OF_CONDUCT.md", atRoot: false, want: "code_of_conduct.md"},
		{name: "route name at root", input: "Settings.md", atRoot: true, want: "settings-1.md"},
		{name: "route name below root", input: "Settings.md", atRoot: false, want: "settings.md"},
		{name: "api below root", input: "API.md", atRoot: false, want: "api.md"},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.NormalizeFilenameToValidSlug(tc.input, tc.atRoot)
			if err != nil {
				t.Fatalf("NormalizeFilenameToValidSlug(%q): %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeFilenameToValidSlug(%q, %v) = %q, want %q", tc.input, tc.atRoot, got, tc.want)
			}
		})
	}
}

// ValidateSlugChange answers whether page (nil for a new page) may get slug
// under parent. Keeping its place and slug (in any case) is no change, so a
// top-level page that predates a reservation stays editable and sortable.
func TestSlugService_ValidateSlugChange(t *testing.T) {
	root := &PageNode{ID: "root"}
	docs := &PageNode{ID: "docs", Slug: "docs", Parent: root}
	notes := &PageNode{ID: "notes", Slug: "notes", Parent: root}
	legacy := &PageNode{ID: "legacy", Slug: "history", Parent: root}
	nested := &PageNode{ID: "nested", Slug: "settings", Parent: docs}
	structural := &PageNode{ID: "structural", Slug: "assets", Parent: docs}

	tests := []struct {
		name         string
		parent       *PageNode
		page         *PageNode
		slug         string
		wantReserved bool
	}{
		{name: "new page with a route name at root", parent: root, slug: "settings", wantReserved: true},
		{name: "new page with a route name in any case at root", parent: root, slug: "Settings", wantReserved: true},
		{name: "new page with a route name below root", parent: docs, slug: "settings"},
		{name: "new page with an ordinary slug at root", parent: root, slug: "guide"},
		{name: "rename a top-level page to a route name", parent: root, page: notes, slug: "login", wantReserved: true},
		{name: "rename a nested page to a route name", parent: docs, page: nested, slug: "login"},
		{name: "keep the slug of an existing top-level page", parent: root, page: legacy, slug: "history"},
		{name: "case-only rename of an existing top-level page", parent: root, page: legacy, slug: "History"},
		{name: "move a route-name page to root", parent: root, page: nested, slug: "settings", wantReserved: true},
		{name: "move a route-name page between sections", parent: notes, page: nested, slug: "settings"},
		{name: "no parent is not checked", parent: nil, slug: "settings"},
		{name: "new page with a structural name at root", parent: root, slug: "index", wantReserved: true},
		{name: "new page with a structural name in any case below root", parent: docs, slug: "Assets", wantReserved: true},
		{name: "rename a nested page to a structural name", parent: docs, page: nested, slug: "index", wantReserved: true},
		{name: "keep the structural slug of an existing page", parent: docs, page: structural, slug: "assets"},
		{name: "case-only rename of an existing structural page", parent: docs, page: structural, slug: "ASSETS"},
		{name: "move a structural page between sections", parent: notes, page: structural, slug: "assets", wantReserved: true},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := s.ValidateSlugChange(tc.parent, tc.page, tc.slug)
			if tc.wantReserved != errors.Is(err, ErrSlugReserved) || (!tc.wantReserved && err != nil) {
				t.Fatalf("ValidateSlugChange(%q) = %v, wantReserved %v", tc.slug, err, tc.wantReserved)
			}
		})
	}
}

// structuralSlugs are the names with a meaning at every level of the tree,
// each derived from the convention that gives it one: reservedSlugs must hold
// exactly these.
var structuralSlugs = map[string]string{
	strings.TrimSuffix(indexFilename, ".md"):          "indexFilename: <dir>/index.md is a section's own content",
	strings.TrimSuffix(markdown.AssetLinkPrefix, "/"): "markdown.AssetLinkPrefix: a relative assets/... link is an asset link at any depth",
}

func TestSlugService_StructuralNames_ReservedAtEveryLevel(t *testing.T) {
	root := &PageNode{ID: "root"}
	docs := &PageNode{ID: "docs", Slug: "docs", Parent: root}
	deep := &PageNode{ID: "deep", Slug: "deep", Parent: docs}
	s := NewSlugService(nil)
	for slug, convention := range structuralSlugs {
		t.Run(slug, func(t *testing.T) {
			for _, parent := range []*PageNode{root, docs, deep} {
				if err := s.ValidateChildSlug(parent, slug); err == nil {
					t.Errorf("ValidateChildSlug(%s, %q) = nil; add it to reservedSlugs in slug_service.go (%s)", parent.ID, slug, convention)
				}
			}
			if !s.IsReservedAtRoot(slug) {
				t.Errorf("IsReservedAtRoot(%q) = false", slug)
			}
		})
	}
}

func TestSlugService_ReservedSlugs_AreStructuralNames(t *testing.T) {
	for slug := range reservedSlugs {
		if _, ok := structuralSlugs[slug]; !ok {
			t.Errorf("reservedSlugs has %q, which no every-level convention needs; a route name is injected through NewSlugService", slug)
		}
	}
}

func TestSlugService_IsReservedAtRoot_MatchesInjectedAndStructuralNamesInAnyCase(t *testing.T) {
	tests := []struct {
		slug string
		want bool
	}{
		{slug: "settings", want: true},
		{slug: "Settings", want: true},
		{slug: "edit", want: true},
		{slug: "index", want: true},
		{slug: "ASSETS", want: true},
		{slug: "guide"},
		{slug: "settings-old"},
	}
	s := NewSlugService(testRootReservedSlugs)
	for _, tc := range tests {
		t.Run(tc.slug, func(t *testing.T) {
			if got := s.IsReservedAtRoot(tc.slug); got != tc.want {
				t.Fatalf("IsReservedAtRoot(%q) = %v, want %v", tc.slug, got, tc.want)
			}
		})
	}
}

// testRootReservedSlugs (root_reserved_slug_test.go) is the explicit list.
func TestSlugService_RootReservedSlugs_ReturnsEveryNameSortedInANewSlice(t *testing.T) {
	s := NewSlugService(testRootReservedSlugs)
	got := s.RootReservedSlugs()
	want := slices.Sorted(slices.Values(testRootReservedSlugs))
	if !slices.Equal(got, want) {
		t.Fatalf("RootReservedSlugs() = %v, want %v (sorted)", got, want)
	}
	got[0] = "changed"
	if s.RootReservedSlugs()[0] == "changed" {
		t.Fatal("RootReservedSlugs() returns shared storage")
	}
}

// The root names come from the caller: nil reserves only the structural names,
// the injected ones are matched in any case, and a structural name passed in
// keeps the error it has at every level.
func TestNewSlugService_InjectedRootNames(t *testing.T) {
	root := &PageNode{ID: "root"}
	tests := []struct {
		name           string
		rootReserved   []string
		slug           string
		wantReserved   bool
		wantStructural bool
		wantRoot       []string
	}{
		{name: "nil reserves no route name", slug: "settings", wantRoot: []string{}},
		{name: "injected name is reserved", rootReserved: []string{"settings"}, slug: "settings", wantReserved: true, wantRoot: []string{"settings"}},
		{name: "injected name is lower-cased", rootReserved: []string{"Settings"}, slug: "SETTINGS", wantReserved: true, wantRoot: []string{"settings"}},
		{name: "other names stay free", rootReserved: []string{"settings"}, slug: "guide", wantRoot: []string{"settings"}},
		{name: "structural name stays structural", rootReserved: []string{"assets", "api"}, slug: "assets", wantReserved: true, wantStructural: true, wantRoot: []string{"api"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSlugService(tc.rootReserved)
			err := s.ValidateSlugChange(root, nil, tc.slug)
			if got := errors.Is(err, ErrSlugReserved); got != tc.wantReserved {
				t.Errorf("ValidateSlugChange(root, %q) = %v, want reserved %v", tc.slug, err, tc.wantReserved)
			}
			if got := errors.Is(err, ErrSlugStructural); got != tc.wantStructural {
				t.Errorf("ValidateSlugChange(root, %q) = %v, want structural %v", tc.slug, err, tc.wantStructural)
			}
			if tc.wantStructural && strings.Contains(err.Error(), "top level") {
				t.Errorf("ValidateSlugChange(root, %q) = %q, want IsValidSlug's message, not the top-level one", tc.slug, err)
			}
			if got := s.RootReservedSlugs(); !slices.Equal(got, tc.wantRoot) {
				t.Errorf("RootReservedSlugs() = %v, want %v", got, tc.wantRoot)
			}
		})
	}
}

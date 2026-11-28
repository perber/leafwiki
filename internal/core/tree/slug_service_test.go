package tree

import (
	"errors"
	"testing"
)

func TestGenerateUniqueChildSlug_NoConflict(t *testing.T) {
	parent := &PageNode{
		Children: []*PageNode{},
	}

	s := NewSlugService()
	result := s.GenerateUniqueChildSlug(parent, "", "My Page")

	if result != "my-page" {
		t.Errorf("Expected 'my-page', got '%s'", result)
	}
}

func TestGenerateUniqueChildSlug_WithConflict(t *testing.T) {
	parent := &PageNode{
		Children: []*PageNode{
			{ID: "id", Slug: "my-page"},
		},
	}

	s := NewSlugService()
	result := s.GenerateUniqueChildSlug(parent, "new-id-same-parent", "My Page")

	if result != "my-page-1" {
		t.Errorf("Expected 'my-page-1', got '%s'", result)
	}
}

func TestGenerateUniqueChildSlug_MultipleConflicts(t *testing.T) {
	parent := &PageNode{
		Children: []*PageNode{
			{ID: "id1", Slug: "my-page"},
			{ID: "id2", Slug: "my-page-1"},
			{ID: "id3", Slug: "my-page-2"},
		},
	}

	s := NewSlugService()
	result := s.GenerateUniqueChildSlug(parent, "new-id", "My Page")

	if result != "my-page-3" {
		t.Errorf("Expected 'my-page-3', got '%s'", result)
	}
}

func TestGenerateUniqueChildSlug_SlugShouldBeTheSame(t *testing.T) {
	parent := &PageNode{
		Children: []*PageNode{
			{ID: "id1", Slug: "my-page"},
		},
	}

	s := NewSlugService()
	result := s.GenerateUniqueChildSlug(parent, "id1", "My Page")

	if result != "my-page" {
		t.Errorf("Expected 'my-page', got '%s'", result)
	}
}

func TestGenerateUniqueChildSlug_SpecialCharacters(t *testing.T) {
	parent := &PageNode{}

	s := NewSlugService()
	result := s.GenerateUniqueChildSlug(parent, "", "Äpfel & Bäume!")

	if result != "apfel-and-baume" {
		t.Errorf("Expected 'aepfel-and-baume', got '%s'", result)
	}
}

func TestNormalizePath(t *testing.T) {
	s := NewSlugService()

	tests := []struct {
		input    string
		expected string
	}{
		{"folder/subfolder/page.md", "folder/subfolder/page-md"},
		{"My Folder/Another Folder/Page Title.md", "my-folder/another-folder/page-title-md"},
		{"Äpfel & Bäume/Über uns.md", "apfel-and-baume/uber-uns-md"},
		{"folder//subfolder///page.md", "folder/subfolder/page-md"},
		{"/leading/slash/page.md", "leading/slash/page-md"},
		{"only-file.md", "only-file-md"},
		{"MediaWiki/Main_Page", "mediawiki/main_page"},
	}

	for _, test := range tests {

		result, err := s.NormalizePath(test.input, true)
		if err != nil {
			t.Errorf("Unexpected error for input %v: %v", test.input, err)
			continue
		}

		if result != test.expected {
			t.Errorf("For input %v, expected %v but got %v", test.input, test.expected, result)
		}
	}
}

func TestIsValidSlug_AllowsUppercase(t *testing.T) {
	s := NewSlugService()

	if err := s.IsValidSlug("ABCD-efg"); err != nil {
		t.Fatalf("expected uppercase slug to be valid, got %v", err)
	}
}

func TestIsValidSlug_AllowsUnderscore(t *testing.T) {
	s := NewSlugService()

	if err := s.IsValidSlug("Main_Page-2"); err != nil {
		t.Fatalf("expected underscore slug to be valid, got %v", err)
	}
	if err := s.IsValidSlug("main page"); err == nil {
		t.Fatal("expected slug with space to be invalid")
	}
}

func TestGenerateValidSlug_KeepsUnderscores(t *testing.T) {
	s := NewSlugService()

	tests := []struct {
		input    string
		expected string
	}{
		{"Main_Page", "main_page"},
		{"Foo_Bar (Baz)", "foo_bar-baz"},
		{"_x_", "x"}, // gosimple/slug trims leading and trailing underscores
	}

	for _, test := range tests {
		if got := s.GenerateValidSlug(test.input); got != test.expected {
			t.Errorf("GenerateValidSlug(%q) = %q, want %q", test.input, got, test.expected)
		}
	}
}

func TestGenerateValidSlug_ReservedSlugGetsSuffix(t *testing.T) {
	s := NewSlugService()

	if got := s.GenerateValidSlug("assets"); got != "assets-1" {
		t.Fatalf("GenerateValidSlug(assets) = %q, want assets-1", got)
	}
	// Route names are reserved only at the top level, GenerateValidSlug has no parent.
	if got := s.GenerateValidSlug("api"); got != "api" {
		t.Fatalf("GenerateValidSlug(api) = %q, want api", got)
	}
}

func TestNormalizePathToValidSlugs_ReservedSegmentGetsSuffix(t *testing.T) {
	s := NewSlugService()

	got, err := s.NormalizePathToValidSlugs("Reference/Assets", false)
	if err != nil {
		t.Fatalf("NormalizePathToValidSlugs err: %v", err)
	}
	if got != "reference/assets-1" {
		t.Fatalf("NormalizePathToValidSlugs = %q, want reference/assets-1", got)
	}
}

func TestNormalizeFilenameToValidSlug_ReservedSlugGetsSuffix(t *testing.T) {
	s := NewSlugService()

	got, err := s.NormalizeFilenameToValidSlug("Assets.md", false)
	if err != nil {
		t.Fatalf("NormalizeFilenameToValidSlug err: %v", err)
	}
	if got != "assets-1.md" {
		t.Fatalf("NormalizeFilenameToValidSlug = %q, want assets-1.md", got)
	}
}

func TestNormalizeFilenameToValidSlug_UnderscoreFilename(t *testing.T) {
	s := NewSlugService()

	got, err := s.NormalizeFilenameToValidSlug("CODE_OF_CONDUCT.md", false)
	if err != nil {
		t.Fatalf("NormalizeFilenameToValidSlug err: %v", err)
	}
	if got != "code_of_conduct.md" {
		t.Fatalf("NormalizeFilenameToValidSlug = %q, want code_of_conduct.md", got)
	}
}

func TestGenerateUniqueChildSlug_SymbolOnlyTitleFallsBack(t *testing.T) {
	s := NewSlugService()
	for _, title := range []string{"\U0001F3E0", "", "   ", "\u2192", "\u2605 \u2606"} {
		parent := &PageNode{Children: []*PageNode{}}
		if got := s.GenerateUniqueChildSlug(parent, "", title); got != "page" {
			t.Errorf("title %q: expected 'page', got '%s'", title, got)
		}
	}
}

func TestGenerateUniqueChildSlug_SymbolOnlyTitleWithConflict(t *testing.T) {
	parent := &PageNode{
		Children: []*PageNode{
			{ID: "id1", Slug: "page"},
			{ID: "id2", Slug: "page-1"},
		},
	}

	s := NewSlugService()
	if got := s.GenerateUniqueChildSlug(parent, "other", "\U0001F3E0"); got != "page-2" {
		t.Errorf("Expected 'page-2', got '%s'", got)
	}
}

func TestGenerateUniqueChildSlug_SuffixesRootReservedSlugOnlyAtRoot(t *testing.T) {
	s := NewSlugService()
	root := &PageNode{ID: "root"}
	section := &PageNode{ID: "docs", Parent: root}

	tests := []struct {
		name   string
		parent *PageNode
		title  string
		want   string
	}{
		{name: "static at root", parent: root, title: "Static", want: "static-1"},
		{name: "static below root", parent: section, title: "Static", want: "static"},
		{name: "settings at root", parent: root, title: "Settings", want: "settings-1"},
		{name: "settings below root", parent: section, title: "Settings", want: "settings"},
		{name: "forgot-password at root", parent: root, title: "Forgot password", want: "forgot-password-1"},
		{name: "index stays reserved below root", parent: section, title: "Index", want: "index-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.GenerateUniqueChildSlug(tc.parent, "", tc.title); got != tc.want {
				t.Fatalf("GenerateUniqueChildSlug(%q) = %q, want %q", tc.title, got, tc.want)
			}
		})
	}
}

func TestSlugService_IsValidSlug_ReservesOnlyIndexAndAssetsEverywhere(t *testing.T) {
	tests := []struct {
		name    string
		slug    string
		wantErr bool
	}{
		{name: "index is reserved", slug: "index", wantErr: true},
		{name: "index is reserved in any case", slug: "Index", wantErr: true},
		{name: "assets is reserved", slug: "assets", wantErr: true},
		{name: "settings is a route name, checked only at the root", slug: "settings"},
		{name: "login is a route name, checked only at the root", slug: "login"},
		{name: "e is a route name, checked only at the root", slug: "e"},
		{name: "static is a route name, checked only at the root", slug: "static"},
		{name: "p is a route name, checked only at the root", slug: "p"},
	}
	s := NewSlugService()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.IsValidSlug(tc.slug); (err != nil) != tc.wantErr {
				t.Fatalf("IsValidSlug(%q) = %v, wantErr %v", tc.slug, err, tc.wantErr)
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
	s := NewSlugService()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.GenerateValidSlugAt(tc.input, tc.atRoot); got != tc.want {
				t.Fatalf("GenerateValidSlugAt(%q, %v) = %q, want %q", tc.input, tc.atRoot, got, tc.want)
			}
		})
	}
}

func TestSlugService_NormalizePathToValidSlugs_RootReservationOnlyForFirstSegment(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		atRoot bool
		want   string
	}{
		{name: "route name as first segment at root", input: "Settings/X", atRoot: true, want: "settings-1/x"},
		{name: "route name after a leading slash", input: "/Settings/X", atRoot: true, want: "settings-1/x"},
		{name: "route name as second segment", input: "Docs/Settings", atRoot: true, want: "docs/settings"},
		{name: "route name as first segment below root", input: "Settings/X", atRoot: false, want: "settings/x"},
		{name: "route name below root", input: "Reference/API", atRoot: false, want: "reference/api"},
		{name: "index deeper down", input: "Docs/Index/X", atRoot: true, want: "docs/index-1/x"},
	}
	s := NewSlugService()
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

func TestSlugService_NormalizeFilenameToValidSlug_RootReservationOnlyAtRoot(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		atRoot bool
		want   string
	}{
		{name: "route name at root", input: "Settings.md", atRoot: true, want: "settings-1.md"},
		{name: "route name below root", input: "Settings.md", atRoot: false, want: "settings.md"},
		{name: "api below root", input: "API.md", atRoot: false, want: "api.md"},
	}
	s := NewSlugService()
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
	}
	s := NewSlugService()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := s.ValidateSlugChange(tc.parent, tc.page, tc.slug)
			if tc.wantReserved != errors.Is(err, ErrSlugReserved) || (!tc.wantReserved && err != nil) {
				t.Fatalf("ValidateSlugChange(%q) = %v, wantReserved %v", tc.slug, err, tc.wantReserved)
			}
		})
	}
}

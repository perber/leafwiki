package tree

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/ignore"
	"github.com/perber/wiki/internal/core/markdown"
)

// isCaseSensitive reports whether the filesystem at t.TempDir() is case-sensitive.
func isCaseSensitive(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	f1 := filepath.Join(dir, "cschk_A")
	f2 := filepath.Join(dir, "cschk_a")
	if err := os.WriteFile(f1, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(f2)
	return os.IsNotExist(err)
}

func findChildBySlug(t *testing.T, parent *PageNode, slug string) *PageNode {
	t.Helper()
	for _, ch := range parent.Children {
		if ch.Slug == slug {
			return ch
		}
	}
	t.Fatalf("child with slug %q not found under %q", slug, parent.Slug)
	return nil
}

func slugs(children []*PageNode) []string {
	out := make([]string, 0, len(children))
	for _, c := range children {
		out = append(out, c.Slug)
	}
	return out
}

// --- tests ---

func TestNodeStore_ReconstructTreeFromFS_EmptyStorage_ReturnsRoot(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	if tree == nil || tree.ID != "root" || tree.Kind != NodeKindSection {
		t.Fatalf("unexpected root: %#v", tree)
	}
	if tree.Parent != nil {
		t.Fatalf("expected root parent nil")
	}
	if len(tree.Children) != 0 {
		t.Fatalf("expected root to have no children, got %d", len(tree.Children))
	}
}

func TestNodeStore_ReconstructTreeFromFS_BuildsSectionsAndPages_SkipsIndexMdAsPage(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	// FS layout:
	// <tmp>/docs/index.md (section content)
	// <tmp>/docs/intro.md (page)
	// <tmp>/readme.md (page at root)
	mustMkdir(t, filepath.Join(tmp, "root", "docs"))

	secIndex := `---
leafwiki_id: sec-docs
leafwiki_title: Documentation
---
# Section`
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "index.md"), secIndex, 0o644)

	pageIntro := `---
leafwiki_id: page-intro
leafwiki_title: Introduction
---
# Intro`
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "intro.md"), pageIntro, 0o644)

	rootPage := `---
leafwiki_id: page-readme
leafwiki_title: Readme
---
# Readme`
	mustWriteFile(t, filepath.Join(tmp, "root", "readme.md"), rootPage, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	// root has: docs(section), readme(page)
	docs := findChildBySlug(t, tree, "docs")
	if docs.Kind != NodeKindSection {
		t.Fatalf("expected docs to be section, got %q", docs.Kind)
	}
	// section title/id from index frontmatter
	if docs.ID != "sec-docs" {
		t.Fatalf("expected docs.ID=sec-docs, got %q", docs.ID)
	}
	if docs.Title != "Documentation" {
		t.Fatalf("expected docs.Title=Documentation, got %q", docs.Title)
	}

	// ensure index.md wasn't turned into a page child
	for _, ch := range docs.Children {
		if ch.Slug == "index" {
			t.Fatalf("index.md must be skipped as page, but found slug index")
		}
	}

	intro := findChildBySlug(t, docs, "intro")
	if intro.Kind != NodeKindPage {
		t.Fatalf("expected intro to be page, got %q", intro.Kind)
	}
	// page title/id from frontmatter
	if intro.ID != "page-intro" {
		t.Fatalf("expected intro.ID=page-intro, got %q", intro.ID)
	}
	if intro.Title != "Introduction" {
		t.Fatalf("expected intro.Title=Introduction, got %q", intro.Title)
	}

	readme := findChildBySlug(t, tree, "readme")
	if readme.Kind != NodeKindPage {
		t.Fatalf("expected readme to be page, got %q", readme.Kind)
	}
	if readme.ID != "page-readme" {
		t.Fatalf("expected readme.ID=page-readme, got %q", readme.ID)
	}
	if readme.Title != "Readme" {
		t.Fatalf("expected readme.Title=Readme, got %q", readme.Title)
	}

	// parent pointers
	if docs.Parent == nil || docs.Parent.ID != "root" {
		t.Fatalf("expected docs parent root, got %#v", docs.Parent)
	}
	if intro.Parent == nil || intro.Parent.ID != docs.ID {
		t.Fatalf("expected intro parent docs, got %#v", intro.Parent)
	}
}

func TestNodeStore_ReconstructTreeFromFS_SectionWithoutIndex_UsesDirNameAsTitleAndMaterializesIndex(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustMkdir(t, filepath.Join(tmp, "root", "emptysec"))

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	sec := findChildBySlug(t, tree, "emptysec")
	if sec.Kind != NodeKindSection {
		t.Fatalf("expected section, got %q", sec.Kind)
	}
	if sec.Title != "emptysec" {
		t.Fatalf("expected title=emptysec, got %q", sec.Title)
	}
	if strings.TrimSpace(sec.ID) == "" {
		t.Fatalf("expected some generated id, got empty")
	}

	indexPath := filepath.Join(tmp, "root", "emptysec", "index.md")
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("expected reconstruct to materialize missing index.md: %v", err)
	}
	fm, body, has, err := markdown.ParseFrontmatter(string(raw))
	if err != nil {
		t.Fatalf("ParseFrontmatter: %v", err)
	}
	if !has {
		t.Fatalf("expected frontmatter in materialized index")
	}
	if fm.LeafWikiID != sec.ID || fm.LeafWikiTitle != sec.Title {
		t.Fatalf("unexpected frontmatter in materialized index: %#v", fm)
	}
	if strings.TrimSpace(body) != "" {
		t.Fatalf("expected empty body in materialized index, got %q", body)
	}
}

func TestNodeStore_ReconstructTreeFromFS_PageWithoutFrontmatter_FallsBackToHeadlineTitle(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	// FS: <tmp>/plain.md (no fm)
	mustWriteFile(t, filepath.Join(tmp, "root", "plain.md"), "# hello\n", 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	p := findChildBySlug(t, tree, "plain")
	if p.Kind != NodeKindPage {
		t.Fatalf("expected page, got %q", p.Kind)
	}

	// title fallback should be headline
	if p.Title != "hello" {
		t.Fatalf("expected title fallback to slug 'plain', got %q", p.Title)
	}
	if strings.TrimSpace(p.ID) == "" {
		// should still have generated id (unless you later decide to keep empty)
		t.Fatalf("expected generated id, got empty")
	}
}

func TestNodeStore_ReconstructTreeFromFS_PositionsAreContiguous(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	// Create several files/dirs
	mustWriteFile(t, filepath.Join(tmp, "root", "b.md"), "# b", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "a.md"), "# a", 0o644)
	mustMkdir(t, filepath.Join(tmp, "root", "zsec"))

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	// Positions should be 0..n-1 regardless of order
	seen := make([]int, 0, len(tree.Children))
	for _, ch := range tree.Children {
		seen = append(seen, ch.Position)
	}
	sort.Ints(seen)
	for i := range seen {
		if seen[i] != i {
			t.Fatalf("expected contiguous positions 0..%d, got %v (slugs=%v)", len(seen)-1, seen, slugs(tree.Children))
		}
	}
}

func TestNodeStore_ReconstructTreeFromFS_OrderFileOverridesDefaultOrder(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "a.md"), "---\nleafwiki_id: id-a\n---\n# A", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "b.md"), "---\nleafwiki_id: id-b\n---\n# B", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "c.md"), "---\nleafwiki_id: id-c\n---\n# C", 0o644)

	orderRaw, err := json.Marshal(map[string][]string{
		"ordered_ids": {"id-c", "id-a"},
	})
	if err != nil {
		t.Fatalf("marshal order file: %v", err)
	}
	mustWriteFile(t, filepath.Join(tmp, "root", ".order.json"), string(orderRaw), 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	got := slugs(tree.Children)
	want := []string{"c", "a", "b"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected child order: got %v want %v", got, want)
	}

	for i, child := range tree.Children {
		if child.Position != i {
			t.Fatalf("expected child %q position %d, got %d", child.Slug, i, child.Position)
		}
	}
}

func TestNodeStore_ReconstructTreeFromFS_OrderFileIgnoresUnknownIDsAndKeepsRemainingStable(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "a.md"), "---\nleafwiki_id: id-a\n---\n# A", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "b.md"), "---\nleafwiki_id: id-b\n---\n# B", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "c.md"), "---\nleafwiki_id: id-c\n---\n# C", 0o644)

	orderRaw, err := json.Marshal(map[string][]string{
		"ordered_ids": {"missing-id", "id-b"},
	})
	if err != nil {
		t.Fatalf("marshal order file: %v", err)
	}
	mustWriteFile(t, filepath.Join(tmp, "root", ".order.json"), string(orderRaw), 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	got := slugs(tree.Children)
	want := []string{"b", "a", "c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected child order: got %v want %v", got, want)
	}
}

func TestNodeStore_ReconstructTreeFromFS_SkipsSectionSubtreeOnDuplicateLeafWikiID(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustMkdir(t, filepath.Join(tmp, "root", "first"))
	mustWriteFile(t, filepath.Join(tmp, "root", "first", "index.md"), `---
leafwiki_id: dup-section-id
leafwiki_title: First
---
# First`, 0o644)

	mustMkdir(t, filepath.Join(tmp, "root", "second"))
	mustWriteFile(t, filepath.Join(tmp, "root", "second", "index.md"), `---
leafwiki_id: dup-section-id
leafwiki_title: Second
---
# Second`, 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "second", "nested.md"), `---
leafwiki_id: nested-id
leafwiki_title: Nested
---
# Nested`, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	got := slugs(tree.Children)
	want := []string{"first"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected children: got %v want %v (second section with a duplicate leafwiki_id, including its subtree, should be skipped)", got, want)
	}
}

func TestNodeStore_ReconstructTreeFromFS_ContinuesPastDuplicateLeafWikiID(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "a.md"), `---
leafwiki_id: dup-id
leafwiki_title: A
---
# A`, 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "b.md"), `---
leafwiki_id: dup-id
leafwiki_title: B
---
# B`, 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "c.md"), `---
leafwiki_id: unique-id
leafwiki_title: C
---
# C`, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	got := slugs(tree.Children)
	want := []string{"a", "c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected children: got %v want %v (reconstruct should continue past the duplicate ID and still pick up unrelated siblings)", got, want)
	}
}

func TestNodeStore_ReconstructTreeFromFS_ReturnsErrorOnCaseInsensitiveDuplicateSlugs(t *testing.T) {
	if !isCaseSensitive(t) {
		t.Skip("skipping case-sensitivity test on case-insensitive filesystem")
	}
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "abc.md"), "# lower", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "ABC.md"), "# upper", 0o644)

	_, err := store.ReconstructTreeFromFS()
	if err == nil {
		t.Fatalf("expected duplicate slug error")
	}
	if !strings.Contains(err.Error(), "duplicate slug") {
		t.Fatalf("expected duplicate slug error, got: %v", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "abc") {
		t.Fatalf("expected conflicting slug to be mentioned, got: %v", err)
	}
}

func TestNodeStore_ReconstructTreeFromFS_ReturnsActionableErrorOnDirectoryFileSlugConflict(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustMkdir(t, filepath.Join(tmp, "root", "notes"))
	mustWriteFile(t, filepath.Join(tmp, "root", "notes", "index.md"), "# Notes section", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "notes.md"), "# Notes page", 0o644)

	_, err := store.ReconstructTreeFromFS()
	if err == nil {
		t.Fatalf("expected duplicate slug error")
	}

	errMsg := err.Error()
	if !strings.Contains(errMsg, `duplicate slug "notes": a directory and a .md file share the same name in root/.`) {
		t.Fatalf("expected actionable duplicate slug summary, got: %v", err)
	}
	if !strings.Contains(errMsg, "Rename or remove one of them") {
		t.Fatalf("expected actionable remediation hint, got: %v", err)
	}
	if !strings.Contains(errMsg, "rename notes.md -> notes-page.md") {
		t.Fatalf("expected rename example in error, got: %v", err)
	}
}

func TestNodeStore_ReconstructTreeFromFS_WritesIDsBackToFiles(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	// Create files without leafwiki_id in frontmatter
	mustWriteFile(t, filepath.Join(tmp, "root", "no-id.md"), "# No ID", 0o644)
	mustMkdir(t, filepath.Join(tmp, "root", "section"))
	mustWriteFile(t, filepath.Join(tmp, "root", "section", "index.md"), "# Section No ID", 0o644)

	// Run reconstruction
	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	// Get the page and section nodes
	page := findChildBySlug(t, tree, "no-id")
	section := findChildBySlug(t, tree, "section")

	// Verify that IDs were generated
	if page.ID == "" {
		t.Fatalf("expected page to have generated ID, got empty")
	}
	if section.ID == "" {
		t.Fatalf("expected section to have generated ID, got empty")
	}

	// Now reload the files and check that IDs were written back
	pageMd, err := markdown.LoadMarkdownFile(filepath.Join(tmp, "root", "no-id.md"))
	if err != nil {
		t.Fatalf("failed to reload page: %v", err)
	}
	if pageMd.GetFrontmatter().LeafWikiID != page.ID {
		t.Fatalf("expected page frontmatter ID=%q, got %q", page.ID, pageMd.GetFrontmatter().LeafWikiID)
	}

	sectionMd, err := markdown.LoadMarkdownFile(filepath.Join(tmp, "root", "section", "index.md"))
	if err != nil {
		t.Fatalf("failed to reload section index: %v", err)
	}
	if sectionMd.GetFrontmatter().LeafWikiID != section.ID {
		t.Fatalf("expected section frontmatter ID=%q, got %q", section.ID, sectionMd.GetFrontmatter().LeafWikiID)
	}

	// Run reconstruction again and verify IDs are stable (deterministic)
	tree2, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("second ReconstructTreeFromFS: %v", err)
	}

	page2 := findChildBySlug(t, tree2, "no-id")
	section2 := findChildBySlug(t, tree2, "section")

	if page2.ID != page.ID {
		t.Fatalf("expected deterministic page ID on second run: first=%q, second=%q", page.ID, page2.ID)
	}
	if section2.ID != section.ID {
		t.Fatalf("expected deterministic section ID on second run: first=%q, second=%q", section.ID, section2.ID)
	}
}

func TestNodeStore_ReconstructTreeFromFS_SkipsInvalidSlugs(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	// Create files and directories with invalid slug names
	mustWriteFile(t, filepath.Join(tmp, "root", "Valid Page.md"), "# Valid", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "UPPERCASE.md"), "# Upper", 0o644)
	mustMkdir(t, filepath.Join(tmp, "root", "Valid Section"))
	mustWriteFile(t, filepath.Join(tmp, "root", "Valid Section", "index.md"), "# Section", 0o644)

	// Create a valid file to ensure the test still works
	mustWriteFile(t, filepath.Join(tmp, "root", "valid.md"), "# Valid", 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	// The valid file should be present with normalized slug
	findChildBySlug(t, tree, "valid")

	findChildBySlug(t, tree, "UPPERCASE")

	if len(tree.Children) != 2 {
		t.Fatalf("expected only invalid names with spaces to be skipped, got %v", slugs(tree.Children))
	}
}

func TestNodeStore_ReconstructTreeFromFS_PreservesMixedCaseSlugNames(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "ABCD-efg.md"), "# Mixed Case", 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	findChildBySlug(t, tree, "ABCD-efg")
}
func TestNodeStore_ReconstructTreeFromFS_ReadsMetadataFromFrontmatter(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "page.md"), `---
leafwiki_id: page-1
leafwiki_title: Page One
leafwiki_created_at: 2026-03-21T10:15:30Z
leafwiki_updated_at: 2026-03-21T11:16:31Z
leafwiki_creator_id: alice
leafwiki_last_author_id: bob
---
# Page One`, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	page := findChildBySlug(t, tree, "page")
	if page.ID != "page-1" {
		t.Fatalf("expected page ID from frontmatter, got %q", page.ID)
	}
	if got := page.Metadata.CreatedAt.UTC().Format(time.RFC3339); got != "2026-03-21T10:15:30Z" {
		t.Fatalf("expected created_at from frontmatter, got %q", got)
	}
	if got := page.Metadata.UpdatedAt.UTC().Format(time.RFC3339); got != "2026-03-21T11:16:31Z" {
		t.Fatalf("expected updated_at from frontmatter, got %q", got)
	}
	if page.Metadata.CreatorID != "alice" || page.Metadata.LastAuthorID != "bob" {
		t.Fatalf("expected author metadata from frontmatter, got %#v", page.Metadata)
	}
}

func TestNodeStore_ReconstructTreeFromFS_MissingMetadataFallsBackToMtimeAndSystem(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	pagePath := filepath.Join(tmp, "root", "page.md")
	mustWriteFile(t, pagePath, `# Page One`, 0o644)

	wantTime := time.Date(2026, time.March, 21, 12, 34, 56, 0, time.UTC)
	if err := os.Chtimes(pagePath, wantTime, wantTime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	page := findChildBySlug(t, tree, "page")
	if strings.TrimSpace(page.ID) == "" {
		t.Fatalf("expected generated ID")
	}
	if got := page.Metadata.CreatedAt.UTC().Format(time.RFC3339); got != wantTime.Format(time.RFC3339) {
		t.Fatalf("expected created_at fallback from mtime, got %q", got)
	}
	if got := page.Metadata.UpdatedAt.UTC().Format(time.RFC3339); got != wantTime.Format(time.RFC3339) {
		t.Fatalf("expected updated_at fallback from mtime, got %q", got)
	}
	if page.Metadata.CreatorID != reconstructSystemUserID || page.Metadata.LastAuthorID != reconstructSystemUserID {
		t.Fatalf("expected system user fallback, got %#v", page.Metadata)
	}

	mdFile, err := markdown.LoadMarkdownFile(pagePath)
	if err != nil {
		t.Fatalf("LoadMarkdownFile: %v", err)
	}
	fm := mdFile.GetFrontmatter()
	if fm.LeafWikiID != page.ID {
		t.Fatalf("expected generated ID to be written back, got %q want %q", fm.LeafWikiID, page.ID)
	}
	if fm.LeafWikiCreatedAt != wantTime.Format(time.RFC3339) {
		t.Fatalf("expected created_at fallback to be written back, got %q", fm.LeafWikiCreatedAt)
	}
	if fm.LeafWikiUpdatedAt != wantTime.Format(time.RFC3339) {
		t.Fatalf("expected updated_at fallback to be written back, got %q", fm.LeafWikiUpdatedAt)
	}
	if fm.LeafWikiCreatorID != reconstructSystemUserID || fm.LeafWikiLastAuthorID != reconstructSystemUserID {
		t.Fatalf("expected system metadata fallback to be written back, got %#v", fm)
	}
}

func TestNodeStore_ReconstructTreeFromFS_InvalidMetadataTimestampFallsBackToMtime(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	pagePath := filepath.Join(tmp, "root", "page.md")
	mustWriteFile(t, pagePath, `---
leafwiki_id: page-1
leafwiki_title: Page One
leafwiki_created_at: not-a-timestamp
leafwiki_updated_at: 2026-03-21T11:16:31Z
leafwiki_creator_id: alice
leafwiki_last_author_id: bob
---
# Page One`, 0o644)

	wantTime := time.Date(2026, time.March, 21, 12, 34, 56, 0, time.UTC)
	if err := os.Chtimes(pagePath, wantTime, wantTime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	page := findChildBySlug(t, tree, "page")
	if got := page.Metadata.CreatedAt.UTC().Format(time.RFC3339); got != wantTime.Format(time.RFC3339) {
		t.Fatalf("expected invalid created_at to fall back to mtime, got %q", got)
	}
	if got := page.Metadata.UpdatedAt.UTC().Format(time.RFC3339); got != "2026-03-21T11:16:31Z" {
		t.Fatalf("expected valid updated_at to be preserved, got %q", got)
	}
	if page.Metadata.CreatorID != "alice" || page.Metadata.LastAuthorID != "bob" {
		t.Fatalf("expected author metadata to be preserved, got %#v", page.Metadata)
	}
}

func TestNodeStore_ReconstructTreeFromFS_IgnoresMatchingFile(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "page1.md"), "# Page 1", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "secret.md"), "# Secret", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "secret.md", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	if findChildBySlugExist(tree, "page1") != nil {

	} else {
		t.Fatal("expected page1 to be in tree")
	}
	if findChildBySlugExist(tree, "secret") != nil {
		t.Fatal("expected secret to NOT be in tree")
	}
}

func TestNodeStore_ReconstructTreeFromFS_IgnoresDirectory(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustMkdir(t, filepath.Join(tmp, "root", "public"))
	mustMkdir(t, filepath.Join(tmp, "root", "private"))
	mustWriteFile(t, filepath.Join(tmp, "root", "public", "a.md"), "# A", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "private", "b.md"), "# B", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "private/", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	if findChildBySlugExist(tree, "public") == nil {
		t.Fatal("expected public dir to be in tree")
	}
	if findChildBySlugExist(tree, "private") != nil {
		t.Fatal("expected private dir to NOT be in tree")
	}
}

func TestNodeStore_ReconstructTreeFromFS_NegationUnignores(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "a.md"), "# A", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "b.md"), "# B", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "important.md"), "# Important", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "*.md\n!important.md", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	if findChildBySlugExist(tree, "important") == nil {
		t.Fatal("expected important to be un-ignored and present")
	}
	if findChildBySlugExist(tree, "a") != nil {
		t.Fatal("expected a to be ignored")
	}
	if findChildBySlugExist(tree, "b") != nil {
		t.Fatal("expected b to be ignored")
	}
}

func TestNodeStore_ReconstructTreeFromFS_NestedIgnoredPath(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustMkdir(t, filepath.Join(tmp, "root", "docs"))
	mustMkdir(t, filepath.Join(tmp, "root", "docs", "archive"))
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "index.md"), "# Docs", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "archive", "old.md"), "# Old", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "docs/archive/", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	docs := findChildBySlugExist(tree, "docs")
	if docs == nil {
		t.Fatal("expected docs section to be present")
	}
	if len(docs.Children) > 0 {
		t.Fatal("expected docs to have no children (archive is ignored)")
	}
}

func findChildBySlugExist(parent *PageNode, slug string) *PageNode {
	for _, ch := range parent.Children {
		if ch.Slug == slug {
			return ch
		}
	}
	return nil
}

func TestReconstructTreeFromFS_MultiLevelIgnore(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "draft*", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", ".leafwikiignore"), "!draft-important.md", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "draft-me.md"), "# Draft Me", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "draft-important.md"), "# Important Draft", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "keep.md"), "# Keep", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	if findChildBySlugExist(tree, "draft-me") != nil {
		t.Fatal("expected draft-me.md to be excluded by root draft*")
	}

	docs := findChildBySlugExist(tree, "docs")
	if docs == nil {
		t.Fatal("expected docs section to exist")
	}

	if findChildBySlugExist(docs, "draft-important") == nil {
		t.Fatal("expected docs/draft-important.md to be un-ignored by !draft-important.md")
	}

	if findChildBySlugExist(docs, "keep") == nil {
		t.Fatal("expected docs/keep.md to be present")
	}
}

func TestCreatePage_MultiLevelIgnore(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	mustWriteFile(t, filepath.Join(tmp, "root", ".leafwikiignore"), "", 0o644)

	cache := ignore.NewCache(filepath.Join(tmp, "root"))
	store.SetIgnoreCache(cache)

	root := &PageNode{ID: "root", Slug: "root", Title: "root", Kind: NodeKindSection}
	draftsSection := &PageNode{ID: "s1", Slug: "drafts", Title: "Drafts", Kind: NodeKindSection, Parent: root}

	if err := store.CreateSection(root, draftsSection); err != nil {
		t.Fatalf("expected CreateSection to succeed for drafts: %v", err)
	}

	mustWriteFile(t, filepath.Join(tmp, "root", "drafts", ".leafwikiignore"), "secret", 0o644)

	entry := &PageNode{ID: "p1", Slug: "secret", Title: "Secret", Kind: NodeKindPage, Parent: draftsSection}
	err := store.CreatePage(draftsSection, entry)
	if err == nil {
		t.Fatal("expected error for ignored path under drafts")
	}
	var opErr *InvalidOpError
	if !errors.As(err, &opErr) {
		t.Fatalf("expected InvalidOpError, got %T: %v", err, err)
	}
	if !strings.Contains(opErr.Reason, "leafwikiignore") {
		t.Fatalf("expected reason mentioning leafwikiignore, got %q", opErr.Reason)
	}

	entry2 := &PageNode{ID: "p2", Slug: "notes", Title: "Notes", Kind: NodeKindPage, Parent: draftsSection}
	if err := store.CreatePage(draftsSection, entry2); err != nil {
		t.Fatalf("expected CreatePage to succeed for non-ignored notes: %v", err)
	}
}

func TestNodeStore_ReconstructTreeFromFS_PageWithUnquotedColonInFrontmatterTitle_IsNotDropped(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	page := `---
leafwiki_id: page-adr
leafwiki_title: ADR-0001: Filesystem as Source of Truth
---
# ADR-0001`
	mustWriteFile(t, filepath.Join(tmp, "root", "adr-0001.md"), page, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	p := findChildBySlug(t, tree, "adr-0001")
	if p.Title != "ADR-0001: Filesystem as Source of Truth" {
		t.Fatalf("expected title %q, got %q", "ADR-0001: Filesystem as Source of Truth", p.Title)
	}
	if p.ID != "page-adr" {
		t.Fatalf("expected ID page-adr, got %q", p.ID)
	}
}

// TestNodeStore_ReconstructTreeFromFS_ColonFixupDoesNotCorruptUnrelatedBlockScalar
// pins down a regression found in code review: the frontmatter colon-fixup
// must not touch an unrelated block-scalar ("notes: |") field just because
// one of its indented content lines happens to start with "leafwiki_title:"
// after left-trim. The page is also missing leafwiki_created_at/updated_at,
// so it goes through the writeback path (needsWriteback) on the same
// resync -- if the fixup corrupted the in-memory ExtraFields, that
// corruption would get permanently persisted back to the file on disk.
func TestNodeStore_ReconstructTreeFromFS_ColonFixupDoesNotCorruptUnrelatedBlockScalar(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp, NewSlugService(nil))

	filePath := filepath.Join(tmp, "root", "adr-0001.md")
	page := `---
leafwiki_id: page-adr
leafwiki_title: ADR-0001: Filesystem as Source of Truth
notes: |
  Meeting notes.
  leafwiki_title: v2: draft notes not real metadata
---
# ADR-0001`
	mustWriteFile(t, filePath, page, 0o644)

	tree, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	p := findChildBySlug(t, tree, "adr-0001")
	if p.Title != "ADR-0001: Filesystem as Source of Truth" {
		t.Fatalf("expected title %q, got %q", "ADR-0001: Filesystem as Source of Truth", p.Title)
	}

	mdFile, err := markdown.LoadMarkdownFile(filePath)
	if err != nil {
		t.Fatalf("LoadMarkdownFile after reconstruct: %v", err)
	}
	fm := mdFile.GetFrontmatter()
	wantNotes := "Meeting notes.\nleafwiki_title: v2: draft notes not real metadata"
	if got, _ := fm.ExtraFields["notes"].(string); got != wantNotes {
		t.Fatalf("notes field was corrupted by the colon fixup and/or writeback: got %q, want %q", got, wantNotes)
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("reading persisted file: %v", err)
	}
	if strings.Contains(string(raw), `\"`) {
		t.Fatalf("on-disk file contains injected escape sequences from the colon fixup, notes field was corrupted on writeback:\n%s", raw)
	}
}

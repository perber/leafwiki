package pagesave

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/search"
)

// setupSearchTest creates a temp-dir-backed tree, SQLiteIndex and SearchIndexSideEffect.
func setupSearchTest(t *testing.T) (*tree.TreeService, *search.SQLiteIndex, *SearchIndexSideEffect) {
	t.Helper()
	tmp := t.TempDir()

	treeSvc := tree.NewTreeService(tmp, tree.NewSlugService(nil))
	if err := treeSvc.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}

	index, err := search.NewSQLiteIndex(tmp)
	if err != nil {
		t.Fatalf("NewSQLiteIndex: %v", err)
	}
	t.Cleanup(func() {
		if err := index.Close(); err != nil {
			t.Errorf("index.Close: %v", err)
		}
	})

	effect := NewSearchIndexSideEffect(index, treeSvc, nil, nil)
	return treeSvc, index, effect
}

// createPageWithContent creates a page node and writes content to it via UpdateNode.
func createPageWithContent(t *testing.T, treeSvc *tree.TreeService, title, slug, content string) *tree.Page {
	t.Helper()
	kind := tree.NodeKindPage
	id, err := treeSvc.CreateNode("system", nil, title, slug, &kind)
	if err != nil {
		t.Fatalf("CreateNode(%q): %v", title, err)
	}
	page, err := treeSvc.GetPage(*id)
	if err != nil {
		t.Fatalf("GetPage after CreateNode: %v", err)
	}
	if err := treeSvc.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: *id, Title: title, Slug: slug, Content: &content, ExpectedVersion: page.Version()}); err != nil {
		t.Fatalf("UpdateNode(%q): %v", title, err)
	}
	page, err = treeSvc.GetPage(*id)
	if err != nil {
		t.Fatalf("GetPage after UpdateNode: %v", err)
	}
	return page
}

// ─── IndexAllPages ────────────────────────────────────────────────────────────

func TestSearchIndexSideEffect_IndexAllPages_IndexesExistingPages(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	page := createPageWithContent(t, treeSvc, "Search Test Page", "search-test", "# Search Test Page\nThis is some uniquecontent for indexing.")

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	result, err := index.Search(t.Context(), "uniquecontent", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count == 0 {
		t.Fatal("expected at least one search hit, got 0")
	}
	if result.Items[0].PageID != page.ID {
		t.Errorf("expected pageID %q, got %q", page.ID, result.Items[0].PageID)
	}
}

func TestSearchIndexSideEffect_IndexAllPages_ClearsStaleEntries(t *testing.T) {
	_, index, effect := setupSearchTest(t)

	// Pre-populate the index with a stale entry not present in the tree.
	if err := index.IndexPage("stale/path", "stale.md", "stale-id", "Stale Page", tree.NodeKindPage, "stale content ghostpage"); err != nil {
		t.Fatalf("IndexPage (stale): %v", err)
	}

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	result, err := index.Search(t.Context(), "ghostpage", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("expected stale entry to be cleared, got %d hits", result.Count)
	}
}

func TestSearchIndexSideEffect_IndexAllPages_EmptyTree(t *testing.T) {
	_, index, effect := setupSearchTest(t)

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("expected no error on empty tree, got: %v", err)
	}

	result, err := index.Search(t.Context(), "anything", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count != 0 {
		t.Errorf("expected 0 hits on empty tree, got %d", result.Count)
	}
}

// ─── Apply ───────────────────────────────────────────────────────────────────

func TestSearchIndexSideEffect_Apply_Create_IndexesPage(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	page := createPageWithContent(t, treeSvc, "Created Page", "created", "some uniqueterm_create content")

	effect.Apply(PageSaveEvent{
		Operation: PageOperationCreate,
		After:     page,
	})

	result, err := index.Search(t.Context(), "uniqueterm_create", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count == 0 {
		t.Fatal("expected page to be indexed after Create event")
	}
	if result.Items[0].PageID != page.ID {
		t.Errorf("expected pageID %q, got %q", page.ID, result.Items[0].PageID)
	}
}

func TestSearchIndexSideEffect_Apply_Update_ReplacesContentAfterBootstrap(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	page := createPageWithContent(t, treeSvc, "My Page", "my-page", "initial uniqueword_before content")

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	before, err := index.Search(t.Context(), "uniqueword_before", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search (before): %v", err)
	}
	if before.Count == 0 {
		t.Fatal("expected initial content to be indexed after bootstrap")
	}

	newContent := "updated uniqueword_after content"
	if err := treeSvc.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: page.ID, Title: page.Title, Slug: page.Slug, Content: &newContent, ExpectedVersion: page.Version()}); err != nil {
		t.Fatalf("UpdateNode: %v", err)
	}
	updated, err := treeSvc.GetPage(page.ID)
	if err != nil {
		t.Fatalf("GetPage after update: %v", err)
	}

	effect.Apply(PageSaveEvent{
		Operation: PageOperationUpdate,
		After:     updated,
	})

	stale, err := index.Search(t.Context(), "uniqueword_before", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search (stale): %v", err)
	}
	if stale.Count != 0 {
		t.Errorf("expected old content to be replaced, but 'uniqueword_before' still found")
	}

	fresh, err := index.Search(t.Context(), "uniqueword_after", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search (fresh): %v", err)
	}
	if fresh.Count == 0 {
		t.Error("expected new content to be searchable after Update event")
	}
}

func TestSearchIndexSideEffect_Apply_Delete_RemovesFromIndex(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	page := createPageWithContent(t, treeSvc, "Delete Me", "delete-me", "deletable uniqueterm_delete content")

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	before, err := index.Search(t.Context(), "uniqueterm_delete", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search (before): %v", err)
	}
	if before.Count == 0 {
		t.Fatal("expected page to be indexed before deletion")
	}

	effect.Apply(PageSaveEvent{
		Operation:     PageOperationDelete,
		AffectedPages: []*tree.Page{page},
	})

	after, err := index.Search(t.Context(), "uniqueterm_delete", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search (after): %v", err)
	}
	if after.Count != 0 {
		t.Errorf("expected page to be removed from index after Delete event, got %d hits", after.Count)
	}
}

func TestSearchIndexSideEffect_Apply_Delete_Recursive_RemovesAllPagesFromIndex(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	parent := createPageWithContent(t, treeSvc, "Parent Section", "parent", "parent uniqueterm_parent content")

	kind := tree.NodeKindPage
	child1ID, err := treeSvc.CreateNode("system", &parent.ID, "Child One", "child-one", &kind)
	if err != nil {
		t.Fatalf("CreateNode child1: %v", err)
	}
	child1, err := treeSvc.GetPage(*child1ID)
	if err != nil {
		t.Fatalf("GetPage child1: %v", err)
	}
	content1 := "child one uniqueterm_child1 content"
	if err := treeSvc.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: child1.ID, Title: child1.Title, Slug: child1.Slug, Content: &content1, ExpectedVersion: child1.Version()}); err != nil {
		t.Fatalf("UpdateNode child1: %v", err)
	}

	child2ID, err := treeSvc.CreateNode("system", &parent.ID, "Child Two", "child-two", &kind)
	if err != nil {
		t.Fatalf("CreateNode child2: %v", err)
	}
	child2, err := treeSvc.GetPage(*child2ID)
	if err != nil {
		t.Fatalf("GetPage child2: %v", err)
	}
	content2 := "child two uniqueterm_child2 content"
	if err := treeSvc.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: child2.ID, Title: child2.Title, Slug: child2.Slug, Content: &content2, ExpectedVersion: child2.Version()}); err != nil {
		t.Fatalf("UpdateNode child2: %v", err)
	}

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	for _, term := range []string{"uniqueterm_parent", "uniqueterm_child1", "uniqueterm_child2"} {
		r, err := index.Search(t.Context(), term, nil, 0, 10)
		if err != nil {
			t.Fatalf("Search(%q) before delete: %v", term, err)
		}
		if r.Count == 0 {
			t.Fatalf("expected %q to be indexed before delete", term)
		}
	}

	// Simulate recursive delete: AffectedPages contains the full subtree.
	child1Final, err := treeSvc.GetPage(*child1ID)
	if err != nil {
		t.Fatalf("GetPage child1Final: %v", err)
	}
	child2Final, err := treeSvc.GetPage(*child2ID)
	if err != nil {
		t.Fatalf("GetPage child2Final: %v", err)
	}
	parentFinal, err := treeSvc.GetPage(parent.ID)
	if err != nil {
		t.Fatalf("GetPage parentFinal: %v", err)
	}
	effect.Apply(PageSaveEvent{
		Operation:     PageOperationDelete,
		AffectedPages: []*tree.Page{child1Final, child2Final, parentFinal},
	})

	for _, term := range []string{"uniqueterm_parent", "uniqueterm_child1", "uniqueterm_child2"} {
		r, err := index.Search(t.Context(), term, nil, 0, 10)
		if err != nil {
			t.Fatalf("Search(%q) after delete: %v", term, err)
		}
		if r.Count != 0 {
			t.Errorf("expected %q to be removed after recursive delete, got %d hits", term, r.Count)
		}
	}
}

func TestSearchIndexSideEffect_Apply_Move_PageStillSearchableAtNewPath(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)

	// Create a parent page (will auto-convert to section when child is added).
	kind := tree.NodeKindPage
	parentID, err := treeSvc.CreateNode("system", nil, "Target Section", "target", &kind)
	if err != nil {
		t.Fatalf("CreateNode parent: %v", err)
	}

	page := createPageWithContent(t, treeSvc, "Movable Page", "movable", "movable uniqueterm_move content")

	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	// Move the page under the parent section.
	if err := treeSvc.MoveNode("system", page.ID, *parentID, page.Version()); err != nil {
		t.Fatalf("MoveNode: %v", err)
	}
	moved, err := treeSvc.GetPage(page.ID)
	if err != nil {
		t.Fatalf("GetPage after move: %v", err)
	}

	effect.Apply(PageSaveEvent{
		Operation:     PageOperationMove,
		AffectedPages: []*tree.Page{moved},
	})

	result, err := index.Search(t.Context(), "uniqueterm_move", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Count == 0 {
		t.Fatal("expected page to remain searchable after Move event")
	}
	if result.Items[0].PageID != page.ID {
		t.Errorf("expected pageID %q, got %q", page.ID, result.Items[0].PageID)
	}

	// Path in index must reflect the new location.
	wantPath := "target/movable"
	if result.Items[0].Path != wantPath {
		t.Errorf("expected path %q after move, got %q", wantPath, result.Items[0].Path)
	}
}

// A changed slug changes the path of every page below, so the results for
// those pages have to link to the new path too.
func TestSearchIndexSideEffect_Apply_UpdateWithNewSlug_MovesTheSubtree(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)
	parent := createPageWithContent(t, treeSvc, "Parent", "before", "parentterm")
	kind := tree.NodeKindPage
	childID, err := treeSvc.CreateNode("system", &parent.ID, "Childterm", "child", &kind)
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}
	if parent, err = treeSvc.GetPage(parent.ID); err != nil {
		t.Fatalf("GetPage: %v", err)
	}
	if err := treeSvc.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: parent.ID, Title: "Renamedterm", Slug: "after", ExpectedVersion: parent.Version()}); err != nil {
		t.Fatalf("UpdateNode: %v", err)
	}
	pages, errs := treeSvc.GetPages([]string{parent.ID, *childID})
	for _, err := range errs {
		if err != nil {
			t.Fatalf("GetPages: %v", err)
		}
	}

	effect.Apply(PageSaveEvent{Operation: PageOperationUpdate, After: pages[0], SlugChanged: true, AffectedPages: pages})

	for query, want := range map[string]string{"renamedterm": "after", "childterm": "after/child"} {
		result, err := index.Search(t.Context(), query, nil, 0, 10)
		if err != nil {
			t.Fatalf("Search(%q): %v", query, err)
		}
		if result.Count != 1 || result.Items[0].Path != want {
			t.Errorf("Search(%q) = %+v, want one result at %q", query, result.Items, want)
		}
	}
}

// Boot reopens search.db, which now keeps its rows (ADR-0022), and then runs
// IndexAllPagesContext. Repeating that must not duplicate any page.
func TestSearchIndexSideEffect_IndexAllPages_AfterReopenDoesNotDuplicateRows(t *testing.T) {
	tmp := t.TempDir()
	treeSvc := tree.NewTreeService(tmp, tree.NewSlugService(nil))
	if err := treeSvc.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}
	createPageWithContent(t, treeSvc, "First", "first", "reopenterm one")
	createPageWithContent(t, treeSvc, "Second", "second", "reopenterm two")

	for boot := range 3 {
		index, err := search.NewSQLiteIndex(tmp)
		if err != nil {
			t.Fatalf("boot %d: NewSQLiteIndex: %v", boot, err)
		}
		effect := NewSearchIndexSideEffect(index, treeSvc, nil, nil)
		if err := effect.IndexAllPagesContext(t.Context()); err != nil {
			t.Fatalf("boot %d: IndexAllPagesContext: %v", boot, err)
		}
		result, err := index.Search(t.Context(), "reopenterm", nil, 0, 10)
		if err != nil {
			t.Fatalf("boot %d: Search: %v", boot, err)
		}
		if result.Count != 2 {
			t.Errorf("boot %d: Search count = %d, want 2", boot, result.Count)
		}
		if err := index.Close(); err != nil {
			t.Fatalf("boot %d: Close: %v", boot, err)
		}
	}
}

// Boot reopens a search.db whose FTS5 shadow tables are damaged (open does
// not see it, ADR-0022) and runs IndexAllPagesContext; afterwards Search must
// work again with exactly the tree's pages.
func TestSearchIndexSideEffect_IndexAllPages_HealsDamagedShadowTablesAfterReopen(t *testing.T) {
	tests := []struct {
		name   string
		damage string
	}{
		{name: "inverted index with missing segments", damage: `DELETE FROM pages_data WHERE id > 10`},
		{name: "missing content rows", damage: `DELETE FROM pages_content`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			treeSvc := tree.NewTreeService(tmp, tree.NewSlugService(nil))
			if err := treeSvc.LoadTree(); err != nil {
				t.Fatalf("LoadTree: %v", err)
			}
			createPageWithContent(t, treeSvc, "First", "first", "healterm one")
			createPageWithContent(t, treeSvc, "Second", "second", "healterm two")

			index, err := search.NewSQLiteIndex(tmp)
			if err != nil {
				t.Fatalf("NewSQLiteIndex: %v", err)
			}
			if err := NewSearchIndexSideEffect(index, treeSvc, nil, nil).IndexAllPagesContext(t.Context()); err != nil {
				t.Fatalf("IndexAllPagesContext: %v", err)
			}
			if err := index.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			raw, err := sql.Open("sqlite", filepath.Join(tmp, "search.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.Exec(tt.damage); err != nil {
				t.Fatalf("damage: %v", err)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}

			index, err = search.NewSQLiteIndex(tmp)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			defer func() {
				if err := index.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()
			if _, err := index.Search(t.Context(), "healterm", nil, 0, 10); err == nil {
				t.Fatal("Search on the damaged index succeeded; the damage no longer reproduces")
			}
			if err := NewSearchIndexSideEffect(index, treeSvc, nil, nil).IndexAllPagesContext(t.Context()); err != nil {
				t.Fatalf("IndexAllPagesContext on the damaged index: %v", err)
			}
			res, err := index.Search(t.Context(), "healterm", nil, 0, 10)
			if err != nil {
				t.Fatalf("Search after boot reindex: %v", err)
			}
			if res.Count != 2 {
				t.Errorf("Search count = %d, want 2", res.Count)
			}
		})
	}
}

// A resync (Clear plus full reindex) while searches run must never make a
// Search fail, and never return more hits than there are pages.
func TestSearchIndexSideEffect_IndexAllPages_ConcurrentSearchesDuringResyncDoNotFail(t *testing.T) {
	treeSvc, index, effect := setupSearchTest(t)
	for i := range 10 {
		createPageWithContent(t, treeSvc, fmt.Sprintf("Page %d", i), fmt.Sprintf("page-%d", i), "resyncterm body")
	}
	if err := effect.IndexAllPages(); err != nil {
		t.Fatalf("IndexAllPages: %v", err)
	}

	stop := make(chan struct{})
	errCh := make(chan error, 100)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				res, err := index.Search(t.Context(), "resyncterm", nil, 0, 50)
				if err != nil {
					errCh <- fmt.Errorf("Search: %w", err)
					return
				}
				if res.Count > 10 {
					errCh <- fmt.Errorf("Search count = %d, more than the 10 pages", res.Count)
					return
				}
			}
		}()
	}
	for range 3 {
		if err := effect.IndexAllPagesContext(t.Context()); err != nil {
			t.Errorf("IndexAllPagesContext: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	res, err := index.Search(t.Context(), "resyncterm", nil, 0, 50)
	if err != nil || res.Count != 10 {
		t.Errorf("after resyncs: count=%v err=%v, want 10", res, err)
	}
}

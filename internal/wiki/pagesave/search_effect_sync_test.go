package pagesave

import (
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/search"
	_ "modernc.org/sqlite"
)

// bootSearch does what a start does with the data directory dir: it loads the
// tree, opens search.db and syncs it.
func bootSearch(t *testing.T, dir string) (*tree.TreeService, *search.SQLiteIndex, *SearchIndexSideEffect) {
	t.Helper()
	treeSvc := tree.NewTreeService(dir, tree.NewSlugService(nil))
	if err := treeSvc.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}
	index, err := search.NewSQLiteIndex(dir)
	if err != nil {
		t.Fatalf("NewSQLiteIndex: %v", err)
	}
	t.Cleanup(func() { _ = index.Close() })
	effect := NewSearchIndexSideEffect(index, treeSvc, nil, nil)
	if err := effect.SyncAllPagesContext(t.Context()); err != nil {
		t.Fatalf("SyncAllPagesContext: %v", err)
	}
	return treeSvc, index, effect
}

func wantHitCount(t *testing.T, index *search.SQLiteIndex, query string, want int) {
	t.Helper()
	result, err := index.Search(t.Context(), query, nil, 0, 50)
	if err != nil {
		t.Fatalf("Search(%q): %v", query, err)
	}
	if result.Count != want {
		t.Errorf("Search(%q) count = %d, want %d", query, result.Count, want)
	}
}

// changeOnDisk writes content to a page file, as an edit outside LeafWiki does.
func changeOnDisk(t *testing.T, dir, file, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "root", file), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", file, err)
	}
}

func TestSearchIndexSideEffect_SyncAllPages_PicksUpChangesMadeWhileStopped(t *testing.T) {
	dir := t.TempDir()
	treeSvc, index, _ := bootSearch(t, dir)
	createPageWithContent(t, treeSvc, "Edited", "edited", "beforeterm")
	createPageWithContent(t, treeSvc, "Kept", "kept", "keptterm")
	if err := index.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// The first start after the pages were written without a side effect.
	_, index, _ = bootSearch(t, dir)
	wantHitCount(t, index, "beforeterm", 1)
	if err := index.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Same number of pages, other text.
	raw, err := os.ReadFile(filepath.Join(dir, "root", "edited.md"))
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	changeOnDisk(t, dir, "edited.md", string(raw)+"\nafterterm\n")
	for boot := range 2 {
		_, index, _ = bootSearch(t, dir)
		wantHitCount(t, index, "afterterm", 1)
		wantHitCount(t, index, "keptterm", 1)
		if err := index.Close(); err != nil {
			t.Fatalf("boot %d: Close: %v", boot, err)
		}
	}
}

func TestSearchIndexSideEffect_SyncAllPages_RebuildsADamagedIndex(t *testing.T) {
	dir := t.TempDir()
	treeSvc, index, effect := bootSearch(t, dir)
	createPageWithContent(t, treeSvc, "First", "first", "healterm one")
	createPageWithContent(t, treeSvc, "Second", "second", "healterm two")
	if err := effect.SyncAllPagesContext(t.Context()); err != nil {
		t.Fatalf("SyncAllPagesContext: %v", err)
	}
	if err := index.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM pages_content`); err != nil {
		t.Fatalf("damage: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	_, index, _ = bootSearch(t, dir)
	wantHitCount(t, index, "healterm", 2)
}

// rowIDs returns the index row of every page. A page keeps its row until it is
// written again.
func rowIDs(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT pageID, id FROM page_rows`)
	if err != nil {
		t.Fatalf("read page_rows: %v", err)
	}
	defer func() { _ = rows.Close() }()
	ids := map[string]int64{}
	for rows.Next() {
		var pageID string
		var id int64
		if err := rows.Scan(&pageID, &id); err != nil {
			t.Fatal(err)
		}
		ids[pageID] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestSearchIndexSideEffect_SyncAllPages_UnchangedPagesAreNotWrittenAgain(t *testing.T) {
	dir := t.TempDir()
	treeSvc, index, effect := bootSearch(t, dir)
	first := createPageWithContent(t, treeSvc, "First", "first", "one")
	createPageWithContent(t, treeSvc, "Second", "second", "two")
	if err := effect.SyncAllPagesContext(t.Context()); err != nil {
		t.Fatalf("SyncAllPagesContext: %v", err)
	}
	// Saving the first page moves it behind the second one. A full reindex
	// would write them in tree order again.
	if err := index.RemovePage(first.ID); err != nil {
		t.Fatalf("RemovePage: %v", err)
	}
	effect.Apply(PageSaveEvent{Operation: PageOperationUpdate, After: first})
	if err := index.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	before := rowIDs(t, dir)
	_, index, _ = bootSearch(t, dir)
	if err := index.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := rowIDs(t, dir); !maps.Equal(before, after) {
		t.Errorf("rows after the second start = %v, want them untouched: %v", after, before)
	}
}

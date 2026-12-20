package search

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
)

// syncPage is the input of a page whose whole text is raw.
func syncPage(id, raw string) IndexPageInput {
	return IndexPageInput{Path: "docs/" + id, FilePath: "docs/" + id + ".md", PageID: id, Title: "Title " + id, Kind: tree.NodeKindPage, Raw: raw}
}

// mustSync runs SyncPages with a fixed set of pages.
func mustSync(t *testing.T, index *SQLiteIndex, pages ...IndexPageInput) SyncResult {
	t.Helper()
	result, err := index.SyncPages(t.Context(), func(context.Context) ([]IndexPageInput, error) { return pages, nil })
	if err != nil {
		t.Fatalf("SyncPages: %v", err)
	}
	return result
}

// wantHits fails unless query finds exactly the pages want, in any order.
func wantHits(t *testing.T, index *SQLiteIndex, query string, want ...string) {
	t.Helper()
	got, err := index.SearchPageIDs(t.Context(), query, nil)
	if err != nil {
		t.Fatalf("SearchPageIDs(%q): %v", query, err)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("SearchPageIDs(%q) = %q, want %q", query, got, want)
	}
}

func TestSQLiteIndex_SyncPages_WritesOnlyWhatDiffers(t *testing.T) {
	base := []IndexPageInput{syncPage("a", "alpha"), syncPage("b", "bravo"), syncPage("c", "charlie")}
	edited := func(i int, edit func(*IndexPageInput)) []IndexPageInput {
		pages := slices.Clone(base)
		edit(&pages[i])
		return pages
	}
	tests := []struct {
		name  string
		pages []IndexPageInput
		want  SyncResult
		query string
		hits  []string
	}{
		{name: "nothing changed", pages: base, want: SyncResult{Unchanged: 3}, query: "alpha", hits: []string{"a"}},
		{name: "text changed", pages: edited(1, func(p *IndexPageInput) { p.Raw = "beta" }), want: SyncResult{Indexed: 1, Unchanged: 2}, query: "beta", hits: []string{"b"}},
		{name: "old text is gone", pages: edited(1, func(p *IndexPageInput) { p.Raw = "beta" }), want: SyncResult{Indexed: 1, Unchanged: 2}, query: "bravo"},
		{name: "title changed", pages: edited(0, func(p *IndexPageInput) { p.Title = "Renamed" }), want: SyncResult{Indexed: 1, Unchanged: 2}, query: "renamed", hits: []string{"a"}},
		{name: "path changed", pages: edited(0, func(p *IndexPageInput) { p.Path = "other/a" }), want: SyncResult{Indexed: 1, Unchanged: 2}, query: "alpha", hits: []string{"a"}},
		{name: "kind changed", pages: edited(0, func(p *IndexPageInput) { p.Kind = tree.NodeKindSection }), want: SyncResult{Indexed: 1, Unchanged: 2}, query: "alpha", hits: []string{"a"}},
		{name: "page added", pages: append(slices.Clone(base), syncPage("d", "delta")), want: SyncResult{Indexed: 1, Unchanged: 3}, query: "delta", hits: []string{"d"}},
		{name: "page replaced by another, same count", pages: edited(2, func(p *IndexPageInput) { *p = syncPage("d", "delta") }), want: SyncResult{Indexed: 1, Removed: 1, Unchanged: 2}, query: "charlie"},
		{name: "every page gone", pages: nil, want: SyncResult{Removed: 3}, query: "alpha"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newTestIndex(t)
			mustSync(t, index, base...)
			if got := mustSync(t, index, tc.pages...); got.Indexed != tc.want.Indexed || got.Removed != tc.want.Removed || got.Unchanged != tc.want.Unchanged {
				t.Errorf("SyncPages = %+v, want %+v", got, tc.want)
			}
			wantHits(t, index, tc.query, tc.hits...)
			if got := mustSync(t, index, tc.pages...); got.Indexed != 0 || got.Removed != 0 {
				t.Errorf("second SyncPages = %+v, want nothing to do", got)
			}
		})
	}
}

// A page saved, deleted or moved while the sync runs is newer than what the
// sync read, so the sync must leave it alone.
func TestSQLiteIndex_SyncPages_PageWrittenDuringSyncWins(t *testing.T) {
	tests := []struct {
		name  string
		write func(*SQLiteIndex) error
		// hits of the query "fresh" and "stale" afterwards
		fresh, stale []string
	}{
		{name: "indexed page saved", fresh: []string{"old"}, stale: []string{"new"}, write: func(s *SQLiteIndex) error {
			_, err := s.IndexPages([]IndexPageInput{syncPage("old", "fresh")})
			return err
		}},
		{name: "saved back to the text the index had", stale: []string{"new"}, write: func(s *SQLiteIndex) error {
			_, err := s.IndexPages([]IndexPageInput{syncPage("old", "before")})
			return err
		}},
		{name: "page not indexed yet saved", fresh: []string{"new"}, stale: []string{"old"}, write: func(s *SQLiteIndex) error {
			_, err := s.IndexPages([]IndexPageInput{syncPage("new", "fresh")})
			return err
		}},
		{name: "saved with frontmatter that doesn't parse", stale: []string{"new"}, write: func(s *SQLiteIndex) error {
			_, err := s.IndexPages([]IndexPageInput{syncPage("old", "---\ntitle: [unclosed\n---\nfresh")})
			return err
		}},
		{name: "indexed page deleted", stale: []string{"new"}, write: func(s *SQLiteIndex) error { return s.RemovePage("old") }},
		{name: "page not indexed yet deleted", stale: []string{"old"}, write: func(s *SQLiteIndex) error { return s.RemovePage("new") }},
		{name: "deleted by file path", stale: []string{"new"}, write: func(s *SQLiteIndex) error {
			_, err := s.RemovePageByFilePath("docs/old.md")
			return err
		}},
		{name: "created after the pages were read", fresh: []string{"late"}, stale: []string{"new", "old"}, write: func(s *SQLiteIndex) error {
			_, err := s.IndexPages([]IndexPageInput{syncPage("late", "fresh")})
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newTestIndex(t)
			mustSync(t, index, syncPage("old", "before"))
			_, err := index.SyncPages(t.Context(), func(context.Context) ([]IndexPageInput, error) {
				// The pages are read, then the write happens, then the sync writes.
				return []IndexPageInput{syncPage("old", "stale"), syncPage("new", "stale")}, tc.write(index)
			})
			if err != nil {
				t.Fatalf("SyncPages: %v", err)
			}
			wantHits(t, index, "fresh", tc.fresh...)
			wantHits(t, index, "stale", tc.stale...)
		})
	}
}

// A resync clears and refills the index itself, so a sync that is still
// running has nothing left to add.
func TestSQLiteIndex_SyncPages_StopsWhenTheIndexIsCleared(t *testing.T) {
	index := newTestIndex(t)
	mustSync(t, index, syncPage("old", "before"))
	_, err := index.SyncPages(t.Context(), func(context.Context) ([]IndexPageInput, error) {
		if err := index.Clear(); err != nil {
			return nil, err
		}
		_, err := index.IndexPages([]IndexPageInput{syncPage("resynced", "fresh")})
		return []IndexPageInput{syncPage("old", "stale")}, err
	})
	if err != nil {
		t.Fatalf("SyncPages: %v", err)
	}
	wantHits(t, index, "stale")
	wantHits(t, index, "fresh", "resynced")
}

func TestSQLiteIndex_SyncPages_UnparsablePageIsReportedAndNotSearchable(t *testing.T) {
	index := newTestIndex(t)
	mustSync(t, index, syncPage("a", "alpha"), syncPage("b", "bravo"))
	got := mustSync(t, index, syncPage("a", "---\ntitle: [unclosed\n---\nalpha"), syncPage("b", "bravo"))
	if len(got.Failures) != 1 || got.Failures[0].PageID != "a" {
		t.Errorf("Failures = %+v, want one for page a", got.Failures)
	}
	wantHits(t, index, "alpha")
	wantHits(t, index, "bravo", "b")
}

func TestSQLiteIndex_SyncPages_MoreThanOneBatch(t *testing.T) {
	index := newTestIndex(t)
	var pages []IndexPageInput
	for i := range 2*syncBatchSize + 1 {
		pages = append(pages, syncPage(fmt.Sprintf("p%03d", i), "batchterm"))
	}
	if got := mustSync(t, index, pages...); got.Indexed != len(pages) {
		t.Errorf("Indexed = %d, want %d", got.Indexed, len(pages))
	}
	if got := mustSync(t, index, pages[:1]...); got.Removed != len(pages)-1 {
		t.Errorf("Removed = %d, want %d", got.Removed, len(pages)-1)
	}
	wantHits(t, index, "batchterm", "p000")
}

// Searches and saves run while the sync writes. None may fail, and every saved
// page has to keep the saved text.
func TestSQLiteIndex_SyncPages_ConcurrentSavesAndSearches(t *testing.T) {
	index := newTestIndex(t)
	var pages, saves []IndexPageInput
	for i := range 3 * syncBatchSize {
		id := fmt.Sprintf("p%03d", i)
		pages = append(pages, syncPage(id, "syncterm stale"))
		saves = append(saves, syncPage(id, "syncterm fresh"))
	}
	var wg sync.WaitGroup
	_, err := index.SyncPages(t.Context(), func(context.Context) ([]IndexPageInput, error) {
		wg.Go(func() {
			// From the last page on, so saves meet pages the sync has and has
			// not written yet.
			for _, save := range slices.Backward(saves) {
				if _, err := index.IndexPages([]IndexPageInput{save}); err != nil {
					t.Errorf("IndexPages: %v", err)
				}
			}
		})
		wg.Go(func() {
			for range 50 {
				if _, err := index.Search(t.Context(), "syncterm", nil, 0, 10); err != nil {
					t.Errorf("Search: %v", err)
				}
			}
		})
		return pages, nil
	})
	if err != nil {
		t.Errorf("SyncPages: %v", err)
	}
	wg.Wait()
	var all []string
	for _, p := range pages {
		all = append(all, p.PageID)
	}
	wantHits(t, index, "fresh", all...)
	wantHits(t, index, "stale")
}

func TestSQLiteIndex_SyncPages_CanceledContext_KeepsTheIndexUsable(t *testing.T) {
	index := newTestIndex(t)
	mustSync(t, index, syncPage("a", "alpha"))
	ctx, cancel := context.WithCancel(t.Context())
	_, err := index.SyncPages(ctx, func(context.Context) ([]IndexPageInput, error) {
		cancel()
		return []IndexPageInput{syncPage("a", "beta")}, nil
	})
	if err != context.Canceled {
		t.Fatalf("SyncPages = %v, want context.Canceled", err)
	}
	wantHits(t, index, "alpha", "a")
	mustSync(t, index, syncPage("a", "beta"))
	wantHits(t, index, "beta", "a")
}

// Rows that went missing in one of the tables make the fingerprints
// worthless: the page would be searched for in a table it isn't in.
func TestSQLiteIndex_SyncPages_IncompleteTables_ReportCorruption(t *testing.T) {
	for _, damage := range []string{
		`DELETE FROM page_text WHERE pageID = 'a'`,
		`DELETE FROM pages_trigram WHERE rowid = 1`,
		`INSERT INTO pages(pages) VALUES('delete-all')`,
	} {
		t.Run(damage, func(t *testing.T) {
			index := newTestIndex(t)
			pages := []IndexPageInput{syncPage("a", "alpha"), syncPage("b", "bravo")}
			mustSync(t, index, pages...)
			if err := index.withDB(func(db *sql.DB) error { _, err := db.Exec(damage); return err }); err != nil {
				t.Fatalf("damage: %v", err)
			}
			_, err := index.SyncPages(t.Context(), func(context.Context) ([]IndexPageInput, error) { return pages, nil })
			if !IsDamaged(err) {
				t.Fatalf("SyncPages = %v, want a damage error", err)
			}
		})
	}
}

// Damage that only a search notices must not survive the next start: the
// failed search marks the file, and opening it again rebuilds it empty.
func TestSQLiteIndex_Search_CorruptionError_RebuildsOnNextOpen(t *testing.T) {
	searches := map[string]func(*SQLiteIndex) error{
		"Search": func(s *SQLiteIndex) error { _, err := s.Search(t.Context(), "alpha", nil, 0, 10); return err },
		"SearchPageIDs": func(s *SQLiteIndex) error {
			_, err := s.SearchPageIDs(t.Context(), "alpha", nil)
			return err
		},
	}
	for name, search := range searches {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			index, err := NewSQLiteIndex(dir)
			if err != nil {
				t.Fatalf("NewSQLiteIndex: %v", err)
			}
			mustSync(t, index, syncPage("a", "alpha"), syncPage("b", "alpha"))
			if err := index.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			execRawSearchDB(t, dir, `DELETE FROM pages_data WHERE id > 10`)

			if index, err = NewSQLiteIndex(dir); err != nil {
				t.Fatalf("reopen: %v", err)
			}
			if err := search(index); !IsDamaged(err) {
				t.Fatalf("%s on the damaged index = %v, want a damage error", name, err)
			}
			if err := index.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			if index, err = NewSQLiteIndex(dir); err != nil {
				t.Fatalf("second reopen: %v", err)
			}
			defer func() { _ = index.Close() }()
			if got := mustSync(t, index, syncPage("a", "alpha"), syncPage("b", "alpha")); got.Indexed != 2 {
				t.Errorf("SyncPages after the rebuild = %+v, want both pages indexed", got)
			}
			wantHits(t, index, "alpha", "a", "b")
		})
	}
}

// SyncPages trusts stored rows until searchSchemaVersion changes, so a change
// to the text the index derives from a page (also one in goldmark or the
// excerpt package) has to bump it. When this test fails: bump
// searchSchemaVersion and update both the version and the expected text here.
func TestSQLiteIndex_StoredText_ChangesOnlyWithTheSchemaVersion(t *testing.T) {
	const raw = "---\ntitle: x\n---\n# Über *uns*\n\nText with **bold**, `code <b>`, [a link](https://example.com) & an ![image](a.png).\n\n" +
		"## Second\n\n- [x] item\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nfunc main() {}\n```\n\n[[Other Page]] e-mail, C++ 🚀.\n"
	index := newTestIndex(t)
	mustSync(t, index, syncPage("a", raw))
	var headings, content string
	if err := index.withDBRead(func(db *sql.DB) error {
		return db.QueryRow(`SELECT headings, content FROM page_text`).Scan(&headings, &content)
	}); err != nil {
		t.Fatalf("read stored text: %v", err)
	}
	if got := normalizeText(content); got != wantIndexedContent {
		t.Errorf("version %d indexes %q, want %q", searchSchemaVersion, got, wantIndexedContent)
	}
	if searchSchemaVersion != wantStoredVersion || headings != wantStoredHeadings || content != wantStoredContent {
		t.Errorf("version %d stores\nheadings %q\ncontent  %q\nwant version %d with\nheadings %q\ncontent  %q",
			searchSchemaVersion, headings, content, wantStoredVersion, wantStoredHeadings, wantStoredContent)
	}
}

const (
	wantStoredVersion  = 5
	wantStoredHeadings = "Über uns Second"
	wantStoredContent  = "Über uns Text with bold, code &lt;b&gt;, a link &amp; an image. Second [x] item | a | b | |---|---| | 1 | 2 | func main() {} Other Page e-mail, C++ 🚀."
	wantIndexedContent = "Über uns Text with bold, code &lt;b&gt;, a link &amp; an image Second [x] item | a | b | |---|---| | 1 | 2 | func main() {} Other Page email, C++ 🚀"
)

func TestPageFingerprint_EveryFieldCounts(t *testing.T) {
	base := syncPage("a", "alpha")
	seen := map[string]string{string(pageFingerprint(base)): "base"}
	for name, edit := range map[string]func(*IndexPageInput){
		"path":               func(p *IndexPageInput) { p.Path += "x" },
		"file path":          func(p *IndexPageInput) { p.FilePath += "x" },
		"title":              func(p *IndexPageInput) { p.Title += "x" },
		"kind":               func(p *IndexPageInput) { p.Kind = tree.NodeKindSection },
		"raw":                func(p *IndexPageInput) { p.Raw += "x" },
		"text moved between": func(p *IndexPageInput) { p.Path, p.FilePath = p.Path+"d", strings.TrimPrefix(p.FilePath, "d") },
	} {
		p := base
		edit(&p)
		fp := string(pageFingerprint(p))
		if other, dup := seen[fp]; dup {
			t.Errorf("%s: same fingerprint as %s", name, other)
		}
		seen[fp] = name
	}
}

package search

import (
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/perber/wiki/internal/core/tree"
)

// propertyQuerySeed fixes the generated queries of
// TestSQLiteIndex_Search_GeneratedQueries_NeverFail.
const propertyQuerySeed = 1893

// TestSQLiteIndex_Search_GeneratedQueries_NeverFail runs a fixed stream of
// generated queries (see searchQueryGenerator) through the full Search and
// SearchPageIDs: rank tiers, substring matches and rendering included.
// Every query must parse to the same searchQuery every time and succeed.
func TestSQLiteIndex_Search_GeneratedQueries_NeverFail(t *testing.T) {
	index := newTestIndex(t)
	// Indexed in one batch: with a page per IndexPage call the 10,000
	// searches below take twice as long.
	pages := []IndexPageInput{
		{PageID: "a1", Title: "Foo Bar", Raw: "foo bar baz alpha über straße"},
		{PageID: "a2", Title: "Markdown-Syntax", Raw: "# Tabellen\n\nit's report-final.v2 near and NOT"},
		{PageID: "a3", Title: "😀 Emoji", Raw: "http example com 10 30 c Users foo"},
	}
	for i := range pages {
		pages[i].Path, pages[i].FilePath, pages[i].Kind = "notes/"+pages[i].PageID, "notes/"+pages[i].PageID+".md", tree.NodeKindPage
	}
	if failures, err := index.IndexPages(pages); err != nil || len(failures) > 0 {
		t.Fatalf("IndexPages: %v, failures %v", err, failures)
	}

	for _, q := range newSearchQueryGenerator(propertyQuerySeed).queries(5000) {
		checkGeneratedQuery(t, index, q)
	}
}

// checkGeneratedQuery checks one query of
// TestSQLiteIndex_Search_GeneratedQueries_NeverFail: deterministic parse,
// non-negative term count, and Search and SearchPageIDs succeed.
func checkGeneratedQuery(t *testing.T, index *SQLiteIndex, q string) {
	t.Helper()
	parsed := parseSearchQuery(q)
	if again := parseSearchQuery(q); !reflect.DeepEqual(parsed, again) {
		t.Errorf("parseSearchQuery(%q) is not deterministic: %+v, then %+v", q, parsed, again)
	}
	if parsed.termCount < 0 {
		t.Errorf("parseSearchQuery(%q).termCount = %d, want >= 0", q, parsed.termCount)
	}
	_, searchErr := index.Search(t.Context(), q, nil, 0, 10)
	_, idsErr := index.SearchPageIDs(t.Context(), q, nil)
	if searchErr != nil || idsErr != nil {
		t.Errorf("query %q (MATCH %q) failed: Search error %v, SearchPageIDs error %v", q, parsed.fts, searchErr, idsErr)
	}
}

// FuzzParseSearchQuery checks that parseSearchQuery never panics, is
// deterministic and builds a MATCH argument without a NUL byte that FTS5
// accepts. It also checks fts5Accepts against FTS5 on the raw input, so the
// replayed parser stays exact. Queries past the use case's rune cap are
// skipped. Seeds are the field alphabet and every string literal of the
// package's tests, plus a phrase with a NUL byte.
func FuzzParseSearchQuery(f *testing.F) {
	seeds := slices.Concat(searchQueryFieldKinds, searchQueryExtraFields, searchTestStringLiterals(f, "."))
	for _, q := range seeds {
		f.Add(q)
	}
	f.Add("\"a\x00b\"")
	db := openFTS5Schema(f)
	f.Fuzz(func(t *testing.T, q string) {
		if utf8.RuneCountInString(q) > maxGeneratedQueryRunes {
			return
		}
		parsed := parseSearchQuery(q)
		if again := parseSearchQuery(q); !reflect.DeepEqual(parsed, again) {
			t.Fatalf("parseSearchQuery(%q) is not deterministic: %+v, then %+v", q, parsed, again)
		}
		if parsed.termCount < 0 {
			t.Fatalf("parseSearchQuery(%q).termCount = %d, want >= 0", q, parsed.termCount)
		}
		if strings.ContainsRune(parsed.fts, 0) {
			t.Fatalf("parseSearchQuery(%q).fts = %q holds a NUL byte", q, parsed.fts)
		}
		if parsed.fts != "" {
			if err := matchFTS5(t, db, parsed.fts); err != nil {
				t.Fatalf("query %q: FTS5 rejects MATCH %q: %v", q, parsed.fts, err)
			}
		}
		if !strings.ContainsRune(q, 0) {
			if err := matchFTS5(t, db, q); fts5Accepts(q) != (err == nil) {
				t.Fatalf("fts5Accepts(%q) = %v, FTS5 error %v", q, fts5Accepts(q), err)
			}
		}
	})
}

// matchFTS5 runs s as the MATCH argument against db's pages table.
func matchFTS5(t *testing.T, db *sql.DB, s string) error {
	t.Helper()
	var n int
	return db.QueryRowContext(t.Context(), "SELECT count(*) FROM pages WHERE pages MATCH ?", s).Scan(&n)
}

// openFTS5Schema creates the search schema in an in-memory database, so a
// MATCH argument is checked against the real tables and tokenizers.
func openFTS5Schema(tb testing.TB) *sql.DB {
	tb.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		tb.Fatalf("open in-memory database: %v", err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	// Every pooled connection would get its own empty :memory: database.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(searchSchema); err != nil {
		tb.Fatalf("create search schema: %v", err)
	}
	return db
}

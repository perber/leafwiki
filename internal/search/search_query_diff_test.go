package search

// Differential dump of the query parser and Search.
//
// TestSQLiteIndex_Search_DifferentialDump_WritesEnvFile writes, for a
// fixed set of queries, what parseSearchQuery and SQLiteIndex make of each
// one, one JSON line per query in query order. Running it on two versions and diffing the output shows
// every query whose parse, error or results changed. It only uses what
// main has (parseSearchQuery, the searchQuery fields, QueryTermCount and the
// SQLiteIndex methods) plus the generator in search_query_generator_test.go,
// so those two files can be copied into an older checkout.
//
// It is skipped unless LEAFWIKI_SEARCH_DIFF_OUT names the output file. To
// compare a branch with origin/main:
//
//	# on the branch
//	LEAFWIKI_SEARCH_DIFF_OUT=/tmp/branch.jsonl \
//	  go test -run TestSQLiteIndex_Search_DifferentialDump_WritesEnvFile -timeout 60m ./internal/search/
//
//	# in a worktree of origin/main
//	cp <branch>/internal/search/search_query_diff_test.go \
//	   <branch>/internal/search/search_query_generator_test.go internal/search/
//	LEAFWIKI_SEARCH_DIFF_OUT=/tmp/main.jsonl \
//	LEAFWIKI_SEARCH_DIFF_SRC=<branch>/internal/search \
//	  go test -run TestSQLiteIndex_Search_DifferentialDump_WritesEnvFile -timeout 60m ./internal/search/
//
//	diff /tmp/main.jsonl /tmp/branch.jsonl
//
// Copy <branch>/internal/search/search_quality_test.go as well only if the
// quality corpus (newQualityIndex) differs between the two checkouts.
//
// LEAFWIKI_SEARCH_DIFF_SRC is the directory whose _test.go string literals
// join the queries (default: this package), so both sides run the same
// query set even when their test files differ.

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/tree"
)

// diffQuerySeed fixes the random queries of the differential dump.
const diffQuerySeed = 20261129

// diffTermCap is maxQueryTerms of internal/wiki/search: a query over it is
// rejected before it reaches the index.
const diffTermCap = 12

// diffLine is one query's line in the dump.
type diffLine struct {
	Query       string     `json:"query"`
	Parsed      diffParsed `json:"parsed"`
	OverTermCap bool       `json:"overTermCap"`
	Search      diffSearch `json:"search"`
	PageIDs     diffIDs    `json:"pageIDs"`
	Filtered    diffSearch `json:"filtered"`
}

// diffParsed mirrors every field of searchQuery, so the dump compares the
// whole struct.
type diffParsed struct {
	Raw            string   `json:"raw"`
	FTS            string   `json:"fts"`
	LiteralOnly    bool     `json:"literalOnly"`
	SubstringTerms []string `json:"substringTerms"`
	ShortTerms     []string `json:"shortTerms"`
	LiteralWords   []string `json:"literalWords"`
	TermCount      int      `json:"termCount"`
}

// diffSearch is the first page of a Search: its error, or the count and
// the hits in order.
type diffSearch struct {
	Error string     `json:"error,omitempty"`
	Count int        `json:"count"`
	Items []diffItem `json:"items"`
}

// diffItem is what a user sees of one hit.
type diffItem struct {
	PageID  string `json:"pageID"`
	Title   string `json:"title"`
	Excerpt string `json:"excerpt"`
}

// diffIDs is the SearchPageIDs set, sorted, or its error.
type diffIDs struct {
	Error string   `json:"error,omitempty"`
	IDs   []string `json:"ids"`
}

func TestSQLiteIndex_Search_DifferentialDump_WritesEnvFile(t *testing.T) {
	out := os.Getenv("LEAFWIKI_SEARCH_DIFF_OUT")
	if out == "" {
		t.Skip("set LEAFWIKI_SEARCH_DIFF_OUT to write the differential dump")
	}
	if n := reflect.TypeFor[searchQuery]().NumField(); n != reflect.TypeFor[diffParsed]().NumField() {
		t.Fatalf("searchQuery has %d fields, diffParsed mirrors %d: add the new ones", n, reflect.TypeFor[diffParsed]().NumField())
	}
	src := os.Getenv("LEAFWIKI_SEARCH_DIFF_SRC")
	if src == "" {
		src = "."
	}

	index := newDiffCorpus(t)
	filter := everyOtherPageID(t, index)
	queries := diffQueries(t, src)

	file, err := os.Create(out)
	if err != nil {
		t.Fatalf("create %s: %v", out, err)
	}
	w := bufio.NewWriter(file)
	start := time.Now()
	for _, q := range queries {
		line := dumpQuery(t, index, q, filter)
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(line); err != nil {
			t.Fatalf("encode %q: %v", q, err)
		}
		if _, err := w.Write(buf.Bytes()); err != nil {
			t.Fatalf("write %s: %v", out, err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("write %s: %v", out, err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close %s: %v", out, err)
	}
	t.Logf("wrote %d queries to %s in %s", len(queries), out, time.Since(start).Round(time.Second))
}

// dumpQuery runs q through the parser and the three search calls.
func dumpQuery(t *testing.T, index *SQLiteIndex, q string, filter []string) diffLine {
	t.Helper()
	p := parseSearchQuery(q)
	line := diffLine{
		Query: q,
		Parsed: diffParsed{
			Raw: p.raw, FTS: p.fts, LiteralOnly: p.literalOnly, SubstringTerms: p.substringTerms,
			ShortTerms: p.shortTerms, LiteralWords: p.literalWords, TermCount: p.termCount,
		},
		OverTermCap: QueryTermCount(q) > diffTermCap,
		Search:      dumpSearch(index.Search(t.Context(), q, nil, 0, 50)),
		Filtered:    dumpSearch(index.Search(t.Context(), q, filter, 0, 50)),
	}
	ids, err := index.SearchPageIDs(t.Context(), q, nil)
	if err != nil {
		line.PageIDs.Error = err.Error()
	} else {
		line.PageIDs.IDs = slices.Sorted(slices.Values(ids))
	}
	return line
}

// dumpSearch keeps what diffSearch compares of a Search result.
func dumpSearch(result *SearchResult, err error) diffSearch {
	if err != nil {
		return diffSearch{Error: err.Error()}
	}
	s := diffSearch{Count: result.Count, Items: []diffItem{}}
	for _, item := range result.Items {
		s.Items = append(s.Items, diffItem{PageID: item.PageID, Title: item.Title, Excerpt: item.Excerpt})
	}
	return s
}

// diffQueries returns the dump's queries, distinct and sorted: every
// sequence of one to three searchQueryFieldKinds, 20,000 generated queries
// and the string literals of the _test.go files in src.
func diffQueries(t *testing.T, src string) []string {
	t.Helper()
	var queries []string
	kinds := searchQueryFieldKinds
	for _, a := range kinds {
		queries = append(queries, a)
		for _, b := range kinds {
			queries = append(queries, a+" "+b)
			for _, c := range kinds {
				queries = append(queries, a+" "+b+" "+c)
			}
		}
	}
	queries = append(queries, newSearchQueryGenerator(diffQuerySeed).queries(20000)...)
	queries = append(queries, searchTestStringLiterals(t, src)...)
	slices.Sort(queries)
	return slices.Compact(queries)
}

// newDiffCorpus indexes the search-quality corpus plus pages that put each
// tier and match kind within reach of the field alphabet: a title equal to
// a query or starting with one, a word only in the headings or only in the
// text, a word only inside a longer token, token punctuation, umlauts, the
// keywords as words, a page with the ID "x" and more matches than one page
// of results.
func newDiffCorpus(t *testing.T) *SQLiteIndex {
	t.Helper()
	index := newQualityIndex(t)
	pages := []IndexPageInput{
		{PageID: "syn-title", Title: "foo bar", Raw: "unrelated text"},
		{PageID: "syn-prefix", Title: "Foobar Guide", Raw: "a guide"},
		{PageID: "syn-headings", Title: "Headings", Raw: "# foo\n\n## über straße\n\nnothing here"},
		{PageID: "syn-content", Title: "Plain", Raw: "foo bar baz alpha"},
		{PageID: "syn-substring", Title: "Glossary", Raw: "seeMarkdown-Syntaxfile and superfoobarbaz"},
		{PageID: "syn-apostrophe", Title: "Apostrophe", Raw: "it's fine"},
		{PageID: "syn-version", Title: "Report", Raw: "see report-final.v2 now"},
		{PageID: "syn-umlaut", Title: "Über die Straße", Raw: "straße über weg"},
		{PageID: "syn-url", Title: "Links", Raw: "see http example com and c Users foo"},
		{PageID: "syn-time", Title: "Meeting", Raw: "meeting at 10 30"},
		{PageID: "syn-keywords", Title: "Keywords", Raw: "salt AND pepper and near the NEAR call OR NOT a b"},
		{PageID: "syn-emoji", Title: "😀 Party", Raw: "😀 emoji text"},
		{PageID: "x", Title: "Page X", Raw: "id x"},
	}
	for i := range 60 {
		pages = append(pages, IndexPageInput{
			PageID: fmt.Sprintf("syn-filler-%02d", i), Title: fmt.Sprintf("Filler %02d", i),
			Raw: fmt.Sprintf("paging filler foo bar number %d", i),
		})
	}
	for i := range pages {
		pages[i].Path = "synthetic/" + strings.ToLower(pages[i].PageID)
		pages[i].FilePath = pages[i].Path + ".md"
		pages[i].Kind = tree.NodeKindPage
	}
	if failures, err := index.IndexPages(pages); err != nil || len(failures) > 0 {
		t.Fatalf("IndexPages: %v, failures %v", err, failures)
	}
	return index
}

// everyOtherPageID returns every other indexed page ID, sorted, as the
// page filter of the filtered Search.
func everyOtherPageID(t *testing.T, index *SQLiteIndex) []string {
	t.Helper()
	var ids []string
	if err := index.withDBRead(func(db *sql.DB) error {
		rows, err := db.QueryContext(t.Context(), `SELECT pageID FROM pages ORDER BY pageID`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for i := 0; rows.Next(); i++ {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if i%2 == 0 {
				ids = append(ids, id)
			}
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("list page IDs: %v", err)
	}
	return ids
}

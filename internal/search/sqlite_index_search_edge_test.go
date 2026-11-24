package search

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/perber/wiki/internal/core/tree"
)

// Edge cases of the trigram index (ADR-0025) and the rank tiers (ADR-0026)
// that the feature tests don't cover: every tier of a two-word query, the
// exact-title tier's normalisation, paging invariants with page filters,
// SearchPageIDs against Search, write paths that fail halfway, the Go-side
// highlight of substring matches, and the cost of a substring query on a
// larger wiki.

func TestSQLiteIndex_Search_RanksEveryTierOfATwoWordQuery(t *testing.T) {
	// One page per tier of "backup plan", in the expected order; the
	// last-word-prefix tiers (3 and 9) only exist for two words or more.
	pages := []substringTestPage{
		{id: "exactTitle", title: "Backup Plan", body: "Short."},
		{id: "titleWhole", title: "Plan for the Backup of servers", body: "x"},
		{id: "titleLastPrefix", title: "Backup Planung", body: "x"},
		{id: "titlePrefix", title: "Backups Planung", body: "x"},
		{id: "titleSubstring", title: "Datenbank-Backup Serverplan", body: "x"},
		{id: "headingWhole", title: "Betrieb", body: "## Backup Plan\n\nNightly."},
		{id: "headingPrefix", title: "Betrieb 2", body: "## Backups Planung\n\nNightly."},
		{id: "textWhole", title: "Notes", body: "backup backup plan plan plan."},
		{id: "textLastPrefix", title: "Notes 2", body: "backup planning planning."},
		{id: "textPrefix", title: "Notes 3", body: "backups planning."},
		{id: "textSubstring", title: "Cron", body: "db-backup and serverplan."},
	}
	index := newSubstringIndex(t, pages...)
	var want []string
	for _, p := range pages {
		want = append(want, p.id)
	}
	if got := searchIDs(t, index, "backup plan", nil); !slices.Equal(got, want) {
		t.Errorf("Search(backup plan) =\n  %q\nwant\n  %q", got, want)
	}
}

// tierOf returns the tier number (searchTierExpr) of every page that the
// token query of q matches, by pageID.
func tierOf(t *testing.T, index *SQLiteIndex, q string) map[string]int {
	t.Helper()
	parsed := parseSearchQuery(strings.TrimSpace(q))
	tierExpr, tierArgs, _ := searchTierExpr(parsed)
	tiers := map[string]int{}
	if err := index.withDBRead(func(db *sql.DB) error {
		args := append(append([]interface{}{}, tierArgs...), parsed.fts)
		rows, err := db.Query(fmt.Sprintf(`SELECT pageID, %s FROM pages WHERE pages MATCH ?`, tierExpr), args...)
		if err != nil {
			return err
		}
		defer closeRows(rows)
		for rows.Next() {
			var id string
			var tier int
			if err := rows.Scan(&id, &tier); err != nil {
				return err
			}
			tiers[id] = tier
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("tiers of %q: %v", q, err)
	}
	return tiers
}

func TestSQLiteIndex_Search_ExactTitleTier_IgnoresASCIICaseAndQuerySpacing(t *testing.T) {
	tests := []struct {
		name, title, query string
		exact              bool
	}{
		{name: "same text", title: "Backup Plan", query: "Backup Plan", exact: true},
		{name: "ASCII case", title: "Backup Plan", query: "bACKUP pLAN", exact: true},
		{name: "extra spaces in the query", title: "Backup Plan", query: "  backup \t  plan ", exact: true},
		{name: "punctuation that is part of a word", title: "C++ Guide", query: "c++ guide", exact: true},
		{name: "a hyphenated title", title: "Backup-Plan", query: "backup-plan", exact: true},
		{name: "CJK", title: "日本語ページ", query: "日本語ページ", exact: true},
		{name: "non-ASCII equal", title: "Über uns", query: "Über uns", exact: true},
		// Documented: only ASCII case is ignored (COLLATE NOCASE).
		{name: "non-ASCII case differs", title: "Über uns", query: "über uns", exact: false},
		// Documented: only the query's spaces are normalised, not the title's.
		{name: "extra spaces in the title", title: "Backup  Plan", query: "backup plan", exact: false},
		// The raw query is compared, so a dropped separator breaks equality.
		{name: "a comma the tokenizer drops", title: "Backup Plan", query: "backup, plan", exact: false},
		{name: "fewer words", title: "Backup Plan", query: "backup", exact: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newSubstringIndex(t, substringTestPage{id: "p", title: tc.title, body: "x"})
			tier, ok := tierOf(t, index, tc.query)["p"]
			if !ok {
				t.Fatalf("Search(%q) does not match title %q", tc.query, tc.title)
			}
			if got := tier == 0; got != tc.exact {
				t.Errorf("title %q, query %q: tier %d, want exact-title tier %v", tc.title, tc.query, tier, tc.exact)
			}
		})
	}
}

// newMixedTierCorpus indexes pages that spread one query ("syntax") over
// title, heading, text, prefix and substring tiers, with ties inside them.
func newMixedTierCorpus(t *testing.T) (*SQLiteIndex, []string) {
	t.Helper()
	var pages []substringTestPage
	for i := 0; i < 4; i++ {
		pages = append(pages,
			substringTestPage{id: fmt.Sprintf("title%d", i), title: "Syntax", body: "x"},
			substringTestPage{id: fmt.Sprintf("titleSub%d", i), title: "Markdwon-Syntax", body: "x"},
			substringTestPage{id: fmt.Sprintf("heading%d", i), title: "H", body: "## Syntax\n\ny"},
			substringTestPage{id: fmt.Sprintf("text%d", i), title: "T", body: "the syntax here"},
			substringTestPage{id: fmt.Sprintf("prefix%d", i), title: "P", body: "syntaxes here"},
			substringTestPage{id: fmt.Sprintf("sub%d", i), title: "S", body: "a wikisyntax here"},
			substringTestPage{id: fmt.Sprintf("none%d", i), title: "N", body: "nothing"},
		)
	}
	index := newSubstringIndex(t, pages...)
	var ids []string
	for _, p := range pages {
		ids = append(ids, p.id)
	}
	return index, ids
}

func TestSQLiteIndex_Search_PagingOverTierAndSubstringBoundariesWithFilters(t *testing.T) {
	index, ids := newMixedTierCorpus(t)
	filters := map[string][]string{
		"nil":      nil,
		"all":      ids,
		"subset":   {"title1", "titleSub2", "heading0", "text3", "prefix1", "sub0", "sub3", "none2", "missing"},
		"onlySub":  {"sub1", "sub2"},
		"onlyNone": {"none0"},
	}
	for _, q := range []string{"syntax", "synt", "ntax", "SYNTAX", "the syntax", "syn"} {
		for fname, filter := range filters {
			name := q + "/" + fname
			all, err := index.Search(t.Context(), q, filter, 0, -1)
			if err != nil {
				t.Fatalf("%s: Search all: %v", name, err)
			}
			want := resultPageIDs(all)
			if all.Count != len(want) {
				t.Errorf("%s: count %d, %d items", name, all.Count, len(want))
			}
			seen := map[string]bool{}
			for _, id := range want {
				if seen[id] {
					t.Errorf("%s: %s listed twice", name, id)
				}
				seen[id] = true
				if filter != nil && !slices.Contains(filter, id) {
					t.Errorf("%s: %s is outside the page filter", name, id)
				}
			}
			for _, limit := range []int{1, 2, 3, 5, 7} {
				var got []string
				for offset := 0; offset < len(want)+limit; offset += limit {
					page, err := index.Search(t.Context(), q, filter, offset, limit)
					if err != nil {
						t.Fatalf("%s: Search(%d, %d): %v", name, offset, limit, err)
					}
					if page.Count != all.Count {
						t.Errorf("%s: count %d at offset %d, want %d", name, page.Count, offset, all.Count)
					}
					got = append(got, resultPageIDs(page)...)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s: pages of %d =\n  %q\nwant\n  %q", name, limit, got, want)
				}
			}
		}
	}
}

// SearchPageIDs feeds the tag facets, so it must return the same set of pages
// as Search. Its order is not Search's: it orders the token matches by bm25
// alone, without the tiers, and lists every substring-only match after them,
// including the ones Search ranks in the title substring tier.
func TestSQLiteIndex_SearchPageIDs_SameSetAsSearch(t *testing.T) {
	index, _ := newMixedTierCorpus(t)
	filters := map[string][]string{
		"nil":    nil,
		"subset": {"title1", "titleSub2", "heading0", "text3", "sub0", "none2", "missing"},
		"empty":  {},
	}
	for _, q := range []string{"syntax", "synt", "ntax", "the syntax", "syn", "title:syntax", "syntax OR nothing", ",", "nomatch"} {
		for fname, filter := range filters {
			name := q + "/" + fname
			result, err := index.Search(t.Context(), q, filter, 0, -1)
			if err != nil {
				t.Fatalf("%s: Search: %v", name, err)
			}
			pageIDs, err := index.SearchPageIDs(t.Context(), q, filter)
			if err != nil {
				t.Fatalf("%s: SearchPageIDs: %v", name, err)
			}
			got := slices.Sorted(slices.Values(pageIDs))
			want := slices.Sorted(slices.Values(resultPageIDs(result)))
			if !slices.Equal(got, want) {
				t.Errorf("%s: SearchPageIDs = %q, Search = %q", name, got, want)
			}
			if len(pageIDs) != result.Count {
				t.Errorf("%s: SearchPageIDs has %d IDs, Search counts %d", name, len(pageIDs), result.Count)
			}
		}
	}

	// The documented order difference, pinned so a change to it is a
	// deliberate one: titleSub0 holds "syntax" only inside "Markdwon-Syntax"
	// (title substring tier), text0 holds the token "syntax" in its text.
	filter := []string{"titleSub0", "text0"}
	search := searchIDs(t, index, "syntax", filter)
	pageIDs, err := index.SearchPageIDs(t.Context(), "syntax", filter)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Search(syntax) = %q, SearchPageIDs(syntax) = %q", search, pageIDs)
	if !slices.Equal(search, []string{"titleSub0", "text0"}) {
		t.Errorf("Search(syntax) = %q, want the title substring first", search)
	}
	if !slices.Equal(pageIDs, []string{"text0", "titleSub0"}) {
		t.Errorf("SearchPageIDs(syntax) = %q, want token matches before substring-only ones", pageIDs)
	}
}

// A write that fails after its first statement must leave both tables as
// they were. Dropping a pages_trigram shadow table makes every write to
// pages_trigram fail after the pages statements of the same transaction ran.
func TestSQLiteIndex_WritePathFailingHalfwayRollsBackBothTables(t *testing.T) {
	tests := []struct {
		name  string
		write func(index *SQLiteIndex) error
	}{
		{name: "IndexPages of new pages", write: func(index *SQLiteIndex) error {
			_, err := index.IndexPages([]IndexPageInput{
				{Path: "docs/x", FilePath: "docs/x.md", PageID: "x", Title: "X", Kind: tree.NodeKindPage, Raw: "new"},
				{Path: "docs/y", FilePath: "docs/y.md", PageID: "y", Title: "Y", Kind: tree.NodeKindPage, Raw: "new"},
			})
			return err
		}},
		{name: "IndexPages replacing a page", write: func(index *SQLiteIndex) error {
			_, err := index.IndexPages([]IndexPageInput{
				{Path: "docs/b", FilePath: "docs/b.md", PageID: "b", Title: "Renamed", Kind: tree.NodeKindPage, Raw: "new"},
			})
			return err
		}},
		{name: "RemovePages", write: func(index *SQLiteIndex) error { return index.RemovePages([]string{"a", "b"}) }},
		{name: "RemovePageByFilePath", write: func(index *SQLiteIndex) error {
			_, err := index.RemovePageByFilePath("docs/a.md")
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newSubstringIndex(t,
				substringTestPage{id: "a", title: "Markdwon-Syntax A", body: "x"},
				substringTestPage{id: "b", title: "Markdwon-Syntax B", body: "x"},
			)
			if err := index.withDB(func(db *sql.DB) error {
				_, err := db.Exec(`DROP TABLE pages_trigram_docsize`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := tc.write(index); err == nil {
				t.Fatalf("%s succeeded with a broken pages_trigram, want an error", tc.name)
			}
			var ids []string
			if err := index.withDB(func(db *sql.DB) error {
				rows, err := db.Query(`SELECT pageID || ':' || title FROM pages ORDER BY pageID`)
				if err != nil {
					return err
				}
				defer closeRows(rows)
				for rows.Next() {
					var id string
					if err := rows.Scan(&id); err != nil {
						return err
					}
					ids = append(ids, id)
				}
				return rows.Err()
			}); err != nil {
				t.Fatal(err)
			}
			if want := []string{"a:Markdwon-Syntax A", "b:Markdwon-Syntax B"}; !slices.Equal(ids, want) {
				t.Errorf("pages after a failed %s = %q, want %q", tc.name, ids, want)
			}
		})
	}
}

func TestHighlightSubstrings_EdgeCases_MarkEveryFoldedOccurrenceOnce(t *testing.T) {
	tests := []struct {
		name, title string
		terms       []string
		want        string
	}{
		{name: "overlapping terms merge", title: "Syntax", terms: []string{"synt", "ntax"}, want: "<b>Syntax</b>"},
		{name: "adjacent terms", title: "Syntax", terms: []string{"syn", "tax"}, want: "<b>Syntax</b>"},
		{name: "every occurrence", title: "abc-abc abc", terms: []string{"abc"}, want: "<b>abc</b>-<b>abc</b> <b>abc</b>"},
		{name: "a term longer than the title", title: "ab", terms: []string{"abc"}, want: "ab"},
		{name: "HTML in the title", title: `<script>alert("x")</script>`, terms: []string{"alert"}, want: "&lt;script&gt;<b>alert</b>(&#34;x&#34;)&lt;/script&gt;"},
		{name: "a term that is an entity name", title: "Tom & Jerry", terms: []string{"amp"}, want: "Tom &amp; Jerry"},
		{name: "multi-byte case and diacritics", title: "STRAßENBELEUCHTUNG", terms: []string{"straßen"}, want: "<b>STRAßEN</b>BELEUCHTUNG"},
		{name: "diacritics in the term", title: "Storungen", terms: []string{"Störung"}, want: "<b>Storung</b>en"},
		{name: "CJK", title: "日本語ページ", terms: []string{"本語ペ"}, want: "日<b>本語ペ</b>ージ"},
		{name: "emoji", title: "Release 🚀🚀🚀 notes", terms: []string{"🚀🚀"}, want: "Release <b>🚀🚀🚀</b> notes"},
		// The trigram tokenizer compares Hangul syllables whole; folding a
		// syllable to its leading jamo would mark 하구어 for 한국어.
		{name: "Hangul syllables are not folded to their first jamo", title: "하구어 한국어", terms: []string{"한국어"}, want: "하구어 <b>한국어</b>"},
		// Likewise kana with a voicing mark and Cyrillic й, which
		// remove_diacritics leaves alone: SQLite does not match カイト for
		// ガイド or мои for мой.
		{name: "kana voicing marks are not folded", title: "カイト ガイド", terms: []string{"ガイド"}, want: "カイト <b>ガイド</b>"},
		{name: "Cyrillic short i is not folded", title: "мои мой", terms: []string{"мой"}, want: "мои <b>мой</b>"},
		{name: "no terms", title: "<b>", terms: nil, want: "&lt;b&gt;"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := highlightSubstrings(tc.title, tc.terms); got != tc.want {
				t.Errorf("highlightSubstrings(%q, %q) = %q, want %q", tc.title, tc.terms, got, tc.want)
			}
		})
	}
}

func TestHighlightSubstrings_InvalidUTF8DoesNotPanicOrLoseTheHit(t *testing.T) {
	for _, title := range []string{"ab\xffsyntax", "\xff\xfe", "syntax\xc3", "\xe6\x97syntax"} {
		got := highlightSubstrings(title, []string{"syntax"})
		if strings.Contains(title, "syntax") && !strings.Contains(got, "<b>syntax</b>") {
			t.Errorf("highlightSubstrings(%q) = %q, want the hit marked", title, got)
		}
		got = substringExcerpt(title, []string{"syntax"})
		if strings.Contains(title, "syntax") && !strings.Contains(got, "<b>syntax</b>") {
			t.Errorf("substringExcerpt(%q) = %q, want the hit marked", title, got)
		}
	}
}

func TestSubstringExcerpt_Window_ShowsWordsAroundTheFirstHit(t *testing.T) {
	words := func(from, to int) string {
		var w []string
		for i := from; i <= to; i++ {
			w = append(w, fmt.Sprintf("w%02d", i))
		}
		return strings.Join(w, " ")
	}
	tests := []struct {
		name, content string
		terms         []string
		want          string
	}{
		{name: "hit in the first word", content: "zzhitzz " + words(1, 30), terms: []string{"hit"},
			want: "zz<b>hit</b>zz " + words(1, 15) + "..."},
		{name: "hit in the last word", content: words(1, 30) + " zzhitzz", terms: []string{"hit"},
			want: "..." + words(16, 30) + " zz<b>hit</b>zz"},
		{name: "short text is shown whole", content: "a b zzhitzz c", terms: []string{"hit"}, want: "a b zz<b>hit</b>zz c"},
		{name: "exactly sixteen words", content: words(1, 15) + " zzhitzz", terms: []string{"hit"}, want: words(1, 15) + " zz<b>hit</b>zz"},
		{name: "no hit in the content shows its start", content: words(1, 30), terms: []string{"hit"}, want: words(1, 16) + "..."},
		{name: "every hit in the window is marked", content: "hit1 " + words(1, 3) + " hit2", terms: []string{"hit"},
			want: "<b>hit</b>1 " + words(1, 3) + " <b>hit</b>2"},
		{name: "multi-byte text around the hit", content: "Ärger über Straßenbeleuchtung und Öl", terms: []string{"beleuchtung"},
			want: "Ärger über Straßen<b>beleuchtung</b> und Öl"},
		{name: "escaped content is unescaped once and escaped once", content: "a &amp;lt;tag&amp;gt; &lt;b&gt;hit&lt;/b&gt;", terms: []string{"hit"},
			want: "a &amp;lt;tag&amp;gt; &lt;b&gt;<b>hit</b>&lt;/b&gt;"},
		// The window follows the first word SQLite matched, not an earlier
		// word that only folds the same in Go (see the kana case above).
		{name: "window around the real hit, not a near miss", content: "カイト " + words(1, 30) + " ガイド", terms: []string{"ガイド"},
			want: "..." + words(16, 30) + " <b>ガイド</b>"},
		{name: "whitespace only", content: " \n\t ", terms: []string{"hit"}, want: ""},
		{name: "empty", content: "", terms: []string{"hit"}, want: ""},
		{name: "newlines and tabs separate words", content: "a\nb\tzzhitzz", terms: []string{"hit"}, want: "a\nb\tzz<b>hit</b>zz"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := substringExcerpt(tc.content, tc.terms); got != tc.want {
				t.Errorf("substringExcerpt(%q) =\n  %q\nwant\n  %q", tc.content, got, tc.want)
			}
		})
	}
}

func TestSQLiteIndex_Search_SubstringResultsAreValidUTF8(t *testing.T) {
	index := newSubstringIndex(t,
		substringTestPage{id: "a", title: "日本語ページ", body: strings.Repeat("日本語のテキスト ", 40)},
		substringTestPage{id: "b", title: "Ärger", body: "Straßenbeleuchtung " + strings.Repeat("ü", 500)},
	)
	for _, q := range []string{"本語ペ", "本語の", "beleuchtung", "üüü"} {
		result, err := index.Search(t.Context(), q, nil, 0, 10)
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if len(result.Items) == 0 {
			t.Errorf("Search(%q) found nothing", q)
		}
		for _, item := range result.Items {
			if !utf8.ValidString(item.Title) || !utf8.ValidString(item.Excerpt) {
				t.Errorf("Search(%q) %s: invalid UTF-8 in %q / %q", q, item.PageID, item.Title, item.Excerpt)
			}
		}
	}
}

// A three-letter word that occurs inside a longer word of every page makes
// every page a substring-only match; a short word that is a token of every
// page makes every page a token match in the lowest tier. Both must stay
// fast on a wiki of a few thousand pages.
func TestSQLiteIndex_Search_SubstringQueryOverEveryPageIsFast(t *testing.T) {
	if testing.Short() {
		t.Skip("indexes 2000 pages")
	}
	const n = 2000
	index := newTestIndex(t)
	inputs := make([]IndexPageInput, 0, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("p%04d", i)
		inputs = append(inputs, IndexPageInput{
			Path: "docs/" + id, FilePath: "docs/" + id + ".md", PageID: id,
			Title: fmt.Sprintf("Page %d about servers", i), Kind: tree.NodeKindPage,
			Raw: fmt.Sprintf("## Section %d\n\nThe database of page %d stores the configuration. %s", i, i, strings.Repeat("filler words to make the page longer. ", 20)),
		})
	}
	start := time.Now()
	if failures, err := index.IndexPages(inputs); err != nil || len(failures) > 0 {
		t.Fatalf("IndexPages: %v %v", failures, err)
	}
	t.Logf("indexed %d pages in %v", n, time.Since(start))

	tests := []struct {
		query string
		count int
	}{
		{query: "ata", count: n},  // only inside "database": every page substring-only
		{query: "abas", count: n}, // four letters, inside a word: substring-only
		{query: "the", count: n},  // a token of every page
		{query: "page servers", count: n},
		{query: "erver", count: n}, // title substring tier for every page
		{query: "nomatchatall", count: 0},
	}
	const budget = 3 * time.Second
	for _, tc := range tests {
		for _, offset := range []int{0, n - 10} {
			start := time.Now()
			result, err := index.Search(t.Context(), tc.query, nil, offset, 20)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Search(%q): %v", tc.query, err)
			}
			t.Logf("Search(%q, offset %d): %d hits in %v", tc.query, offset, result.Count, elapsed)
			if result.Count != tc.count {
				t.Errorf("Search(%q) count %d, want %d", tc.query, result.Count, tc.count)
			}
			if elapsed > budget {
				t.Errorf("Search(%q, offset %d) took %v, want under %v", tc.query, offset, elapsed, budget)
			}
		}
		start := time.Now()
		ids, err := index.SearchPageIDs(t.Context(), tc.query, nil)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("SearchPageIDs(%q): %v", tc.query, err)
		}
		t.Logf("SearchPageIDs(%q): %d IDs in %v", tc.query, len(ids), elapsed)
		if len(ids) != tc.count {
			t.Errorf("SearchPageIDs(%q) = %d IDs, want %d", tc.query, len(ids), tc.count)
		}
		if elapsed > budget {
			t.Errorf("SearchPageIDs(%q) took %v, want under %v", tc.query, elapsed, budget)
		}
	}
}

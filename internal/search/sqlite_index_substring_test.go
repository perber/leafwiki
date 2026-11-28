package search

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/tree"
)

// Substring matching (GitHub discussions #1826 and #1472): a literal word of
// at least minSubstringTermRunes runes also finds pages that contain it inside
// a longer token, through the pages_trigram table. Such pages rank after every
// page that matches the word as a token.

func searchIDs(t *testing.T, index *SQLiteIndex, query string, pageIDs []string) []string {
	t.Helper()
	result, err := index.Search(t.Context(), query, pageIDs, 0, 50)
	if err != nil {
		t.Fatalf("Search(%q) failed: %v", query, err)
	}
	got := resultPageIDs(result)
	if result.Count != len(got) {
		t.Fatalf("Search(%q): count %d but %d items %q", query, result.Count, len(got), got)
	}
	return got
}

func TestSQLiteIndex_Search_FindsAWordInsideALongerToken(t *testing.T) {
	index := newSubstringIndex(t,
		substringTestPage{id: "hyphenTitle", title: "Markdwon-Syntax", body: "How to write pages."},
		substringTestPage{id: "compound", title: "Wikisuche verwenden", body: "Die Volltextsuche findet Seiten."},
		substringTestPage{id: "dateHeading", title: "Logbuch", body: "## 2026-08-26\n\nFestplatte voll."},
		substringTestPage{id: "underscore", title: "Backup", body: "Cron runs backup_daily.sh at night."},
		substringTestPage{id: "camelCase", title: "API", body: "See buildFuzzyQuery in the code."},
		substringTestPage{id: "umlautCompound", title: "Störungsmeldung Straßenbeleuchtung", body: "Lampe defekt."},
		substringTestPage{id: "unrelated", title: "Unrelated", body: "Nothing to see here."},
		substringTestPage{id: "cpp", title: "Toolchain", body: "Links against libc++abi."},
		substringTestPage{id: "hashtag", title: "Tags", body: "Tagged #release-notes today."},
		substringTestPage{id: "cjk", title: "日本語ページ", body: "です"},
		substringTestPage{id: "longWord", title: "Long", body: "x" + strings.Repeat("qwertz", 50)},
	)

	tests := []struct {
		query string
		want  []string
	}{
		{query: "syntax", want: []string{"hyphenTitle"}},
		{query: "SYNTAX", want: []string{"hyphenTitle"}},
		{query: "suche", want: []string{"compound"}},
		{query: "08-26", want: []string{"dateHeading"}},
		{query: "-08-26", want: []string{"dateHeading"}},
		{query: "daily", want: []string{"underscore"}},
		{query: "fuzzy", want: []string{"camelCase"}},
		{query: "beleuchtung", want: []string{"umlautCompound"}},
		{query: "rungsmeld", want: []string{"umlautCompound"}},
		{query: "orungsmeld", want: []string{"umlautCompound"}},
		{query: "markdwon syntax", want: []string{"hyphenTitle"}},
		{query: "wwwnothing", want: []string{}},
		{query: "c++", want: []string{"cpp"}},
		{query: "ease-no", want: []string{"hashtag"}},
		{query: "本語ペ", want: []string{"cjk"}},
		{query: strings.Repeat("ertzqw", 30), want: []string{"longWord"}},
		// remove_diacritics folds the query as well as the text.
		{query: "BELEUCHTÜNG", want: []string{"umlautCompound"}},
		{query: "straßen", want: []string{"umlautCompound"}},
		// Neither tokenizer folds ß to ss.
		{query: "strassen", want: []string{}},
		{query: "...", want: []string{}},
		{query: "in fuzzy", want: []string{"camelCase"}},
		{query: "of fuzzy", want: []string{}},
		// All words shorter than three runes: token prefixes only.
		{query: "at ni", want: []string{"underscore"}},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			if got := searchIDs(t, index, tc.query, nil); !slices.Equal(got, tc.want) {
				t.Errorf("Search(%q) = %q, want %q", tc.query, got, tc.want)
			}
			ids, err := index.SearchPageIDs(t.Context(), tc.query, nil)
			if err != nil {
				t.Fatalf("SearchPageIDs(%q) failed: %v", tc.query, err)
			}
			if !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(tc.want))) {
				t.Errorf("SearchPageIDs(%q) = %q, want the set %q", tc.query, ids, tc.want)
			}
		})
	}
}

func TestSQLiteIndex_Search_RanksSubstringOnlyMatchesAfterTokenMatches(t *testing.T) {
	// The substring-only page has the shortest text, so bm25 over one table
	// would rank it first. (A substring in the title ranks among the title
	// tiers, see TestSQLiteIndex_Search_RankingCases_RankByWhereThenHow.)
	index := newSubstringIndex(t,
		substringTestPage{id: "substringOnly", title: "Notes", body: "Markdwon-Syntax."},
		substringTestPage{id: "prefixOnly", title: "Notes", body: "A long page about syntaxfehler and many other words."},
		substringTestPage{id: "wholeWord", title: "Notes", body: "A long page about the markdown syntax and many other words."},
	)

	want := []string{"wholeWord", "prefixOnly", "substringOnly"}
	if got := searchIDs(t, index, "syntax", nil); !slices.Equal(got, want) {
		t.Errorf("Search(syntax) = %q, want %q", got, want)
	}
	ids, err := index.SearchPageIDs(t.Context(), "syntax", nil)
	if err != nil {
		t.Fatalf("SearchPageIDs failed: %v", err)
	}
	if !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(want))) {
		t.Errorf("SearchPageIDs(syntax) = %q, want the set %q", ids, want)
	}
}

// TestSQLiteIndex_Search_PaginatesAcrossTheSubstringTier pages through a
// result whose token/substring boundary falls inside a page: every page
// reports the full count, and the pages together list every match exactly
// once, token matches first.
func TestSQLiteIndex_Search_PaginatesAcrossTheSubstringTier(t *testing.T) {
	index := newTestIndex(t)
	const perTier = 13
	var token, all []string
	for i := 0; i < perTier; i++ {
		tok, sub := fmt.Sprintf("token%02d", i), fmt.Sprintf("substring%02d", i)
		if err := index.IndexPage("docs/"+tok, "docs/"+tok+".md", tok, "Board", tree.NodeKindPage, "The syntax board."); err != nil {
			t.Fatalf("failed to index %s: %v", tok, err)
		}
		if err := index.IndexPage("docs/"+sub, "docs/"+sub+".md", sub, "Board", tree.NodeKindPage, "The markdown-syntax board."); err != nil {
			t.Fatalf("failed to index %s: %v", sub, err)
		}
		token = append(token, tok)
		all = append(all, tok, sub)
	}

	for _, limit := range []int{1, 5, 10, 50} {
		t.Run(fmt.Sprintf("limit %d", limit), func(t *testing.T) {
			var got []string
			for offset := 0; offset < len(all)+limit; offset += limit {
				result, err := index.Search(t.Context(), "syntax", nil, offset, limit)
				if err != nil {
					t.Fatalf("Search(offset %d) failed: %v", offset, err)
				}
				if result.Count != len(all) {
					t.Fatalf("Search(offset %d): count %d, want %d", offset, result.Count, len(all))
				}
				got = append(got, resultPageIDs(result)...)
			}
			if len(got) != len(all) {
				t.Fatalf("pages list %d results %q, want %d", len(got), got, len(all))
			}
			for _, id := range token {
				if rank := slices.Index(got, id); rank < 0 || rank >= perTier {
					t.Errorf("token match %q at rank %d, want within the first %d of %q", id, rank+1, perTier, got)
				}
			}
			seen := map[string]bool{}
			for _, id := range got {
				if seen[id] {
					t.Errorf("%q listed twice in %q", id, got)
				}
				seen[id] = true
			}
		})
	}
}

func TestSQLiteIndex_Search_SubstringMatchingOnlyForLiteralWordsOfThreeRunes(t *testing.T) {
	index := newSubstringIndex(t,
		substringTestPage{id: "hyphen", title: "Markdwon-Syntax", body: "Write pages."},
		substringTestPage{id: "piHyphen", title: "Raspberry Pi", body: "Uses the markdwon-syntax too."},
	)

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "two runes match only as a prefix", query: "ax", want: []string{}},
		{name: "a short word must still match as a token", query: "pi syntax", want: []string{"piHyphen"}},
		{name: "column filter", query: "title:syntax", want: []string{}},
		{name: "explicit prefix", query: "syntax*", want: []string{}},
		{name: "quoted phrase", query: `"syntax"`, want: []string{}},
		{name: "boolean operator", query: "syntax OR zzz", want: []string{}},
		{name: "near call", query: "NEAR(syntax pages, 5)", want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := searchIDs(t, index, tc.query, nil); !slices.Equal(got, tc.want) {
				t.Errorf("Search(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestSQLiteIndex_Search_PageFilterAppliesToSubstringMatches(t *testing.T) {
	index := newSubstringIndex(t,
		substringTestPage{id: "a", title: "Markdwon-Syntax A", body: "x"},
		substringTestPage{id: "b", title: "Markdwon-Syntax B", body: "x"},
		substringTestPage{id: "c", title: "Plain syntax", body: "x"},
	)

	want := []string{"c", "b"}
	if got := searchIDs(t, index, "syntax", []string{"b", "c", "missing"}); !slices.Equal(got, want) {
		t.Errorf("Search with filter = %q, want %q", got, want)
	}
	ids, err := index.SearchPageIDs(t.Context(), "syntax", []string{"b", "c"})
	if err != nil {
		t.Fatalf("SearchPageIDs failed: %v", err)
	}
	if !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(want))) {
		t.Errorf("SearchPageIDs with filter = %q, want the set %q", ids, want)
	}
}

func TestSQLiteIndex_Search_HighlightsTheSubstringInTitleAndExcerpt(t *testing.T) {
	index := newSubstringIndex(t,
		// Markdown drops raw HTML outside code, so the markup sits in a code span.
		substringTestPage{id: "a", title: "<i>Markdwon</i>-Syntax", body: "Intro text. Uses the `<markdwon-SYNTAX>` & more words after it."},
		substringTestPage{id: "b", title: "Wikisuche", body: "Kein Treffer im Text."},
		substringTestPage{id: "c", title: "Störungsmeldung", body: "x"},
		substringTestPage{id: "d", title: "Entities", body: "Tom & Jerry: camping"},
		substringTestPage{id: "f", title: "カイトとガイド", body: "x"},
		substringTestPage{id: "e", title: "Long", body: "one two three four five six seven eight nine ten eleven twelve foo-barbazqux thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty"},
	)

	tests := []struct {
		query, id, title, excerpt string
	}{
		{query: "syntax", id: "a",
			title:   "&lt;i&gt;Markdwon&lt;/i&gt;-<b>Syntax</b>",
			excerpt: "Intro text. Uses the &lt;markdwon-<b>SYNTAX</b>&gt; &amp; more words after it."},
		{query: "suche", id: "b", title: "Wiki<b>suche</b>", excerpt: "Kein Treffer im Text."},
		{query: "orungs", id: "c", title: "St<b>örungs</b>meldung", excerpt: "x"},
		// The excerpt is escaped exactly once, like snippet()'s.
		{query: "mping", id: "d", title: "Entities", excerpt: "Tom &amp; Jerry: ca<b>mping</b>"},
		// Only the hit SQLite matched is marked, not a word that differs
		// from it in a voicing mark (see TestHighlightSubstrings_EdgeCases_MarkEveryFoldedOccurrenceOnce).
		{query: "ガイド", id: "f", title: "カイトと<b>ガイド</b>", excerpt: "x"},
		// A long body is cut to a window around the first hit.
		{query: "rbazq", id: "e", title: "Long", excerpt: "...six seven eight nine ten eleven twelve foo-ba<b>rbazq</b>ux thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty"},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			result, err := index.Search(t.Context(), tc.query, nil, 0, 10)
			if err != nil {
				t.Fatalf("Search(%q) failed: %v", tc.query, err)
			}
			if len(result.Items) != 1 || result.Items[0].PageID != tc.id {
				t.Fatalf("Search(%q) = %q, want only %q", tc.query, resultPageIDs(result), tc.id)
			}
			item := result.Items[0]
			if item.Title != tc.title {
				t.Errorf("title = %q, want %q", item.Title, tc.title)
			}
			if item.Excerpt != tc.excerpt {
				t.Errorf("excerpt = %q, want %q", item.Excerpt, tc.excerpt)
			}
		})
	}
}

// Numeric entities for the highlight markers (&#2; &#x3;) survive the
// Markdown render as raw control characters; they must not fake a mark in
// a substring-only excerpt.
func TestSQLiteIndex_Search_EntityMarkersInContentDoNotFakeASubstringHighlight(t *testing.T) {
	index := newSubstringIndex(t, substringTestPage{id: "a", title: "Plain", body: "xxfoobarxx &#2;fake&#3; and &#x2;fake2&#x3;"})

	result, err := index.Search(t.Context(), "oobar", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("Search = %q, want one result", resultPageIDs(result))
	}
	got := result.Items[0].Excerpt
	if strings.Count(got, "<b>") != 1 || !strings.Contains(got, "xxf<b>oobar</b>xx") || strings.ContainsAny(got, hitStart+hitEnd) {
		t.Errorf("excerpt = %q, want only oobar marked and no marker characters", got)
	}
}

// Rendering a page of substring-only hits must not cost more than reading
// the page text: the excerpt stops scanning at the first hit and works on a
// window around it.
func TestSQLiteIndex_Search_SubstringHitsInLargePagesRenderQuickly(t *testing.T) {
	if testing.Short() {
		t.Skip("indexes 100 pages of 100 KB")
	}
	index := newTestIndex(t)
	filler := strings.Repeat("Lorem ipsum dolor sit amet, Grüße aus Österreich. ", 2000) // ~100 KB
	var inputs []IndexPageInput
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("big%03d", i)
		inputs = append(inputs, IndexPageInput{Path: "docs/" + id, FilePath: "docs/" + id + ".md", PageID: id, Title: "Big " + id, Kind: tree.NodeKindPage, Raw: filler + " xxfoobarxx"})
	}
	if _, err := index.IndexPages(inputs); err != nil {
		t.Fatalf("IndexPages: %v", err)
	}

	start := time.Now()
	result, err := index.Search(t.Context(), "oobar", nil, 0, 100)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(result.Items) != 100 {
		t.Fatalf("Search found %d items, want 100", len(result.Items))
	}
	t.Logf("Search(oobar) over 100 pages of 100 KB: %v", elapsed)
	if elapsed > 1500*time.Millisecond {
		t.Errorf("Search took %v, want well under a second", elapsed)
	}
}

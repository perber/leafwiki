package search

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func buildSearchWhereClause(ftsQuery string, pageIDs []string) (string, []interface{}) {
	clauses := make([]string, 0, 2)
	args := make([]interface{}, 0, 1+len(pageIDs))

	if ftsQuery != "" {
		clauses = append(clauses, "pages MATCH ?")
		args = append(args, ftsQuery)
	}

	if len(pageIDs) > 0 {
		list, idArgs := pageIDList(pageIDs)
		clauses = append(clauses, "pageID IN ("+list+")")
		args = append(args, idArgs...)
	}

	return strings.Join(clauses, " AND "), args
}

// pageIDList returns the placeholders of an SQL IN list of pageIDs and its
// arguments.
func pageIDList(pageIDs []string) (string, []interface{}) {
	args := make([]interface{}, len(pageIDs))
	for i, pageID := range pageIDs {
		args[i] = pageID
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(pageIDs)), ","), args
}

func searchTitleExpr(hasQuery bool) string {
	if hasQuery {
		return fmt.Sprintf("highlight(pages, 4, char(%d), char(%d))", hitStart[0], hitEnd[0])
	}
	return "title"
}

func searchExcerptExpr(hasQuery bool) string {
	if hasQuery {
		return "snippet(pages, 6, '<b>', '</b>', '...', 16)"
	}
	return "''"
}

// The bm25 column weights of title, headings and content, the same for the
// token table (searchRankExpr) and the substring table (substringRankExpr).
const (
	titleWeight    = 20.0
	headingsWeight = 5.0
	contentWeight  = 1.0
)

func searchRankExpr(hasQuery bool) string {
	if hasQuery {
		// path, filepath, pageID and kind don't count.
		return fmt.Sprintf("bm25(pages, 0.0, 0.0, 0.0, 0.0, %.1f, %.1f, %.1f)", titleWeight, headingsWeight, contentWeight)
	}
	return "0.0"
}

// minTitleSubstringRunes is the shortest word whose substring match in a
// title ranks among the title tiers. A three-letter word is mostly still
// being typed, and inside a longer title word ("set" in "Asset") it is too
// weak to beat a match in the text, so its substring matches stay in the
// last tier.
const minTitleSubstringRunes = 4

// searchTier is one rank tier: cond is an SQL boolean over the current pages
// row (rowid, columns), args are its bound arguments. A tier is a predicate
// rather than a MATCH string so that tiers on other tables or on plain
// equality can join the list. substring is true for a tier that pages which
// match only as substrings can meet; such a tier is also evaluated over
// pages_trigram, which is contentless, so its cond may refer to the row only
// by rowid (subqueries on either table are fine).
type searchTier struct {
	cond      string
	args      []interface{}
	substring bool
}

// matchTier is the tier of the pages that match the FTS5 expression expr.
// The subquery is not correlated, so SQLite runs the MATCH once.
func matchTier(expr string) searchTier {
	return searchTier{
		cond: "rowid IN (SELECT rowid FROM pages WHERE pages MATCH ?)",
		args: []interface{}{expr},
	}
}

// searchTiers returns the rank tiers of q, best first; a page ranks in the
// first tier whose cond it meets and after all of them if it meets none.
// This is the one place that decides on tiers. Only a literal-only query has
// them: in an operator query the user chose the matching, so it keeps the
// plain bm25 order.
//
// The tiers follow the attribute-before-exactness order of search engines
// (ADR-0026): where every word matches decides first, how it matches second.
//
//  1. the title equals the query (ignoring ASCII case and extra spaces);
//  2. every word is a whole word of the title;
//  3. in the title, every word but the last is a whole word and the last one
//     a prefix (search as you type: the last word is still being typed);
//  4. every word is a whole word or a prefix in the title ("instal" ranks
//     "Installation unter Windows" first);
//  5. every word occurs in the title, words of minTitleSubstringRunes or more
//     anywhere in it ("syntax" in "Markdown-Syntax"), shorter ones as a
//     prefix;
//  6. every word is a whole word of the headings;
//  7. every word is a whole word or a prefix in the headings;
//  8. every word is a whole word anywhere;
//  9. every word but the last is a whole word, the last one a prefix;
//  10. (implicit) every other token match ("pi" only in "Pipeline");
//  11. (implicit) the pages that match only as substrings
//     (substringOnlyWhere).
//
// A tier that equals another one for this query (the last-word-prefix tiers
// of a single word) is left out. Like quoteWordsAsPrefixTerms the terms need no
// escaping, because the words come from splitIntoIndexWords and can't
// contain a quote.
//
// Tiers only order coarse match quality. Scores within a tier (proximity,
// backlinks, recency) belong in the rank expression (searchRankExpr), not in
// more tiers.
//
// Known limitation: the index keeps a sentence's final period on the last
// word ("voll."), so such a word never matches as a whole word and its page
// only reaches the prefix tiers.
func searchTiers(q searchQuery) []searchTier {
	if q.fts == "" || !q.literalOnly || len(q.literalWords) == 0 {
		return nil
	}
	whole := quoteWords(q.literalWords, "")
	prefix := quoteWords(q.literalWords, "*")
	tiers := []searchTier{
		{
			cond: "rowid IN (SELECT rowid FROM pages WHERE pages MATCH ? AND title = ? COLLATE NOCASE)",
			args: []interface{}{"title : (" + whole + ")", strings.Join(strings.Fields(q.raw), " ")},
		},
		matchTier("title : (" + whole + ")"),
	}
	if lastPrefix, ok := lastWordPrefix(q.literalWords); ok {
		tiers = append(tiers, matchTier("title : ("+lastPrefix+")"))
	}
	tiers = append(tiers, matchTier("title : ("+prefix+")"))
	if t, ok := titleSubstringTier(q); ok {
		tiers = append(tiers, t)
	}
	tiers = append(tiers,
		matchTier("headings : ("+whole+")"),
		matchTier("headings : ("+prefix+")"),
		matchTier(whole),
	)
	if lastPrefix, ok := lastWordPrefix(q.literalWords); ok {
		tiers = append(tiers, matchTier(lastPrefix))
	}
	return tiers
}

// lastWordPrefix quotes every word but the last as a whole word and the last
// one as a prefix (search as you type: the last word is the one still being
// typed). For a single word that equals the plain prefix query, so there is
// none.
func lastWordPrefix(words []string) (string, bool) {
	if len(words) < 2 {
		return "", false
	}
	last := len(words) - 1
	return quoteWords(words[:last], "") + " " + quoteWords(words[last:], "*"), true
}

// titleSubstringTier is the tier of the pages whose title holds every word of
// q: those of at least minTitleSubstringRunes runes anywhere (pages_trigram),
// the shorter ones as a token prefix ("git syntax" ranks "Git
// Markdown-Syntax" here). Without a word that long there is no such tier;
// the title prefix tier already covers the query.
func titleSubstringTier(q searchQuery) (searchTier, bool) {
	long, short := titleSubstringWords(q)
	if len(long) == 0 {
		return searchTier{}, false
	}
	t := searchTier{
		cond:      "rowid IN (SELECT rowid FROM pages_trigram WHERE pages_trigram MATCH ?)",
		args:      []interface{}{"title : (" + quoteWords(long, "") + ")"},
		substring: true,
	}
	if len(short) > 0 {
		t.cond += " AND rowid IN (SELECT rowid FROM pages WHERE pages MATCH ?)"
		t.args = append(t.args, "title : ("+quoteWords(short, "*")+")")
	}
	return t, true
}

// titleSubstringWords splits the literal words of q into those that may
// match a title as a substring (minTitleSubstringRunes or more) and the rest,
// which have to match as a token prefix. An operator query has none.
func titleSubstringWords(q searchQuery) (long, short []string) {
	if !q.literalOnly {
		return nil, nil
	}
	for _, w := range q.literalWords {
		if utf8.RuneCountInString(w) >= minTitleSubstringRunes {
			long = append(long, w)
		} else {
			short = append(short, w)
		}
	}
	return long, short
}

// searchOrderBy is the ORDER BY clause of a token search and its bound
// arguments, which go after the WHERE arguments: the tier from searchTiers,
// then the bm25 order. Without tiers a short query lists prefix hits with
// short titles above pages that contain the word itself.
func searchOrderBy(q searchQuery) (string, []interface{}) {
	orderBy := searchOrderByExpr(q.fts != "")
	tier, args, n := searchTierExpr(q)
	if n == 0 {
		return orderBy, nil
	}
	return tier + ", " + orderBy, args
}

// searchTierExpr is the SQL expression that numbers the tier of a pages row
// that matches q (see searchTiers), its bound arguments, and the number of
// tiers it names; a row in none of them gets that number. Without tiers the
// expression is "0".
func searchTierExpr(q searchQuery) (string, []interface{}, int) {
	tiers := searchTiers(q)
	if len(tiers) == 0 {
		return "0", nil, 0
	}
	var tier strings.Builder
	tier.WriteString("CASE")
	var args []interface{}
	for i, t := range tiers {
		fmt.Fprintf(&tier, " WHEN %s THEN %d", t.cond, i)
		args = append(args, t.args...)
	}
	fmt.Fprintf(&tier, " ELSE %d END", len(tiers))
	return tier.String(), args, len(tiers)
}

// substringTierExpr numbers the tier of a substring-only match of q like
// searchTierExpr numbers a token match: the tiers such a page can meet keep
// their number, every other substring-only match ranks after all token
// matches. It returns the expression and its bound arguments.
func substringTierExpr(q searchQuery) (string, []interface{}) {
	tiers := searchTiers(q)
	var tier strings.Builder
	var args []interface{}
	for i, t := range tiers {
		if t.substring {
			fmt.Fprintf(&tier, " WHEN %s THEN %d", t.cond, i)
			args = append(args, t.args...)
		}
	}
	last := fmt.Sprintf("%d", len(tiers)+1)
	if tier.Len() == 0 {
		return last, nil
	}
	return "CASE" + tier.String() + " ELSE " + last + " END", args
}

// substringRankExpr ranks substring-only matches like searchRankExpr ranks
// token matches, with the same column weights.
var substringRankExpr = fmt.Sprintf("bm25(pages_trigram, %.1f, %.1f, %.1f)", titleWeight, headingsWeight, contentWeight)

// substringOnlyWhere returns the WHERE condition over pages_trigram, and its
// arguments, for the pages that a literal-only query q matches only as
// substrings, and false when q has no substring part (ADR-0025).
//
// Each word of at least minSubstringTermRunes runes must occur anywhere in
// the page's text (pages_trigram MATCH); a shorter word still has to match
// as a token prefix, since a trigram index can't match it. Pages that q
// matches as tokens are left out: they already rank above, from the pages
// table, with bm25, highlight and snippet. For the long words a substring
// match covers a token-prefix match (both tables fold case and diacritics),
// so the two parts together are the pages that match each word one way or
// the other.
//
// The rowid conditions are written +rowid so SQLite can't hand them to FTS5
// as a rowid lookup: driving the query from a rowid list would evaluate the
// trigram MATCH once per row instead of once.
//
// Operator queries (column filters, AND/OR/NOT, NEAR, quoted phrases, term*)
// never get a substring part: there the user chose the matching. Like
// searchTiers the terms need no escaping, because the words come from
// splitIntoIndexWords and can't contain a quote.
func substringOnlyWhere(q searchQuery, pageIDs []string) (string, []interface{}, bool) {
	if q.fts == "" || !q.literalOnly || len(q.substringTerms) == 0 {
		return "", nil, false
	}
	clauses := []string{"pages_trigram MATCH ?"}
	args := []interface{}{quoteWords(q.substringTerms, "")}
	if len(q.shortTerms) > 0 {
		clauses = append(clauses, "+rowid IN (SELECT rowid FROM pages WHERE pages MATCH ?)")
		args = append(args, quoteWords(q.shortTerms, "*"))
	}
	clauses = append(clauses, "+rowid NOT IN (SELECT rowid FROM pages WHERE pages MATCH ?)")
	args = append(args, q.fts)
	if len(pageIDs) > 0 {
		list, idArgs := pageIDList(pageIDs)
		clauses = append(clauses, "+rowid IN (SELECT rowid FROM pages WHERE pageID IN ("+list+"))")
		args = append(args, idArgs...)
	}
	return strings.Join(clauses, " AND "), args, true
}

func searchOrderByExpr(hasQuery bool) string {
	if hasQuery {
		return "bm25_score ASC"
	}
	return "title COLLATE NOCASE ASC, path COLLATE NOCASE ASC"
}

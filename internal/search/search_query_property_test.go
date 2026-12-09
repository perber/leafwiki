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
// TestSQLiteIndex_Search_GeneratedQueries_FailOnlyWhereMainIsKnownToFail.
const propertyQuerySeed = 1893

// TestSQLiteIndex_Search_GeneratedQueries_FailOnlyWhereMainIsKnownToFail
// runs a fixed stream of generated queries (see searchQueryGenerator)
// through the full Search and SearchPageIDs: rank tiers, substring matches
// and rendering included. A query must parse to the same searchQuery every
// time and either succeed or be one of the queries main is known to send
// as invalid FTS5 (failsOnMainByDesign, failsOnMainAsBug). Those must
// fail, so the exclusion can't grow past what it describes. The generator
// produces no NUL byte (see matchHoldsNUL).
func TestSQLiteIndex_Search_GeneratedQueries_FailOnlyWhereMainIsKnownToFail(t *testing.T) {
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

	var byDesign, asBug int
	for _, q := range newSearchQueryGenerator(propertyQuerySeed).queries(5000) {
		switch {
		case failsOnMainByDesign(q):
			byDesign++
			checkGeneratedQuery(t, index, q, true)
		case failsOnMainAsBug(q):
			asBug++
			checkGeneratedQuery(t, index, q, true)
		default:
			checkGeneratedQuery(t, index, q, false)
		}
	}
	t.Logf("excluded as failing on main: %d by design, %d as a bug", byDesign, asBug)
}

// matchHoldsNUL reports whether the MATCH argument main builds for q holds
// a NUL byte, which only a quoted phrase passes through. SQLite reads the
// argument only up to the NUL, so whether FTS5 then rejects it depends on
// where the cut falls (inside a phrase it is an unterminated string): a
// known bug on main whose outcome the exclusions can't predict, so these
// queries are not checked.
func matchHoldsNUL(q string) bool {
	return strings.ContainsRune(parseSearchQuery(q).fts, 0)
}

// checkGeneratedQuery checks one query of
// TestSQLiteIndex_Search_GeneratedQueries_FailOnlyWhereMainIsKnownToFail:
// deterministic parse, non-negative term count, and Search and
// SearchPageIDs fail exactly when knownToFail.
func checkGeneratedQuery(t *testing.T, index *SQLiteIndex, q string, knownToFail bool) {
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
	switch {
	case knownToFail && (searchErr == nil || idsErr == nil):
		t.Errorf("query %q (MATCH %q) is excluded as failing on main but succeeded: Search error %v, SearchPageIDs error %v",
			q, parsed.fts, searchErr, idsErr)
	case !knownToFail && (searchErr != nil || idsErr != nil):
		t.Errorf("query %q (MATCH %q) failed: Search error %v, SearchPageIDs error %v", q, parsed.fts, searchErr, idsErr)
	}
}

// FuzzParseSearchQuery checks that parseSearchQuery never panics, is
// deterministic and builds a MATCH argument FTS5 accepts, apart from the
// queries main is known to fail on (which must fail). Queries past the
// use case's rune cap or with a NUL byte in the MATCH (see matchHoldsNUL)
// are skipped. Seeds are the field alphabet and every
// string literal of the package's tests, plus a phrase with a NUL byte.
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
		if parsed.fts == "" || matchHoldsNUL(q) {
			return
		}
		var n int
		err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM pages WHERE pages MATCH ?", parsed.fts).Scan(&n)
		knownToFail := failsOnMainByDesign(q) || failsOnMainAsBug(q)
		switch {
		case knownToFail && err == nil:
			t.Fatalf("query %q (MATCH %q) is excluded as failing on main but FTS5 accepts it", q, parsed.fts)
		case !knownToFail && err != nil:
			t.Fatalf("query %q: FTS5 rejects MATCH %q: %v", q, parsed.fts, err)
		}
	})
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

// failsOnMainByDesign reports whether q is one of the queries that main's
// parser sends to FTS5 as invalid syntax, a known gap the query parser is
// meant to close: a NEAR call trusted verbatim that FTS5 rejects (a
// lowercase or mixed-case "near(", a comma between terms, a non-integer
// distance, a group, keyword or punctuation inside the call), or an
// operator field around an upper-case keyword ("(NOT", "OR)", "(AND)",
// "NOT*"). It mirrors main's parser, so it goes away with it.
func failsOnMainByDesign(q string) bool {
	q = strings.TrimSpace(q)
	if nearCallEnd(q) == len(q) && q != "" {
		return !isValidFTS5NearCall(q)
	}
	groupNear := nearCallEnd(q) > 0 && strings.HasSuffix(q, ")")
	fields := splitFTS5AwareFields(q, groupNear)
	for i, f := range fields {
		if groupNear && nearCallEnd(f) == len(f) {
			if !isValidFTS5NearCall(f) {
				return true
			}
			continue
		}
		if isFTS5Keyword(f) {
			continue
		}
		trusted, _, ok := trustedFTS5Field(fields, i)
		if ok && isWellFormedOperatorField(trusted) &&
			slices.ContainsFunc(strings.FieldsFunc(trusted, isOperatorRune), isFTS5Keyword) {
			return true
		}
	}
	return false
}

// failsOnMainAsBug reports whether q is a query main's parser sends to FTS5
// as invalid syntax outside the classes of failsOnMainByDesign: a field that
// starts and ends with a double quote is trusted verbatim as one phrase
// even when it holds several quoted spans with FTS5 syntax between them
// (`"a"-"b"`, `"x"c:"y"`).
func failsOnMainAsBug(q string) bool {
	q = strings.TrimSpace(q)
	if nearCallEnd(q) == len(q) {
		return false
	}
	groupNear := nearCallEnd(q) > 0 && strings.HasSuffix(q, ")")
	for _, f := range splitFTS5AwareFields(q, groupNear) {
		if groupNear && nearCallEnd(f) == len(f) {
			continue
		}
		if isBalancedQuotedField(f) && !isValidFTS5PhraseSequence(f) {
			return true
		}
	}
	return false
}

// isOperatorRune reports whether r is a prefix marker or a parenthesis.
func isOperatorRune(r rune) bool {
	return r == '*' || r == '(' || r == ')'
}

// fts5Token is one token of FTS5's query syntax, as lexFTS5 splits it.
type fts5Token struct {
	kind byte // 's' string, 'w' bareword, or the punctuation character itself
	text string
}

// lexFTS5 splits s into FTS5 query tokens the way FTS5's own lexer does:
// double-quoted strings with "" as an escaped quote, barewords of ASCII
// letters, digits, "_", 0x1A and every non-ASCII byte, and single
// punctuation characters. ok is false for an unterminated string.
func lexFTS5(s string) (tokens []fts5Token, ok bool) {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '"':
			j := i + 1
			for {
				k := strings.IndexByte(s[j:], '"')
				if k < 0 {
					return nil, false
				}
				j += k + 1
				if j < len(s) && s[j] == '"' {
					j++
					continue
				}
				break
			}
			tokens = append(tokens, fts5Token{kind: 's', text: s[i:j]})
			i = j
		case isFTS5BarewordByte(c):
			j := i
			for j < len(s) && isFTS5BarewordByte(s[j]) {
				j++
			}
			tokens = append(tokens, fts5Token{kind: 'w', text: s[i:j]})
			i = j
		default:
			tokens = append(tokens, fts5Token{kind: c, text: s[i : i+1]})
			i++
		}
	}
	return tokens, true
}

// isFTS5BarewordByte reports whether FTS5 lets c appear in a bareword.
func isFTS5BarewordByte(c byte) bool {
	return c >= 0x80 || c == '_' || c == 0x1A ||
		('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// isValidFTS5NearCall reports whether call, a complete NEAR call as
// nearCallEnd finds it, is one FTS5 accepts: the upper-case keyword, then
// one or more phrases (a string or non-keyword bareword, optionally "*",
// joined by "+") and an optional ", <digits>" before the ")".
func isValidFTS5NearCall(call string) bool {
	tokens, ok := lexFTS5(call)
	if !ok || len(tokens) < 3 || tokens[0].text != "NEAR" || tokens[1].kind != '(' || tokens[len(tokens)-1].kind != ')' {
		return false
	}
	inner := tokens[2 : len(tokens)-1]
	if n := len(inner); n >= 2 && inner[n-2].kind == ',' {
		if inner[n-1].kind != 'w' || strings.Trim(inner[n-1].text, "0123456789") != "" {
			return false
		}
		inner = inner[:n-2]
	}
	phrases := 0
	for i := 0; i < len(inner); {
		if !isFTS5PhraseTerm(inner[i]) {
			return false
		}
		i++
		if i < len(inner) && inner[i].kind == '*' {
			i++
		}
		if i < len(inner) && inner[i].kind == '+' {
			i++
			if i == len(inner) {
				return false
			}
			continue
		}
		phrases++
	}
	return phrases > 0
}

// isValidFTS5PhraseSequence reports whether f, a field that starts and
// ends with a double quote, lexes into strings and barewords FTS5 reads as
// an implicit AND, each optionally followed by "*" or joined to the next by
// "+", and each bareword naming a real column optionally followed by ":"
// as a column filter.
func isValidFTS5PhraseSequence(f string) bool {
	tokens, ok := lexFTS5(f)
	if !ok {
		return false
	}
	for i, tok := range tokens {
		switch tok.kind {
		case 's', 'w':
		case '*':
			if i == 0 || !isFTS5PhraseTerm(tokens[i-1]) {
				return false
			}
		case '+':
			prev := i - 1
			if prev >= 0 && tokens[prev].kind == '*' {
				prev--
			}
			if prev < 0 || !isFTS5PhraseTerm(tokens[prev]) || i+1 == len(tokens) || !isFTS5PhraseTerm(tokens[i+1]) {
				return false
			}
		case ':':
			if i == 0 || tokens[i-1].kind != 'w' || !searchColumns[strings.ToLower(tokens[i-1].text)] ||
				i+1 == len(tokens) || !isFTS5PhraseTerm(tokens[i+1]) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// isFTS5PhraseTerm reports whether tok can be a term of a phrase: a string
// or a bareword that isn't a boolean keyword.
func isFTS5PhraseTerm(tok fts5Token) bool {
	return tok.kind == 's' || tok.kind == 'w' && !isFTS5Keyword(tok.text)
}

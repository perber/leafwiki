package search

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestBuildFuzzyQuery_TranslatesFieldsToFTS5 pins the exact MATCH argument
// for each kind of field (literal text, trusted operator syntax, column
// filter, NEAR call), so restructuring the parser can be checked for
// byte-identical output. Whether the output is valid FTS5 is covered by the
// SQLiteIndex.Search tests in sqlite_index_test.go.
func TestBuildFuzzyQuery_TranslatesFieldsToFTS5(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "whitespace only", input: "   ", want: ""},
		{name: "single word becomes quoted prefix", input: "search", want: `"search"*`},
		{name: "surrounding whitespace is trimmed", input: "  search  ", want: `"search"*`},
		{name: "words are ANDed", input: "foo bar", want: `"foo"* "bar"*`},
		{name: "comma splits words", input: "bar,baz", want: `"bar"* "baz"*`},
		{name: "apostrophe splits words", input: "it's", want: `"it"* "s"*`},
		{name: "hyphenated word stays one token", input: "Markdwon-Syntax", want: `"Markdwon-Syntax"*`},
		{name: "non-ASCII letters are word characters", input: "über", want: `"über"*`},
		{name: "punctuation-only query is empty", input: ",", want: ""},
		{name: "punctuation-only field leaves no space", input: "foo ,", want: `"foo"*`},
		{name: "operator and punctuation fields without words are empty", input: "* ,", want: ""},
		{name: "lone parens without words are empty", input: "( )", want: ""},
		{name: "prefix operator is trusted", input: "foo*", want: "foo*"},
		{name: "operator field does not vouch for its neighbour", input: "foo* bar,baz", want: `foo* "bar"* "baz"*`},
		{name: "operator with token punctuation is literal", input: "report.v2*", want: `"report.v2"*`},
		{name: "bare star is dropped", input: "*", want: ""},
		{name: "balanced paren group is trusted", input: "(apple OR cherry) AND banana", want: `(apple OR cherry) AND "banana"*`},
		{name: "lone open paren is literal", input: "(foo", want: `"foo"*`},
		{name: "group then literal is joined with AND", input: "(foo) bar", want: `(foo) AND "bar"*`},
		{name: "literal then group is joined with AND", input: "foo (bar OR baz)", want: `"foo"* AND (bar OR baz)`},
		{name: "two groups are joined with AND", input: "(a OR b) (c OR d)", want: `(a OR b) AND (c OR d)`},
		{name: "column filter next to a literal is joined with AND", input: "alpha content:bravo", want: `"alpha"* AND content:("bravo"*)`},
		{name: "group across an empty slot is joined with AND", input: "(foo) , bar", want: `(foo) AND "bar"*`},
		{name: "nested group after an open paren is joined with AND", input: "(a (b OR c))", want: `(a AND (b OR c))`},
		{name: "open paren before a group gets no AND", input: "( (a))", want: `( (a))`},
		{name: "keyword next to a group gets no extra AND", input: "(foo) OR bar", want: `(foo) OR "bar"*`},
		{name: "NOT before a group gets no extra AND", input: "foo NOT (a OR b)", want: `"foo"* NOT (a OR b)`},
		{name: "NOT after a group gets no extra AND", input: "(a) NOT b", want: `(a) NOT "b"*`},
		{name: "OR between groups gets no extra AND", input: "(a) OR (b)", want: `(a) OR (b)`},
		{name: "deeply nested group is joined at every closing boundary", input: "((a OR b) c) d", want: `((a OR b) AND c) AND "d"*`},
		{name: "prefix group and prefix operator are joined with AND", input: "(foo*) bar*", want: `(foo*) AND bar*`},
		{name: "two column filters are joined with AND", input: "title:a content:b,c", want: `title:("a"*) AND content:("b"* "c"*)`},
		{name: "column filter then group is joined with AND", input: "content:a,b (c OR d)", want: `content:("a"* "b"*) AND (c OR d)`},
		{name: "upper-case column filter after a literal is joined with AND", input: "foo CONTENT:bar", want: `"foo"* AND CONTENT:("bar"*)`},
		{name: "quoted phrase with a colon-paren next to a group is joined with AND", input: `"a :(" (b)`, want: `"a :(" AND (b)`},
		{name: "quoted phrase ending in a paren is not a group", input: `"a)" b`, want: `"a)" "b"*`},
		{name: "unknown column with a paren-like value is not a column filter", input: "foo nope:(bar", want: `"foo"* "nope"* "bar"*`},
		{name: "dangling keyword after a group is literal and joined with AND", input: "(a) AND", want: `(a) AND "AND"*`},
		{name: "unbalanced trailing paren makes the group literal", input: "(a) b)", want: `"a"* "b"*`},
		{name: "operator field ending in a paren inside a group is joined with AND", input: "((a) b)", want: `((a) AND b)`},
		{name: "NEAR call with a trailing group stays verbatim", input: "NEAR(a b) AND (c)", want: "NEAR(a b) AND (c)"},
		{name: "NEAR call then a group is joined with AND", input: "NEAR(a b) (c)", want: "NEAR(a b) AND (c)"},
		{name: "NEAR call then a caret word and a group is per field", input: "NEAR(a b) ^foo (c)", want: `NEAR(a b) AND "foo"* AND (c)`},
		{name: "NEAR call with unicode terms then a group", input: "NEAR(über straße) (ä)", want: "NEAR(über straße) AND (ä)"},
		{name: "NEAR call with spaces before its paren then a group", input: "NEAR  (a b) (c)", want: "NEAR  (a b) AND (c)"},
		{name: "NEAR call then an unbalanced paren field is literal", input: "NEAR(a b) foo)", want: `NEAR(a b) AND "foo"*`},
		{name: "NEAR call then a colon path is literal", input: `NEAR(a b) c:\x\.. )`, want: `NEAR(a b) AND "c"* "x"* ".."*`},
		{name: "two NEAR calls are joined with AND", input: "NEAR(a b) NEAR(c d)", want: "NEAR(a b) AND NEAR(c d)"},
		{name: "NEAR calls around a keyword stay verbatim", input: "NEAR(a b) OR NEAR(c d)", want: "NEAR(a b) OR NEAR(c d)"},
		{name: "paren inside a quoted NEAR term does not close the call", input: `NEAR("a)" b) (c)`, want: `NEAR("a)" b) AND (c)`},
		{name: "keyword between operands is trusted", input: "foo AND bar", want: `"foo"* AND "bar"*`},
		{name: "dangling keyword is literal", input: "AND foo", want: `"AND"* "foo"*`},
		{name: "doubled keyword is literal", input: "foo AND AND bar", want: `"foo"* "AND"* "AND"* "bar"*`},
		{name: "keyword before a field without words is literal", input: "foo OR ,", want: `"foo"* "OR"*`},
		{name: "keyword after a field without words is literal", input: ", AND foo", want: `"AND"* "foo"*`},
		{name: "keyword before a bare star is literal", input: "foo NOT *", want: `"foo"* "NOT"*`},
		{name: "keyword before a lone closing paren is literal", input: "(foo) AND )", want: `(foo) AND "AND"*`},
		{name: "keyword after an open paren is literal", input: "( AND b)", want: `( "AND"* b)`},
		{name: "keyword across an empty slot is trusted", input: "foo AND , bar", want: `"foo"* AND "bar"*`},
		{name: "keywords meeting across an empty slot are literal", input: "foo AND , OR bar", want: `"foo"* "AND"* "OR"* "bar"*`},
		{name: "leading literal keyword across an empty slot is an operand", input: "OR , NOT foo", want: `"OR"* NOT "foo"*`},
		{name: "trailing literal keyword across an empty slot is an operand", input: `"foo bar" OR , OR`, want: `"foo bar" OR "OR"*`},
		{name: "balanced quoted phrase is trusted", input: `"foo bar"`, want: `"foo bar"`},
		{name: "quoted phrase prefix is trusted", input: `"foo bar"*`, want: `"foo bar"*`},
		{name: "unbalanced quote is literal", input: `"foo`, want: `"foo"*`},
		{name: "column filter is rewritten per word", input: "content:search", want: `content:("search"*)`},
		{name: "column filter keeps column case and splits value", input: "Title:foo,bar", want: `Title:("foo"* "bar"*)`},
		{name: "colon without a real column is literal", input: "http://example.com", want: `"http"* "//example.com"*`},
		{name: "column filter without words is literal", input: "title:,", want: `"title"*`},
		{name: "NEAR call is trusted verbatim", input: "NEAR(foo bar, 5)", want: "NEAR(foo bar, 5)"},
		{name: "lowercase keyword is an ordinary word", input: "foo and bar", want: `"foo"* "and"* "bar"*`},
		{name: "mixed-case keyword is an ordinary word", input: "foo Or bar", want: `"foo"* "Or"* "bar"*`},
		{name: "trailing keyword is literal", input: "foo NOT", want: `"foo"* "NOT"*`},
		{name: "combining mark splits the word", input: "e\u0301clair", want: `"e"* "clair"*`},
		{name: "emoji-only query is empty", input: "🙂🙂🙂", want: ""},
		{name: "no-break space separates words", input: "foo\u00a0bar", want: `"foo"* "bar"*`},
		{name: "quote inside a word splits it", input: `abc"def`, want: `"abc"* "def"*`},
		// Queries FTS5 would reject degrade field by field to literal words.
		{name: "lowercase NEAR call is literal", input: "near(a b)", want: `"near"* "a"* "b"*`},
		{name: "mixed-case NEAR call is literal", input: "Near(a b)", want: `"Near"* "a"* "b"*`},
		{name: "lowercase NEAR call with a trailing group is literal", input: "near(a b) (c)", want: `"near"* "a"* "b"* "c"*`},
		{name: "NEAR call with a comma between terms is literal", input: "NEAR(a, b)", want: `"NEAR"* "a"* "b"*`},
		{name: "NEAR call with a non-integer distance is literal", input: "NEAR(a b, x)", want: `"NEAR"* "a"* "b"* "x"*`},
		{name: "NEAR call holding a group is literal", input: "NEAR(a (b))", want: `"NEAR"* "a"* "b"*`},
		{name: "NEAR call holding a keyword is literal", input: "NEAR(a OR b)", want: `"NEAR"* "a"* "OR"* "b"*`},
		{name: "NEAR call holding a dangling keyword is literal", input: "NEAR(a AND )", want: `"NEAR"* "a"* "AND"*`},
		{name: "malformed NEAR call after a valid one is literal", input: "NEAR(a b) NEAR(c, d)", want: `NEAR(a b) AND "NEAR"* "c"* "d"*`},
		{name: "keyword opening a group is literal", input: "(NOT b)", want: `"NOT"* "b"*`},
		{name: "keyword closing a group is literal", input: "(a OR)", want: `"a"* "OR"*`},
		{name: "keyword alone in a group is literal", input: "(AND)", want: `"AND"*`},
		{name: "keyword prefix is literal", input: "NOT*", want: `"NOT"*`},
		{name: "keyword prefix after a word is literal", input: "foo NOT*", want: `"foo"* "NOT"*`},
		{name: "keyword in a group keeps an unrelated group literal", input: "(a) (NOT", want: `"a"* "NOT"*`},
		{name: "field of several quoted spans is literal", input: `"a"-"b"`, want: `"a"* "-"* "b"*`},
		{name: "quoted spans around an unknown column are literal", input: `"x"c:"y"`, want: `"x"* "c"* "y"*`},
		{name: "quoted spans FTS5 reads as one AND are trusted", input: `"a"b"c"`, want: `"a"b"c"`},
		{name: "NUL in a phrase is a separator", input: "\"a\x00b\"", want: `"a"* "b"*`},
		{name: "column name folded outside ASCII is literal", input: "\u212Aind:x", want: "\"\u212Aind\"* \"x\"*"},
		{name: "deepest group FTS5 can parse is trusted", input: strings.Repeat("(", 97) + "a" + strings.Repeat(")", 97), want: strings.Repeat("(", 97) + "a" + strings.Repeat(")", 97)},
		{name: "group too deep for FTS5's parser is literal", input: strings.Repeat("(", 98) + "a" + strings.Repeat(")", 98), want: `"a"*`},
		{name: "keyword chain too deep for FTS5's parser keeps the keywords", input: strings.Repeat("(a OR ", 33) + "b" + strings.Repeat(")", 33), want: strings.Repeat(`"a"* OR `, 33) + `"b"*`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildFuzzyQuery(tc.input); got != tc.want {
				t.Errorf("buildFuzzyQuery(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestParseSearchQuery_LiteralOnlyPerFieldKind(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "empty query has nothing to match", input: "", want: false},
		{name: "plain words", input: "foo bar", want: true},
		{name: "punctuation is split, not syntax", input: "it's bar,baz", want: true},
		{name: "punctuation-only query", input: ",", want: true},
		{name: "malformed operator falls back to literal", input: "report.v2*", want: true},
		{name: "lone paren falls back to literal", input: "(foo", want: true},
		{name: "dangling keyword falls back to literal", input: "AND foo", want: true},
		{name: "unbalanced quote falls back to literal", input: `"foo`, want: true},
		{name: "colon without a real column", input: "http://example.com", want: true},
		{name: "prefix operator", input: "foo*", want: false},
		{name: "one operator field among literals", input: "foo* bar", want: false},
		{name: "paren group", input: "(apple OR cherry) AND banana", want: false},
		{name: "keyword between operands", input: "foo AND bar", want: false},
		{name: "quoted phrase", input: `"foo bar"`, want: false},
		{name: "column filter", input: "content:search", want: false},
		{name: "NEAR call", input: "NEAR(foo bar, 5)", want: false},
		{name: "NEAR call with a trailing group", input: "NEAR(foo bar) (baz)", want: false},
		{name: "keyword next to a field without words falls back to literal", input: "foo OR ,", want: true},
		{name: "whitespace-only query", input: " \t ", want: false},
		{name: "emoji-only query has no words but is literal", input: "🙂", want: true},
		{name: "lowercase keyword is an ordinary word", input: "foo and bar", want: true},
		{name: "quote inside a word", input: `abc"def`, want: true},
		{name: "lowercase NEAR call falls back to literal", input: "near(a b)", want: true},
		{name: "malformed NEAR call falls back to literal", input: "NEAR(a, b)", want: true},
		{name: "keyword in a group falls back to literal", input: "(NOT b)", want: true},
		{name: "keyword prefix falls back to literal", input: "NOT*", want: true},
		{name: "field of several quoted spans falls back to literal", input: `"a"-"b"`, want: true},
		{name: "phrase with a NUL falls back to literal", input: "\"a\x00b\"", want: true},
		{name: "group too deep for FTS5 falls back to literal", input: strings.Repeat("(", 98) + "a" + strings.Repeat(")", 98), want: true},
		{name: "malformed NEAR call next to a valid one", input: "NEAR(a b) NEAR(c, d)", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSearchQuery(tc.input).literalOnly; got != tc.want {
				t.Errorf("parseSearchQuery(%q).literalOnly = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestParseSearchQuery_SplitsLiteralWordsByLength(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		wantSubstring []string
		wantShort     []string
	}{
		{name: "empty", input: ""},
		{name: "words keep their order", input: "syntax markdown", wantSubstring: []string{"syntax", "markdown"}},
		{name: "hyphenated word is one term", input: "Markdwon-Syntax", wantSubstring: []string{"Markdwon-Syntax"}},
		{name: "length counts runes, not bytes", input: "über äö", wantSubstring: []string{"über"}, wantShort: []string{"äö"}},
		{name: "three runes is a substring term", input: "abc", wantSubstring: []string{"abc"}},
		{name: "two-rune words are short terms", input: "go is fun", wantSubstring: []string{"fun"}, wantShort: []string{"go", "is"}},
		{name: "punctuation splits words", input: "it's bar,baz", wantSubstring: []string{"bar", "baz"}, wantShort: []string{"it", "s"}},
		{name: "punctuation-only query has no terms", input: ","},
		{name: "operator field contributes no terms", input: "foo* barbaz", wantSubstring: []string{"barbaz"}},
		{name: "keyword between operands contributes no terms", input: "foo AND bar", wantSubstring: []string{"foo", "bar"}},
		{name: "dangling keyword is a literal word", input: "AND foo", wantSubstring: []string{"AND", "foo"}},
		{name: "quoted phrase contributes no terms", input: `"foo bar" baz`, wantSubstring: []string{"baz"}},
		{name: "column filter contributes no terms", input: "content:search page", wantSubstring: []string{"page"}},
		{name: "NEAR call contributes no terms", input: "NEAR(foo bar, 5)"},
		{name: "whitespace only", input: " \t\n "},
		{name: "two-rune CJK word is a short term", input: "日本 日本語", wantSubstring: []string{"日本語"}, wantShort: []string{"日本"}},
		{name: "combining mark splits the word", input: "e\u0301clair", wantSubstring: []string{"clair"}, wantShort: []string{"e"}},
		{name: "token punctuation counts as word characters", input: "c++ ... #", wantSubstring: []string{"c++", "..."}, wantShort: []string{"#"}},
		{name: "emoji is dropped", input: "🙂 abc", wantSubstring: []string{"abc"}},
		{name: "literals around an operator field keep their order", input: "it's foo* barbaz", wantSubstring: []string{"barbaz"}, wantShort: []string{"it", "s"}},
		{name: "column filter value contributes no terms", input: "title:abc def", wantSubstring: []string{"def"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSearchQuery(tc.input)
			if !slices.Equal(got.substringTerms, tc.wantSubstring) {
				t.Errorf("parseSearchQuery(%q).substringTerms = %q, want %q", tc.input, got.substringTerms, tc.wantSubstring)
			}
			if !slices.Equal(got.shortTerms, tc.wantShort) {
				t.Errorf("parseSearchQuery(%q).shortTerms = %q, want %q", tc.input, got.shortTerms, tc.wantShort)
			}
		})
	}
}

// TestQueryTermCount_CountsSearchTermsPerFieldKind pins how many terms each
// kind of field adds to the count the search use case caps: every word that
// reaches FTS5 as something to match counts once, boolean keywords and the
// NEAR keyword itself don't.
func TestQueryTermCount_CountsSearchTermsPerFieldKind(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int
	}{
		{name: "empty", input: "", want: 0},
		{name: "whitespace only", input: " \t ", want: 0},
		{name: "plain words", input: "foo bar baz", want: 3},
		{name: "comma splits words", input: "a,b", want: 2},
		{name: "hyphenated word is one term", input: "foo-bar", want: 1},
		{name: "keyword between operands counts nothing", input: "x OR y", want: 2},
		{name: "dangling keyword is a literal word", input: "AND foo", want: 2},
		{name: "column filter counts its value words", input: "title:foo", want: 1},
		{name: "column filter with several value words", input: "title:foo,bar", want: 2},
		{name: "quoted phrase counts its words", input: `"a b"`, want: 2},
		{name: "operator field counts its barewords", input: "(apple OR cherry*) AND banana", want: 3},
		{name: "NEAR call counts its words but not NEAR or the distance", input: "NEAR(a b, 5)", want: 2},
		{name: "punctuation-only query", input: ",", want: 0},
		{name: "one-letter words each count", input: "a b c d", want: 4},
		{name: "every comma-separated word counts", input: "a,b,c,d,e,f,g,h,i,j,k,l,m", want: 13},
		{name: "dotted and slashed word is one term", input: "foo-bar-baz.v2/x", want: 1},
		{name: "each column filter counts its own words", input: "title:a title:b content:c,d", want: 4},
		{name: "unknown column counts as literal words", input: "nope:a,b", want: 3},
		{name: "nested groups count only barewords", input: "((a OR b) AND (c OR d*))", want: 4},
		{name: "AND inserted between groups counts nothing", input: "(a OR b) (c OR d) content:e", want: 5},
		{name: "prefix operators count their words", input: "a* b* c*", want: 3},
		{name: "long quoted phrase counts every word", input: `"a b c d e f g h i j k l m"`, want: 13},
		{name: "quoted phrase prefix counts its words", input: `"a b"*`, want: 2},
		{name: "unbalanced quote counts the literal words", input: `"a b c`, want: 3},
		{name: "NOT between operands counts nothing", input: "a NOT b", want: 2},
		{name: "doubled keyword counts as literal words", input: "a AND AND b", want: 4},
		{name: "mixed operators, filters and phrases", input: `(a OR b) NOT title:c,d "e f" g*`, want: 7},
		{name: "CJK runs count as one term each", input: "日本語 中文", want: 2},
		{name: "emoji are separators", input: "🙂foo🙂bar🙂", want: 2},
		{name: "NEAR with many words", input: "NEAR(a b c d e f g h i j k l m)", want: 13},
		{name: "NEAR with many words and a distance", input: "NEAR(a b c d e f g h i j k l, 10)", want: 12},
		{name: "phrase of circled numbers counts every token", input: `"① ② ③ ④ ⑤ ⑥ ⑦ ⑧ ⑨ ⑩ ⑪ ⑫ ⑬ ⑭ ⑮ ⑯ ⑰ ⑱ ⑲ ⑳"`, want: 20},
		{name: "phrase with superscript digits is one token", input: `"x²y²z²"`, want: 1},
		{name: "phrase with letter numbers and private use counts them", input: "\"Ⅻ \ue000\"", want: 2},
		{name: "NEAR call with circled numbers counts them", input: "NEAR(① ② ③)", want: 3},
		// U+19B0 is a letter in Go but a separator in SQLite's unicode61.
		{name: "literal word split by a unicode61 separator counts its tokens", input: strings.Repeat("aᦰbᦰ", 63) + "a", want: 127},
		{name: "quoted phrase split by a unicode61 separator counts its tokens", input: `"` + strings.Repeat("aᦰ", 126) + `a"`, want: 127},
		{name: "column filter split by a unicode61 separator counts its tokens", input: "title:" + strings.Repeat("aᦰ", 124) + "a", want: 125},
		{name: "operator field split by a unicode61 separator counts its tokens", input: "(" + strings.Repeat("aᦰ", 126) + "a*)", want: 127},
		{name: "NEAR call with a trailing group counts both", input: "NEAR(a b) (c)", want: 3},
		{name: "keyword next to a field without words is a literal word", input: "foo OR ,", want: 2},
		{name: "NEAR call split by a unicode61 separator counts its tokens", input: "NEAR(" + strings.Repeat("aᦰ", 120) + "a)", want: 121},
		{name: "lowercase NEAR call counts its literal words", input: "near(a b)", want: 3},
		{name: "malformed NEAR call counts NEAR as a word", input: "NEAR(a b c d e f g h i j k, x)", want: 13},
		{name: "keyword in a group counts as a word", input: "(NOT b)", want: 2},
		{name: "field of several quoted spans counts its literal words", input: `"a"-"b"`, want: 3},
		{name: "malformed NEAR call next to a valid one counts both", input: "NEAR(a b) NEAR(c, d)", want: 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := QueryTermCount(tc.input); got != tc.want {
				t.Errorf("QueryTermCount(%q) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
}

// BenchmarkParseSearchQuery measures parseSearchQuery on worst cases at the
// search use case's 256-rune cap and on 100,000-rune inputs, which core
// search has no cap against: the cost must grow linearly with the input.
// Groups too deep for FTS5 and fields of several quoted spans take the
// fallback parses.
func BenchmarkParseSearchQuery(b *testing.B) {
	shapes := []struct {
		name  string
		build func(n int) string // a query of about n runes
	}{
		{name: "nested groups", build: func(n int) string { return nested("(", "a", ")", n/2) }},
		{name: "nested OR groups", build: func(n int) string { return nested("(a OR ", "b", ")", n/7) }},
		{name: "open quote", build: func(n int) string { return strings.Repeat(`"`, n) }},
		{name: "phrases", build: func(n int) string { return strings.Repeat(`"a b" `, n/6) }},
		{name: "several quoted spans", build: func(n int) string { return strings.Repeat(`"a"-"b" `, n/8) }},
		{name: "NEAR calls", build: func(n int) string { return strings.Repeat("NEAR(a b, 5) ", n/13) }},
		{name: "unclosed NEAR calls", build: func(n int) string { return "NEAR(a b) " + strings.Repeat("NEAR(a ", n/7-2) + ")" }},
		{name: "words", build: func(n int) string { return strings.Repeat("a ", n/2) }},
		{name: "keywords around empty fields", build: func(n int) string { return strings.Repeat("a AND , ", n/8) }},
	}
	for _, runes := range []int{maxGeneratedQueryRunes, 100_000} {
		for _, s := range shapes {
			q := s.build(runes)
			b.Run(fmt.Sprintf("%s/%d runes", s.name, runes), func(b *testing.B) {
				for b.Loop() {
					parseSearchQuery(q)
				}
			})
		}
	}
}

// nested returns mid inside n levels of open and close.
func nested(open, mid, close string, n int) string {
	return strings.Repeat(open, n) + mid + strings.Repeat(close, n)
}

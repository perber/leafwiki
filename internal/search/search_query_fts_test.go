package search

import (
	"slices"
	"strings"
	"testing"
)

// TestFTS5Accepts_AgreesWithSQLite checks the replayed FTS5 parser against
// SQLite: every FTS5 construct, the checks of the parser's actions (column
// names, NEAR keyword, distance), and nesting on both sides of the parser
// stack limit for each kind of frame a group can sit in. A SQLite upgrade
// that changes the grammar or the stack depth fails here.
func TestFTS5Accepts_AgreesWithSQLite(t *testing.T) {
	tests := []struct {
		name  string
		match string
		want  bool
	}{
		{name: "bareword", match: "foo", want: true},
		{name: "implicit AND", match: `foo "bar baz"* qux`, want: true},
		{name: "keywords by precedence", match: "a OR b AND c NOT d", want: true},
		{name: "phrase joined with plus", match: `a + "b" * + c`, want: true},
		{name: "caret phrase", match: `^a b`, want: true},
		{name: "column filter", match: `title:a TITLE : "b"`, want: true},
		{name: "quoted column name", match: `"title":a`, want: true},
		{name: "excluded column", match: `-title:a`, want: true},
		{name: "column set", match: `{title content}:a -{kind}:b`, want: true},
		{name: "column group", match: `title:(a OR b) AND c`, want: true},
		{name: "column group next to a phrase", match: `a title:(b)`, want: false},
		{name: "unknown column", match: `nope:a`, want: false},
		{name: "column outside ASCII case folding", match: "Kind:a", want: false},
		{name: "column of a caret phrase", match: `^title:a`, want: false},
		{name: "column of a joined phrase", match: `a+title:b`, want: false},
		{name: "empty column set", match: `{}:a`, want: false},
		{name: "NEAR call", match: `NEAR(a b+c* "d", 10)`, want: true},
		{name: "NEAR call after a column filter", match: `title:NEAR(a b)`, want: true},
		{name: "NEAR call with spaces before its paren", match: "NEAR \t(a b)", want: true},
		{name: "lowercase NEAR", match: "near(a b)", want: false},
		{name: "quoted NEAR", match: `"NEAR"(a b)`, want: false},
		{name: "NEAR call without phrases", match: "NEAR()", want: false},
		{name: "NEAR call with a comma between phrases", match: "NEAR(a, b)", want: false},
		{name: "NEAR call with a word as distance", match: "NEAR(a b, x)", want: false},
		{name: "NEAR call with a quoted distance", match: `NEAR(a b, "5")`, want: false},
		{name: "NEAR call holding a group", match: "NEAR(a (b))", want: false},
		{name: "NEAR call holding a keyword", match: "NEAR(a OR b)", want: false},
		{name: "NEAR call holding a caret", match: "NEAR(^a b)", want: false},
		{name: "group then phrase", match: "(a) b", want: false},
		{name: "phrase then group", match: "a (b)", want: false},
		{name: "dangling keyword", match: "a AND", want: false},
		{name: "keyword prefix", match: "NOT*", want: false},
		{name: "unbalanced paren", match: "(a", want: false},
		{name: "unterminated string", match: `"a`, want: false},
		{name: "punctuation outside the grammar", match: "a.b", want: false},
		{name: "vertical tab is no whitespace", match: "a\vb", want: false},
		{name: "several quoted spans", match: `"a"-"b"`, want: false},
		{name: "NUL byte", match: "\"a\x00b\"", want: false},
		{name: "empty", match: "", want: false},
	}
	for _, depth := range []struct {
		name     string
		pre, mid string
		post     string
		max      int
	}{
		{name: "nested groups", pre: "(", mid: "a", post: ")", max: 97},
		{name: "nested OR groups", pre: "(a OR ", mid: "b", post: ")", max: 32},
		{name: "groups after AND", pre: "a AND (", mid: "b", post: ")", max: 32},
		{name: "groups after a keyword chain", pre: "a OR b AND c NOT (", mid: "d", post: ")", max: 13},
		{name: "nested column groups", pre: "(title:(", mid: "a", post: "))", max: 24},
		{name: "nested groups around a joined phrase", pre: "(", mid: "title:a+b*", post: ")", max: 93},
		{name: "nested groups around a NEAR call", pre: "(", mid: "NEAR(a b+c*, 5)", post: ")", max: 92},
	} {
		for _, k := range []int{depth.max, depth.max + 1} {
			tests = append(tests, struct {
				name  string
				match string
				want  bool
			}{
				name:  depth.name + " " + strings.Repeat("I", k-depth.max+1),
				match: strings.Repeat(depth.pre, k) + depth.mid + strings.Repeat(depth.post, k),
				want:  k == depth.max,
			})
		}
	}
	db := openFTS5Schema(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := fts5Accepts(tc.match); got != tc.want {
				t.Errorf("fts5Accepts(%q) = %v, want %v", tc.match, got, tc.want)
			}
			if tc.match == "" || strings.ContainsRune(tc.match, 0) {
				return
			}
			if err := matchFTS5(t, db, tc.match); (err == nil) != tc.want {
				t.Errorf("SQLite on MATCH %q: error %v, want accepted = %v", tc.match, err, tc.want)
			}
		})
	}
}

// TestFTS5Accepts_AgreesWithSQLiteOnGeneratedInput checks fts5Accepts
// against SQLite on generated queries and the package's test literals sent
// to MATCH as they are.
func TestFTS5Accepts_AgreesWithSQLiteOnGeneratedInput(t *testing.T) {
	db := openFTS5Schema(t)
	inputs := slices.Concat(newSearchQueryGenerator(propertyQuerySeed).queries(5000), searchTestStringLiterals(t, "."))
	for _, s := range inputs {
		if strings.ContainsRune(s, 0) {
			continue
		}
		if err := matchFTS5(t, db, s); fts5Accepts(s) != (err == nil) {
			t.Errorf("fts5Accepts(%q) = %v, SQLite error %v", s, fts5Accepts(s), err)
		}
	}
}

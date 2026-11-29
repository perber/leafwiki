package search

// The query generator and the query sources shared by the property test,
// the fuzz seeds and the differential dump. Nothing here touches parser
// internals, only test data and the standard library, so the file can be
// copied into an older or newer checkout and produce the same queries.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// searchTestStringLiterals returns every distinct string literal of up to
// maxGeneratedQueryRunes runes in the _test.go files of dir, sorted: the
// inputs of the package's test tables, plus expected values and page
// texts, which make fine queries too.
func searchTestStringLiterals(tb testing.TB, dir string) []string {
	tb.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		tb.Fatalf("list test files in %s: %v", dir, err)
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range files {
		parsed, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			tb.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && s != "" && utf8.RuneCountInString(s) <= maxGeneratedQueryRunes {
				seen[s] = true
			}
			return true
		})
	}
	literals := make([]string, 0, len(seen))
	for s := range seen {
		literals = append(literals, s)
	}
	slices.Sort(literals)
	return literals
}

// maxGeneratedQueryRunes is the longest query the generator produces: the
// search use case rejects anything longer (maxQueryRunes in
// internal/wiki/search), so longer input never reaches parseSearchQuery.
const maxGeneratedQueryRunes = 256

// searchQueryFieldKinds is one representative field per kind of input the
// parser tells apart: literal words (plain, with token punctuation, with an
// apostrophe, non-ASCII), prefixes, phrases (empty, with an escaped quote,
// half-open), column filters (real, upper-case, empty, unknown), keywords
// in upper and lower case, NEAR calls (valid and malformed), groups
// (balanced, half-open, around a keyword) and punctuation-only fields. Every
// sequence of up to three of them runs through the differential dump.
var searchQueryFieldKinds = []string{
	"foo", "über", "it's", "report-final.v2", "foo*",
	`"foo bar"`, `""`, `"a""b"`, `"foo`, `bar"`,
	"title:foo", "PAGEID:x", "title:", "unknown:foo",
	"AND", "OR", "NOT", "and", "near",
	"NEAR(foo bar)", "NEAR(foo bar, 5)", "near(a b)", "NEAR(a, b)", "NEAR(a (b))", "NEAR(a OR b)",
	"(foo)", "(foo", "bar)", "(NOT b)", "NOT*",
	"-x", ",", "😀",
}

// searchQueryExtraFields widens the generator's alphabet beyond
// searchQueryFieldKinds with the remaining shapes worth combining: the other
// column names, more NEAR and group variants, single punctuation
// characters and pasted text like URLs, Windows paths and times.
var searchQueryExtraFields = []string{
	"a*", "bar", "straße", "Markdown-Syntax", "10:30", "http://example.com", `c:\Users\foo`,
	`"x :("`, `"y)"*`, `"""`, `"`, `"foo bar"*`,
	"TITLE:bar", "content:a,b", ":foo", "or", "not", "Near(a b)", "nEaR (a b)",
	"NEAR(a b, x)", "NEAR(a b, 99999999999)", "NEAR(a)", "NEAR(", "NEAR()", "NEAR(a b,)",
	"(a OR)", "(AND)", "((a", "b))", "(foo*)", "(", ")", "()",
	"#t", "^f", ":", "'", ".", "+", "_", "*",
}

// searchQueryNoiseRunes are the runes random noise fields are drawn from:
// word characters, every character with a meaning in FTS5 syntax, the
// tokenizer's extra token characters, non-ASCII letters, an emoji and
// whitespace inside a field.
var searchQueryNoiseRunes = []rune("abcXYZ019_-./#+:,'\"()*^{}äöüßéñ😀\t")

// searchQuerySeparators join generated fields. Most are a space; the empty
// separator glues two fields into one ("foo*bar", `"a"-x`).
var searchQuerySeparators = []string{" ", " ", " ", " ", "\t", "\r\n", "  ", ""}

// searchQueryGenerator produces a deterministic stream of search queries
// from a fixed seed: a few fields from the field alphabet, now and then a
// field of random noise, joined by random separators and cut to
// maxGeneratedQueryRunes runes.
type searchQueryGenerator struct {
	rng      *rand.Rand
	alphabet []string
}

// newSearchQueryGenerator returns a generator whose stream depends only on
// seed, so a run on main and one on a branch see the same queries.
func newSearchQueryGenerator(seed uint64) *searchQueryGenerator {
	alphabet := slices.Concat(searchQueryFieldKinds, searchQueryExtraFields, searchQueryColumnFilters)
	return &searchQueryGenerator{rng: rand.New(rand.NewPCG(seed, seed^0x5eed)), alphabet: alphabet}
}

// searchQueryColumnFilters is a filter for every column of the pages
// table, sorted. It is spelled out rather than built from searchColumns so
// the generated stream stays the same on both sides of a differential dump.
var searchQueryColumnFilters = []string{
	"content:foo", "filepath:foo", "headings:foo", "kind:foo", "pageid:foo", "path:foo", "title:foo",
}

// next returns the next query of the stream.
func (g *searchQueryGenerator) next() string {
	var b strings.Builder
	fields := 1 + g.rng.IntN(8)
	for i := range fields {
		if i > 0 {
			b.WriteString(searchQuerySeparators[g.rng.IntN(len(searchQuerySeparators))])
		}
		if g.rng.IntN(7) == 0 {
			b.WriteString(g.noise())
		} else {
			b.WriteString(g.alphabet[g.rng.IntN(len(g.alphabet))])
		}
	}
	return truncateRunes(b.String(), maxGeneratedQueryRunes)
}

// queries returns the next n queries of the stream.
func (g *searchQueryGenerator) queries(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = g.next()
	}
	return out
}

// noise returns one to six random runes from searchQueryNoiseRunes.
func (g *searchQueryGenerator) noise() string {
	n := 1 + g.rng.IntN(6)
	runes := make([]rune, n)
	for i := range runes {
		runes[i] = searchQueryNoiseRunes[g.rng.IntN(len(searchQueryNoiseRunes))]
	}
	return string(runes)
}

// truncateRunes cuts s to at most n runes.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

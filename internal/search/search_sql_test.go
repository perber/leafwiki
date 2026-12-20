package search

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestSearchTiers_MatchExpressions pins the MATCH arguments of the rank
// tiers, best tier first. They are built only from splitIntoIndexWords output,
// so quotes, apostrophes and SQL punctuation can never reach them as syntax.
func TestSearchTiers_MatchExpressions(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "empty query has no tier", input: ""},
		{name: "single word has only the whole-word tier", input: "pi", want: []string{`"pi"`}},
		{name: "two words add the last-word-prefix tier", input: "pi setup", want: []string{`"pi" "setup"`, `"pi" "setup"*`}},
		{name: "only the last word gets the prefix", input: "a b c", want: []string{`"a" "b" "c"`, `"a" "b" "c"*`}},
		// FTS5 ANDs a repeated term, so a page needs the word only once:
		// "Raspberry Pi Setup" has set only as a prefix of setup, which
		// leaves it in the last tier.
		{name: "a repeated word stays in every tier", input: "set pi set", want: []string{`"set" "pi" "set"`, `"set" "pi" "set"*`}},
		{name: "apostrophe splits words", input: "it's", want: []string{`"it" "s"`, `"it" "s"*`}},
		{name: "quote inside a word splits it", input: `abc"def`, want: []string{`"abc" "def"`, `"abc" "def"*`}},
		{name: "unbalanced quote is literal", input: `"pi`, want: []string{`"pi"`}},
		{name: "SQL punctuation is dropped", input: `pi'); DROP TABLE pages;--`,
			want: []string{`"pi" "DROP" "TABLE" "pages"`, `"pi" "DROP" "TABLE" "pages"*`}},
		{name: "emoji is a word", input: "pi 🚀", want: []string{`"pi" "🚀"`, `"pi" "🚀"*`}},
		{name: "punctuation-only query has no tier", input: ","},
		{name: "prefix operator has no tier", input: "pi*"},
		{name: "quoted phrase has no tier", input: `"pi"`},
		{name: "column filter has no tier", input: "title:pi"},
		{name: "keyword between operands has no tier", input: "pi OR x"},
		{name: "lowercase keyword is a tier word", input: "pi and setup", want: []string{`"pi" "and" "setup"`, `"pi" "and" "setup"*`}},
		{name: "one operator field disables the tier for the whole query", input: "pi* setup"},
		{name: "NEAR call has no tier", input: "NEAR(pi setup, 5)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The title and headings tiers repeat these words under a column
			// filter (TestSearchTiers_LiteralQuery_ListsTitleAndHeadingsTiersFirst); this compares the
			// tiers over every column.
			var got []string
			for _, tier := range searchTiers(parseSearchQuery(tc.input)) {
				expr := tier.args[0].(string)
				if len(tier.args) == 1 && !tier.substring && !strings.HasPrefix(expr, "title : ") && !strings.HasPrefix(expr, "headings : ") {
					got = append(got, expr)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("searchTiers(%q) MATCH expressions = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSearchTiers_LiteralQuery_ListsTitleAndHeadingsTiersFirst(t *testing.T) {
	type tier struct {
		args      []interface{}
		substring bool
	}
	tests := []struct {
		input string
		want  []tier
	}{
		{input: "pi", want: []tier{
			{args: []interface{}{`title : ("pi")`, "pi"}},
			{args: []interface{}{`title : ("pi")`}},
			{args: []interface{}{`title : ("pi"*)`}},
			{args: []interface{}{`headings : ("pi")`}},
			{args: []interface{}{`headings : ("pi"*)`}},
			{args: []interface{}{`"pi"`}},
		}},
		{input: "  Pi   Setup ", want: []tier{
			{args: []interface{}{`title : ("Pi" "Setup")`, "Pi Setup"}},
			{args: []interface{}{`title : ("Pi" "Setup")`}},
			{args: []interface{}{`title : ("Pi" "Setup"*)`}},
			{args: []interface{}{`title : ("Pi"* "Setup"*)`}},
			{args: []interface{}{`title : ("Setup")`, `title : ("Pi"*)`}, substring: true},
			{args: []interface{}{`headings : ("Pi" "Setup")`}},
			{args: []interface{}{`headings : ("Pi"* "Setup"*)`}},
			{args: []interface{}{`"Pi" "Setup"`}},
			{args: []interface{}{`"Pi" "Setup"*`}},
		}},
		// A three-rune word gets no title substring tier.
		{input: "set", want: []tier{
			{args: []interface{}{`title : ("set")`, "set"}},
			{args: []interface{}{`title : ("set")`}},
			{args: []interface{}{`title : ("set"*)`}},
			{args: []interface{}{`headings : ("set")`}},
			{args: []interface{}{`headings : ("set"*)`}},
			{args: []interface{}{`"set"`}},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			var got []tier
			for _, st := range searchTiers(parseSearchQuery(tc.input)) {
				got = append(got, tier{args: st.args, substring: st.substring})
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("searchTiers(%q) =\n  %v\nwant\n  %v", tc.input, got, tc.want)
			}
		})
	}
}

// A substring tier is also evaluated over the contentless pages_trigram, so
// its condition may refer to the row by rowid only.
func TestSearchTiers_SubstringTiers_ReferToTheRowByRowidOnly(t *testing.T) {
	for _, q := range []string{"syntax", "git syntax", "pi markdown syntax"} {
		for _, tier := range searchTiers(parseSearchQuery(q)) {
			if !tier.substring {
				continue
			}
			for _, part := range strings.Split(tier.cond, ") AND ") {
				if !strings.HasPrefix(part, "rowid IN (SELECT ") {
					t.Errorf("searchTiers(%q): substring tier cond %q refers to the row other than by rowid", q, tier.cond)
				}
			}
		}
	}
}

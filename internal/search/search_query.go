package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// minSubstringTermRunes is the shortest literal word that also counts as a
// substring term: a trigram index cannot match anything shorter.
const minSubstringTermRunes = 3

// searchQuery is raw user search input parsed into an FTS5 MATCH argument
// plus the literal words it was built from.
type searchQuery struct {
	// raw is the trimmed user input.
	raw string
	// fts is the FTS5 MATCH argument; "" when there is nothing to match.
	fts string
	// literalOnly is true when every field went through the literal path:
	// no trusted operator, keyword, quoted phrase, column filter or NEAR
	// call. An empty query is not literalOnly.
	literalOnly bool
	// substringTerms are the literal words of at least
	// minSubstringTermRunes runes, in query order.
	substringTerms []string
	// shortTerms are the literal words shorter than that, in query order.
	shortTerms []string
	// literalWords are all literal words, in query order, whatever their
	// length. searchTiers builds the rank tiers from them.
	literalWords []string
	// termCount is the number of words the query asks FTS5 to match, over
	// every kind of field; boolean keywords and the NEAR keyword don't
	// count. QueryTermCount exposes it so callers can cap the query's cost.
	termCount int
}

// QueryTermCount returns the number of search terms q parses into: each
// literal word, each word of a quoted phrase or column filter value and each
// bareword of an operator field counts once, AND/OR/NOT and NEAR don't.
// Every term is one more MATCH the index has to evaluate, so this is the
// measure to cap a query by, not its length.
func QueryTermCount(q string) int {
	return parseSearchQuery(q).termCount
}

// buildFuzzyQuery turns raw user search input into an FTS5 MATCH argument.
func buildFuzzyQuery(q string) string {
	return parseSearchQuery(q).fts
}

// parseSearchQuery turns raw user search input into a searchQuery: it lexes
// the query into fields, parses them into nodes (search_query_parse.go) and
// renders those into the MATCH argument (search_query_fts.go).
//
// Each field is classified on its own rather than trusting or quoting the
// whole query at once (github.com/perber/leafwiki/issues/1577), so one
// field's operator syntax can't vouch for another field's stray
// punctuation. A field that would make FTS5 reject the query becomes
// literal words; fts5Accepts checks the rendered argument, and a parse
// that trusts less syntax runs when it fails, down to literal words only.
func parseSearchQuery(q string) searchQuery {
	q = strings.TrimSpace(q)
	if q == "" {
		return searchQuery{}
	}
	fields := lexQueryFields(q)
	// A query that is one valid NEAR call is sent as it is.
	if len(fields) == 1 && fields[0].near && len(fields[0].text) == len(q) && fts5Accepts(q) {
		return searchQuery{fts: normalizeSyntax(q), termCount: nearCallTermCount(q)}
	}
	var nodes []queryNode
	var fts string
	for level := trustAll; level <= trustNothing; level++ {
		nodes = parseQueryNodes(fields, level)
		if fts = renderFTS5(nodes); fts == "" || fts5Accepts(fts) {
			break
		}
	}
	parsed := searchQuery{raw: q, fts: fts, literalOnly: true}
	for _, n := range nodes {
		parsed.termCount += n.terms
		if n.kind != nodeLiteral {
			parsed.literalOnly = false
			continue
		}
		parsed.literalWords = append(parsed.literalWords, n.words...)
		for _, w := range n.words {
			if utf8.RuneCountInString(w) >= minSubstringTermRunes {
				parsed.substringTerms = append(parsed.substringTerms, w)
			} else {
				parsed.shortTerms = append(parsed.shortTerms, w)
			}
		}
	}
	return parsed
}

// nearCallTermCount counts the terms of a NEAR(...) call q: the tokens
// between the parentheses, without the NEAR keyword and without a trailing
// ", <distance>".
func nearCallTermCount(q string) int {
	inner := q[strings.Index(q, "(")+1 : strings.LastIndex(q, ")")]
	if comma := strings.LastIndex(inner, ","); comma >= 0 {
		distance := strings.TrimSpace(inner[comma+1:])
		if distance != "" && strings.Trim(distance, "0123456789") == "" {
			inner = inner[:comma]
		}
	}
	return countTokenizerTokens(inner)
}

// countWordsTokens counts the tokens FTS5 makes of words from
// splitIntoIndexWords. Usually one per word, but a word can hold a rune Go
// calls a letter and unicode61 splits on (see unicode61Separators).
func countWordsTokens(words []string) int {
	n := 0
	for _, w := range words {
		n += countTokenizerTokens(w)
	}
	return n
}

// countTokenizerTokens counts the tokens the pages table's unicode61
// tokenizer makes of text sent to FTS5 (a word, a quoted phrase, a NEAR
// call), by the tokenizer's own classes (see isTokenizerTokenRune).
func countTokenizerTokens(text string) int {
	n := 0
	inToken := false
	for _, r := range text {
		if isCombiningDiacritic(r) {
			continue
		}
		isToken := isTokenizerTokenRune(r)
		if isToken && !inToken {
			n++
		}
		inToken = isToken
	}
	return n
}

// unicode61Separators are the runes Go's Unicode tables call letters,
// numbers or symbols but the unicode61 tokenizer compiled into modernc.org/sqlite
// splits on: its tables predate the Unicode version that reclassified them
// (New Tai Lue vowel signs, Vedic signs, a Canadian syllabics sign). The term count must split there
// too, or "aᦰbᦰa…" counts as one term while FTS5 matches every letter.
// TestIsTokenizerTokenRune_AgreesWithUnicode61 checks this list against the
// real tokenizer, so a Go or SQLite upgrade that shifts it fails the test.
var unicode61Separators = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x166D, Hi: 0x166D, Stride: 1},
		{Lo: 0x19B0, Hi: 0x19C0, Stride: 1},
		{Lo: 0x19C8, Hi: 0x19C9, Stride: 1},
		{Lo: 0x1CF2, Hi: 0x1CF3, Stride: 1},
	},
}

// isTokenizerTokenRune reports whether the pages table's unicode61
// tokenizer keeps r inside a token rather than splitting on it. It may call
// a rune a separator that unicode61 keeps (unassigned code points, combining
// marks): that only makes the term count too high, never too low.
func isTokenizerTokenRune(r rune) bool {
	if strings.ContainsRune(searchTokenChars, r) {
		return true
	}
	if r >= utf8.RuneSelf && strings.ContainsRune(searchSeparators, r) {
		return false
	}
	return unicode.In(r, unicode.L, unicode.N, unicode.Co, unicode.So) && !unicode.Is(unicode61Separators, r) || isSkinTone(r)
}

// isSkinTone reports whether r is an emoji skin tone modifier. Unicode calls it
// a modifier symbol, but the tokenizer's tables are older than it and keep
// every character they don't know.
func isSkinTone(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

// isBarewordRune reports whether r may appear in an unquoted FTS5 bareword.
// The tokenizer's searchTokenChars (- . / # +) are deliberately not
// included: they are word characters for indexing but not valid query
// syntax.
func isBarewordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// isWellFormedOperatorField reports whether f consists only of barewords,
// prefix markers and parentheses in a shape FTS5 accepts: "(" only at the
// start or after another "(", "*" only directly after a word, ")" only after
// a word, "*" or ")", and nothing following ")" except another ")".
func isWellFormedOperatorField(f string) bool {
	var prev rune // 0 = start of field
	for _, r := range f {
		switch {
		case r == '*':
			if !isBarewordRune(prev) {
				return false
			}
		case r == '(':
			if prev != 0 && prev != '(' {
				return false
			}
		case r == ')':
			if !isBarewordRune(prev) && prev != '*' && prev != ')' {
				return false
			}
		case isBarewordRune(r):
			if prev == '*' || prev == ')' {
				return false
			}
		default:
			return false
		}
		prev = r
	}
	return true
}

// quoteWordsAsPrefixTerms wraps each word as its own quoted-phrase-prefix
// match ("word"*) and joins them with a space (FTS5's implicit AND). Since
// each word came from splitIntoIndexWords, none of them can contain a
// quote, comma, or apostrophe, so no escaping is needed here.
func quoteWordsAsPrefixTerms(words []string) string {
	return quoteWords(words, "*")
}

// searchTokenChars is the punctuation that is part of a word rather than a
// separator for the pages table's tokenizer, so "report-final.v2" is one word.
const searchTokenChars = "-_/+#."

// searchSeparators are symbols that end a word although the tokenizer keeps
// symbols in general (pagesTokenizer), because they stand between words rather
// than for one: "20°C", "Foo™", tables and trees drawn with box characters,
// menu paths with arrows ("File▶Save", "A➜B").
var searchSeparators = func() string {
	var b strings.Builder
	b.WriteString("©®°™№")
	for _, block := range [][2]rune{
		{0x2500, 0x25FF},                   // box drawing, block elements, geometric shapes
		{0x2794, 0x2794}, {0x2798, 0x27BE}, // dingbat arrows
	} {
		for r := block[0]; r <= block[1]; r++ {
			b.WriteRune(r)
		}
	}
	return b.String()
}()

// pagesTokenizer is the tokenize option of the pages table: unicode61 with
// symbols (So, where the emoji are) as word characters, so that they can be
// searched for. isTokenizerTokenRune describes the same classes in Go.
var pagesTokenizer = "unicode61 categories 'L* N* Co So' separators '" + searchSeparators + "' tokenchars '" + searchTokenChars + "'"

// isFTS5Keyword reports whether f is a boolean-operator keyword. Only the
// upper-case forms count, because FTS5 itself only accepts upper-case
// operators: a lowercase "and" or "or" is an ordinary word to search for. Callers
// must also confirm it sits between two real operands (see
// resolveKeywords) before trusting it — FTS5's AND/OR/NOT are binary
// operators, so a dangling "AND"/"OR"/"NOT" with no left or right neighbor
// is itself a syntax error, not valid-but-unusual syntax.
func isFTS5Keyword(f string) bool {
	switch f {
	case "AND", "OR", "NOT":
		return true
	default:
		return false
	}
}

// searchColumns are the pages FTS5 table's real column names, lowercased,
// against which a field's "col:" prefix is validated before trusting it as
// an FTS5 column filter (see isSearchColumn). FTS5 column-name
// matching is case-insensitive, so column names are compared lowercased.
var searchColumns = map[string]bool{
	"path":     true,
	"filepath": true,
	"pageid":   true,
	"kind":     true,
	"title":    true,
	"headings": true,
	"content":  true,
}

// isBalancedQuotedField reports whether f is a complete, balanced quoted
// FTS5 phrase — e.g. `"foo bar"` or `"foo bar"*` — as opposed to a
// lone/unbalanced " that only looks like the start of one.
func isBalancedQuotedField(f string) bool {
	body := strings.TrimSuffix(f, "*")
	if len(body) < 2 || !strings.HasPrefix(body, `"`) || !strings.HasSuffix(body, `"`) {
		return false
	}
	inner := body[1 : len(body)-1]
	return strings.Count(inner, `"`)%2 == 0
}

// quoteWords quotes each word as an FTS5 string and appends suffix ("" or
// "*"), space-separated, which FTS5 reads as AND. The words come from
// splitIntoIndexWords and can't contain a quote, so they need no escaping.
func quoteWords(words []string, suffix string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = `"` + w + `"` + suffix
	}
	return strings.Join(quoted, " ")
}

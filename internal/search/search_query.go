package search

import (
	"fmt"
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

// parseSearchQuery turns raw user search input into a searchQuery.
//
// It classifies each whitespace-separated field independently rather than
// making one all-or-nothing trust decision for the whole query string. The
// earlier whole-query approach (github.com/perber/leafwiki/issues/1577)
// trusted the *entire* query as deliberate FTS5 syntax the moment it saw an
// operator character (*, (, ), :, AND, OR) anywhere in it — so a query like
// `foo* bar,baz` or `it's* thing` still reached SQLite with an unescaped
// comma or apostrophe in the other field and failed with an FTS5 syntax
// error. Classifying field-by-field means one field's operator syntax can
// no longer vouch for a different field's stray punctuation.
func parseSearchQuery(q string) searchQuery {
	q = strings.TrimSpace(q)
	if q == "" {
		return searchQuery{}
	}

	// A NEAR(...) proximity call is the one FTS5 construct whose syntax
	// genuinely spans multiple whitespace-separated fields tied together
	// by punctuation (NEAR(term1 term2, distance)) — per-field
	// classification below would treat "term2," and "distance)" as two
	// unrelated fields and strip the comma the call's own grammar requires,
	// silently breaking it instead of erroring. Trusting the whole call
	// verbatim when it's shaped like one preserves this narrow,
	// already-supported case exactly as it worked before this function
	// existed.
	nearEnd := nearCallEnd(q)
	if nearEnd == len(q) {
		return searchQuery{fts: q, termCount: nearCallTermCount(q)}
	}
	// A query that starts with a NEAR call and ends in ")" after something
	// else ("NEAR(a b) AND (c)", "NEAR(a b) foo)") is classified per field,
	// with each NEAR call kept whole as one trusted field, so the rest can't
	// get unbalanced parens or a bogus column past FTS5 on the NEAR call's
	// trust.
	groupNear := nearEnd > 0 && strings.HasSuffix(q, ")")

	fields := splitFTS5AwareFields(q, groupNear)
	// Keywords are resolved after every other field is sanitized, in two
	// steps. First a keyword at either end of the query or next to another
	// keyword is a literal word. The others then need a real operand on each
	// side among the sanitized fields, where those literal keywords count as
	// operands (see hasRealOperandNeighbors).
	results := make([]fieldResult, len(fields))
	for i, f := range fields {
		switch {
		case groupNear && nearCallEnd(f) == len(f):
			results[i] = fieldResult{fts: f, terms: nearCallTermCount(f), trusted: true}
		case isFTS5Keyword(f):
			if !hasRawOperandNeighbors(fields, i) {
				results[i] = literalField(f)
			}
		default:
			results[i] = classifyField(fields, i)
		}
	}
	trustedKeyword := make([]bool, len(fields))
	for i, f := range fields {
		if isFTS5Keyword(f) && results[i].fts == "" {
			trustedKeyword[i] = hasRealOperandNeighbors(fields, results, i)
		}
	}
	for i, f := range fields {
		if !isFTS5Keyword(f) || results[i].fts != "" {
			continue
		}
		if trustedKeyword[i] {
			results[i] = fieldResult{fts: f, trusted: true}
		} else {
			results[i] = literalField(f)
		}
	}

	parsed := searchQuery{raw: q, literalOnly: true}
	sanitized := make([]string, len(fields))
	for i, r := range results {
		sanitized[i] = r.fts
		parsed.termCount += r.terms
		if r.trusted {
			parsed.literalOnly = false
			continue
		}
		parsed.literalWords = append(parsed.literalWords, r.words...)
		for _, w := range r.words {
			if utf8.RuneCountInString(w) >= minSubstringTermRunes {
				parsed.substringTerms = append(parsed.substringTerms, w)
			} else {
				parsed.shortTerms = append(parsed.shortTerms, w)
			}
		}
	}
	parsed.fts = joinSanitizedFields(sanitized)
	return parsed
}

// fieldResult is one field of a query as it goes to FTS5: its sanitized
// text, the search terms it adds (see QueryTermCount), whether it is trusted
// syntax and, for literal text, its index words.
type fieldResult struct {
	fts     string
	terms   int
	trusted bool
	words   []string
}

// classifyField sanitizes fields[i], which is neither a boolean keyword nor
// a grouped NEAR call: trusted FTS5 syntax as returned by trustedFTS5Field,
// literal text otherwise.
func classifyField(fields []string, i int) fieldResult {
	if trusted, terms, ok := trustedFTS5Field(fields, i); ok {
		return fieldResult{fts: trusted, terms: terms, trusted: true}
	}
	return literalField(fields[i])
}

// literalField sanitizes f as literal text: it splits f into the same
// "words" the pages table's tokenizer would (see splitIntoIndexWords) and
// ANDs together a quoted-prefix match for each one, rather than quoting the
// whole field as a single phrase. A single quoted phrase would need FTS5 to
// treat the words on either side of the dropped punctuation as consecutive
// token positions, which does not hold for every separator character —
// SQLite's unicode61 tokenizer does not leave "it" and "s" (from "it's") at
// adjacent positions the way it does for, say, a comma, so a `"it's"` phrase
// query fails to match content containing "it's" even though both tokenize
// the same way. AND-ing independent terms doesn't depend on that adjacency
// at all.
func literalField(f string) fieldResult {
	words := splitIntoIndexWords(f)
	return fieldResult{fts: quoteWordsAsPrefixTerms(words), terms: countWordsTokens(words), words: words}
}

// joinSanitizedFields joins the sanitized fields with a space (FTS5's
// implicit AND), except at a parenthesized group boundary: FTS5 has no
// implicit AND next to a group, so `(foo) bar`, `foo (bar)` and a rewritten
// column filter like `foo col:("bar"*)` are syntax errors. There it writes
// an explicit AND, unless one side already is a keyword or the left side is
// an open parenthesis ("( (a))"). Empty fields (literal text without index
// words) are dropped, so the AND never dangles and a query of nothing but
// such fields joins to "" rather than to whitespace, which FTS5 rejects.
func joinSanitizedFields(fields []string) string {
	var b strings.Builder
	prev := ""
	for _, f := range fields {
		if f == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		if needsExplicitAnd(prev, f) {
			b.WriteString("AND ")
		}
		b.WriteString(f)
		prev = f
	}
	return b.String()
}

// needsExplicitAnd reports whether two consecutive non-empty sanitized
// fields meet at a group boundary that FTS5 cannot juxtapose (see
// joinSanitizedFields). left is "" for the first field.
func needsExplicitAnd(left, right string) bool {
	if left == "" || isFTS5Keyword(left) || isFTS5Keyword(right) || strings.HasSuffix(left, "(") {
		return false
	}
	return strings.HasSuffix(left, ")") || strings.HasPrefix(right, "(") || isRewrittenColumnFilter(right)
}

// isRewrittenColumnFilter reports whether f is the output of
// rewriteColumnFilterField, which always starts with `col:(`.
func isRewrittenColumnFilter(f string) bool {
	idx := strings.Index(f, ":(")
	return idx > 0 && searchColumns[strings.ToLower(f[:idx])]
}

// nearCallEnd returns the length of the FTS5 NEAR(...) proximity call s
// starts with ("NEAR", optional whitespace, then "(" up to the ")" matching
// it), or 0 when s doesn't start with a complete one. Parentheses inside a
// "double-quoted span" don't count. It is a shape check, not a syntax
// guarantee: just enough to single out this specific construct from
// ordinary text before per-field classification would otherwise take it
// apart.
func nearCallEnd(s string) int {
	const keyword = "NEAR"
	if len(s) < len(keyword) || !strings.EqualFold(s[:len(keyword)], keyword) {
		return 0
	}
	open := len(s) - len(strings.TrimLeftFunc(s[len(keyword):], unicode.IsSpace))
	if open >= len(s) || s[open] != '(' {
		return 0
	}
	depth := 0
	inQuote := false
	for i := open; i < len(s); i++ {
		switch {
		case s[i] == '"':
			inQuote = !inQuote
		case inQuote:
		case s[i] == '(':
			depth++
		case s[i] == ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

// splitFTS5AwareFields splits q on whitespace like strings.Fields, except
// whitespace inside a "double-quoted span" doesn't split the field, so a
// quoted phrase (balanced or not) reaches trustedFTS5Field as one field to
// classify as a whole instead of being cut apart mid-phrase. With groupNear,
// a NEAR(...) call at the start of a field (see nearCallEnd) is one field,
// whatever whitespace it holds.
func splitFTS5AwareFields(q string, groupNear bool) []string {
	var fields []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(q); {
		if groupNear && cur.Len() == 0 {
			if n := nearCallEnd(q[i:]); n > 0 {
				fields = append(fields, q[i:i+n])
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(q[i:])
		i += size
		switch {
		case r == '"':
			cur.WriteRune(r)
			inQuote = !inQuote
		case !inQuote && (r == ' ' || r == '\t' || r == '\n' || r == '\r'):
			if cur.Len() > 0 {
				fields = append(fields, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		fields = append(fields, cur.String())
	}
	return fields
}

// trustedFTS5Field decides whether fields[i], which is not a boolean keyword
// (see hasRealOperandNeighbors), is trustworthy, deliberate FTS5 syntax (an
// operator, a column filter naming a real column, an already-quoted phrase)
// and returns it in the form to send to FTS5, with the number of
// search terms it contributes (see QueryTermCount). ok is false for literal
// search text that needs quoting so it can't be misread as syntax.
//
// A comma or apostrophe — never valid FTS5 syntax on their own — and an
// unbalanced double quote always disqualify a field from the "trust it"
// path, even if the same field also contains an operator character like *
// or : (that combination is exactly what #1577's follow-up reports found:
// "sometimes # and \"" alongside other punctuation).
func trustedFTS5Field(fields []string, i int) (string, int, bool) {
	f := fields[i]
	if isBalancedQuotedField(f) {
		return f, countTokenizerTokens(f), true
	}

	// A column filter is always rewritten (never trusted verbatim) into a
	// safe, per-word-quoted form scoped to that column — see
	// rewriteColumnFilterField for why: the raw value can contain anything
	// (a pasted URL's second ":", an apostrophe, ...) without needing its
	// own escaping rules, because it's built from the same safe
	// splitIntoIndexWords primitive as the plain-literal-text path.
	if rewritten, terms, ok := rewriteColumnFilterField(f); ok {
		return rewritten, terms, true
	}

	// An operator field ("foo*", "(foo", "bar)") is only trusted when it is
	// well-formed FTS5 syntax on its own and the query's parentheses balance
	// overall. Anything else ("foo-bar*", "report.v2*", "(foo" without a
	// partner, a bare "*") is literal text.
	if strings.ContainsAny(f, "*()") {
		if isWellFormedOperatorField(f) && (!strings.ContainsAny(f, "()") || operatorParensBalanced(fields)) {
			// A well-formed operator field holds only barewords, "*" and
			// parentheses, so its index words are exactly its barewords.
			return f, countTokenizerTokens(f), true
		}
	}
	return "", 0, false
}

// nearCallTermCount counts the terms of a NEAR(...) call q (see
// nearCallEnd): the tokens between the parentheses, without the NEAR
// keyword and without a trailing ", <distance>".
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
// call). It uses the tokenizer's own classes (see isTokenizerTokenRune),
// which are wider than splitIntoIndexWords': counting with those would miss
// "①" or "Ⅻ" and let a phrase of them past the term cap.
func countTokenizerTokens(text string) int {
	n := 0
	inToken := false
	for _, r := range text {
		isToken := isTokenizerTokenRune(r)
		if isToken && !inToken {
			n++
		}
		inToken = isToken
	}
	return n
}

// unicode61Separators are the runes Go's Unicode tables call letters or
// numbers but the unicode61 tokenizer compiled into modernc.org/sqlite
// splits on: its tables predate the Unicode version that reclassified them
// (New Tai Lue vowel signs, Vedic signs). The term count must split there
// too, or "aᦰbᦰa…" counts as one term while FTS5 matches every letter.
// TestIsTokenizerTokenRune_AgreesWithUnicode61 checks this list against the
// real tokenizer, so a Go or SQLite upgrade that shifts it fails the test.
var unicode61Separators = &unicode.RangeTable{
	R16: []unicode.Range16{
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
	return unicode.In(r, unicode.L, unicode.N, unicode.Co) && !unicode.Is(unicode61Separators, r)
}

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

// operatorParensBalanced reports whether the parentheses in the query's
// well-formed operator fields pair up, so a group may span several fields
// ("(apple OR cherry) AND banana") but a lone "(foo" is not trusted.
func operatorParensBalanced(fields []string) bool {
	depth := 0
	for _, f := range fields {
		if !isWellFormedOperatorField(f) {
			continue
		}
		for _, r := range f {
			switch r {
			case '(':
				depth++
			case ')':
				depth--
				if depth < 0 {
					return false
				}
			}
		}
	}
	return depth == 0
}

// quoteWordsAsPrefixTerms wraps each word as its own quoted-phrase-prefix
// match ("word"*) and joins them with a space (FTS5's implicit AND). Since
// each word came from splitIntoIndexWords, none of them can contain a
// quote, comma, or apostrophe, so no escaping is needed here.
func quoteWordsAsPrefixTerms(words []string) string {
	return quoteWords(words, "*")
}

// hasRawOperandNeighbors reports whether the keyword fields[i] sits strictly
// between two fields that aren't keywords themselves. FTS5's AND/OR/NOT are
// binary operators: a dangling "AND"/"OR"/"NOT" with no operand on one side,
// or with another keyword standing in for the operand (a doubled
// "foo AND AND bar"), is itself a syntax error, not valid-but-unusual
// syntax.
func hasRawOperandNeighbors(fields []string, i int) bool {
	if i <= 0 || i >= len(fields)-1 {
		return false
	}
	return !isFTS5Keyword(fields[i-1]) && !isFTS5Keyword(fields[i+1])
}

// hasRealOperandNeighbors reports whether the keyword fields[i], which
// passed hasRawOperandNeighbors, still has a real operand on each side once
// the fields are sanitized. results holds the sanitized fields and the
// keywords already made literal words; the nearest field on either side
// that is a keyword or sanitizes to something must exist, must not be a
// keyword still to be resolved, and must not leave the keyword just inside
// a group ("( AND b)", "a OR )"). A neighbour like the comma in "foo OR ,"
// sanitizes to nothing, so the raw check alone would leave OR dangling.
func hasRealOperandNeighbors(fields []string, results []fieldResult, i int) bool {
	left, ok := nearestOperand(fields, results, i, -1)
	if !ok || strings.HasSuffix(left, "(") {
		return false
	}
	right, ok := nearestOperand(fields, results, i, 1)
	return ok && !strings.HasPrefix(right, ")")
}

// nearestOperand walks from fields[i] in direction step (-1 or 1) to the
// first field that is a keyword or sanitizes to something and returns its
// sanitized text; ok is false when there is none or it is a keyword that
// isn't a literal word yet.
func nearestOperand(fields []string, results []fieldResult, i, step int) (string, bool) {
	for j := i + step; j >= 0 && j < len(fields); j += step {
		if isFTS5Keyword(fields[j]) && results[j].fts == "" {
			return "", false
		}
		if results[j].fts != "" {
			return results[j].fts, true
		}
	}
	return "", false
}

// searchTokenChars is the extra tokenchars given to the pages table's
// unicode61 tokenizer (see ensureSchema) — the punctuation that's part of a
// word rather than a separator (so "report-final.v2" indexes as one token,
// not three). splitIntoIndexWords uses the same alphabet so a literal
// search field is split into exactly the "words" the tokenizer would
// itself produce; both must stay in sync with the schema's tokenize
// argument or search can silently miss content that's plainly there.
const searchTokenChars = "-_/+#."

// splitIntoIndexWords splits a raw field into the same run-of-word-chars
// units the pages table's tokenizer (see searchTokenChars) would treat as
// tokens, dropping any other character (comma, apostrophe, a stray ") as a
// separator instead of embedding it as literal phrase content — since
// split words can never contain a quote, comma, or apostrophe, none of
// them need escaping.
func splitIntoIndexWords(f string) []string {
	var words []string
	var cur strings.Builder
	for _, r := range f {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(searchTokenChars, r) {
			cur.WriteRune(r)
			continue
		}
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

// isFTS5Keyword reports whether f is a boolean-operator keyword. Only the
// upper-case forms count, because FTS5 itself only accepts upper-case
// operators: a lowercase "and" or "or" is an ordinary word to search for. Callers
// must also confirm it sits between two real operands (see
// hasRealOperandNeighbors) before trusting it — FTS5's AND/OR/NOT are binary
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
// an FTS5 column filter (see rewriteColumnFilterField). FTS5 column-name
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

// rewriteColumnFilterField checks whether f looks like a deliberate FTS5
// column filter (e.g. "content:search") naming one of the pages table's
// real columns, as opposed to incidental punctuation with a colon in it —
// a pasted URL ("http://example.com"), a Windows path ("c:\Users\foo"), or
// a time ("10:30") all contain ":" but aren't column filters, and trusting
// any colon-bearing field unconditionally (the pre-#1577 behavior) sends
// SQLite a "no such column" error for all three.
//
// When the prefix does name a real column, the *value* after the colon is
// never trusted verbatim either — it's rewritten into a parenthesized,
// per-word quoted-prefix group scoped to that column
// (`col:("word1"* "word2"*)`), built with the same splitIntoIndexWords
// primitive as the plain-literal-text path. That handles a value
// containing anything (another ":" from a pasted URL, an apostrophe, ...)
// safely without a separate "is this value simple enough to trust"
// predicate, and — unlike simply falling back to an unscoped literal
// search — still honors the column scope the user asked for instead of
// silently searching every column. terms is the number of tokens FTS5
// makes of the value words (see countWordsTokens).
func rewriteColumnFilterField(f string) (rewritten string, terms int, ok bool) {
	idx := strings.Index(f, ":")
	if idx <= 0 {
		return "", 0, false
	}
	col := f[:idx]
	if !searchColumns[strings.ToLower(col)] {
		return "", 0, false
	}
	words := splitIntoIndexWords(f[idx+1:])
	if len(words) == 0 {
		return "", 0, false
	}
	terms = countWordsTokens(words)
	return col + ":(" + quoteWordsAsPrefixTerms(words) + ")", terms, true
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

package search

import (
	"strings"
	"unicode/utf8"
)

// The query parser: lexQueryFields splits raw user input into fields,
// parseQueryNodes turns them into a flat syntax tree of queryNodes, and
// search_query_fts.go renders that into the MATCH argument. A
// node is literal text unless its field is FTS5 syntax that is safe to send:
// a quoted phrase, a column filter on a real column, an operator field
// ("foo*", "(foo", "bar)") of a balanced group, a well-formed NEAR call or a
// boolean keyword between two operands. Everything else is searched for as
// literal words, so a malformed field degrades on its own instead of
// failing the whole query.

// queryField is one field of a query. near marks a NEAR(...) call kept
// whole, whatever whitespace it holds.
type queryField struct {
	text string
	near bool
}

// queryNodeKind is the kind of FTS5 syntax a queryNode stands for.
type queryNodeKind uint8

const (
	nodeLiteral  queryNodeKind = iota // literal words, each a quoted prefix
	nodePhrase                        // quoted phrase(s), verbatim
	nodeColumn                        // column filter, text is the column
	nodeOperator                      // barewords with "*" and parens, verbatim
	nodeNear                          // NEAR call, verbatim
	nodeKeyword                       // AND, OR or NOT between two operands
)

// queryNode is one field of a parsed query: its kind, its source text, the
// index words of a literal field or column filter value and the search
// terms it adds (see QueryTermCount).
type queryNode struct {
	kind  queryNodeKind
	text  string
	words []string
	terms int
}

// Trust levels of parseQueryNodes. Each level trusts less FTS5 syntax than
// the one before; parseSearchQuery takes the first whose MATCH argument
// FTS5 accepts (see fts5Accepts).
const (
	// trustAll trusts every field of a trusted kind.
	trustAll = iota
	// trustValidPhrases also requires a phrase field to be valid FTS5 on
	// its own: a field like `"a"-"b"` is trusted at trustAll because FTS5
	// reads several quoted spans in one field fine as long as what lies
	// between them is valid.
	trustValidPhrases
	// trustNoGroups also makes every operator field with a parenthesis
	// literal, for groups nested deeper than FTS5's parser stack allows.
	trustNoGroups
	// trustNothing makes every field literal.
	trustNothing
)

// lexQueryFields splits q, which is trimmed and not empty, on spaces, tabs
// and line breaks outside "double-quoted spans". A NEAR call is the one
// construct whose syntax spans fields ("NEAR(a b, 5)"): when q starts with
// one and ends in ")", every NEAR call at the start of a field is one
// field. Invalid UTF-8 in a field becomes U+FFFD.
func lexQueryFields(q string) []queryField {
	var closing []int
	if strings.HasPrefix(q, "NEAR") && strings.HasSuffix(q, ")") {
		if closing = matchingParens(q); nearCallEnd(q, 0, closing) == 0 {
			closing = nil
		}
	}
	var fields []queryField
	start := -1 // start of the current field, -1 between fields
	inQuote := false
	flush := func(end int) {
		if start >= 0 {
			fields = append(fields, queryField{text: validUTF8(q[start:end])})
			start = -1
		}
	}
	for i := 0; i < len(q); {
		if start < 0 && closing != nil {
			if n := nearCallEnd(q, i, closing); n > 0 {
				fields = append(fields, queryField{text: q[i:n], near: true})
				i = n
				continue
			}
		}
		switch c := q[i]; {
		case c == '"':
			inQuote = !inQuote
		case !inQuote && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			flush(i)
			i++
			continue
		}
		if start < 0 {
			start = i
		}
		i++
	}
	flush(len(q))
	return fields
}

// validUTF8 replaces every byte of s that is not part of valid UTF-8 with
// U+FFFD.
func validUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r)
	}
	return b.String()
}

// nearCallEnd returns the end of the NEAR call that starts at q[i] (the
// upper-case keyword, optional whitespace, then "(" up to its matching
// ")"), or 0 when there is none. closing is matchingParens(q). It is a
// shape check: fts5Accepts decides whether the call is valid.
func nearCallEnd(q string, i int, closing []int) int {
	if !strings.HasPrefix(q[i:], "NEAR") {
		return 0
	}
	open := i + len("NEAR")
	for open < len(q) && isFTS5Space(q[open]) {
		open++
	}
	if open == len(q) || q[open] != '(' {
		return 0
	}
	return closing[open]
}

// matchingParens maps the index of each "(" in q outside double quotes to
// the index after its matching ")", 0 when it has none. One pass, so a
// query of many NEAR-shaped fields stays linear.
func matchingParens(q string) []int {
	closing := make([]int, len(q))
	var open []int
	inQuote := false
	for i := 0; i < len(q); i++ {
		switch {
		case q[i] == '"':
			inQuote = !inQuote
		case inQuote:
		case q[i] == '(':
			open = append(open, i)
		case q[i] == ')' && len(open) > 0:
			closing[open[len(open)-1]] = i + 1
			open = open[:len(open)-1]
		}
	}
	return closing
}

// parseQueryNodes classifies every field at the given trust level and
// resolves the boolean keywords between them.
func parseQueryNodes(fields []queryField, level int) []queryNode {
	groups := level < trustNoGroups && operatorGroupsTrusted(fields)
	nodes := make([]queryNode, len(fields))
	for i, f := range fields {
		switch {
		case level == trustNothing:
			nodes[i] = literalNode(f.text)
		case f.near:
			nodes[i] = nearNode(f.text)
		case isFTS5Keyword(f.text):
			nodes[i] = queryNode{kind: nodeKeyword, text: f.text}
		default:
			nodes[i] = classifyField(f.text, groups, level)
		}
	}
	resolveKeywords(nodes)
	return nodes
}

// classifyField parses a field that is neither a NEAR call nor a keyword.
func classifyField(f string, groups bool, level int) queryNode {
	switch {
	case isBalancedQuotedField(f):
		if level < trustValidPhrases || fts5Accepts(f) {
			return queryNode{kind: nodePhrase, text: f, terms: countTokenizerTokens(f)}
		}
	case isColumnFilter(f):
		col, value, _ := strings.Cut(f, ":")
		words := splitIntoIndexWords(value)
		return queryNode{kind: nodeColumn, text: col, words: words, terms: countWordsTokens(words)}
	case strings.ContainsAny(f, "*()") && isTrustedOperatorField(f):
		// FTS5 only knows a group the query's parens balance around.
		if groups || !strings.ContainsAny(f, "()") {
			return queryNode{kind: nodeOperator, text: f, terms: countTokenizerTokens(f)}
		}
	}
	return literalNode(f)
}

// literalNode searches for f as literal text: it splits f into the same
// words the pages table's tokenizer would (see splitIntoIndexWords) and
// ANDs a quoted-prefix match for each, rather than quoting the whole field
// as one phrase. A phrase would need FTS5 to see the words on either side
// of dropped punctuation at adjacent token positions, which doesn't hold
// for every separator: unicode61 doesn't leave "it" and "s" (from "it's")
// adjacent the way it does for a comma, so `"it's"` misses content that
// contains "it's".
func literalNode(f string) queryNode {
	words := splitIntoIndexWords(f)
	return queryNode{kind: nodeLiteral, text: f, words: words, terms: countWordsTokens(words)}
}

// nearNode parses a NEAR call field: trusted when FTS5 accepts it, literal
// otherwise (a lowercase "near", a comma between terms, a keyword or group
// inside).
func nearNode(f string) queryNode {
	if !fts5Accepts(f) {
		return literalNode(f)
	}
	return queryNode{kind: nodeNear, text: f, terms: nearCallTermCount(f)}
}

// isColumnFilter reports whether f is a column filter ("content:search"):
// a prefix naming one of the pages table's columns, a colon and a value
// with at least one index word. A pasted URL, a Windows path or a time
// holds a colon too, but no column name before it.
func isColumnFilter(f string) bool {
	col, value, ok := strings.Cut(f, ":")
	return ok && isSearchColumn(col) && len(splitIntoIndexWords(value)) > 0
}

// isSearchColumn reports whether name is a column of the pages table.
// Like FTS5, it ignores the case of ASCII letters only: "Kind" spelled
// with the Kelvin sign (U+212A) is no "kind".
func isSearchColumn(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			return false
		}
	}
	return searchColumns[strings.ToLower(name)]
}

// isTrustedOperatorField reports whether f is a well-formed operator field
// (see isWellFormedOperatorField) whose bareword isn't a boolean keyword:
// "(NOT", "OR)" and "AND*" are no valid FTS5.
func isTrustedOperatorField(f string) bool {
	return isWellFormedOperatorField(f) && !isFTS5Keyword(strings.Trim(f, "()*"))
}

// operatorGroupsTrusted reports whether the query's parens may be sent as
// FTS5 groups: they pair up over the well-formed operator fields, so a
// group may span several fields ("(apple OR cherry) AND banana") but a lone
// "(foo" is literal, and no field with a paren holds a keyword ("(NOT b)").
func operatorGroupsTrusted(fields []queryField) bool {
	depth := 0
	for _, f := range fields {
		if f.near || !isWellFormedOperatorField(f.text) {
			continue
		}
		if strings.ContainsAny(f.text, "()") && !isTrustedOperatorField(f.text) {
			return false
		}
		for _, r := range f.text {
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

// resolveKeywords decides for every keyword node whether it stays an FTS5
// operator or becomes a literal word. FTS5's AND, OR and NOT are binary, so
// a keyword without an operand on one side is a syntax error. First a
// keyword at either end of the query or next to another keyword is
// literal. The others then need an operand on each side among the nodes
// that render to something, where those literal keywords count as
// operands: not a keyword still pending, and not just inside a group
// ("( AND b)"). A neighbour like the comma in "foo OR ," renders to
// nothing, so it doesn't count.
func resolveKeywords(nodes []queryNode) {
	pending := func(i int) bool { return nodes[i].kind == nodeKeyword }
	for i := range nodes {
		// The neighbours' text is still their raw field, resolved or not.
		if pending(i) && (i == 0 || i == len(nodes)-1 || isFTS5Keyword(nodes[i-1].text) || isFTS5Keyword(nodes[i+1].text)) {
			nodes[i] = literalNode(nodes[i].text)
		}
	}
	// left[i] and right[i] are the nearest nodes before and after i that
	// render to something or are pending keywords, -1 if there is none.
	left, right := make([]int, len(nodes)), make([]int, len(nodes))
	for i, last := 0, -1; i < len(nodes); i++ {
		left[i] = last
		if pending(i) || !nodes[i].empty() {
			last = i
		}
	}
	for i, next := len(nodes)-1, -1; i >= 0; i-- {
		right[i] = next
		if pending(i) || !nodes[i].empty() {
			next = i
		}
	}
	operator := make([]bool, len(nodes))
	for i := range nodes {
		if pending(i) {
			l, r := left[i], right[i]
			operator[i] = l >= 0 && r >= 0 && !pending(l) && !pending(r) && !nodes[l].opensGroupOnly()
		}
	}
	for i := range nodes {
		if pending(i) && !operator[i] {
			nodes[i] = literalNode(nodes[i].text)
		}
	}
}

// empty reports whether n renders to nothing: literal text without index
// words.
func (n queryNode) empty() bool {
	return n.kind == nodeLiteral && len(n.words) == 0
}

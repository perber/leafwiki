package search

import "strings"

// renderFTS5 renders parsed query nodes into an FTS5 MATCH argument:
// trusted syntax verbatim, a literal field as its quoted-prefix words, a
// column filter as `col:("word"* …)` (never its raw value, which may hold
// anything). Nodes are joined with a space, FTS5's implicit AND, except at
// a group boundary: FTS5 has no implicit AND next to a group, so `(foo)
// bar` and `foo col:("bar"*)` are syntax errors. There it writes an
// explicit AND, unless one side is a keyword or the left side is an open
// paren ("( (a))"). Nodes that render to nothing are skipped, so no AND
// dangles and a query of nothing but such nodes renders to "" rather than
// to whitespace, which FTS5 rejects.
func renderFTS5(nodes []queryNode) string {
	var b strings.Builder
	var left *queryNode
	for i := range nodes {
		n := &nodes[i]
		if n.empty() {
			continue
		}
		if left != nil {
			b.WriteByte(' ')
			if needsExplicitAnd(*left, *n) {
				b.WriteString("AND ")
			}
		}
		switch n.kind {
		case nodeLiteral:
			b.WriteString(quoteWordsAsPrefixTerms(n.words))
		case nodeColumn:
			b.WriteString(n.text + ":(" + quoteWordsAsPrefixTerms(n.words) + ")")
		case nodeKeyword:
			b.WriteString(n.text)
		default:
			b.WriteString(normalizeSyntax(n.text))
		}
		left = n
	}
	return b.String()
}

// normalizeSyntax normalises the words inside FTS5 syntax like the index does
// ("\"Festplatte voll.\""). Should that make syntax of a word (a full-width
// AND), s stays as it is.
func normalizeSyntax(s string) string {
	if normalized := normalizeText(s); fts5Accepts(normalized) == fts5Accepts(s) {
		return normalized
	}
	return s
}

// needsExplicitAnd reports whether two consecutive rendered nodes meet at a
// group boundary that FTS5 cannot juxtapose (see renderFTS5).
func needsExplicitAnd(left, right queryNode) bool {
	if left.kind == nodeKeyword || right.kind == nodeKeyword || left.opensGroupOnly() {
		return false
	}
	closes := left.kind == nodeColumn || left.kind == nodeNear ||
		left.kind == nodeOperator && strings.HasSuffix(left.text, ")")
	opens := right.kind == nodeColumn || right.kind == nodeOperator && strings.HasPrefix(right.text, "(")
	return closes || opens
}

// opensGroupOnly reports whether n is an operator field of nothing but
// opening parens.
func (n queryNode) opensGroupOnly() bool {
	return n.kind == nodeOperator && strings.HasSuffix(n.text, "(")
}

// fts5ParserStack is the number of entries of FTS5's query parser stack
// (fts5YYSTACKDEPTH); one holds the start state. A MATCH argument nested
// deeper fails with "fts5: parser stack overflow": 98 nested parens, or 33
// groups of the shape "(a OR (".
const fts5ParserStack = 100

// fts5Sym is a symbol of FTS5's query grammar (fts5parse.y): a token or a
// nonterminal on the parser stack.
type fts5Sym uint8

const (
	symNone fts5Sym = iota // below the bottom of the stack
	symString
	symLP
	symNearLP // the LP of a NEAR call
	symRP
	symLCP
	symRCP
	symColon
	symComma
	symPlus
	symStar
	symMinus
	symCaret
	// OR, AND and NOT in rising precedence, all left-associative.
	symOr
	symAnd
	symNot
	symEOF
	symExpr
	symExprlist
	symColset
	symColsetlist
	symPhrase
	symStarOpt
	symNearphrases
	symNeardist
)

// fts5Entry is one parser stack entry; text is the source of a STRING.
type fts5Entry struct {
	sym  fts5Sym
	text string
}

// fts5Parser replays FTS5's LALR parser on its stack: the same symbols,
// shifted and reduced in the same order, so the stack grows exactly as far
// as SQLite's and overflows at the same depth. It checks what the parser's
// actions check too: column names, the NEAR keyword and its distance. The
// expression depth limit (256 levels of nested operators) is not checked:
// a query reaches it only far past the search use case's caps.
type fts5Parser struct {
	stack []fts5Entry
}

// fts5Accepts reports whether FTS5 accepts s as the MATCH argument of the
// pages table. A NUL byte is rejected: SQLite would cut s off there.
func fts5Accepts(s string) bool {
	if strings.IndexByte(s, 0) >= 0 {
		return false
	}
	var p fts5Parser
	for i := 0; ; {
		sym, text, next, ok := lexFTS5Token(s, i)
		if !ok || !p.reduce(sym) {
			return false
		}
		if sym == symEOF {
			return len(p.stack) == 1 && p.stack[0].sym == symExpr
		}
		if !p.canShift(sym) || !p.push(sym, text) {
			return false
		}
		i = next
	}
}

// lexFTS5Token reads the FTS5 token at s[i:] after whitespace, as
// fts5ExprGetToken does: a "string" with "" as an escaped quote, a bareword
// (ASCII letters and digits, "_", 0x1A and every non-ASCII byte; AND, OR
// and NOT are operators) or one punctuation character. ok is false for an
// unterminated string or a character FTS5 doesn't know.
func lexFTS5Token(s string, i int) (sym fts5Sym, text string, next int, ok bool) {
	for i < len(s) && isFTS5Space(s[i]) {
		i++
	}
	if i == len(s) {
		return symEOF, "", i, true
	}
	if k := strings.IndexByte(fts5Punctuation, s[i]); k >= 0 {
		return fts5PunctuationSyms[k], s[i : i+1], i + 1, true
	}
	j := i + 1
	switch {
	case s[i] == '"':
		for {
			k := strings.IndexByte(s[j:], '"')
			if k < 0 {
				return 0, "", 0, false
			}
			j += k + 1
			if j == len(s) || s[j] != '"' {
				break
			}
			j++
		}
	case isFTS5BarewordByte(s[i]):
		for j < len(s) && isFTS5BarewordByte(s[j]) {
			j++
		}
		switch s[i:j] {
		case "OR":
			return symOr, s[i:j], j, true
		case "AND":
			return symAnd, s[i:j], j, true
		case "NOT":
			return symNot, s[i:j], j, true
		}
	default:
		return 0, "", 0, false
	}
	return symString, s[i:j], j, true
}

// fts5Punctuation are FTS5's single-character tokens, fts5PunctuationSyms
// their symbols.
const fts5Punctuation = "(){}:,+*-^"

var fts5PunctuationSyms = [len(fts5Punctuation)]fts5Sym{
	symLP, symRP, symLCP, symRCP, symColon, symComma, symPlus, symStar, symMinus, symCaret,
}

// isFTS5Space reports whether FTS5's lexer skips c as whitespace.
func isFTS5Space(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isFTS5BarewordByte reports whether c may appear in an FTS5 bareword.
func isFTS5BarewordByte(c byte) bool {
	return c >= 0x80 || c == '_' || c == 0x1A ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// at returns the symbol i entries below the top of the stack (0 is the
// top), symNone past the bottom.
func (p *fts5Parser) at(i int) fts5Sym {
	if i >= len(p.stack) {
		return symNone
	}
	return p.stack[len(p.stack)-1-i].sym
}

// push shifts sym, or pushes the nonterminal of an empty rule; false when
// the stack overflows.
func (p *fts5Parser) push(sym fts5Sym, text string) bool {
	if sym == symLP && p.at(0) == symString {
		sym = symNearLP
	}
	if len(p.stack) >= fts5ParserStack-1 {
		return false
	}
	p.stack = append(p.stack, fts5Entry{sym: sym, text: text})
	return true
}

// replace pops n entries and pushes sym: the reduction of a rule with n
// symbols on its right-hand side.
func (p *fts5Parser) replace(n int, sym fts5Sym) {
	p.stack = append(p.stack[:len(p.stack)-n], fts5Entry{sym: sym})
}

// startsExpr reports whether sym, the top of the stack, leaves the parser
// expecting the start of an expression.
func startsExpr(sym fts5Sym) bool {
	switch sym {
	case symNone, symLP, symOr, symAnd, symNot:
		return true
	}
	return false
}

// reduce applies every reduction the lookahead look calls for; false on a
// syntax error or a failed check of a reduction's action.
func (p *fts5Parser) reduce(look fts5Sym) bool {
	for {
		switch p.at(0) {
		case symString:
			text := p.stack[len(p.stack)-1].text
			switch below := p.at(1); {
			case below == symComma: // neardist_opt ::= COMMA STRING
				if strings.Trim(text, "0123456789") != "" {
					return false
				}
				p.replace(2, symNeardist)
			case below == symLCP || below == symColsetlist: // colsetlist ::= [colsetlist] STRING
				if !isFTS5Column(text) {
					return false
				}
				if below == symLCP {
					p.replace(1, symColsetlist)
				} else {
					p.stack = p.stack[:len(p.stack)-1]
				}
			case below == symMinus: // colset ::= MINUS STRING
				if !isFTS5Column(text) {
					return false
				}
				p.replace(2, symColset)
			case look == symColon: // colset ::= STRING
				if !startsExpr(below) && below != symExprlist || !isFTS5Column(text) {
					return false
				}
				p.replace(1, symColset)
				return true
			case look == symLP: // a NEAR call
				return text == "NEAR" && (startsExpr(below) || below == symExprlist || below == symColon)
			case look == symStar:
				return true
			default: // star_opt ::= (empty)
				if !p.push(symStarOpt, "") {
					return false
				}
			}
		case symStar: // star_opt ::= STAR
			p.replace(1, symStarOpt)
		case symStarOpt: // phrase ::= [phrase PLUS] STRING star_opt
			if p.at(2) == symPlus {
				p.stack = p.stack[:len(p.stack)-3]
			} else {
				p.replace(2, symPhrase)
			}
		case symPhrase:
			if look == symPlus {
				return true
			}
			switch p.at(1) {
			case symNearLP: // nearphrases ::= phrase
				p.replace(1, symNearphrases)
			case symNearphrases: // nearphrases ::= nearphrases phrase
				p.stack = p.stack[:len(p.stack)-1]
			case symCaret: // nearset ::= CARET phrase
				p.reduceNearset(2)
			default: // nearset ::= phrase
				p.reduceNearset(1)
			}
		case symNearphrases:
			if look != symRP {
				return true
			}
			if !p.push(symNeardist, "") { // neardist_opt ::= (empty)
				return false
			}
		case symRP:
			switch {
			case p.at(1) == symNeardist: // nearset ::= STRING LP nearphrases neardist_opt RP
				p.reduceNearset(5)
			case p.at(3) == symColon: // expr ::= colset COLON LP expr RP
				p.replace(5, symExpr)
			default: // expr ::= LP expr RP
				p.replace(3, symExpr)
			}
		case symRCP: // colset ::= [MINUS] LCP colsetlist RCP
			if p.at(3) == symMinus {
				p.replace(4, symColset)
			} else {
				p.replace(3, symColset)
			}
		case symExprlist:
			switch look {
			case symString, symMinus, symLCP, symCaret:
				return true
			}
			p.replace(1, symExpr) // expr ::= exprlist
		case symExpr:
			op := p.at(1)
			if op < symOr || op > symNot || look >= symOr && look <= symNot && look > op {
				return true
			}
			p.replace(3, symExpr) // expr ::= expr OP expr
		default:
			return true
		}
	}
}

// reduceNearset reduces the n entries on top of the stack to a nearset,
// then through cnearset ([colset COLON] nearset) into the exprlist.
func (p *fts5Parser) reduceNearset(n int) {
	p.stack = p.stack[:len(p.stack)-n]
	if p.at(0) == symColon {
		p.stack = p.stack[:len(p.stack)-2]
	}
	if p.at(0) != symExprlist {
		p.stack = append(p.stack, fts5Entry{sym: symExprlist})
	}
}

// canShift reports whether the grammar allows the token sym on top of the
// reduced stack.
func (p *fts5Parser) canShift(sym fts5Sym) bool {
	top := p.at(0)
	switch {
	case startsExpr(top):
		return sym == symLP || sym == symString || sym == symMinus || sym == symLCP || sym == symCaret
	case top == symExprlist:
		return sym == symString || sym == symMinus || sym == symLCP || sym == symCaret
	case top == symColon:
		// A group after a column filter only starts an expression, not
		// a cnearset next to others.
		return sym == symString || sym == symCaret || sym == symLP && p.at(2) != symExprlist
	case top == symExpr:
		if sym == symRP {
			return p.at(1) == symLP
		}
		return sym >= symOr && sym <= symNot
	case top == symString:
		return sym == symStar || sym == symLP || sym == symColon
	case top == symNearLP, top == symCaret, top == symPlus, top == symComma, top == symLCP, top == symMinus:
		return sym == symString || top == symMinus && sym == symLCP
	case top == symColsetlist:
		return sym == symString || sym == symRCP
	case top == symColset:
		return sym == symColon
	case top == symPhrase:
		return sym == symPlus
	case top == symNearphrases:
		return sym == symString || sym == symComma
	case top == symNeardist:
		return sym == symRP
	}
	return false
}

// isFTS5Column reports whether the STRING token text, dequoted, names a
// column of the pages table (see isSearchColumn).
func isFTS5Column(text string) bool {
	if strings.HasPrefix(text, `"`) {
		text = strings.ReplaceAll(text[1:len(text)-1], `""`, `"`)
	}
	return isSearchColumn(text)
}

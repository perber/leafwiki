package search

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/perber/wiki/internal/core/shared/htmlutil"
	"golang.org/x/text/unicode/norm"
)

// A substring-only match comes from pages_trigram, which is contentless and
// so has no highlight() or snippet(). The title and excerpt of such a match
// are marked here instead, in the same shape the token path returns: HTML
// escaped once, the hit wrapped in <b></b>. The match itself is SQLite's;
// this only places the marks, so a folding difference (SQLite leaves a
// letter with two diacritics such as "ǖ" alone) costs a missing or an extra
// mark, never a wrong result.

// substringExcerptWords is the length of a substring-only excerpt in words,
// like the 16 tokens of snippet() in searchExcerptExpr.
const substringExcerptWords = 16

// substringScanBytes bounds how much of a page's text substringExcerpt scans
// for the first hit. A hit further in is shown as the start of the text,
// like a hit in the title, so rendering a page of results never costs more
// than this per page, whatever the page size.
const substringScanBytes = 64 << 10

// substringWindowBytes bounds the text around the hit that the excerpt's
// words are taken from: enough for substringExcerptWords ordinary words.
const substringWindowBytes = 1 << 10

// highlightSubstrings returns title HTML-escaped with every occurrence of a
// term marked.
func highlightSubstrings(title string, terms []string) string {
	return escapeWithHits(markRanges(title, substringRanges(title, foldTerms(terms), false)))
}

// substringExcerpt returns about substringExcerptWords words of content
// around the first occurrence of a term in its first substringScanBytes (the
// start of content when there is none, because the hit is in the title or
// headings or further in), with every occurrence marked and "..." where the
// text was cut. content is the HTML-escaped text of the pages table; it is
// unescaped first so a mark never splits an entity, and stripped of the hit
// markers, which a numeric entity (&#2;) can bring back.
func substringExcerpt(content string, terms []string) string {
	// Only the scanned part and the window after it are ever shown.
	cut := len(content) > substringScanBytes+substringWindowBytes
	if cut {
		content = prefixBytes(content, substringScanBytes+substringWindowBytes)
	}
	text := stripHighlightMarkers(html.UnescapeString(content))
	folded := foldTerms(terms)
	hit := 0
	if first := substringRanges(prefixBytes(text, substringScanBytes), folded, true); len(first) > 0 {
		hit = first[0].start
	}

	// Take the words from a window around the hit only, so a large page
	// costs no more than a small one.
	lo := runeStart(text, max(0, hit-substringWindowBytes/4))
	hi := len(prefixBytes(text[lo:], substringWindowBytes)) + lo
	words := wordSpans(text[lo:hi])
	if len(words) == 0 {
		return ""
	}
	hitWord := 0
	for hitWord < len(words)-1 && lo+words[hitWord].end <= hit {
		hitWord++
	}
	// A window that starts inside the text may start inside a word.
	firstWhole := 0
	if lo > 0 && len(words) > 1 && words[0].start == 0 {
		firstWhole = 1
	}
	start := max(firstWhole, hitWord-substringExcerptWords/4)
	end := min(len(words), start+substringExcerptWords)
	start = max(firstWhole, end-substringExcerptWords)
	if end < len(words) || hi < len(text) {
		// The last word of a window cut short may be cut too.
		if hi < len(text) && end == len(words) && end-1 > start {
			end--
		}
	}

	window := text[lo+words[start].start : lo+words[end-1].end]
	marked := markRanges(window, substringRanges(window, folded, false))
	if lo+words[start].start > 0 {
		marked = "..." + marked
	}
	if cut || lo+words[end-1].end < len(strings.TrimRightFunc(text, unicode.IsSpace)) {
		marked += "..."
	}
	return escapeWithHits(marked)
}

// prefixBytes returns at most n bytes of text, cut at a rune boundary.
func prefixBytes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:runeStart(text, n)]
}

// runeStart moves i back to the start of the rune it falls into.
func runeStart(text string, i int) int {
	for i > 0 && i < len(text) && !utf8.RuneStart(text[i]) {
		i--
	}
	return i
}

func escapeWithHits(marked string) string {
	return htmlutil.EscapeTextWithAllowedMarkers(
		marked,
		htmlutil.AllowedMarker{Marker: hitStart, HTML: "<b>"},
		htmlutil.AllowedMarker{Marker: hitEnd, HTML: "</b>"},
	)
}

type byteRange struct{ start, end int }

// wordSpans returns the byte ranges of the whitespace-separated words of text.
func wordSpans(text string) []byteRange {
	var spans []byteRange
	start := -1
	for i, r := range text {
		if unicode.IsSpace(r) {
			if start >= 0 {
				spans = append(spans, byteRange{start, i})
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		spans = append(spans, byteRange{start, len(text)})
	}
	return spans
}

// foldTerms folds every term (see foldRune) and drops empty ones.
func foldTerms(terms []string) [][]rune {
	folded := make([][]rune, 0, len(terms))
	for _, term := range terms {
		var f []rune
		for _, r := range term {
			f = append(f, foldRune(r))
		}
		if len(f) > 0 {
			folded = append(folded, f)
		}
	}
	return folded
}

// substringRanges returns the byte ranges of text that equal one of the
// folded terms after folding text the same way, in order and merged where
// they overlap. With firstOnly it stops at the first one. It folds text rune
// by rune while it compares, without copying it.
func substringRanges(text string, terms [][]rune, firstOnly bool) []byteRange {
	var ranges []byteRange
	for i := 0; i < len(text); {
		_, size := utf8.DecodeRuneInString(text[i:])
		for _, term := range terms {
			end, ok := matchFolded(text, i, term)
			if !ok {
				continue
			}
			if n := len(ranges); n > 0 && i <= ranges[n-1].end {
				ranges[n-1].end = max(ranges[n-1].end, end)
			} else {
				ranges = append(ranges, byteRange{i, end})
			}
			if firstOnly {
				return ranges
			}
		}
		i += size
	}
	return ranges
}

// matchFolded reports whether text from byte i on starts with the folded,
// normalised term, and where that match ends. It allows for what
// normalizeWord changes inside a word: "ß" counts as "ss", and a hyphen the
// term doesn't have is skipped.
func matchFolded(text string, i int, term []rune) (int, bool) {
	for n := 0; n < len(term); {
		if i >= len(text) {
			return 0, false
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		switch {
		case r == 'ß' || r == 'ẞ':
			// The term may end between the two: "stras" in "Straße".
			for range min(2, len(term)-n) {
				if term[n] != 's' {
					return 0, false
				}
				n++
			}
		case foldRune(r) == term[n]:
			n++
		case r == '-' && n > 0:
		default:
			return 0, false
		}
	}
	return i, true
}

// latinBase maps the Latin letters with diacritics below U+0250 (Latin-1
// Supplement, Latin Extended-A and -B), lower-cased, to their base letter.
// It is built once, so folding them needs no Unicode normalisation per rune.
var latinBase = func() map[rune]rune {
	m := make(map[rune]rune)
	for r := rune(0xC0); r < 0x250; r++ {
		if !unicode.Is(unicode.Latin, r) {
			continue
		}
		lower := unicode.ToLower(r)
		base, _ := utf8.DecodeRuneInString(norm.NFD.String(string(lower)))
		if base != lower {
			m[lower] = base
		}
	}
	return m
}()

// foldRune folds r about the way pages_trigram's tokenizer compares text
// (case-insensitive, remove_diacritics 1): lower case, then, for a Latin
// letter only, the base rune of its canonical decomposition ("Ö" → "o").
// SQLite removes diacritics from Latin letters only; decomposing every
// script would fold runes it keeps apart (Hangul "한" to "하", "ガ" to "カ",
// "й" to "и") and mark words that did not match.
func foldRune(r rune) rune {
	r = unicode.ToLower(r)
	if r < utf8.RuneSelf {
		return r
	}
	if base, ok := latinBase[r]; ok {
		return base
	}
	if r < 0x250 || !unicode.Is(unicode.Latin, r) {
		return r
	}
	base, _ := utf8.DecodeRuneInString(norm.NFD.String(string(r)))
	return base
}

// markRanges wraps each range of text in hitStart/hitEnd. Callers strip the
// markers from the text first (stripHighlightMarkers), so they mark only the
// hits.
func markRanges(text string, ranges []byteRange) string {
	if len(ranges) == 0 {
		return text
	}
	var b strings.Builder
	prev := 0
	for _, r := range ranges {
		b.WriteString(text[prev:r.start])
		b.WriteString(hitStart)
		b.WriteString(text[r.start:r.end])
		b.WriteString(hitEnd)
		prev = r.end
	}
	b.WriteString(text[prev:])
	return b.String()
}

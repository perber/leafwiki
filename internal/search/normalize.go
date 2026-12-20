package search

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Page text and queries are normalised the same way before FTS5 sees them, so
// that spellings of one word find each other: "voll." and "voll", "e-mail"
// and "email", "Straße" and "strasse", "m²" and "m2". FTS5 itself folds case
// and diacritics. The driver has no tokenizer API, so this happens in Go.
//
// The pages table indexes the normalised text but reads the original from
// page_text, and highlight() and snippet() mark the n-th word of the original
// when the n-th word of the index matched. So normalising must never change
// how many words the tokenizer finds (ADR-0029): normalizeWord replaces one
// word by exactly one word or leaves it alone.
//
// Any change here needs a searchSchemaVersion bump.

// normalizeText returns text with every word normalised and everything
// between the words unchanged.
func normalizeText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	forEachWord(text, func(gap, word string) {
		b.WriteString(gap)
		b.WriteString(normalizeWord(word))
	})
	return b.String()
}

// splitIntoIndexWords returns the normalised words of text, as the index has
// them. Words of punctuation only ("-", "...") are left out: nobody searches
// for them, and "foo - bar" should find pages without a dash. A word never
// holds a quote, so it needs no escaping inside an FTS5 string.
func splitIntoIndexWords(text string) []string {
	var words []string
	forEachWord(text, func(_, word string) {
		if word = normalizeWord(word); strings.IndexFunc(word, isSearchable) >= 0 {
			words = append(words, word)
		}
	})
	return words
}

// forEachWord calls fn for every word of text, as the tokenizer of the pages
// table splits it, with the text between it and the word before. The last
// call has the rest of text and an empty word.
func forEachWord(text string, fn func(gap, word string)) {
	gapStart, wordStart := 0, -1
	for i, r := range text {
		if isWordRune(r) {
			if wordStart < 0 {
				wordStart = i
			}
		} else if wordStart >= 0 {
			fn(text[gapStart:wordStart], text[wordStart:i])
			gapStart, wordStart = i, -1
		}
	}
	if wordStart >= 0 {
		fn(text[gapStart:wordStart], text[wordStart:])
		gapStart = len(text)
	}
	fn(text[gapStart:], "")
}

// isWordRune reports whether r belongs to a word: a character the tokenizer
// keeps, or a combining diacritic, which it drops without ending the word.
func isWordRune(r rune) bool {
	return isTokenizerTokenRune(r) || isCombiningDiacritic(r)
}

// isCombiningDiacritic reports whether r is one of the combining marks that
// unicode61 drops without ending the word. It splits words on all others. The
// masks are those of sqlite3Fts5UnicodeIsdiacritic.
func isCombiningDiacritic(r rune) bool {
	switch {
	case r < 0x300 || r > 0x331:
		return false
	case r < 0x320:
		return 0x08029FDF>>(r-0x300)&1 == 1
	default:
		return 0x000361F8>>(r-0x320)&1 == 1
	}
}

// isSearchable reports whether r alone makes a word worth searching for.
func isSearchable(r rune) bool {
	return !strings.ContainsRune(searchTokenChars, r) && !isCombiningDiacritic(r)
}

var sharpSReplacer = strings.NewReplacer("ß", "ss", "ẞ", "SS")

// normalizeWord returns the form of word that the index and queries use:
//
//   - compatibility forms as plain characters (NFKC: "ﬁ", "²", "Ⅻ", full width),
//     "ß" as "ss";
//   - without punctuation that only surrounds it: a trailing ". - / _" and a
//     leading "-", but "C++", "C#" and ".env" stay;
//   - without symbols around letters or digits: "✅Done" is "Done", while an
//     emoji on its own stays a word;
//   - without a hyphen between two letters: "e-mail" is "email", while
//     "2026-08-26" and "v1-2" stay.
func normalizeWord(word string) string {
	if isPlainWord(word) {
		return word
	}
	w := norm.NFKC.String(word)
	w = sharpSReplacer.Replace(w)
	hasText := strings.ContainsFunc(w, isLetterOrNumber)
	for {
		trimmed := strings.TrimLeft(strings.TrimRight(w, ".-/_"), "-")
		if hasText {
			trimmed = strings.TrimFunc(trimmed, func(r rune) bool { return unicode.Is(unicode.So, r) || isSkinTone(r) })
		}
		if trimmed == w {
			break
		}
		w = trimmed
	}
	w = joinLetterHyphens(w)
	if countTokenizerTokens(word) != 1 || countTokenizerTokens(w) != 1 {
		return word
	}
	return w
}

// isPlainWord reports whether word is ASCII letters and digits only, the
// common case, which normalizeWord never changes.
func isPlainWord(word string) bool {
	for i := 0; i < len(word); i++ {
		c := word[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

func isLetterOrNumber(r rune) bool { return unicode.In(r, unicode.L, unicode.N) }

// joinLetterHyphens removes every hyphen between two letters.
func joinLetterHyphens(w string) string {
	if !strings.Contains(w, "-") {
		return w
	}
	var b strings.Builder
	prev := rune(0)
	for i, r := range w {
		if r == '-' && unicode.IsLetter(prev) {
			if next, _ := utf8.DecodeRuneInString(w[i+1:]); unicode.IsLetter(next) {
				prev = r
				continue
			}
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

# ADR-0029: Search indexes normalised words over the original text

## Status

Proposed (2026-12-20)

## Context

FTS5 compares words as its tokenizer splits them, folding only case and diacritics. Several
spellings of one word therefore didn't find each other:

- `"Festplatte voll"` missed "Festplatte voll.", because `.` is a word character (for `v0.14.2`
  and `config.yaml`) and the index kept the final period;
- `email` missed "e-mail", `strasse` missed "Straße", `m2` missed "m²";
- an emoji could not be searched for.

The bundled `modernc.org/sqlite` driver has no tokenizer API, so any further folding has to happen
in Go, for the page text and for the query. Results still have to show the original text, with the
hits marked in it by `highlight()` and `snippet()`.

## Decision

- `internal/search/normalize.go` normalises one word at a time (`normalizeWord`): NFKC, "ß" to "ss",
  no trailing `. - / _`, no leading `-`, no hyphen between two letters, no symbols around letters
  or digits. "C++", "C#", ".env", dates and versions stay as they are. Page text and queries go
  through the same function.
- **One word stays one word.** If normalising would change how many words the tokenizer finds
  ("½" would become "1⁄2"), the word is left alone. FTS5 marks hits by word position, so this is
  what lets it index the normalised text and mark the original.
- `page_text` is an ordinary table with the original text of each page, plus its fingerprint.
  `pages` is an FTS5 **external content** table over it: it gets the normalised text to index, and
  reads the original for columns, `highlight()` and `snippet()`. `pages_trigram` indexes the
  normalised text too, so substring search follows the same rules.
- FTS5 deletes a row of an external content table only when it is given the text it indexed. That
  text is normalised again from `page_text`, so it has to come out the same. Any change to the
  normaliser bumps `searchSchemaVersion` ([ADR-0022](./0022-versioned-derived-search-index.md)),
  and the schema names the Unicode versions of Go and `x/text`, so a toolchain update with other
  Unicode tables rebuilds the index as well.
- The tokenizer keeps symbols (`So`), so that an emoji is a word. `© ® ° ™ №`, box-drawing
  characters, geometric shapes and dingbat arrows separate words instead ("20°C", tables in code
  blocks, "File▶Save").
- Words of punctuation only are dropped from queries. `pageID` is no longer indexed.

## Alternatives considered

- **Contentless `pages` table and highlighting in Go** (the original plan): `highlight()` returns
  nothing on such a table, so every mark and excerpt, also for phrases, `NEAR`, `NOT` and column
  filters, would have to be rebuilt in Go and kept in line with FTS5's matching.
- **Store the normalised text next to the original in one FTS5 table**: results would need two
  versions of each column, and highlighting would mark the wrong one.
- **Expand the query into spelling variants**: each variant is one more `MATCH` term, and phrases
  multiply them. It remains the plan for "ae/oe/ue", where the index can't decide which is meant.
- **Compare at query time with a collation or function**: doesn't work inside an FTS5 index.

## Consequences

- The search-quality set goes from 50 to 55 hits of 62.
- The whole word is marked, as before: "<b>voll.</b>", "<b>e-mail</b>".
- A fragment across a hyphen needs three letters besides it, the substring minimum: `r-w` no longer
  finds "Server-Wartung", `ver-wart` does.
- A hyphenated word matches its joined spelling ("Markdown-Syntax" and "markdownsyntax"). Its parts
  are still found through the substring search.
- An emoji in a query is now a word that the page must contain. Before, it was ignored.
- `-word` now finds pages with "word" instead of nothing. Excluding a word is still `NOT word`.
- A page that a save rewrites is normalised twice (delete and insert). This is small next to the
  trigram index.
- Upgrading rebuilds search.db once.

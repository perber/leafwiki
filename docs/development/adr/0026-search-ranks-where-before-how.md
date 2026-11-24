# ADR-0026: Search ranks where a query matches before how well it matches: title, headings, then text

## Status

Proposed (2026-11-24)

## Context

Search ranked a literal query by two tiers over the whole page (every word whole, then the last
word as a prefix) and bm25 inside them, with column weights title 20, headings 5, content 1
(`searchTiers`, `searchRankExpr` in `internal/search/search_query.go`). A whole word anywhere
beat a title that starts with the word: `日本語` listed a page that mentions it in a sentence
above the page titled `日本語ページ`, and bm25 could put a long page that repeats a word above
the page named after it. Substring matches (ADR-0025) add a weaker kind of match that must not
push better ones down.

This amends [ADR-0025](./0025-substring-search-through-a-trigram-table.md), under which every
substring-only match ranked after all token matches: a substring of four or more runes in the
title now ranks among the title tiers.

Search engines order these criteria the same way: Meilisearch's default ranking rules apply
`attributeRank` (title before description) before `exactness` (whole word before prefix), and
Algolia's tie-breaking formula applies `attribute` before `exact`. In both, each rule only
breaks the ties the earlier ones leave. Documentation search (DocSearch) ranks by page and
heading level before position.

## Decision

`searchTiers` is the one list of tiers of a literal-only query, best first; the substring-only
matches of `pages_trigram` take part in the tiers they can meet:

1. the title equals the query (ASCII case and extra spaces ignored);
2. every word is a whole word of the title;
3. in the title, every word but the last is whole and the last one a prefix;
4. every word is whole or a prefix in the title;
5. every word occurs in the title, words of four or more runes anywhere in it, shorter ones as
   a token prefix (`minTitleSubstringRunes`): `git syntax` ranks "Git Markdown-Syntax" here;
6. every word is whole in the headings; 7. whole or a prefix in the headings;
8. every word is whole anywhere; 9. all but the last whole, the last a prefix anywhere;
10. every other token match; 11. every other substring-only match.

Within a tier: token matches before substring-only matches, then bm25 (same column weights),
then rowid. Operator queries keep the plain bm25 order. A token match whose title holds a word of
four or more runes only inside a longer word gets that title mark from Go; operator queries and
shorter words get no such marks. A tier that substring-only matches can meet is also evaluated
over the contentless `pages_trigram`, so it refers to the row by rowid only. Each tier is one uncorrelated MATCH
subquery, which SQLite runs once per search.

## Alternatives considered

- **Only column weights in bm25:** weights shift scores but cannot guarantee that a title match
  beats a long page that repeats the word; tiers make the order predictable.
- **Exactness before attribute (whole word anywhere before a title prefix):** that was the old
  order; it ranks pages that merely mention a word above the page about it, against the order
  of established engines.
- **Three-letter substrings in the title tier:** a three-letter word is usually still being
  typed and too weak inside a longer word (`set` in `Asset`), so it stays in the last tier.
- **More signals now (proximity, backlinks, recency):** they belong in the rank expression
  inside a tier and are left for later.

## Consequences

- A search costs up to about ten extra MATCH subqueries, each over a small doclist; measured
  in milliseconds on thousands of pages.
- Queries whose first result changes: a title prefix now beats a whole word in the text, a
  heading beats the text. The quality test set (`search_quality_test.go`) and the ranking
  tests pin the order.
- Revisit when proximity, backlinks or recency are added, or when users report a tier order
  that feels wrong.

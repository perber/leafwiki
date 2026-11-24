package search

import (
	"slices"
	"testing"
)

// Ranking of a literal query (ADR-0026): where a page matches comes first
// (title, then headings, then anywhere), how well it matches second (whole
// word, then prefix, then substring), bm25 last.

func TestSQLiteIndex_Search_RanksTitleMatchesFirstThenHeadingsThenText(t *testing.T) {
	// One page per tier, in the expected order. The bodies of the title
	// pages don't mention the word, and the body-only pages repeat it so
	// that bm25 alone would rank them higher.
	pages := []substringTestPage{
		{id: "exactTitle", title: "Backup", body: "Short."},
		{id: "titleWhole", title: "Backup und Wiederherstellung", body: "How to restore."},
		{id: "titlePrefix", title: "Backups planen", body: "Plan them."},
		{id: "titleSubstring", title: "Datenbank-Backup", body: "Nightly."},
		{id: "headingWhole", title: "Betrieb", body: "## Backup\n\nNightly at two."},
		{id: "headingPrefix", title: "Betrieb 2", body: "## Backupstrategie\n\nNightly at two."},
		{id: "textWhole", title: "Notes", body: "backup backup backup, we run a backup every night."},
		{id: "textPrefix", title: "Notes 2", body: "backups backups backups are kept for a week."},
		{id: "textSubstring", title: "Cron", body: "runs nightly-backup.sh and db-backup.sh and fs-backup.sh"},
	}
	index := newSubstringIndex(t, pages...)
	var want []string
	for _, p := range pages {
		want = append(want, p.id)
	}

	if got := searchIDs(t, index, "backup", nil); !slices.Equal(got, want) {
		t.Errorf("Search(backup) =\n  %q\nwant\n  %q", got, want)
	}
	for _, limit := range []int{1, 2, 4} {
		var got []string
		for offset := 0; offset < len(want); offset += limit {
			result, err := index.Search(t.Context(), "backup", nil, offset, limit)
			if err != nil {
				t.Fatalf("Search(offset %d): %v", offset, err)
			}
			got = append(got, resultPageIDs(result)...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("Search(backup) in pages of %d =\n  %q\nwant\n  %q", limit, got, want)
		}
	}
}

func TestSQLiteIndex_Search_RankingCases_RankByWhereThenHow(t *testing.T) {
	tests := []struct {
		name  string
		pages []substringTestPage
		query string
		want  []string
	}{
		{
			name: "exact title is case-insensitive",
			pages: []substringTestPage{
				{id: "longer", title: "Raspberry Pi einrichten Teil 2", body: "x"},
				{id: "exact", title: "Raspberry Pi einrichten", body: "x"},
			},
			query: "raspberry pi EINRICHTEN",
			want:  []string{"exact", "longer"},
		},
		{
			name: "every word must be in the title for a title tier",
			pages: []substringTestPage{
				{id: "split", title: "Raspberry", body: "Set up the pi."},
				{id: "both", title: "Raspberry Pi", body: "x"},
			},
			query: "raspberry pi",
			want:  []string{"both", "split"},
		},
		{
			name: "the word being typed matches the title as a prefix",
			pages: []substringTestPage{
				{id: "body", title: "Notes", body: "We installed it."},
				{id: "title", title: "Installation unter Windows", body: "x"},
			},
			query: "instal",
			want:  []string{"title", "body"},
		},
		{
			// A three-letter word is usually still being typed; inside a
			// longer title word it is too weak to beat a match in the text.
			name: "a three-letter substring in the title stays in the last tier",
			pages: []substringTestPage{
				{id: "asset", title: "Asset Management", body: "x"},
				{id: "text", title: "Notes", body: "Please set the value."},
			},
			query: "set",
			want:  []string{"text", "asset"},
		},
		{
			name: "a title substring of four letters or more ranks above the text",
			pages: []substringTestPage{
				{id: "text", title: "Notes", body: "The syntax of links."},
				{id: "title", title: "Markdwon-Syntax", body: "x"},
			},
			query: "syntax",
			want:  []string{"title", "text"},
		},
		{
			name: "a page with a token match in the text and a substring in the title ranks by its title",
			pages: []substringTestPage{
				{id: "text", title: "Notes", body: "The syntax of links."},
				{id: "both", title: "Markdwon-Syntax", body: "The syntax of tables."},
			},
			query: "syntax",
			want:  []string{"both", "text"},
		},
		{
			// A three-letter acronym still has to be in the title, as a
			// prefix; it does not drop the tier for the whole query.
			name: "a three-letter word next to a longer one keeps the title substring tier",
			pages: []substringTestPage{
				{id: "text", title: "Plain", body: "git syntax somewhere"},
				{id: "title", title: "Git Markdwon-Syntax", body: "nothing"},
			},
			query: "git syntax",
			want:  []string{"title", "text"},
		},
		{
			name: "a short word must be in the title too",
			pages: []substringTestPage{
				{id: "title", title: "Pi Markdwon-Syntax", body: "x"},
				{id: "split", title: "Markdwon-Syntax", body: "On a pi."},
			},
			query: "pi syntax",
			want:  []string{"title", "split"},
		},
		{
			// Where a word matches decides before how: a title prefix ranks
			// above a whole word in the text.
			name: "CJK title prefix above a whole word in the text",
			pages: []substringTestPage{
				{id: "text", title: "Sprachen im Team", body: "Wir sprechen 日本語 und Deutsch."},
				{id: "title", title: "日本語ページ", body: "です"},
			},
			query: "日本語",
			want:  []string{"title", "text"},
		},
		{
			name: "headings rank above the text",
			pages: []substringTestPage{
				{id: "text", title: "A", body: "The deployment runs nightly. Deployment deployment."},
				{id: "heading", title: "B", body: "## Deployment\n\nIt runs."},
			},
			query: "deployment",
			want:  []string{"heading", "text"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newSubstringIndex(t, tc.pages...)
			if got := searchIDs(t, index, tc.query, nil); !slices.Equal(got, tc.want) {
				t.Errorf("Search(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestSQLiteIndex_Search_TitleSubstringOfATextMatchIsHighlighted(t *testing.T) {
	index := newSubstringIndex(t, substringTestPage{id: "both", title: "Markdwon-Syntax", body: "The syntax of tables."})

	result, err := index.Search(t.Context(), "syntax", nil, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("Search = %q, want one result", resultPageIDs(result))
	}
	if got, want := result.Items[0].Title, "Markdwon-<b>Syntax</b>"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got, want := result.Items[0].Excerpt, "The <b>syntax</b> of tables."; got != want {
		t.Errorf("excerpt = %q, want %q", got, want)
	}
}

func TestSQLiteIndex_Search_TitleSubstringMarks_OnlyForLiteralWordsOfFourRunes(t *testing.T) {
	index := newSubstringIndex(t,
		substringTestPage{id: "phrase", title: "Markdwon-Syntax", body: "An exact phrase about syntax."},
		substringTestPage{id: "asset", title: "Asset Management", body: "Please set the value."},
	)

	tests := []struct{ query, id, title string }{
		// An operator query keeps SQLite's own matching and marks.
		{query: `"exact phrase" syntax`, id: "phrase", title: "Markdwon-Syntax"},
		// A three-letter word is too weak for a substring mark in the title.
		{query: "set", id: "asset", title: "Asset Management"},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			result, err := index.Search(t.Context(), tc.query, nil, 0, 10)
			if err != nil {
				t.Fatalf("Search(%q): %v", tc.query, err)
			}
			for _, item := range result.Items {
				if item.PageID == tc.id && item.Title != tc.title {
					t.Errorf("Search(%q): title of %s = %q, want %q", tc.query, tc.id, item.Title, tc.title)
				}
			}
		})
	}
}

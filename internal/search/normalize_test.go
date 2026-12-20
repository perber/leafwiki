package search

import (
	"database/sql"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeWord_Rules(t *testing.T) {
	tests := []struct{ name, word, want string }{
		{"plain", "Wiki2", "Wiki2"},
		{"final period", "voll.", "voll"},
		{"ellipsis after a word", "voll...", "voll"},
		{"trailing slash", "docs/", "docs"},
		{"trailing hyphen while typing", "e-", "e"},
		{"option", "--help", "help"},
		{"leading dot stays", ".env", ".env"},
		{"leading slash stays", "/api/search", "/api/search"},
		{"C++", "C++", "C++"},
		{"C# at the end of a sentence", "C#.", "C#"},
		{"hyphen between letters", "e-mail", "email"},
		{"several hyphens", "a-b-c", "abc"},
		{"date", "2026-08-26", "2026-08-26"},
		{"hyphen next to a digit", "covid-19", "covid-19"},
		{"file name", "report-final.v2", "reportfinal.v2"},
		{"version", "v0.14.2", "v0.14.2"},
		{"sharp s", "Straße", "Strasse"},
		{"capital sharp s", "STRAẞE", "STRASSE"},
		{"superscript", "m²", "m2"},
		{"roman numeral", "Ⅻ", "XII"},
		{"ligature", "ﬁle", "file"},
		{"full width", "ＡＢＣ", "ABC"},
		{"decomposed umlaut", "u\u0308ber", "über"},
		{"emoji alone", "🚀", "🚀"},
		{"emoji with a period", "🙂.", "🙂"},
		{"emoji before a word", "✅Done", "Done"},
		{"emoji after a word", "Launch🎉.", "Launch"},
		{"emoji inside a word stays", "a🚀b", "a🚀b"},
		{"fraction would become two words", "½", "½"},
		{"punctuation only", "...", "..."},
		{"rule", "---", "---"},
		{"CJK", "日本語", "日本語"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeWord(tc.word)
			if got != tc.want {
				t.Errorf("normalizeWord(%q) = %q, want %q", tc.word, got, tc.want)
			}
			if again := normalizeWord(got); again != got {
				t.Errorf("normalizeWord(%q) = %q, want a normalised word unchanged", got, again)
			}
		})
	}
}

func TestSplitIntoIndexWords_Normalised(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{"Die Festplatte ist voll.", []string{"Die", "Festplatte", "ist", "voll"}},
		{"foo - bar ... baz", []string{"foo", "bar", "baz"}},
		{"it's", []string{"it", "s"}},
		{"20°C", []string{"20", "C"}},
		{"LeafWiki™ ©2026", []string{"LeafWiki", "2026"}},
		{"│foo│bar│", []string{"foo", "bar"}},
		{"File▶Save➜As", []string{"File", "Save", "As"}},
		{"🚀 🙂.", []string{"🚀", "🙂"}},
		{"- . /", nil},
		{"", nil},
	}
	for _, tc := range tests {
		if got := splitIntoIndexWords(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("splitIntoIndexWords(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// highlight() and snippet() mark the n-th word of the original text when the
// n-th word of the index matched, so both must have the same number of words
// for SQLite itself, whatever the text holds.
func TestNormalizeText_KeepsTheWordCountOfTheTokenizer(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`CREATE VIRTUAL TABLE words USING fts5(c, content = '', tokenize = "` + pagesTokenizer + `")`,
		`CREATE VIRTUAL TABLE words_vocab USING fts5vocab(words, 'instance')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	pieces := []string{
		"a", "Z", "7", "ß", "ẞ", "ü", "u\u0308", "é", "İ", "ǆ", "-", "-", ".", ".", "/", "_", "+", "#", " ", " ", "\n", "'", `"`, "&amp;",
		"🚀", "✅", "🙂", "👩‍💻", "👍🏽", "❤️", "°", "™", "│", "─", "→", "½", "²", "Ⅻ", "①", "⒈", "㎏", "㈱", "ﬁ", "ﷺ", "Ａ", "＋", "．", "－", "∕",
		"\u0336", "\u0342", "\u0345", "\u0313", "\u0331", "\u034f", "e" + strings.Repeat("\u0301", 40), "▶", "➜", "⭐",
		"日本", "한글", "ガ", "ｶﾞ", "й", "ा", "\u00ad", "\u200d", "\ufe0f", "\u0000", "\ufffd", "\ue000",
	}
	rng := rand.New(rand.NewSource(20261220))
	count := func(id int, text string) int {
		if _, err := db.Exec(`INSERT INTO words(rowid, c) VALUES (?, ?)`, id, text); err != nil {
			t.Fatalf("insert %q: %v", text, err)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM words_vocab WHERE doc = ?`, id).Scan(&n); err != nil {
			t.Fatalf("count words of %q: %v", text, err)
		}
		if _, err := db.Exec(`INSERT INTO words(words) VALUES ('delete-all')`); err != nil {
			t.Fatal(err)
		}
		return n
	}
	bad := 0
	for range 4000 {
		var b strings.Builder
		for range 1 + rng.Intn(8) {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		text := b.String()
		normalized := normalizeText(text)
		if before, after := count(1, text), count(2, normalized); before != after {
			if bad++; bad <= 15 {
				t.Errorf("%+q has %d words, normalised %+q has %d", text, before, normalized, after)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d texts changed their word count", bad)
	}
}

// "⑴" is "(1)" in plain characters, which would be a group inside the call.
func TestNormalizeSyntax_NeverMakesSyntaxOfAWord(t *testing.T) {
	for in, want := range map[string]string{
		"NEAR(⑴ foo)":         "NEAR(⑴ foo)",
		"NEAR(straße foo, 5)": "NEAR(strasse foo, 5)",
		`"voll."*`:            `"voll"*`,
	} {
		if got := normalizeSyntax(in); got != want {
			t.Errorf("normalizeSyntax(%q) = %q, want %q", in, got, want)
		}
	}
}

// The tokenizer drops some combining marks and splits words on the others.
func TestIsCombiningDiacritic_AgreesWithUnicode61(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`CREATE VIRTUAL TABLE words USING fts5(c, content = '', tokenize = "` + pagesTokenizer + `")`,
		`CREATE VIRTUAL TABLE words_vocab USING fts5vocab(words, 'instance')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for r := rune(0x300); r <= 0x36F; r++ {
		if _, err := db.Exec(`INSERT INTO words(rowid, c) VALUES (?, ?)`, r, "α"+string(r)+"b"); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM words_vocab WHERE doc = ?`, r).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if kept := n == 1; kept != isWordRune(r) {
			t.Errorf("%U: tokenizer keeps the word together = %v, isWordRune = %v", r, kept, isWordRune(r))
		}
	}
}

func TestSQLiteIndex_Search_FindsOtherSpellings(t *testing.T) {
	tests := []struct {
		name, title, text, query string
		wantTitle, wantExcerpt   string
	}{
		{name: "sharp s", title: "Straße", text: "x", query: "strasse", wantTitle: "<b>Straße</b>"},
		{name: "sharp s in the query", title: "Strasse", text: "x", query: "straße", wantTitle: "<b>Strasse</b>"},
		{name: "sharp s inside a longer word", title: "Hauptstraßenfest", text: "x", query: "strassen", wantTitle: "Haupt<b>straßen</b>fest"},
		{name: "hyphen only in the text", title: "T", text: "send an e-mail now", query: "email", wantExcerpt: "send an <b>e-mail</b> now"},
		{name: "hyphen only in the query", title: "T", text: "send an email now", query: "e-mail", wantExcerpt: "send an <b>email</b> now"},
		{name: "joined word across a hyphen", title: "Server-Wartungsplan", text: "x", query: "verwartung", wantTitle: "Ser<b>ver-Wartung</b>splan"},
		{name: "phrase before a period", title: "T", text: "Festplatte voll. Danke", query: `"Festplatte voll"`, wantExcerpt: "<b>Festplatte voll.</b> Danke"},
		{name: "phrase with a period in the query", title: "T", text: "Festplatte voll und laut", query: `"Festplatte voll."`, wantExcerpt: "<b>Festplatte voll</b> und laut"},
		{name: "phrase with a hyphen", title: "T", text: "the e-mail address", query: `"email address"`, wantExcerpt: "the <b>e-mail address</b>"},
		{name: "column filter", title: "Maßstab", text: "x", query: "title:massstab", wantTitle: "<b>Maßstab</b>"},
		{name: "prefix operator", title: "Maßstab", text: "x", query: "maßst*", wantTitle: "<b>Maßstab</b>"},
		{name: "near call", title: "T", text: "die Straße war lang", query: "NEAR(straße lang)", wantExcerpt: "die <b>Straße</b> war <b>lang</b>"},
		{name: "emoji", title: "Start 🚀", text: "x", query: "🚀", wantTitle: "Start <b>🚀</b>"},
		{name: "word next to an emoji", title: "✅ok", text: "x", query: "ok", wantTitle: "<b>✅ok</b>"},
		{name: "superscript", title: "Fläche in m²", text: "x", query: "m2", wantTitle: "Fläche in <b>m²</b>"},
		{name: "marks the tokenizer splits on", title: "τω\u0342ν ἀνθρώπων λόγος ἔργον", text: "x", query: "λόγος", wantTitle: "τω\u0342ν ἀνθρώπων <b>λόγος</b> ἔργον"},
		{name: "phrase across an arrow", title: "File▶Save now", text: "x", query: `"File Save"`, wantTitle: "<b>File▶Save</b> now"},
		{name: "dash between words", title: "foo bar", text: "x", query: "foo - bar", wantTitle: "<b>foo</b> <b>bar</b>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := newTestIndex(t)
			page := syncPage("a", tc.text)
			page.Title = tc.title
			mustSync(t, index, page, syncPage("other", "nothing here"))
			result, err := index.Search(t.Context(), tc.query, nil, 0, 10)
			if err != nil {
				t.Fatalf("Search(%q): %v", tc.query, err)
			}
			if result.Count != 1 || result.Items[0].PageID != "a" {
				t.Fatalf("Search(%q) = %+v, want page a only", tc.query, result.Items)
			}
			if got := result.Items[0].Title; tc.wantTitle != "" && got != tc.wantTitle {
				t.Errorf("title = %q, want %q", got, tc.wantTitle)
			}
			if got := result.Items[0].Excerpt; tc.wantExcerpt != "" && got != tc.wantExcerpt {
				t.Errorf("excerpt = %q, want %q", got, tc.wantExcerpt)
			}
		})
	}
}

// An external content table keeps entries of a deleted row when it isn't
// given exactly the text it indexed.
func TestSQLiteIndex_RewritingPages_LeavesNoOldWords(t *testing.T) {
	index := newTestIndex(t)
	for _, text := range []string{"Straße voll. e-mail 🚀 ½ m²", "ﬁle -- C++. a🚀b", "last"} {
		mustSync(t, index, syncPage("a", text), syncPage("b", text))
	}
	if err := index.RemovePage("b"); err != nil {
		t.Fatalf("RemovePage: %v", err)
	}
	if err := index.withDB(func(db *sql.DB) error {
		if _, err := db.Exec(`CREATE VIRTUAL TABLE temp.vocab USING fts5vocab(main, pages, 'instance')`); err != nil {
			return err
		}
		rows, err := db.Query(`SELECT DISTINCT term FROM temp.vocab ORDER BY term`)
		if err != nil {
			return err
		}
		defer closeRows(rows)
		var terms []string
		for rows.Next() {
			var term string
			if err := rows.Scan(&term); err != nil {
				return err
			}
			terms = append(terms, term)
		}
		if want := []string{"a", "last", "title"}; !slices.Equal(terms, want) {
			t.Errorf("indexed words = %q, want %q", terms, want)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("read the index: %v", err)
	}
}

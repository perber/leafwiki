package search

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/perber/wiki/internal/core/excerpt"
	"github.com/perber/wiki/internal/core/markdown"
	"github.com/perber/wiki/internal/core/shared/htmlutil"
	"github.com/perber/wiki/internal/core/shared/sqliteutil"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"
)

type SQLiteIndex struct {
	mu         sync.RWMutex
	storageDir string
	filename   string
	db         *sql.DB

	syncMu sync.Mutex // held for a whole SyncPages
	sync   *syncState // the running SyncPages, nil when there is none; guarded by mu
}

func searchIndexDatabasePath(storageDir string, filename string) string {
	normalizedStorageDir := filepath.FromSlash(strings.ReplaceAll(storageDir, `\`, `/`))
	return filepath.Join(normalizedStorageDir, filename)
}

var headingParser = goldmark.New()

func extractHeadings(src string) string {
	srcBytes := []byte(src)
	reader := text.NewReader(srcBytes)
	doc := headingParser.Parser().Parse(reader)

	var buf bytes.Buffer

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if _, ok := n.(*ast.Heading); !ok {
			return ast.WalkContinue, nil
		}

		var headingText bytes.Buffer
		_ = ast.Walk(n, func(child ast.Node, childEntering bool) (ast.WalkStatus, error) {
			if !childEntering || child == n {
				return ast.WalkContinue, nil
			}
			if t, ok := child.(*ast.Text); ok {
				headingText.Write(t.Segment.Value(srcBytes))
				headingText.WriteByte(' ')
			}
			return ast.WalkContinue, nil
		})

		headingStr := strings.TrimSpace(headingText.String())
		if headingStr != "" {
			buf.WriteString(headingStr)
			buf.WriteByte('\n')
		}

		return ast.WalkSkipChildren, nil
	})

	return excerpt.PlainTextFromMarkdown(buf.String())
}

func NewSQLiteIndex(storageDir string) (*SQLiteIndex, error) {
	s := &SQLiteIndex{
		storageDir: storageDir,
		filename:   "search.db",
	}

	err := sqliteutil.OpenWithPolicy(searchIndexDatabasePath(s.storageDir, s.filename), sqliteutil.RebuildOnCorruption, func() error {
		if err := s.ensureSchema(); err != nil {
			if closeErr := s.Close(); closeErr != nil {
				slog.Default().Warn("failed to close corrupt search database before recovery", "error", closeErr)
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return s, nil
}

// connect returns the open *sql.DB, opening it on first use. Safe for
// concurrent callers on both the read and write paths: the common case
// (already open) only takes the cheap RLock; opening the connection is
// the one operation that mutates s.db itself, so it's re-checked under
// the exclusive Lock (standard double-checked locking) rather than
// requiring every caller — including read-only ones — to hold the
// exclusive lock just to be safe against a lazy-init race that almost
// never happens after the first call.
func (s *SQLiteIndex) connect() (*sql.DB, error) {
	s.mu.RLock()
	if s.db != nil {
		db := s.db
		s.mu.RUnlock()
		return db, nil
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		db, err := sql.Open("sqlite", searchIndexDatabasePath(s.storageDir, s.filename)+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
		if err != nil {
			return nil, err
		}
		s.db = db
	}
	return s.db, nil
}

// withDB runs fn under the exclusive lock — use for anything that writes.
func (s *SQLiteIndex) withDB(fn func(db *sql.DB) error) error {
	db, err := s.connect()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(db)
}

// withDBRead runs fn under a shared read lock — use for read-only
// queries (Search, SearchPageIDs, Ping) so concurrent readers don't
// serialize behind each other the way withDB's writers must. Load-tested:
// this is what fixed Search's reader-self-contention (see
// loadtest/k6/search-only.js results), the same fix already applied to
// internal/links/links_store.go for the identical symptom.
func (s *SQLiteIndex) withDBRead(fn func(db *sql.DB) error) error {
	db, err := s.connect()
	if err != nil {
		return err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(db)
}

// searchSchemaVersion is stored in search.db's PRAGMA user_version. Bump it
// whenever the columns of a search table change, or the text written into
// them does, so an existing search.db is rebuilt instead of read in a shape
// or normalisation this binary doesn't expect (ADR-0022).
const searchSchemaVersion = 5

// searchSchema creates every table of search.db. ensureSchema compares the
// schema SQLite stores for it against the one in the file, so it is the
// single description of what a current search.db looks like.
//
// page_text has one row per page with its original text, as results show it,
// and the fingerprint that SyncPages compares. pages and pages_trigram index
// the normalised text (normalize.go) under the same rowid.
//
// pages takes its column values from page_text (external content), so reading
// a column, highlight() and snippet() give the original text. Deleting a row
// needs exactly the text that was indexed, which is normalised again from
// page_text. The Unicode versions in the DDL make a binary whose normaliser
// may differ rebuild the index.
//
// pages_trigram is for substring matching (ADR-0025). It is contentless, so it
// costs only its index; rows are deleted by rowid (contentless_delete).
var searchSchema = `
	CREATE TABLE page_text (
		/* normalised with Unicode ` + unicode.Version + ` and ` + norm.Version + ` */
		id INTEGER PRIMARY KEY,
		pageID TEXT NOT NULL UNIQUE,
		fingerprint BLOB NOT NULL,
		path TEXT NOT NULL,
		filepath TEXT NOT NULL,
		kind TEXT NOT NULL,
		title TEXT NOT NULL,
		headings TEXT NOT NULL,
		content TEXT NOT NULL
	);
	CREATE VIRTUAL TABLE pages USING fts5(
		path UNINDEXED,
		filepath UNINDEXED,
		pageID UNINDEXED,
		kind UNINDEXED,
		title,
		headings,
		content,
		content = 'page_text',
		content_rowid = 'id',
		tokenize = "` + pagesTokenizer + `"
	);
	CREATE VIRTUAL TABLE pages_trigram USING fts5(
		title,
		headings,
		content,
		content = '',
		contentless_delete = 1,
		tokenize = "trigram remove_diacritics 1"
	);
`

// ensureSchema keeps search.db as it is when its user_version and its schema
// match this binary, and otherwise drops every table and recreates them
// empty. The schema check matters on its own: binaries before ADR-0022 drop
// and recreate pages in their own shape without touching user_version.
//
// The check and the rebuild run in one BEGIN IMMEDIATE transaction on one
// connection. Taking the write lock up front honours busy_timeout, whereas a
// deferred transaction that upgrades from read to write in WAL mode fails
// with SQLITE_BUSY at once when another opener wrote first. Checking inside
// the lock lets a waiting opener see the schema the first one just rebuilt
// and keep it.
//
// Boot trusts the rows kept here and syncs only what changed (SyncPages).
func (s *SQLiteIndex) ensureSchema() error {
	want, err := expectedSearchSchema()
	if err != nil {
		return fmt.Errorf("build expected search schema: %w", err)
	}
	return s.withDB(func(db *sql.DB) error {
		return inImmediateTx(db, func(ctx context.Context, conn *sql.Conn) error {
			var version int
			if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
				return err
			}
			got, err := readSchema(conn)
			if err != nil {
				return err
			}
			if version == searchSchemaVersion && got == want {
				// Kept tables must still open. Without this a corrupt FTS5
				// table behind an intact sqlite_master passes the check, and
				// every later query fails without RebuildOnCorruption seeing it.
				return openVirtualTables(ctx, conn)
			}
			dropped, err := recreateSearchSchema(ctx, conn)
			if err != nil {
				return err
			}
			if dropped > 0 {
				slog.Default().Info("search index schema changed, rebuilding it empty",
					"storedVersion", version, "schemaVersion", searchSchemaVersion)
			}
			return nil
		})
	})
}

// inImmediateTx runs fn in a BEGIN IMMEDIATE transaction on one connection
// and commits it, or rolls it back if fn or the commit fails.
func inImmediateTx(db *sql.DB, fn func(ctx context.Context, conn *sql.Conn) error) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	if err := fn(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true
	return nil
}

// ownSchemaObjects selects the objects that make up our schema: our tables,
// views, indexes and triggers and the FTS5 shadow tables (pages_*). SQLite's
// internal sqlite_* objects (sqlite_stat1 after ANALYZE or PRAGMA optimize,
// sqlite_sequence, sqlite_autoindex_*) are left out: SQLite manages them, and
// the ones that follow from our DDL are covered by comparing that DDL.
const ownSchemaObjects = `name NOT LIKE 'sqlite\_%' ESCAPE '\'`

// expectedSearchSchema creates searchSchema in an empty in-memory database
// and returns what SQLite stores for it. Comparing SQLite's own text instead
// of our DDL string sidesteps how SQLite normalises CREATE statements and
// includes the FTS5 shadow tables.
func expectedSearchSchema() (string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	// Every pooled connection would get its own empty :memory: database.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(searchSchema); err != nil {
		return "", err
	}
	return readSchema(db)
}

// schemaConn is what readSchema and recreateSearchSchema need from a
// *sql.DB or a *sql.Conn.
type schemaConn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readSchema returns our schema objects (see ownSchemaObjects) in a stable
// order.
func readSchema(db schemaConn) (string, error) {
	rows, err := db.QueryContext(context.Background(), `SELECT type, name, tbl_name, COALESCE(sql, '') FROM sqlite_master WHERE `+ownSchemaObjects+` ORDER BY type, name`)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var typ, name, table, ddl string
		if err := rows.Scan(&typ, &name, &table, &ddl); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%s|%s|%s|%s\n", typ, name, table, ddl)
	}
	return b.String(), rows.Err()
}

// openVirtualTables reads one row of every virtual table in our schema, which
// runs its module's constructor: FTS5 reads its %_config table and fails with
// SQLITE_CORRUPT if that is unreadable. It is deliberately not an FTS5
// integrity-check, whose cost grows with the index; corruption deeper in the
// index surfaces when a query or write first reaches it.
func openVirtualTables(ctx context.Context, conn schemaConn) error {
	rows, err := conn.QueryContext(ctx, `
		SELECT name FROM sqlite_master
		WHERE type = 'table' AND `+ownSchemaObjects+` AND sql LIKE 'CREATE VIRTUAL TABLE%'
		ORDER BY name`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, name := range names {
		var rowid int64
		err := conn.QueryRowContext(ctx, fmt.Sprintf(`SELECT rowid FROM %s LIMIT 1`, quoteIdentifier(name))).Scan(&rowid)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// quoteIdentifier quotes a table or view name for SQL.
func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// recreateSearchSchema drops every table and view of our schema (see
// ownSchemaObjects), creates searchSchema and stamps searchSchemaVersion, and
// returns how many objects it dropped. It runs inside the caller's
// transaction. Virtual tables are dropped first, because dropping one also
// drops its shadow tables.
//
// A virtual table whose module this binary lacks cannot be dropped. That is
// reported as sqliteutil.ErrUnusableDatabase, so NewSQLiteIndex's
// RebuildOnCorruption replaces the file: search.db is derived.
func recreateSearchSchema(ctx context.Context, conn schemaConn) (int, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT type, name FROM sqlite_master
		WHERE type IN ('table', 'view') AND `+ownSchemaObjects+`
		ORDER BY sql NOT LIKE 'CREATE VIRTUAL TABLE%', name`)
	if err != nil {
		return 0, err
	}
	var drops []string
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			_ = rows.Close()
			return 0, err
		}
		drops = append(drops, fmt.Sprintf(`DROP %s IF EXISTS %s`, strings.ToUpper(typ), quoteIdentifier(name)))
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, stmt := range drops {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			// SQLite reports this as a plain SQLITE_ERROR; the text is the
			// only way to tell it apart.
			if strings.Contains(err.Error(), "no such module") {
				return 0, fmt.Errorf("%w: %s: %w", sqliteutil.ErrUnusableDatabase, stmt, err)
			}
			return 0, err
		}
	}
	if _, err := conn.ExecContext(ctx, searchSchema); err != nil {
		return 0, err
	}
	_, err = conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, searchSchemaVersion))
	return len(drops), err
}

// Clear empties the index by dropping and recreating every search table
// rather than deleting rows, which keeps damaged FTS5 shadow tables around.
// It is the healing point: resync, and boot when SyncPages finds damage, run
// Clear plus a full reindex, which heals what ensureSchema's cheap open check
// cannot see (ADR-0022). Searches wait on s.mu while Clear runs.
func (s *SQLiteIndex) Clear() error {
	return s.withDB(func(db *sql.DB) error {
		err := inImmediateTx(db, func(ctx context.Context, conn *sql.Conn) error {
			_, err := recreateSearchSchema(ctx, conn)
			return err
		})
		if err == nil && s.sync != nil {
			s.sync.cleared = true
		}
		return err
	})
}

func (s *SQLiteIndex) Ping() error {
	return s.withDBRead(func(db *sql.DB) error {
		return db.Ping()
	})
}

func (s *SQLiteIndex) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

// IndexPageInput bundles one page's worth of IndexPages input.
type IndexPageInput struct {
	Path     string
	FilePath string
	PageID   string
	Title    string
	Kind     tree.NodeKind
	Raw      string
}

// IndexFailure pairs a failed input with why it failed, returned by
// IndexPages for inputs skipped due to a per-page problem (e.g.
// unparsable frontmatter) rather than a transaction-level failure.
type IndexFailure struct {
	PageID string
	Err    error
}

// IndexPages indexes multiple pages in a single transaction — used for
// subtree operations (recursive delete healing/move) where a naive
// one-IndexPage-call-per-page loop would pay for one commit per page.
// Load-tested: for a 200-page subtree this cut the search side effect's
// share of total Move/Delete cost from ~75-93% to a small fraction (see
// the Delete/Move/Rename load-test results).
//
// Inputs whose frontmatter fails to parse are skipped and reported via
// the returned []IndexFailure rather than aborting the whole batch — the
// rest still commit together. Only a transaction-level failure (e.g. the
// commit itself failing) returns a non-nil error, in which case none of
// the inputs were indexed. This preserves IndexPage's per-page fault
// isolation for the most likely failure mode (bad content) while still
// getting the throughput win for the common case (everything valid).
func (s *SQLiteIndex) IndexPages(inputs []IndexPageInput) ([]IndexFailure, error) {
	prepared, failures := preparePages(inputs)
	err := s.withTx(func(tx *sql.Tx) error {
		// The failures too: their old text is as outdated as the others'.
		for _, in := range inputs {
			s.touchedDuringSync(in.PageID)
		}
		return writePages(tx, prepared)
	})
	return failures, err
}

// preparedPage is an IndexPageInput turned into the text the index stores.
type preparedPage struct {
	path, filePath, pageID, title string
	kind                          tree.NodeKind
	headings, sanitizedBody       string
	fingerprint                   []byte
}

// preparePages turns inputs into rows, without the database. Inputs whose
// frontmatter doesn't parse are returned as failures instead.
func preparePages(inputs []IndexPageInput) ([]preparedPage, []IndexFailure) {
	var failures []IndexFailure
	prepared := make([]preparedPage, 0, len(inputs))
	for _, in := range inputs {
		_, content, _, err := markdown.ParseFrontmatter(in.Raw)
		if err != nil {
			failures = append(failures, IndexFailure{PageID: in.PageID, Err: err})
			continue
		}
		content = excerpt.NormalizeMarkdownBody(stripHighlightMarkers(content))
		prepared = append(prepared, preparedPage{
			path:          in.Path,
			filePath:      in.FilePath,
			pageID:        in.PageID,
			title:         stripHighlightMarkers(in.Title),
			kind:          in.Kind,
			headings:      extractHeadings(content),
			sanitizedBody: excerpt.PlainTextForSearch(content),
			fingerprint:   pageFingerprint(in),
		})
	}
	return prepared, failures
}

// withTx runs fn in one write transaction and commits it if fn succeeds.
func (s *SQLiteIndex) withTx(fn func(tx *sql.Tx) error) error {
	return s.withDB(func(db *sql.DB) error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// writePages replaces the rows of pages in every search table.
func writePages(tx *sql.Tx, pages []preparedPage) error {
	insertText, err := tx.Prepare(`
		INSERT INTO page_text (pageID, fingerprint, path, filepath, kind, title, headings, content)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?);
	`)
	if err != nil {
		return err
	}
	defer func() { _ = insertText.Close() }()
	insertPage, err := tx.Prepare(`INSERT INTO pages (rowid, title, headings, content) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = insertPage.Close() }()
	insertTrigram, err := tx.Prepare(`INSERT INTO pages_trigram (rowid, title, headings, content) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = insertTrigram.Close() }()

	for _, p := range pages {
		// One page at a time, so the last input wins when one ID comes twice.
		if _, err := removePages(tx, "pageID = ?", []string{p.pageID}); err != nil {
			return err
		}
		res, err := insertText.Exec(p.pageID, p.fingerprint, p.path, p.filePath, string(p.kind), p.title, p.headings, p.sanitizedBody)
		if err != nil {
			return err
		}
		rowid, err := res.LastInsertId()
		if err != nil {
			return err
		}
		title := normalizeText(p.title)
		if _, err := insertPage.Exec(rowid, title, normalizeText(p.headings), normalizeText(p.sanitizedBody)); err != nil {
			return err
		}
		// page_text holds headings and content HTML-escaped for snippet();
		// the substring index gets the text itself, so a query never
		// matches inside an entity ("amp" in "&amp;").
		if _, err := insertTrigram.Exec(rowid, title, normalizeText(html.UnescapeString(p.headings)), normalizeText(html.UnescapeString(p.sanitizedBody))); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteIndex) IndexPage(path string, filePath string, pageID string, title string, kind tree.NodeKind, raw string) error {
	failures, err := s.IndexPages([]IndexPageInput{{Path: path, FilePath: filePath, PageID: pageID, Title: title, Kind: kind, Raw: raw}})
	if err != nil {
		return err
	}
	if len(failures) > 0 {
		return failures[0].Err
	}
	return nil
}

// RemovePages removes multiple pages from the index in a single
// transaction — the batch counterpart to RemovePage, used for subtree
// deletes for the same reason IndexPages exists (one commit instead of
// one per page).
func (s *SQLiteIndex) RemovePages(pageIDs []string) error {
	if len(pageIDs) == 0 {
		return nil
	}
	return s.withTx(func(tx *sql.Tx) error {
		s.touchedDuringSync(pageIDs...)
		_, err := removePages(tx, "pageID = ?", pageIDs)
		return err
	})
}

func (s *SQLiteIndex) RemovePage(pageID string) error {
	return s.RemovePages([]string{pageID})
}

func (s *SQLiteIndex) RemovePageByFilePath(filePath string) (int64, error) {
	var removed []string
	err := s.withTx(func(tx *sql.Tx) error {
		var err error
		removed, err = removePages(tx, "filepath = ?", []string{filePath})
		s.touchedDuringSync(removed...)
		return err
	})
	if err != nil {
		return 0, err
	}
	return int64(len(removed)), nil
}

// removePages deletes the rows of the pages whose page_text row matches where,
// a fixed condition with one placeholder (never user input), for each of args,
// and returns their page IDs. It is the only way rows leave the index besides
// Clear. An external content FTS5 table deletes a row only through the
// 'delete' command with the values that were indexed.
func removePages(tx *sql.Tx, where string, args []string) ([]string, error) {
	type row struct {
		id                       int64
		title, headings, content string
	}
	var removed []string
	for _, arg := range args {
		rows, err := tx.Query(`SELECT id, pageID, title, headings, content FROM page_text WHERE `+where, arg)
		if err != nil {
			return nil, err
		}
		var found []row
		for rows.Next() {
			var r row
			var pageID string
			if err := rows.Scan(&r.id, &pageID, &r.title, &r.headings, &r.content); err != nil {
				_ = rows.Close()
				return nil, err
			}
			found = append(found, r)
			removed = append(removed, pageID)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		for _, r := range found {
			if _, err := tx.Exec(`INSERT INTO pages (pages, rowid, title, headings, content) VALUES ('delete', ?, ?, ?, ?)`,
				r.id, normalizeText(r.title), normalizeText(r.headings), normalizeText(r.content)); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`DELETE FROM pages_trigram WHERE rowid = ?`, r.id); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`DELETE FROM page_text WHERE id = ?`, r.id); err != nil {
				return nil, err
			}
		}
	}
	return removed, nil
}

// Search returns one page of the hits for query, restricted to pageIDs when
// that is non-nil. Every statement runs under ctx: once ctx ends, the running
// statement is interrupted and Search returns ctx's error and no result.
//
// The hits are the token matches of the pages table, in their tiers, followed
// by the substring-only matches of pages_trigram (substringOnlyWhere). The
// counts, the ranking and the rendering run under one read lock, which index
// writes wait for, so they see the same index.
func (s *SQLiteIndex) Search(ctx context.Context, query string, pageIDs []string, offset, limit int) (*SearchResult, error) {
	query = strings.TrimSpace(query)
	// ftsQuery, not the raw query, decides whether there's anything to MATCH
	// on: a query built entirely from characters outside the tokenizer's
	// word alphabet (e.g. "," or "'" alone) sanitizes to "" even though the
	// raw query wasn't empty, and `pages MATCH ''` is itself an FTS5 syntax
	// error — the same crash class #1577 reported, for the simplest
	// possible input.
	parsed := parseSearchQuery(query)
	ftsQuery := parsed.fts

	if len(pageIDs) == 0 && pageIDs != nil {
		return &SearchResult{
			Count:     0,
			Items:     []SearchResultItem{},
			Offset:    offset,
			Limit:     limit,
			TagFacets: []SearchTagFacet{},
		}, nil
	}

	if ftsQuery == "" && len(pageIDs) == 0 {
		return &SearchResult{
			Count:     0,
			Items:     []SearchResultItem{},
			Offset:    offset,
			Limit:     limit,
			TagFacets: []SearchTagFacet{},
		}, nil
	}

	sr := &SearchResult{TagFacets: []SearchTagFacet{}}

	err := s.withDBRead(func(db *sql.DB) error {
		var tokenCount int
		whereClause, whereArgs := buildSearchWhereClause(ftsQuery, pageIDs)

		countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM pages WHERE %s;`, whereClause)
		if err := db.QueryRowContext(ctx, countQuery, whereArgs...).Scan(&tokenCount); err != nil {
			return err
		}
		substringWhere, substringArgs, hasSubstring := substringOnlyWhere(parsed, pageIDs)
		var substringCount int
		if hasSubstring {
			countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM pages_trigram WHERE %s;`, substringWhere)
			if err := db.QueryRowContext(ctx, countQuery, substringArgs...).Scan(&substringCount); err != nil {
				return err
			}
		}
		sr.Count = tokenCount + substringCount

		var results []SearchResultItem
		var err error
		if ftsQuery == "" {
			results, err = listFilteredPages(ctx, db, whereClause, whereArgs, offset, limit)
		} else {
			var substring *substringPart
			if hasSubstring {
				substring = &substringPart{where: substringWhere, args: substringArgs}
			}
			var ranked []rankedMatch
			ranked, err = rankMatches(ctx, db, parsed, whereClause, whereArgs, substring, offset, limit)
			if err == nil {
				results, err = renderRanked(ctx, db, parsed, ranked)
			}
		}
		if err != nil {
			return err
		}
		sr.Items = results
		sr.Offset = offset
		sr.Limit = limit
		return nil
	})
	if err != nil {
		s.markDamaged(err)
		return nil, err
	}
	return sr, nil
}

// rankedMatch is one ranked hit: its rowid in pages (and pages_trigram),
// whether only pages_trigram matched it, and its bm25 score in that table.
type rankedMatch struct {
	rowid     int64
	substring bool
	score     float64
}

// substringPart is the substring-only condition of a query over
// pages_trigram (substringOnlyWhere) and its arguments.
type substringPart struct {
	where string
	args  []interface{}
}

// rankMatches returns one page of the matches, best first: the pages rows
// that match whereClause by tier (searchTiers), bm25 and rowid, then, when
// substring is not nil, the substring-only matches in one more tier, by bm25
// over pages_trigram. rowid breaks ties so pages keep their order from page
// to page. It reads no page text, so the sort holds a few numbers per match
// instead of each match's text, highlight and snippet.
//
// ctx bounds this statement only because its heavy work (MATCH, bm25 and the
// sort) runs in the first sqlite3_step, which the driver interrupts when ctx
// ends; later rows.Next steps only read the sorted rows and are not
// interrupted. An ORDER BY that an index satisfies under the LIMIT, or
// SQLITE_ENABLE_SORTER_REFERENCES, would move that work into those
// uninterruptible steps.
func rankMatches(ctx context.Context, db *sql.DB, parsed searchQuery, whereClause string, whereArgs []interface{}, substring *substringPart, offset, limit int) ([]rankedMatch, error) {
	orderBy, orderArgs := searchOrderBy(parsed)
	rankQuery := fmt.Sprintf(`
		SELECT rowid, 0 AS substring_only, %s AS bm25_score
		FROM pages
		WHERE %s
		ORDER BY %s, rowid
		LIMIT ? OFFSET ?;
	`, searchRankExpr(true), whereClause, orderBy)
	queryArgs := append(append(append([]interface{}{}, whereArgs...), orderArgs...), limit, offset)
	if substring != nil {
		tierExpr, tierArgs, _ := searchTierExpr(parsed)
		substringTier, substringTierArgs := substringTierExpr(parsed)
		rankQuery = fmt.Sprintf(`
		SELECT rowid, substring_only, score FROM (
			SELECT rowid, %s AS tier, 0 AS substring_only, %s AS score
			FROM pages
			WHERE %s
			UNION ALL
			SELECT rowid, %s, 1, %s
			FROM pages_trigram
			WHERE %s
		)
		ORDER BY tier, substring_only, score ASC, rowid
		LIMIT ? OFFSET ?;
	`, tierExpr, searchRankExpr(true), whereClause, substringTier, substringRankExpr, substring.where)
		queryArgs = append(append(append(append(append([]interface{}{}, tierArgs...), whereArgs...), substringTierArgs...), substring.args...), limit, offset)
	}
	rows, err := db.QueryContext(ctx, rankQuery, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)

	var ranked []rankedMatch
	for rows.Next() {
		var m rankedMatch
		if err := rows.Scan(&m.rowid, &m.substring, &m.score); err != nil {
			return nil, err
		}
		ranked = append(ranked, m)
	}
	return ranked, rows.Err()
}

// renderRanked returns the result items of ranked, in that order: the token
// matches with SQLite's highlight and snippet (renderMatches), the
// substring-only matches with marks set in Go (renderSubstringMatches).
func renderRanked(ctx context.Context, db *sql.DB, parsed searchQuery, ranked []rankedMatch) ([]SearchResultItem, error) {
	var tokenRowids, substringRowids []int64
	for _, m := range ranked {
		if m.substring {
			substringRowids = append(substringRowids, m.rowid)
		} else {
			tokenRowids = append(tokenRowids, m.rowid)
		}
	}
	tokenItems, err := renderMatches(ctx, db, parsed.fts, titleMarkWords(parsed), tokenRowids)
	if err != nil {
		return nil, err
	}
	substringItems, err := renderSubstringMatches(ctx, db, parsed.substringTerms, substringRowids)
	if err != nil {
		return nil, err
	}

	// Non-nil so a query without a match serializes as [] and not null.
	results := make([]SearchResultItem, 0, len(ranked))
	// Every statement runs under the same read lock, which index writes
	// wait for, so every ranked rowid is there.
	for _, m := range ranked {
		items := tokenItems
		if m.substring {
			items = substringItems
		}
		r, ok := items[m.rowid]
		if !ok {
			continue
		}
		if m.substring {
			r.Rank = rankFromBM25(m.score)
		}
		results = append(results, r)
	}
	return results, nil
}

// titleMarkWords are the words that a token match's title is marked with in
// Go when SQLite's highlight finds none of them there: the words that may
// match a title as a substring (the title substring tier). Shorter words and
// operator queries get no such marks.
func titleMarkWords(parsed searchQuery) []string {
	long, _ := titleSubstringWords(parsed)
	return long
}

// renderSubstringMatches returns the result items of substring-only matches
// by rowid. pages_trigram is contentless and has no highlight() or snippet(),
// so the title and an excerpt around the first hit are marked in Go
// (substring_highlight.go).
func renderSubstringMatches(ctx context.Context, db *sql.DB, terms []string, rowids []int64) (map[int64]SearchResultItem, error) {
	items := make(map[int64]SearchResultItem, len(rowids))
	if len(rowids) == 0 {
		return items, nil
	}
	const renderQuery = `
		SELECT rowid, pageID, path, kind, title, content
		FROM pages
		WHERE rowid IN (SELECT value FROM json_each(?));
	`
	rowidList, err := json.Marshal(rowids)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, renderQuery, string(rowidList))
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)

	for rows.Next() {
		var rowid int64
		var r SearchResultItem
		var title, content string
		if err := rows.Scan(&rowid, &r.PageID, &r.Path, &r.Kind, &title, &content); err != nil {
			return nil, err
		}
		r.Title = highlightSubstrings(title, terms)
		r.Excerpt = substringExcerpt(content, terms)
		items[rowid] = r
	}
	return items, rows.Err()
}

// renderMatches returns the result items of token-matched rowids by rowid,
// with the title highlight and snippet of ftsQuery. Its MATCH drives the
// query and +rowid keeps the rowid list a filter: as a rowid lookup, FTS5
// would evaluate the MATCH once per row. highlight() and snippet() then run
// for these rows only. The rowids travel as one JSON array, since a page of
// a search with a negative limit ("all") can hold more rowids than SQLite
// allows bound variables.
func renderMatches(ctx context.Context, db *sql.DB, ftsQuery string, titleWords []string, rowids []int64) (map[int64]SearchResultItem, error) {
	items := make(map[int64]SearchResultItem, len(rowids))
	if len(rowids) == 0 {
		return items, nil
	}
	renderQuery := fmt.Sprintf(`
		SELECT
			rowid,
			pageID,
			path,
			kind,
			%s AS highlighted_title,
			%s AS excerpt,
			content,
			%s AS bm25_score
		FROM pages
		WHERE pages MATCH ? AND +rowid IN (SELECT value FROM json_each(?));
	`, searchTitleExpr(true), searchExcerptExpr(true), searchRankExpr(true))
	rowidList, err := json.Marshal(rowids)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, renderQuery, ftsQuery, string(rowidList))
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)

	for rows.Next() {
		var rowid int64
		var r SearchResultItem
		var bm25Score float64
		var content string
		if err := rows.Scan(&rowid, &r.PageID, &r.Path, &r.Kind, &r.Title, &r.Excerpt, &content, &bm25Score); err != nil {
			return nil, err
		}
		if !strings.Contains(r.Title, hitStart) && len(titleWords) > 0 {
			// The token match is in the text; a title that holds a word only
			// inside a longer word (the title substring tier) gets that mark.
			r.Title = highlightSubstrings(r.Title, titleWords)
		} else {
			r.Title = sanitizeSearchTitle(r.Title)
		}
		if strings.TrimSpace(r.Excerpt) == "" {
			r.Excerpt = excerpt.FromBody(content)
		}
		r.Rank = rankFromBM25(bm25Score)
		items[rowid] = r
	}
	return items, rows.Err()
}

// listFilteredPages returns one page of the pages that whereClause (a page
// filter without a query) selects, by title and path.
func listFilteredPages(ctx context.Context, db *sql.DB, whereClause string, whereArgs []interface{}, offset, limit int) ([]SearchResultItem, error) {
	listQuery := fmt.Sprintf(`
		SELECT pageID, path, kind, title, content
		FROM pages
		WHERE %s
		ORDER BY %s
		LIMIT ? OFFSET ?;
	`, whereClause, searchOrderByExpr(false))
	queryArgs := append(append([]interface{}{}, whereArgs...), limit, offset)
	rows, err := db.QueryContext(ctx, listQuery, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)

	// Non-nil so a query without a match serializes as [] and not null.
	results := []SearchResultItem{}
	for rows.Next() {
		var r SearchResultItem
		var content string
		if err := rows.Scan(&r.PageID, &r.Path, &r.Kind, &r.Title, &content); err != nil {
			return nil, err
		}
		r.Title = sanitizeSearchTitle(r.Title)
		r.Excerpt = excerpt.FromBody(content)
		r.Rank = 1
		results = append(results, r)
	}
	return results, rows.Err()
}

// rankFromBM25 converts a bm25 score to a rank (lower score = higher rank).
func rankFromBM25(score float64) float64 {
	if score < 0 {
		score = 0
	}
	return 1.0 / (1.0 + score)
}

func closeRows(rows *sql.Rows) {
	if err := rows.Close(); err != nil {
		slog.Default().Error("could not close rows", "error", err)
	}
}

// SearchPageIDs returns the IDs of all pages matching query, restricted to
// pageIDs when that is non-nil, in no particular order: the same set Search
// counts (token matches, then substring-only matches). It honours ctx like
// Search. Its caller, the tag facets, needs only the set, so it computes no
// bm25 and sorts nothing.
func (s *SQLiteIndex) SearchPageIDs(ctx context.Context, query string, pageIDs []string) ([]string, error) {
	query = strings.TrimSpace(query)
	parsed := parseSearchQuery(query)
	ftsQuery := parsed.fts

	if len(pageIDs) == 0 && pageIDs != nil {
		return []string{}, nil
	}

	if ftsQuery == "" && len(pageIDs) == 0 {
		return []string{}, nil
	}

	var result []string

	err := s.withDBRead(func(db *sql.DB) error {
		whereClause, whereArgs := buildSearchWhereClause(ftsQuery, pageIDs)
		ids, err := queryPageIDs(ctx, db, `SELECT pageID FROM pages WHERE `+whereClause, whereArgs)
		if err != nil {
			return err
		}
		result = ids

		if substringWhere, substringArgs, ok := substringOnlyWhere(parsed, pageIDs); ok {
			// The subquery keeps the trigram MATCH the driver; pages is read
			// by rowid only for the pageID.
			substringQuery := `
			SELECT p.pageID
			FROM (SELECT rowid FROM pages_trigram WHERE ` + substringWhere + `) AS s
			CROSS JOIN pages AS p ON p.rowid = s.rowid`
			ids, err := queryPageIDs(ctx, db, substringQuery, substringArgs)
			if err != nil {
				return err
			}
			result = append(result, ids...)
		}
		return nil
	})
	if err != nil {
		s.markDamaged(err)
		return nil, err
	}
	return result, nil
}

// queryPageIDs runs query, whose rows are a pageID each, and returns them.
func queryPageIDs(ctx context.Context, db *sql.DB, query string, args []interface{}) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)

	var ids []string
	for rows.Next() {
		var pageID string
		if err := rows.Scan(&pageID); err != nil {
			return nil, err
		}
		ids = append(ids, pageID)
	}
	return ids, rows.Err()
}

// hitStart and hitEnd are the single-byte markers highlight() puts around a
// hit in the title (searchTitleExpr); sanitizeSearchTitle turns them into
// <b>/</b>.
const (
	hitStart = "\u0002"
	hitEnd   = "\u0003"
)

// highlightMarkerReplacer replaces the hit markers in page text with a
// space, so page text can never fake a highlight. A space rather than
// nothing keeps the words on either side apart.
var highlightMarkerReplacer = strings.NewReplacer(hitStart, " ", hitEnd, " ")

func stripHighlightMarkers(text string) string {
	return highlightMarkerReplacer.Replace(text)
}

func sanitizeSearchTitle(title string) string {
	return htmlutil.EscapeTextWithAllowedMarkers(
		title,
		htmlutil.AllowedMarker{Marker: hitStart, HTML: "<b>"},
		htmlutil.AllowedMarker{Marker: hitEnd, HTML: "</b>"},
	)
}

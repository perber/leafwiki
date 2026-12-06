package sharing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/perber/wiki/internal/core/shared/sqliteutil"
	_ "modernc.org/sqlite"
)

// ListedShareLink is a link with its statistics, for the admin list.
type ListedShareLink struct {
	*ShareLink
	Views          int64      // total over all days
	LastAccessedAt *time.Time // nil = never opened
}

// LinkViews are the views of one link that are not stored yet.
type LinkViews struct {
	PerDay         map[string]int64 // UTC day (YYYY-MM-DD) -> views
	LastAccessedAt time.Time
}

// ShareLinkStore persists share links in share_links.db, storing only a
// SHA-256 hash of each token, and their views per UTC day and last access
// (ADR-0028). It is real state: quarantined on corruption (ADR-0013) and part
// of snapshots (ADR-0016). Same shape as FavoritesStore.
type ShareLinkStore struct {
	mu        sync.Mutex
	db        *sql.DB
	suspended bool // set by PauseForSwap until Replace reopens the file
	log       *slog.Logger
}

// NewShareLinkStore opens (or creates) storageDir/share_links.db.
func NewShareLinkStore(storageDir string, log *slog.Logger) (*ShareLinkStore, error) {
	normalized := filepath.FromSlash(strings.ReplaceAll(storageDir, `\`, `/`))
	dbPath := filepath.Join(normalized, "share_links.db")

	s := &ShareLinkStore{log: log}
	err := sqliteutil.OpenWithPolicy(dbPath, sqliteutil.QuarantineOnCorruption, func() error {
		db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
		if err != nil {
			return fmt.Errorf("failed to open share links database: %w", err)
		}
		s.db = db
		if err := s.ensureSchema(); err != nil {
			_ = db.Close()
			s.db = nil
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *ShareLinkStore) ensureSchema() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS share_links (
			id                  TEXT PRIMARY KEY,
			token_hash          TEXT NOT NULL UNIQUE,
			page_id             TEXT NOT NULL,
			include_descendants INTEGER NOT NULL,
			expires_at          TIMESTAMP NULL,
			created_by          TEXT NOT NULL,
			created_at          TIMESTAMP NOT NULL
		);
		CREATE INDEX IF NOT EXISTS share_links_page_id_idx ON share_links(page_id);
		CREATE TABLE IF NOT EXISTS share_link_stats (
			link_id          TEXT PRIMARY KEY,
			last_accessed_at TIMESTAMP NOT NULL
		);
		CREATE TABLE IF NOT EXISTS share_link_daily_views (
			link_id TEXT NOT NULL,
			day     TEXT NOT NULL,
			views   INTEGER NOT NULL,
			PRIMARY KEY (link_id, day)
		);
	`)
	return err
}

// withDB runs fn, or fails while the store is suspended for a restore.
func (s *ShareLinkStore) withDB(fn func(db *sql.DB) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.suspended || s.db == nil {
		return errShareLinkStoreUnavailable()
	}
	return fn(s.db)
}

// Insert stores link with its token hash.
func (s *ShareLinkStore) Insert(ctx context.Context, link *ShareLink) error {
	return s.withDB(func(db *sql.DB) error {
		_, err := db.ExecContext(ctx,
			`INSERT INTO share_links (id, token_hash, page_id, include_descendants, expires_at, created_by, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			link.ID, link.tokenHash, link.PageID, link.IncludeDescendants, nullableTime(link.ExpiresAt), link.CreatedBy, link.CreatedAt.UTC(),
		)
		if err != nil {
			return fmt.Errorf("failed to insert share link %s: %w", link.ID, err)
		}
		return nil
	})
}

// FindByTokenHash returns the link for tokenHash (ignoring expiry) or errLinkNotStored.
func (s *ShareLinkStore) FindByTokenHash(ctx context.Context, tokenHash string) (*ShareLink, error) {
	var link *ShareLink
	err := s.withDB(func(db *sql.DB) error {
		var err error
		link, err = scanLink(db.QueryRowContext(ctx,
			`SELECT `+linkColumns+`, token_hash FROM share_links WHERE token_hash = ?`, tokenHash), true)
		return err
	})
	if err != nil {
		return nil, err
	}
	return link, nil
}

// The list queries order newest first, ties by ID, and never select token_hash.
// The admin list adds each link's total views and last access.
const (
	listByPageQuery       = `SELECT ` + linkColumns + ` FROM share_links WHERE page_id = ? ORDER BY created_at DESC, id`
	listAllWithStatsQuery = `SELECT ` + linkColumns + `,
		COALESCE((SELECT SUM(d.views) FROM share_link_daily_views d WHERE d.link_id = share_links.id), 0), s.last_accessed_at
		FROM share_links LEFT JOIN share_link_stats s ON s.link_id = share_links.id ORDER BY created_at DESC, id`
)

// The flush upserts write nothing for a link that no longer exists, so views
// counted before a revoke don't outlive it. last_accessed_at is stored in
// whole seconds, so MAX over the stored text is the latest time.
const (
	upsertDailyViewsQuery = `INSERT INTO share_link_daily_views (link_id, day, views)
		SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM share_links WHERE id = ?)
		ON CONFLICT (link_id, day) DO UPDATE SET views = views + excluded.views`
	upsertLastAccessQuery = `INSERT INTO share_link_stats (link_id, last_accessed_at)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM share_links WHERE id = ?)
		ON CONFLICT (link_id) DO UPDATE SET last_accessed_at = MAX(last_accessed_at, excluded.last_accessed_at)`
)

// ListByPage returns the links of pageID, newest first, without their token hashes.
func (s *ShareLinkStore) ListByPage(ctx context.Context, pageID string) ([]*ShareLink, error) {
	return s.queryLinks(ctx, listByPageQuery, pageID)
}

// ListAllWithStats returns every link, newest first, without their token
// hashes, with their total views and last access.
func (s *ShareLinkStore) ListAllWithStats(ctx context.Context) ([]ListedShareLink, error) {
	var links []ListedShareLink
	err := s.queryRows(ctx, listAllWithStatsQuery, nil, func(rows *sql.Rows) error {
		var (
			listed ListedShareLink
			last   sql.NullTime
			err    error
		)
		if listed.ShareLink, err = scanLink(rows, false, &listed.Views, &last); err != nil {
			return err
		}
		if last.Valid {
			t := last.Time.UTC()
			listed.LastAccessedAt = &t
		}
		links = append(links, listed)
		return nil
	})
	return links, err
}

// queryLinks runs query and scans its rows as links.
func (s *ShareLinkStore) queryLinks(ctx context.Context, query string, args ...any) ([]*ShareLink, error) {
	var links []*ShareLink
	err := s.queryRows(ctx, query, args, func(rows *sql.Rows) error {
		link, err := scanLink(rows, false)
		if err != nil {
			return err
		}
		links = append(links, link)
		return nil
	})
	return links, err
}

// queryRows runs query and calls scan for each row. query is always a
// package constant, never built from input; values are bound through args.
func (s *ShareLinkStore) queryRows(ctx context.Context, query string, args []any, scan func(*sql.Rows) error) error {
	return s.withDB(func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to list share links: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

// FlushViews adds views to the stored counts in one transaction; views of a
// link that no longer exists are dropped.
func (s *ShareLinkStore) FlushViews(ctx context.Context, views map[string]LinkViews) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for id, v := range views {
			for day, n := range v.PerDay {
				if _, err := tx.ExecContext(ctx, upsertDailyViewsQuery, id, day, n, id); err != nil {
					return fmt.Errorf("failed to store views of share link %s: %w", id, err)
				}
			}
			last := v.LastAccessedAt.UTC().Truncate(time.Second)
			if _, err := tx.ExecContext(ctx, upsertLastAccessQuery, id, last, id); err != nil {
				return fmt.Errorf("failed to store last access of share link %s: %w", id, err)
			}
		}
		return nil
	})
}

// Delete removes the link id with its statistics and reports whether it existed.
func (s *ShareLinkStore) Delete(ctx context.Context, id string) (bool, error) {
	var removed bool
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("failed to delete share link %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		removed = n > 0
		for _, q := range []string{`DELETE FROM share_link_stats WHERE link_id = ?`, `DELETE FROM share_link_daily_views WHERE link_id = ?`} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return fmt.Errorf("failed to delete statistics of share link %s: %w", id, err)
			}
		}
		return nil
	})
	return removed, err
}

// inTx runs fn in a transaction, committed when fn succeeds.
func (s *ShareLinkStore) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return s.withDB(func(db *sql.DB) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("failed to begin share link transaction: %w", err)
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	})
}

// PauseForSwap closes the database and keeps it closed until Replace, so a
// live restore can rename the file (restore.SwappableStore). Idempotent.
func (s *ShareLinkStore) PauseForSwap() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.suspended = true
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// Replace reopens share_links.db from storageDir after a restore.
func (s *ShareLinkStore) Replace(storageDir string) error {
	fresh, err := NewShareLinkStore(storageDir, s.log)
	if err != nil {
		return err
	}

	s.mu.Lock()
	old := s.db
	s.db = fresh.db
	s.suspended = false
	s.mu.Unlock()

	if old != nil {
		if err := old.Close(); err != nil && s.log != nil {
			s.log.Warn("failed to close previous share link store after restore", "error", err)
		}
	}
	return nil
}

// Close closes the database.
func (s *ShareLinkStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db != nil {
		if err := s.db.Close(); err != nil {
			return err
		}
		s.db = nil
	}
	return nil
}

// linkColumns are the columns scanLink reads, in its order. token_hash is not
// among them: only a lookup by hash selects it, appended last.
const linkColumns = `id, page_id, include_descendants, expires_at, created_by, created_at`

// rowScanner is *sql.Row or *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanLink reads one row of linkColumns, followed by token_hash if withHash,
// then by the columns extra points to.
func scanLink(row rowScanner, withHash bool, extra ...any) (*ShareLink, error) {
	var (
		l         ShareLink
		expiresAt sql.NullTime
	)
	dest := []any{&l.ID, &l.PageID, &l.IncludeDescendants, &expiresAt, &l.CreatedBy, &l.CreatedAt}
	if withHash {
		dest = append(dest, &l.tokenHash)
	}
	dest = append(dest, extra...)
	err := row.Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errLinkNotStored
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read share link: %w", err)
	}
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		l.ExpiresAt = &t
	}
	l.CreatedAt = l.CreatedAt.UTC()
	return &l, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

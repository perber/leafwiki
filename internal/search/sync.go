package search

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/perber/wiki/internal/core/shared/sqliteutil"
)

// syncBatchSize is how many pages SyncPages writes per transaction. A search
// waits while one is written, so it is kept small.
const syncBatchSize = 20

// errIncompleteIndex reports search tables that don't hold the same pages.
var errIncompleteIndex = errors.New("search tables disagree on the indexed pages")

// IsDamaged reports whether err, from a method of SQLiteIndex, means that the
// index itself is damaged. Clear plus a full reindex repairs that.
func IsDamaged(err error) bool {
	return errors.Is(err, errIncompleteIndex) || sqliteutil.IsSQLiteRecoverableError(err)
}

// SyncResult counts what SyncPages did. Failures are the pages it could not
// index, which are not searchable afterwards.
type SyncResult struct {
	Indexed, Removed, Unchanged int
	Failures                    []IndexFailure
}

// syncState records the pages written while a SyncPages call runs. Guarded by
// SQLiteIndex.mu.
type syncState struct {
	touched map[string]struct{} // page IDs indexed or removed since the sync began
	cleared bool                // Clear ran since the sync began
}

// touchedDuringSync tells a running SyncPages that ids were just written by
// someone else. The caller holds s.mu (withDB).
func (s *SQLiteIndex) touchedDuringSync(ids ...string) {
	if s.sync == nil {
		return
	}
	for _, id := range ids {
		s.sync.touched[id] = struct{}{}
	}
}

// SyncPages makes the index hold exactly the pages load returns, writing only
// those that are new or whose fingerprint differs from the stored one and
// removing the rest. Boot uses it instead of a full reindex (ADR-0022).
//
// load runs after the sync started to record other writes, so whatever it
// reads is at least as old as they are: a page that is saved or deleted while
// the sync runs keeps that newer state. If Clear runs meanwhile, the sync
// stops without an error, because the caller of Clear refills the index.
//
// When the tables are damaged it returns an error for which IsDamaged is true
// and the caller has to fall back to Clear plus a full reindex.
func (s *SQLiteIndex) SyncPages(ctx context.Context, load func(context.Context) ([]IndexPageInput, error)) (SyncResult, error) {
	var result SyncResult
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	stored, err := s.beginSync(ctx)
	if err != nil {
		return result, err
	}
	defer s.endSync()

	pages, err := load(ctx)
	if err != nil {
		return result, err
	}
	var changed []IndexPageInput
	for _, page := range pages {
		if stored[page.PageID] == string(pageFingerprint(page)) {
			delete(stored, page.PageID)
			result.Unchanged++
			continue
		}
		changed = append(changed, page)
	}

	for batch := range slices.Chunk(changed, syncBatchSize) {
		prepared, failures := preparePages(batch)
		result.Failures = append(result.Failures, failures...)
		err := s.syncBatch(ctx, func(tx *sql.Tx, sync *syncState) error {
			prepared = slices.DeleteFunc(prepared, func(p preparedPage) bool { return sync.has(p.pageID) })
			return writePages(tx, prepared)
		})
		if errors.Is(err, errIndexCleared) {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		for _, p := range prepared {
			delete(stored, p.pageID)
		}
		result.Indexed += len(prepared)
	}

	// Left in stored: pages that load didn't return or that can't be indexed.
	gone := make([]string, 0, len(stored))
	for id := range stored {
		gone = append(gone, id)
	}
	for batch := range slices.Chunk(gone, syncBatchSize) {
		err := s.syncBatch(ctx, func(tx *sql.Tx, sync *syncState) error {
			batch = slices.DeleteFunc(batch, sync.has)
			_, err := removePages(tx, "pageID = ?", batch)
			return err
		})
		if errors.Is(err, errIndexCleared) {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		result.Removed += len(batch)
	}
	return result, nil
}

func (s *syncState) has(pageID string) bool {
	_, ok := s.touched[pageID]
	return ok
}

// beginSync starts recording other writes and returns the stored fingerprint
// of every indexed page.
func (s *SQLiteIndex) beginSync(ctx context.Context) (map[string]string, error) {
	stored := map[string]string{}
	err := s.withDB(func(db *sql.DB) error {
		if err := checkSameRows(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, `SELECT pageID, fingerprint FROM page_rows`)
		if err != nil {
			return err
		}
		defer closeRows(rows)
		for rows.Next() {
			var id, fingerprint string
			if err := rows.Scan(&id, &fingerprint); err != nil {
				return err
			}
			stored[id] = fingerprint
		}
		if err := rows.Err(); err != nil {
			return err
		}
		s.sync = &syncState{touched: map[string]struct{}{}}
		return nil
	})
	return stored, err
}

func (s *SQLiteIndex) endSync() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sync = nil
}

// checkSameRows compares the row counts of the search tables. Each write
// changes all of them in one transaction, so a difference means damage. It
// reads FTS5's docsize and content tables, whose size doesn't depend on the
// text, or only their keys. Damage inside the inverted index stays unseen
// here; a search that meets it calls markDamaged.
func checkSameRows(ctx context.Context, db *sql.DB) error {
	var pages, docsize, content, trigram int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM page_rows),
		(SELECT count(*) FROM pages_docsize),
		(SELECT count(*) FROM pages_content),
		(SELECT count(*) FROM pages_trigram_docsize)`).Scan(&pages, &docsize, &content, &trigram); err != nil {
		return err
	}
	if pages != docsize || pages != content || pages != trigram {
		return fmt.Errorf("%w: page_rows %d, pages %d, page contents %d, pages_trigram %d", errIncompleteIndex, pages, docsize, content, trigram)
	}
	return nil
}

// errIndexCleared ends a sync whose index was cleared meanwhile.
var errIndexCleared = errors.New("search index cleared during sync")

// syncBatch runs fn in one transaction of the running sync.
func (s *SQLiteIndex) syncBatch(ctx context.Context, fn func(tx *sql.Tx, sync *syncState) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.withTx(func(tx *sql.Tx) error {
		if s.sync.cleared {
			return errIndexCleared
		}
		return fn(tx, s.sync)
	})
}

// markDamaged makes the next open rebuild search.db when err, from a search,
// means that the index is damaged: opening only checks what is cheap to
// check, and the sync at boot trusts rows whose fingerprint matches.
func (s *SQLiteIndex) markDamaged(err error) {
	if err == nil || !IsDamaged(err) {
		return
	}
	slog.Default().Warn("search index is damaged, it is rebuilt on the next start or resync", "error", err)
	if markErr := s.withDB(func(db *sql.DB) error {
		_, err := db.Exec(`PRAGMA user_version = 0`)
		return err
	}); markErr != nil {
		slog.Default().Warn("failed to mark the search index for a rebuild", "error", markErr)
	}
}

// pageFingerprint identifies everything the index stores about a page. How
// that is turned into rows is covered by searchSchemaVersion.
func pageFingerprint(in IndexPageInput) []byte {
	h := sha256.New()
	for _, field := range []string{in.Path, in.FilePath, in.Title, string(in.Kind), in.Raw} {
		// The length keeps text that moves from one field to the next apart.
		_ = binary.Write(h, binary.BigEndian, uint64(len(field)))
		_, _ = h.Write([]byte(field))
	}
	return h.Sum(nil)
}

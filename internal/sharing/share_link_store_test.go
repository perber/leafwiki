package sharing

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/test_utils"
)

func newTestStore(t *testing.T) *ShareLinkStore {
	t.Helper()
	store, err := NewShareLinkStore(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(store.Close, t) })
	return store
}

// storedLinkIDs returns the IDs of every stored link, newest first.
func storedLinkIDs(t *testing.T, store *ShareLinkStore) []string {
	t.Helper()
	links, err := store.ListAllWithStats(context.Background())
	if err != nil {
		t.Fatalf("storedLinkIDs: %v", err)
	}
	var ids []string
	for _, l := range links {
		ids = append(ids, l.ID)
	}
	return ids
}

// linksOf drops the statistics of a listing, for tests that compare links only.
func linksOf(listed []ListedShareLink, err error) ([]*ShareLink, error) {
	if err != nil {
		return nil, err
	}
	links := make([]*ShareLink, 0, len(listed))
	for _, l := range listed {
		links = append(links, l.ShareLink)
	}
	return links, nil
}

func testLink(id, pageID, tokenHash string) *ShareLink {
	return &ShareLink{
		ID:        id,
		PageID:    pageID,
		CreatedBy: "editor-1",
		CreatedAt: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC),
		tokenHash: tokenHash,
	}
}

func TestShareLinkStore_CreatesDatabaseInStorageDir(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewShareLinkStore(tmp, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(store.Close, t)

	if _, err := os.Stat(filepath.Join(tmp, "share_links.db")); err != nil {
		t.Fatalf("expected share_links.db to exist: %v", err)
	}
}

func TestShareLinkStore_IdempotentSchema(t *testing.T) {
	tmp := t.TempDir()
	for i := 0; i < 3; i++ {
		store, err := NewShareLinkStore(tmp, nil)
		if err != nil {
			t.Fatalf("NewShareLinkStore (run %d): %v", i, err)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("Close (run %d): %v", i, err)
		}
	}
}

func TestShareLinkStore_Insert_ThenFindByTokenHash_RoundTrips(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	expires := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	want := testLink("share-1", "page-1", "hash-1")
	want.IncludeDescendants = true
	want.ExpiresAt = &expires

	if err := store.Insert(ctx, want); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	got, err := store.FindByTokenHash(ctx, "hash-1")
	if err != nil {
		t.Fatalf("FindByTokenHash: %v", err)
	}
	if got.ID != want.ID || got.PageID != want.PageID || !got.IncludeDescendants ||
		got.CreatedBy != want.CreatedBy || !got.CreatedAt.Equal(want.CreatedAt) ||
		got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestShareLinkStore_FindByTokenHash_UnknownIsNotFound(t *testing.T) {
	store := newTestStore(t)

	if _, err := store.FindByTokenHash(context.Background(), "nope"); !errors.Is(err, errLinkNotStored) {
		t.Fatalf("err = %v, want errLinkNotStored", err)
	}
}

func TestShareLinkStore_Insert_DuplicateTokenHashFails(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	if err := store.Insert(ctx, testLink("share-1", "page-1", "same-hash")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := store.Insert(ctx, testLink("share-2", "page-2", "same-hash")); err == nil {
		t.Fatal("expected a second link with the same token hash to be rejected")
	}
}

func TestShareLinkStore_Delete_ReportsWhetherARowWasRemoved(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	if err := store.Insert(ctx, testLink("share-1", "page-1", "hash-1")); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	removed, err := store.Delete(ctx, "share-1")
	if err != nil || !removed {
		t.Fatalf("Delete existing = %v, %v; want true, nil", removed, err)
	}
	removed, err = store.Delete(ctx, "share-1")
	if err != nil || removed {
		t.Fatalf("Delete again = %v, %v; want false, nil", removed, err)
	}
	if _, err := store.FindByTokenHash(ctx, "hash-1"); !errors.Is(err, errLinkNotStored) {
		t.Fatalf("deleted link still found: %v", err)
	}
}

func TestShareLinkStore_PauseForSwap_ClosesDBAndBlocksQueries(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	if err := store.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}
	if store.db != nil {
		t.Fatal("expected db to be nil immediately after PauseForSwap")
	}

	queries := []struct {
		name  string
		query func() error
	}{
		{name: "find by token hash", query: func() error { _, err := store.FindByTokenHash(ctx, "hash-1"); return err }},
		{name: "list a page's links", query: func() error { _, err := store.ListByPage(ctx, "page-1"); return err }},
		{name: "list all links", query: func() error { _, err := store.ListAllWithStats(ctx); return err }},
		{name: "flush views", query: func() error {
			return store.FlushViews(ctx, map[string]LinkViews{"share-1": viewsOn(testNow, map[string]int64{"2026-10-01": 1})})
		}},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.query()
			if loc, ok := sharederrors.AsLocalizedError(err); !ok || loc.Code != ErrCodeShareLinkStoreUnavailable {
				t.Fatalf("expected %s, got %v", ErrCodeShareLinkStoreUnavailable, err)
			}
			if store.db != nil {
				t.Fatal("a query against a suspended store must not reopen it")
			}
		})
	}
	if err := store.PauseForSwap(); err != nil {
		t.Fatalf("second PauseForSwap: %v", err)
	}
}

func TestShareLinkStore_Replace_ReopensAgainstNewFile(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	store, err := NewShareLinkStore(dir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(store.Close, t) })
	if err := store.Insert(ctx, testLink("pre-restore", "page-1", "h-pre")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := store.PauseForSwap(); err != nil {
		t.Fatalf("PauseForSwap: %v", err)
	}

	// Simulate a restore swapping in a different share_links.db.
	if err := os.Remove(filepath.Join(dir, "share_links.db")); err != nil {
		t.Fatalf("remove original share_links.db: %v", err)
	}
	replacement, err := NewShareLinkStore(dir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore (replacement): %v", err)
	}
	if err := replacement.Insert(ctx, testLink("restored", "page-1", "h-restored")); err != nil {
		t.Fatalf("Insert (replacement): %v", err)
	}
	if err := replacement.Close(); err != nil {
		t.Fatalf("Close (replacement): %v", err)
	}

	if err := store.Replace(dir); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if ids := storedLinkIDs(t, store); len(ids) != 1 || ids[0] != "restored" {
		t.Fatalf("expected Replace to reflect the file on disk (restored), got %v", ids)
	}
}

// A corrupt share_links.db is moved aside with its sidecars, never deleted,
// and the store keeps working on an empty database (ADR-0013).
func TestNewShareLinkStore_CorruptFileIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "share_links.db")
	files := test_utils.WriteCorruptSQLiteDB(t, dbPath)

	store, err := NewShareLinkStore(dir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(store.Close, t)
	if err := store.Insert(context.Background(), testLink("share-1", "page-1", "hash-1")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	test_utils.AssertSQLiteQuarantined(t, dbPath, files)
}

// Both lists are newest first (ties by ID) and never carry the token hash;
// ListByPage keeps only the page's links.
func TestShareLinkStore_List_ReturnsLinksNewestFirstWithoutHash(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	expires := base.Add(48 * time.Hour)
	for _, l := range []struct {
		id, pageID string
		createdAt  time.Time
	}{
		{id: "old", pageID: "page-1", createdAt: base},
		{id: "new", pageID: "page-1", createdAt: base.Add(2 * time.Hour)},
		{id: "middle", pageID: "page-1", createdAt: base.Add(time.Hour)},
		{id: "tie-b", pageID: "page-2", createdAt: base.Add(3 * time.Hour)},
		{id: "tie-a", pageID: "page-2", createdAt: base.Add(3 * time.Hour)},
		// created_at is stored as text with trailing zero digits trimmed, so
		// these differ in length; the order must still follow the time.
		{id: "a-whole-second", pageID: "page-4", createdAt: base},
		{id: "b-half-second", pageID: "page-4", createdAt: base.Add(500 * time.Millisecond)},
		{id: "c-0.45s", pageID: "page-4", createdAt: base.Add(450 * time.Millisecond)},
		{id: "d-1ns", pageID: "page-4", createdAt: base.Add(time.Nanosecond)},
	} {
		link := testLink(l.id, l.pageID, "hash-"+l.id)
		link.CreatedAt = l.createdAt
		if l.id == "new" {
			link.IncludeDescendants = true
			link.ExpiresAt = &expires
		}
		if err := store.Insert(ctx, link); err != nil {
			t.Fatalf("Insert %s: %v", l.id, err)
		}
	}

	tests := []struct {
		name    string
		list    func() ([]*ShareLink, error)
		wantIDs []string
	}{
		{name: "a page's links", list: func() ([]*ShareLink, error) { return store.ListByPage(ctx, "page-1") }, wantIDs: []string{"new", "middle", "old"}},
		{name: "same time, ordered by id", list: func() ([]*ShareLink, error) { return store.ListByPage(ctx, "page-2") }, wantIDs: []string{"tie-a", "tie-b"}},
		{name: "a page without links", list: func() ([]*ShareLink, error) { return store.ListByPage(ctx, "page-3") }, wantIDs: nil},
		{name: "sub-second times of different lengths", list: func() ([]*ShareLink, error) { return store.ListByPage(ctx, "page-4") }, wantIDs: []string{"b-half-second", "c-0.45s", "d-1ns", "a-whole-second"}},
		{name: "all links", list: func() ([]*ShareLink, error) { return linksOf(store.ListAllWithStats(ctx)) }, wantIDs: []string{"tie-a", "tie-b", "new", "middle", "b-half-second", "c-0.45s", "d-1ns", "a-whole-second", "old"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			links, err := tc.list()
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			var ids []string
			for _, l := range links {
				ids = append(ids, l.ID)
				if l.tokenHash != "" {
					t.Errorf("link %s carries its token hash", l.ID)
				}
			}
			if strings.Join(ids, ",") != strings.Join(tc.wantIDs, ",") {
				t.Errorf("ids = %v, want %v", ids, tc.wantIDs)
			}
		})
	}

	links, err := store.ListByPage(ctx, "page-1")
	if err != nil {
		t.Fatalf("ListByPage: %v", err)
	}
	got := links[0]
	if got.PageID != "page-1" || !got.IncludeDescendants || got.CreatedBy != "editor-1" ||
		!got.CreatedAt.Equal(base.Add(2*time.Hour)) || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("listed link = %+v, want every stored field but the hash", got)
	}
}

func TestShareLinkStore_ListAllWithStats_EmptyStoreIsEmpty(t *testing.T) {
	store := newTestStore(t)

	links, err := store.ListAllWithStats(context.Background())
	if err != nil || len(links) != 0 {
		t.Fatalf("ListAllWithStats = %v, %v; want no links", links, err)
	}
}

// viewsOn is the pending views of one link: views per UTC day and the last access.
func viewsOn(last time.Time, perDay map[string]int64) LinkViews {
	return LinkViews{PerDay: perDay, LastAccessedAt: last}
}

func mustFlush(t *testing.T, store *ShareLinkStore, views map[string]LinkViews) {
	t.Helper()
	if err := store.FlushViews(context.Background(), views); err != nil {
		t.Fatalf("FlushViews: %v", err)
	}
}

// dailyViewRows returns every row of share_link_daily_views as "link/day" -> views.
func dailyViewRows(t *testing.T, store *ShareLinkStore) map[string]int64 {
	t.Helper()
	rows := map[string]int64{}
	err := store.withDB(func(db *sql.DB) error {
		res, err := db.Query(`SELECT link_id, day, views FROM share_link_daily_views`)
		if err != nil {
			return err
		}
		defer func() { _ = res.Close() }()
		for res.Next() {
			var id, day string
			var views int64
			if err := res.Scan(&id, &day, &views); err != nil {
				return err
			}
			rows[id+"/"+day] = views
		}
		return res.Err()
	})
	if err != nil {
		t.Fatalf("read share_link_daily_views: %v", err)
	}
	return rows
}

// statsRows counts the rows of share_link_stats.
func statsRows(t *testing.T, store *ShareLinkStore) int {
	t.Helper()
	var n int
	if err := store.withDB(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM share_link_stats`).Scan(&n)
	}); err != nil {
		t.Fatalf("count share_link_stats: %v", err)
	}
	return n
}

// listedByID lists every link with its statistics, keyed by ID.
func listedByID(t *testing.T, store *ShareLinkStore) map[string]ListedShareLink {
	t.Helper()
	links, err := store.ListAllWithStats(context.Background())
	if err != nil {
		t.Fatalf("ListAllWithStats: %v", err)
	}
	byID := map[string]ListedShareLink{}
	for _, l := range links {
		byID[l.ID] = l
	}
	return byID
}

// Flushes add up per link and UTC day; the last access is the latest one
// flushed, whatever order the flushes come in (AC-T1).
func TestShareLinkStore_FlushViews_AddsUpPerDayAndKeepsTheLatestAccess(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"opened", "never-opened"} {
		if err := store.Insert(ctx, testLink(id, "page-1", "hash-"+id)); err != nil {
			t.Fatalf("Insert %s: %v", id, err)
		}
	}
	late := time.Date(2026, 10, 2, 0, 0, 1, 0, time.UTC)
	early := time.Date(2026, 10, 1, 23, 59, 59, 0, time.UTC)

	mustFlush(t, store, map[string]LinkViews{"opened": viewsOn(late, map[string]int64{"2026-10-01": 2, "2026-10-02": 1})})
	mustFlush(t, store, map[string]LinkViews{"opened": viewsOn(early, map[string]int64{"2026-10-01": 3})})

	wantRows := map[string]int64{"opened/2026-10-01": 5, "opened/2026-10-02": 1}
	if got := dailyViewRows(t, store); len(got) != len(wantRows) || got["opened/2026-10-01"] != 5 || got["opened/2026-10-02"] != 1 {
		t.Errorf("daily rows = %v, want %v", got, wantRows)
	}
	listed := listedByID(t, store)
	opened, never := listed["opened"], listed["never-opened"]
	if opened.Views != 6 || opened.LastAccessedAt == nil || !opened.LastAccessedAt.Equal(late) || opened.LastAccessedAt.Location() != time.UTC {
		t.Errorf("opened = %d views, last access %v; want 6, %v UTC", opened.Views, opened.LastAccessedAt, late)
	}
	if never.Views != 0 || never.LastAccessedAt != nil {
		t.Errorf("never opened = %d views, last access %v; want 0, nil", never.Views, never.LastAccessedAt)
	}
	if opened.ShareLink == nil || opened.PageID != "page-1" || opened.CreatedBy != "editor-1" || opened.tokenHash != "" {
		t.Errorf("listed link = %+v, want the stored fields without the hash", opened.ShareLink)
	}
}

// A view recorded before its link was revoked writes nothing once the link
// is gone, so a revoked link leaves no statistics behind.
func TestShareLinkStore_FlushViews_ForADeletedLinkWritesNothing(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	if err := store.Insert(ctx, testLink("kept", "page-1", "hash-kept")); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	mustFlush(t, store, map[string]LinkViews{
		"kept":    viewsOn(testNow, map[string]int64{"2026-10-01": 1}),
		"deleted": viewsOn(testNow, map[string]int64{"2026-10-01": 4}),
	})

	if got := dailyViewRows(t, store); len(got) != 1 || got["kept/2026-10-01"] != 1 {
		t.Errorf("daily rows = %v, want only kept's", got)
	}
	if n := statsRows(t, store); n != 1 {
		t.Errorf("share_link_stats rows = %d, want 1", n)
	}
}

// Revoking a link deletes its statistics with it (AC-T4); other links keep theirs.
func TestShareLinkStore_Delete_RemovesTheLinksStatistics(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"revoked", "kept"} {
		if err := store.Insert(ctx, testLink(id, "page-1", "hash-"+id)); err != nil {
			t.Fatalf("Insert %s: %v", id, err)
		}
	}
	mustFlush(t, store, map[string]LinkViews{
		"revoked": viewsOn(testNow, map[string]int64{"2026-10-01": 1, "2026-10-02": 2}),
		"kept":    viewsOn(testNow, map[string]int64{"2026-10-01": 3}),
	})

	if removed, err := store.Delete(ctx, "revoked"); err != nil || !removed {
		t.Fatalf("Delete = %v, %v; want true, nil", removed, err)
	}

	if got := dailyViewRows(t, store); len(got) != 1 || got["kept/2026-10-01"] != 3 {
		t.Errorf("daily rows = %v, want only kept's", got)
	}
	if n := statsRows(t, store); n != 1 {
		t.Errorf("share_link_stats rows = %d, want only kept's", n)
	}
}

// The statistics tables hold a link ID, a UTC day, counts and one time per
// link, nothing about the visitor (AC-T3). Restore only probes share_links,
// so this is the guard for their shape.
func TestShareLinkStore_StatisticsTables_HaveExactlyTheseColumns(t *testing.T) {
	store := newTestStore(t)
	tests := []struct {
		name  string
		table string
		want  string
	}{
		{name: "last access per link", table: "share_link_stats", want: "link_id,last_accessed_at"},
		{name: "views per link and day", table: "share_link_daily_views", want: "link_id,day,views"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cols []string
			err := store.withDB(func(db *sql.DB) error {
				rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, tc.table)
				if err != nil {
					return err
				}
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var name string
					if err := rows.Scan(&name); err != nil {
						return err
					}
					cols = append(cols, name)
				}
				return rows.Err()
			})
			if err != nil {
				t.Fatalf("table_info %s: %v", tc.table, err)
			}
			if got := strings.Join(cols, ","); got != tc.want {
				t.Errorf("columns of %s = %s, want %s", tc.table, got, tc.want)
			}
		})
	}
}

// writeOldShareLinksDB writes dir/share_links.db as an instance before view
// statistics wrote it: only the share_links table, holding one link "old".
func writeOldShareLinksDB(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "share_links.db"))
	if err != nil {
		t.Fatalf("open old share_links.db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`
		CREATE TABLE share_links (
			id                  TEXT PRIMARY KEY,
			token_hash          TEXT NOT NULL UNIQUE,
			page_id             TEXT NOT NULL,
			include_descendants INTEGER NOT NULL,
			expires_at          TIMESTAMP NULL,
			created_by          TEXT NOT NULL,
			created_at          TIMESTAMP NOT NULL
		);
		CREATE INDEX share_links_page_id_idx ON share_links(page_id);`); err != nil {
		t.Fatalf("create old schema: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO share_links VALUES ('old', 'hash-old', 'page-1', 0, NULL, 'editor-1', ?)`, testNow); err != nil {
		t.Fatalf("insert old link: %v", err)
	}
}

// A share_links.db from before view statistics, opened at startup or swapped
// in by a restore of an old snapshot, gets the statistics tables: its links
// list with no views and count views from then on.
func TestShareLinkStore_OldDatabaseWithoutStatistics_GetsTheTablesOnOpen(t *testing.T) {
	tests := []struct {
		name string
		open func(t *testing.T, oldDir string) *ShareLinkStore
	}{
		{name: "opened at startup", open: func(t *testing.T, oldDir string) *ShareLinkStore {
			store, err := NewShareLinkStore(oldDir, nil)
			if err != nil {
				t.Fatalf("NewShareLinkStore: %v", err)
			}
			t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(store.Close, t) })
			return store
		}},
		{name: "swapped in by Replace", open: func(t *testing.T, oldDir string) *ShareLinkStore {
			store := newTestStore(t)
			if err := store.PauseForSwap(); err != nil {
				t.Fatalf("PauseForSwap: %v", err)
			}
			if err := store.Replace(oldDir); err != nil {
				t.Fatalf("Replace: %v", err)
			}
			return store
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeOldShareLinksDB(t, dir)
			store := tc.open(t, dir)

			if old := listedByID(t, store)["old"]; old.ShareLink == nil || old.Views != 0 || old.LastAccessedAt != nil {
				t.Fatalf("old link = %+v; want listed with no views", old)
			}
			mustFlush(t, store, map[string]LinkViews{"old": viewsOn(testNow, map[string]int64{"2026-10-22": 2})})
			if old := listedByID(t, store)["old"]; old.Views != 2 || old.LastAccessedAt == nil {
				t.Errorf("old link after a flush = %d views, last access %v; want 2 and a time", old.Views, old.LastAccessedAt)
			}
		})
	}
}

// A link stored again under the ID of a revoked one starts without views:
// the revoke took the statistics with it.
func TestShareLinkStore_ReinsertedID_StartsWithoutViews(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	if err := store.Insert(ctx, testLink("same", "page-1", "hash-1")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	mustFlush(t, store, map[string]LinkViews{"same": viewsOn(testNow, map[string]int64{"2026-10-22": 5})})
	if _, err := store.Delete(ctx, "same"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Insert(ctx, testLink("same", "page-2", "hash-2")); err != nil {
		t.Fatalf("Insert again: %v", err)
	}

	if l := listedByID(t, store)["same"]; l.Views != 0 || l.LastAccessedAt != nil {
		t.Errorf("re-inserted link = %d views, last access %v; want 0, nil", l.Views, l.LastAccessedAt)
	}
}

// Many links, several days each and counts beyond 32 bits go into one flush
// and come back exactly. The time is logged as a loose check of the cost of
// one transaction per interval (on a Pi it is the only write per minute).
func TestShareLinkStore_FlushViews_ManyLinksAndLargeCountsInOneFlush(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	const links = 500
	const big = int64(1) << 40
	batch := make(map[string]LinkViews, links)
	for i := 0; i < links; i++ {
		id := "link-" + strings.Repeat("x", i%7) + time.Duration(i).String()
		if err := store.Insert(ctx, testLink(id, "page-1", "hash-"+id)); err != nil {
			t.Fatalf("Insert %s: %v", id, err)
		}
		batch[id] = viewsOn(testNow, map[string]int64{"2026-10-20": 1, "2026-10-21": 2, "2026-10-22": big})
	}

	start := time.Now()
	mustFlush(t, store, batch)
	mustFlush(t, store, batch)
	t.Logf("two flushes of %d links x 3 days took %v", links, time.Since(start))

	listed := listedByID(t, store)
	if len(listed) != links {
		t.Fatalf("listed %d links, want %d", len(listed), links)
	}
	for id, l := range listed {
		if want := 2 * (3 + big); l.Views != want {
			t.Fatalf("%s: views = %d, want %d", id, l.Views, want)
		}
	}
}

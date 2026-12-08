package snapshot

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/sharing"
	"github.com/perber/wiki/internal/test_utils"
	_ "modernc.org/sqlite" // Import SQLite driver
)

func newTestConfig(t *testing.T) Config {
	t.Helper()
	base := t.TempDir()

	rootDir := filepath.Join(base, "root")
	assetsDir := filepath.Join(base, "assets")
	backupsDir := filepath.Join(base, "backups")
	usersDBPath := filepath.Join(base, "users.db")
	brandingConfigFile := test_utils.WriteFile(t, base, "branding.json", `{"siteName":"Test Site"}`)
	publicAccessFile := test_utils.WriteFile(t, base, "public-access.json", `{"enabled":true}`)
	tocDisplayFile := test_utils.WriteFile(t, base, "toc-display.json", `{"alwaysShow":true}`)

	test_utils.WriteFile(t, rootDir, "page.md", "# Hello\n")
	test_utils.WriteFile(t, assetsDir, "image.png", "fake-image-bytes")

	createTestUsersDB(t, usersDBPath)

	return Config{
		BackupsDir:         backupsDir,
		RootDir:            rootDir,
		AssetsDir:          assetsDir,
		BrandingConfigFile: brandingConfigFile,
		SettingsFiles:      []string{publicAccessFile, tocDisplayFile},
		UsersDBPath:        usersDBPath,
		WikiVersion:        "v0.0.0-test",
	}
}

func createTestUsersDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("failed to open users db: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(db.Close, t)

	if _, err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)"); err != nil {
		t.Fatalf("failed to create users table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO users (email) VALUES (?)", "admin@example.com"); err != nil {
		t.Fatalf("failed to seed users table: %v", err)
	}
}

func createTestAPIKeysDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("failed to open api keys db: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(db.Close, t)

	if _, err := db.Exec("CREATE TABLE api_keys (id INTEGER PRIMARY KEY, prefix TEXT)"); err != nil {
		t.Fatalf("failed to create api_keys table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO api_keys (prefix) VALUES (?)", "ab12cd"); err != nil {
		t.Fatalf("failed to seed api_keys table: %v", err)
	}
}

func createTestFavoritesDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("failed to open favorites db: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(db.Close, t)

	if _, err := db.Exec("CREATE TABLE favorites (user_id TEXT, page_id TEXT)"); err != nil {
		t.Fatalf("failed to create favorites table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO favorites (user_id, page_id) VALUES (?, ?)", "user-1", "page-1"); err != nil {
		t.Fatalf("failed to seed favorites table: %v", err)
	}
}

func createTestUserSettingsDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("failed to open user settings db: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(db.Close, t)

	if _, err := db.Exec("CREATE TABLE user_settings (user_id TEXT, language TEXT)"); err != nil {
		t.Fatalf("failed to create user_settings table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO user_settings (user_id, language) VALUES (?, ?)", "user-1", "en"); err != nil {
		t.Fatalf("failed to seed user_settings table: %v", err)
	}
}

func TestCreateSnapshot_CreatesZip(t *testing.T) {
	cfg := newTestConfig(t)

	id, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("createSnapshot failed: %v", err)
	}

	zipPath := filepath.Join(cfg.BackupsDir, id+".zip")
	if _, err := os.Stat(zipPath); err != nil {
		t.Fatalf("expected zip file at %s: %v", zipPath, err)
	}

	sidecarPath := filepath.Join(cfg.BackupsDir, id+".json")
	data, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatalf("expected sidecar file at %s: %v", sidecarPath, err)
	}

	var entry SnapshotEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatalf("failed to parse sidecar json: %v", err)
	}
	if entry.ID != id {
		t.Errorf("sidecar id = %q, want %q", entry.ID, id)
	}
	if entry.SizeBytes <= 0 {
		t.Errorf("sidecar sizeBytes = %d, want > 0", entry.SizeBytes)
	}
	if entry.CreatedAt.IsZero() {
		t.Errorf("sidecar createdAt is zero")
	}
}

func TestCreateSnapshot_ContainsExpectedFiles(t *testing.T) {
	cfg := newTestConfig(t)

	id, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("createSnapshot failed: %v", err)
	}

	zipPath := filepath.Join(cfg.BackupsDir, id+".zip")
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(r.Close, t)

	got := map[string]bool{}
	for _, f := range r.File {
		got[f.Name] = true
	}

	for _, want := range []string{"root/page.md", "assets/image.png", "users.db", "branding.json", "public-access.json", "toc-display.json", "backup-meta.json"} {
		if !got[want] {
			t.Errorf("zip missing expected entry %q; got entries: %v", want, got)
		}
	}
}

func TestCreateSnapshot_BrandingConfigFileIsOptional(t *testing.T) {
	// An instance that has never touched branding settings has no
	// branding.json on disk yet — createSnapshot must not fail over that
	// (matches addFileToZip's existing "missing optional source" behavior).
	cfg := newTestConfig(t)
	cfg.BrandingConfigFile = filepath.Join(t.TempDir(), "does-not-exist", "branding.json")

	id, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("createSnapshot failed: %v", err)
	}

	zipPath := filepath.Join(cfg.BackupsDir, id+".zip")
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(r.Close, t)

	for _, f := range r.File {
		if f.Name == "branding.json" {
			t.Error("expected no branding.json entry when the source file doesn't exist")
		}
	}
}

func TestCreateSnapshot_MissingSettingsFileIsSkipped(t *testing.T) {
	// public-access.json / toc-display.json only exist once an admin has
	// toggled the setting; a missing one must not fail the snapshot.
	cfg := newTestConfig(t)
	cfg.SettingsFiles = []string{filepath.Join(t.TempDir(), "public-access.json")}

	id, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("createSnapshot failed: %v", err)
	}

	r, err := zip.OpenReader(filepath.Join(cfg.BackupsDir, id+".zip"))
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(r.Close, t)

	for _, f := range r.File {
		if f.Name == "public-access.json" {
			t.Error("expected no public-access.json entry when the source file doesn't exist")
		}
	}
}

// stateDBCases are the state databases a snapshot captures through
// StateDBPaths; each case builds a real database file of that kind.
var stateDBCases = []struct {
	file   string
	create func(t *testing.T, path string)
}{
	{file: "api_keys.db", create: createTestAPIKeysDB},
	{file: "favorites.db", create: createTestFavoritesDB},
	{file: "usersettings.db", create: createTestUserSettingsDB},
	{file: "share_links.db", create: createTestShareLinksDB},
}

func createTestShareLinksDB(t *testing.T, path string) {
	t.Helper()
	store, err := sharing.NewShareLinkStore(filepath.Dir(path), nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore: %v", err)
	}
	test_utils.WrapCloseWithErrorCheck(store.Close, t)
}

// zipEntryNames returns the entry names of snapshot id's ZIP.
func zipEntryNames(t *testing.T, cfg Config, id string) map[string]bool {
	t.Helper()
	r, err := zip.OpenReader(filepath.Join(cfg.BackupsDir, id+".zip"))
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(r.Close, t)

	names := map[string]bool{}
	for _, f := range r.File {
		names[f.Name] = true
	}
	return names
}

// A state database can be missing: API key management is off by default, and
// a data dir can predate favorites/usersettings or have no data in them yet.
// createSnapshot must not fail over that (matches addFileToZip's "missing
// optional source" behavior) and must not add an entry.
func TestCreateSnapshot_StateDBIsOptional(t *testing.T) {
	for _, tc := range stateDBCases {
		t.Run(tc.file, func(t *testing.T) {
			cfg := newTestConfig(t)
			cfg.StateDBPaths = []string{filepath.Join(t.TempDir(), tc.file)}

			id, err := createSnapshot(context.Background(), cfg)
			if err != nil {
				t.Fatalf("createSnapshot failed: %v", err)
			}
			if zipEntryNames(t, cfg, id)[tc.file] {
				t.Errorf("expected no %s entry when the source file doesn't exist", tc.file)
			}
		})
	}
}

func TestCreateSnapshot_ContainsStateDBWhenPresent(t *testing.T) {
	for _, tc := range stateDBCases {
		t.Run(tc.file, func(t *testing.T) {
			cfg := newTestConfig(t)
			path := filepath.Join(t.TempDir(), tc.file)
			tc.create(t, path)
			cfg.StateDBPaths = []string{path}

			id, err := createSnapshot(context.Background(), cfg)
			if err != nil {
				t.Fatalf("createSnapshot failed: %v", err)
			}
			if !zipEntryNames(t, cfg, id)[tc.file] {
				t.Errorf("expected a %s entry when the source file exists", tc.file)
			}
		})
	}
}

// TestCreateSnapshot_StateDBStatErrorOtherThanNotExist_FailsSnapshot is the
// regression test for a real bug found in review: an os.Stat error other
// than "file doesn't exist" (e.g. permission denied, or here a path with a NUL
// byte, which every OS rejects as invalid instead of reporting it missing;
// a file used as a directory reports not-exist on Windows) used to be
// silently treated the same as "the database just doesn't exist on this data
// dir yet", producing a snapshot that quietly omits its data instead of
// failing loudly.
func TestCreateSnapshot_StateDBStatErrorOtherThanNotExist_FailsSnapshot(t *testing.T) {
	for _, tc := range stateDBCases {
		t.Run(tc.file, func(t *testing.T) {
			cfg := newTestConfig(t)
			badName := "bad\x00" + tc.file
			cfg.StateDBPaths = []string{filepath.Join(t.TempDir(), badName)}

			_, err := createSnapshot(context.Background(), cfg)
			if err == nil {
				t.Fatalf("expected createSnapshot to fail on a %s stat error other than not-exist", tc.file)
			}
			// Name the file so "failed to stat snapshot zip" can't satisfy this.
			if !strings.Contains(err.Error(), "failed to stat "+badName) {
				t.Fatalf("expected the stat error of %s to fail the snapshot, got: %v", tc.file, err)
			}
		})
	}
}

func TestCreateSnapshot_SameSecondCallsDoNotCollide(t *testing.T) {
	cfg := newTestConfig(t)

	id1, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("first createSnapshot failed: %v", err)
	}
	id2, err := createSnapshot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("second createSnapshot failed: %v", err)
	}

	if id1 == id2 {
		t.Fatalf("expected distinct IDs for two createSnapshot calls, got %q twice", id1)
	}

	for _, id := range []string{id1, id2} {
		if _, err := os.Stat(filepath.Join(cfg.BackupsDir, id+".zip")); err != nil {
			t.Errorf("expected zip for %s to still exist: %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.BackupsDir, id+".json")); err != nil {
			t.Errorf("expected sidecar for %s to still exist: %v", id, err)
		}
	}
}

func TestUniqueSnapshotID_ReturnsSameIDWhenNoCollision(t *testing.T) {
	backupsDir := t.TempDir()
	ts := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	id, err := uniqueSnapshotID(backupsDir, ts)
	if err != nil {
		t.Fatalf("uniqueSnapshotID failed: %v", err)
	}
	want := "snapshot-20260101-120000"
	if id != want {
		t.Errorf("id = %q, want %q", id, want)
	}
}

func TestUniqueSnapshotID_AppendsSuffixOnCollision(t *testing.T) {
	backupsDir := t.TempDir()
	ts := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	base := "snapshot-20260101-120000"

	if err := os.WriteFile(filepath.Join(backupsDir, base+".zip"), []byte("x"), 0o644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}

	id, err := uniqueSnapshotID(backupsDir, ts)
	if err != nil {
		t.Fatalf("uniqueSnapshotID failed: %v", err)
	}
	want := base + "-2"
	if id != want {
		t.Errorf("id = %q, want %q", id, want)
	}
}

func TestVacuumSQLiteDB_WaitsForBusyWriter(t *testing.T) {
	base := t.TempDir()
	srcPath := filepath.Join(base, "users.db")
	createTestUsersDB(t, srcPath)

	// _txlock=exclusive makes Begin() issue "BEGIN EXCLUSIVE", grabbing the
	// database lock immediately instead of lazily on first write.
	holderDB, err := sql.Open("sqlite", srcPath+"?_txlock=exclusive")
	if err != nil {
		t.Fatalf("failed to open holder connection: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(holderDB.Close, t)

	tx, err := holderDB.Begin()
	if err != nil {
		t.Fatalf("failed to begin exclusive transaction: %v", err)
	}

	committed := make(chan struct{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if err := tx.Commit(); err != nil {
			t.Errorf("failed to commit holder transaction: %v", err)
		}
		close(committed)
	}()

	dstPath := filepath.Join(base, "users-copy.db")
	if err := vacuumSQLiteDB(context.Background(), srcPath, dstPath); err != nil {
		t.Fatalf("vacuumSQLiteDB failed while a writer briefly held the database: %v", err)
	}

	<-committed

	if _, err := os.Stat(dstPath); err != nil {
		t.Fatalf("expected vacuum output at %s: %v", dstPath, err)
	}
}

func TestManager_ErrAlreadyRunning(t *testing.T) {
	cfg := newTestConfig(t)
	m := NewManager(cfg)

	if err := m.TriggerSnapshot(); err != nil {
		t.Fatalf("first TriggerSnapshot failed: %v", err)
	}

	assertLocalizedErrorCode(t, m.TriggerSnapshot(), "snapshot_already_running")

	waitForSnapshotDone(t, m)
}

func waitForSnapshotDone(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !m.Status().IsRunning {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("snapshot did not finish within deadline")
}

func TestManager_List(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir})

	older := SnapshotEntry{ID: "snapshot-20260101-000000", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), SizeBytes: 100}
	newer := SnapshotEntry{ID: "snapshot-20260201-000000", CreatedAt: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), SizeBytes: 200}

	writeSidecarFixture(t, backupsDir, older)
	writeSidecarFixture(t, backupsDir, newer)

	entries, err := m.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("List returned %d entries, want 2", len(entries))
	}
	if entries[0].ID != newer.ID || entries[1].ID != older.ID {
		t.Errorf("List order = [%s, %s], want [%s, %s]", entries[0].ID, entries[1].ID, newer.ID, older.ID)
	}
}

func TestManager_List_EmptyWhenBackupsDirMissing(t *testing.T) {
	m := NewManager(Config{BackupsDir: filepath.Join(t.TempDir(), "does-not-exist")})

	entries, err := m.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("List returned %d entries, want 0", len(entries))
	}
}

func writeSidecarFixture(t *testing.T, backupsDir string, entry SnapshotEntry) {
	t.Helper()
	if err := os.MkdirAll(backupsDir, 0o755); err != nil {
		t.Fatalf("failed to create backups dir: %v", err)
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("failed to marshal fixture: %v", err)
	}
	path := filepath.Join(backupsDir, entry.ID+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}
}

func TestManager_Delete_NotFound(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir})

	err := m.Delete("snapshot-20260101-000000")
	assertLocalizedErrorCode(t, err, "snapshot_not_found")
}

func TestManager_Delete_RemovesFiles(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir})

	entry := SnapshotEntry{ID: "snapshot-20260101-000000", CreatedAt: time.Now().UTC(), SizeBytes: 42}
	writeSidecarFixture(t, backupsDir, entry)
	zipPath := filepath.Join(backupsDir, entry.ID+".zip")
	if err := os.WriteFile(zipPath, []byte("fake-zip"), 0o644); err != nil {
		t.Fatalf("failed to write fixture zip: %v", err)
	}

	if err := m.Delete(entry.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	if _, err := os.Stat(zipPath); !os.IsNotExist(err) {
		t.Errorf("expected zip file to be removed")
	}
	if _, err := os.Stat(filepath.Join(backupsDir, entry.ID+".json")); !os.IsNotExist(err) {
		t.Errorf("expected sidecar file to be removed")
	}
}

func TestManager_RunOnce_ErrAlreadyRunning(t *testing.T) {
	cfg := newTestConfig(t)
	m := NewManager(cfg)

	if !m.status.TryStart() {
		t.Fatal("expected TryStart to succeed")
	}
	defer m.status.SetSuccess(time.Now().UTC(), "")

	assertLocalizedErrorCode(t, m.RunOnce(context.Background()), "snapshot_already_running")
}

func TestManager_PruneOldSnapshots_KeepsNewestOnly(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir, RetentionCount: 2})

	entries := []SnapshotEntry{
		{ID: "snapshot-20260101-000000", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), SizeBytes: 1},
		{ID: "snapshot-20260102-000000", CreatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), SizeBytes: 1},
		{ID: "snapshot-20260103-000000", CreatedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), SizeBytes: 1},
	}
	for _, e := range entries {
		writeSidecarFixture(t, backupsDir, e)
	}

	if err := m.pruneOldSnapshots(); err != nil {
		t.Fatalf("pruneOldSnapshots failed: %v", err)
	}

	remaining, err := m.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining snapshots, got %d", len(remaining))
	}
	want := map[string]bool{"snapshot-20260103-000000": true, "snapshot-20260102-000000": true}
	for _, r := range remaining {
		if !want[r.ID] {
			t.Errorf("unexpected snapshot retained: %s", r.ID)
		}
	}
}

func TestManager_PruneOldSnapshots_UnlimitedWhenRetentionNotPositive(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir, RetentionCount: 0})

	writeSidecarFixture(t, backupsDir, SnapshotEntry{ID: "snapshot-20260101-000000", CreatedAt: time.Now().UTC(), SizeBytes: 1})
	writeSidecarFixture(t, backupsDir, SnapshotEntry{ID: "snapshot-20260102-000000", CreatedAt: time.Now().UTC(), SizeBytes: 1})

	if err := m.pruneOldSnapshots(); err != nil {
		t.Fatalf("pruneOldSnapshots failed: %v", err)
	}

	remaining, err := m.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(remaining) != 2 {
		t.Errorf("expected no pruning with RetentionCount=0, got %d remaining", len(remaining))
	}
}

func TestManager_RunOnce_PrunesAfterSuccess(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.RetentionCount = 2
	m := NewManager(cfg)

	for i := 0; i < 3; i++ {
		if err := m.RunOnce(context.Background()); err != nil {
			t.Fatalf("RunOnce #%d failed: %v", i, err)
		}
	}

	remaining, err := m.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected retention to keep 2 snapshots, got %d", len(remaining))
	}
}

func TestManager_Delete_InvalidID(t *testing.T) {
	backupsDir := t.TempDir()
	m := NewManager(Config{BackupsDir: backupsDir})

	for _, id := range []string{"../etc/passwd", "not-a-snapshot", "snapshot-../evil"} {
		assertLocalizedErrorCode(t, m.Delete(id), "snapshot_invalid_id")
	}
}

func assertLocalizedErrorCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	localized, ok := sharederrors.AsLocalizedError(err)
	if !ok {
		t.Fatalf("expected localized error, got %T (%v)", err, err)
	}
	if localized.Code != wantCode {
		t.Fatalf("localized error code = %q, want %q", localized.Code, wantCode)
	}
}

// seedSnapshotFiles writes count snapshots (zip + sidecar), the newest at
// newest and each older one step before it, and returns their IDs.
func seedSnapshotFiles(t *testing.T, backupsDir string, count int, newest time.Time, step time.Duration) []string {
	t.Helper()
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		createdAt := newest.Add(-time.Duration(i) * step)
		id := "snapshot-" + createdAt.Format("20060102-150405")
		test_utils.WriteFile(t, backupsDir, id+".zip", "zip")
		writeSidecarFixture(t, backupsDir, SnapshotEntry{ID: id, CreatedAt: createdAt, SizeBytes: 3})
		ids = append(ids, id)
	}
	return ids
}

// assertSnapshotFilesOnDisk checks that every wanted snapshot still has both
// its zip and its sidecar. It reads the directory directly, so it also works
// when List fails.
func assertSnapshotFilesOnDisk(t *testing.T, backupsDir string, want []string) {
	t.Helper()
	for _, id := range want {
		for _, ext := range []string{".zip", ".json"} {
			if _, err := os.Stat(filepath.Join(backupsDir, id+ext)); err != nil {
				t.Errorf("snapshot %s lost its %s file: %v", id, ext, err)
			}
		}
	}
}

// A failed snapshot must not prune: otherwise every failing run would delete
// one more good snapshot.
func TestManager_RunOnce_FailedSnapshot_KeepsExistingSnapshots(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.RetentionCount = 1
	seeded := seedSnapshotFiles(t, cfg.BackupsDir, 3, time.Now().UTC().Add(-time.Hour), time.Hour)
	cfg.UsersDBPath = t.TempDir() // a directory, so copying users.db fails
	m := NewManager(cfg)

	if err := m.RunOnce(context.Background()); err == nil {
		t.Fatal("expected RunOnce to fail")
	}

	assertSnapshotFilesOnDisk(t, cfg.BackupsDir, seeded)
}

// An unreadable sidecar makes the listing fail, so pruning must stop instead
// of deleting snapshots it cannot account for.
func TestManager_RunOnce_UnreadableSidecar_PrunesNothing(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.RetentionCount = 1
	seeded := seedSnapshotFiles(t, cfg.BackupsDir, 3, time.Now().UTC().Add(-time.Hour), time.Hour)
	test_utils.WriteFile(t, cfg.BackupsDir, "snapshot-broken.json", "{not json")
	m := NewManager(cfg)

	if err := m.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}

	if m.Status().LastPruneError == "" {
		t.Error("expected the prune error to be reported in the status")
	}
	assertSnapshotFilesOnDisk(t, cfg.BackupsDir, seeded)
}

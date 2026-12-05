package restore

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/perber/wiki/internal/core/shared"
	snapshotSvc "github.com/perber/wiki/internal/snapshot"
	"github.com/perber/wiki/internal/test_utils"
)

func TestExtractAndValidate_HappyPath(t *testing.T) {
	zipPath := buildFixtureSnapshot(t, "v1.2.3")
	dataDir := t.TempDir()

	stagingDir, meta, err := extractAndValidate(zipPath, dataDir)
	if err != nil {
		t.Fatalf("extractAndValidate failed: %v", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	if meta.Version != "v1.2.3" {
		t.Errorf("meta.Version = %q, want v1.2.3", meta.Version)
	}
	for _, want := range []string{"root/welcome.md", "assets/logo.png", "branding/logo.png", "branding.json", "schema.json", "users.db"} {
		if _, err := os.Stat(filepath.Join(stagingDir, want)); err != nil {
			t.Errorf("expected staged %s: %v", want, err)
		}
	}

	rel, err := filepath.Rel(dataDir, stagingDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		t.Errorf("expected staging dir inside dataDir (so the later rename stays on one filesystem), got %s", stagingDir)
	}
}

func TestExtractAndValidate_MissingUsersDB(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a zip missing users.db")
	}
}

func TestExtractAndValidate_CorruptZip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "corrupt.zip")
	if err := os.WriteFile(zipPath, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a corrupt zip")
	}
}

func TestExtractAndValidate_RejectsZipSlip(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "irrelevant here, rejected before it's ever opened",
		"../../evil.txt":   "pwned",
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a zip entry escaping the staging dir")
	}
}

func TestExtractAndValidate_RejectsCorruptUsersDB(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "this is not a sqlite database",
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a users.db that fails the sanity query")
	}
}

// TestExtractAndValidate_RejectsCorruptFavoritesDB and
// TestExtractAndValidate_RejectsCorruptUserSettingsDB are regression tests
// for a real bug found in review: favorites.db/usersettings.db weren't
// sanity-checked at all, unlike users.db. Both stores open via
// sqliteutil.QuarantineOnCorruption (see NewFavoritesStore/
// NewUserSettingsStore), which moves a corrupt database file aside and
// continues with an empty one — so without this check, a corrupt staged
// favorites.db/usersettings.db would get swapped in, then taken out of
// service the moment Manager.Replace reopens it, while the restore itself
// reports success.
func TestExtractAndValidate_RejectsCorruptFavoritesDB(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(validUsersDBBytes(t)),
		"favorites.db":     "this is not a sqlite database",
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a favorites.db that fails the sanity query")
	}
}

// TestExtractAndValidate_RejectsCorruptAPIKeysDB is the regression test for
// a real bug found in review: extractAndValidateWithLimits sanity-checked
// users.db/favorites.db/usersettings.db but never api_keys.db, even though
// it's just as much a staged optional database — a corrupt or wrong-schema
// api_keys.db would pass validation, get swapped in by SwapAll, and only
// fail later inside APIKeyService.Replace() after Auth/Favorites/UserSettings
// had already been paused and swapped, forcing the NeedsIntervention/rollback
// path instead of being rejected cleanly up front.
func TestExtractAndValidate_RejectsCorruptAPIKeysDB(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(validUsersDBBytes(t)),
		"api_keys.db":      "this is not a sqlite database",
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for an api_keys.db that fails the sanity query")
	}
}

func TestExtractAndValidate_RejectsCorruptUserSettingsDB(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(validUsersDBBytes(t)),
		"usersettings.db":  "this is not a sqlite database",
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a usersettings.db that fails the sanity query")
	}
}

// TestExtractAndValidate_RejectsUserSettingsDBWithWrongSchema is the
// regression test for a real bug found in review: a valid SQLite file whose
// user_settings table exists but has different columns than expected (e.g.
// CREATE TABLE user_settings (x TEXT)) used to pass the old
// "SELECT count(*) FROM user_settings" sanity check — that query only
// proves the table exists, not that it has the right shape — and would then
// get swapped in, with every real query against it failing afterward
// because the expected columns simply aren't there.
func TestExtractAndValidate_RejectsUserSettingsDBWithWrongSchema(t *testing.T) {
	wrongSchemaPath := filepath.Join(t.TempDir(), "usersettings.db")
	db, err := sql.Open("sqlite", wrongSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE user_settings (x TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	wrongSchemaBytes, err := os.ReadFile(wrongSchemaPath)
	if err != nil {
		t.Fatal(err)
	}

	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(validUsersDBBytes(t)),
		"usersettings.db":  string(wrongSchemaBytes),
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected error for a usersettings.db whose user_settings table has the wrong columns")
	}
}

// TestExtractAndValidate_AcceptsUsersDBPredatingTOTPMigration pins down
// usersRequiredColumns' compatibility contract: a users.db from before the
// totp_*/must_set_password columns existed must still validate — Replace's
// fresh UserStore reopen additively migrates those columns back in
// afterward (see UserStore.ensureTOTPColumns/ensureMustSetPasswordColumn).
// Requiring those columns in the restore sanity check would reject a
// legitimately-restorable old backup before it ever gets that chance.
func TestExtractAndValidate_AcceptsUsersDBPredatingTOTPMigration(t *testing.T) {
	oldSchemaPath := filepath.Join(t.TempDir(), "users.db")
	db, err := sql.Open("sqlite", oldSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE users (
		id TEXT PRIMARY KEY,
		username TEXT NOT NULL UNIQUE,
		password TEXT NOT NULL,
		email TEXT NOT NULL UNIQUE,
		role TEXT NOT NULL,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, password, email, role) VALUES ('u1', 'admin', 'hash', 'admin@example.com', 'admin')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	oldSchemaBytes, err := os.ReadFile(oldSchemaPath)
	if err != nil {
		t.Fatal(err)
	}

	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(oldSchemaBytes),
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err != nil {
		t.Fatalf("expected a pre-TOTP-migration users.db to still pass validation, got: %v", err)
	}
}

// TestExtractAndValidate_RejectsStructurallyCorruptedUsersDB is the
// regression test for the other half of the same review finding: a
// structurally corrupt SQLite file (bad page/index data, not just "not a
// database at all") can still have a table that exists with the expected
// columns — a schema probe alone wouldn't catch this, only
// PRAGMA integrity_check does.
func TestExtractAndValidate_RejectsStructurallyCorruptedUsersDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE users (
		id TEXT PRIMARY KEY,
		username TEXT NOT NULL UNIQUE,
		password TEXT NOT NULL,
		email TEXT NOT NULL UNIQUE,
		role TEXT NOT NULL,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		t.Fatal(err)
	}
	// Enough rows to span multiple pages, so corrupting a later page still
	// leaves the schema-defining first page (and thus the column probe)
	// intact — this must be caught by the integrity check, not the probe.
	for i := 0; i < 500; i++ {
		if _, err := db.Exec(`INSERT INTO users (id, username, password, email, role) VALUES (?, ?, 'hash', ?, 'admin')`,
			fmt.Sprintf("u%d", i), fmt.Sprintf("user%d", i), fmt.Sprintf("user%d@example.com", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const pageSize = 4096
	if len(raw) < 2*pageSize {
		t.Fatalf("fixture too small to corrupt a later page safely: %d bytes", len(raw))
	}
	corrupted := append([]byte(nil), raw...)
	for i := pageSize; i < 2*pageSize; i++ {
		corrupted[i] ^= 0xFF
	}

	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         string(corrupted),
	})

	if _, _, err := extractAndValidate(zipPath, t.TempDir()); err == nil {
		t.Fatal("expected a structurally corrupted users.db to fail the integrity check")
	}
}

// validUsersDBBytes returns the raw bytes of a users.db that passes
// sanityCheckSQLiteDB, so tests targeting a different staged file's
// corruption don't fail earlier at the (already-covered) users.db check.
func validUsersDBBytes(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "users.db")
	createTestUsersDB(t, path, "a@example.com")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read fixture users.db: %v", err)
	}
	return b
}

// Regression tests for the zip-bomb unbounded-decompression DoS (CWE-409):
// extractAndValidateWithLimits must enforce a per-file cap, a
// cumulative-per-archive cap, and a decompression-ratio cap during restore
// extraction, mirroring internal/importer's fix for the same gap.

func TestExtractAndValidateWithLimits_RejectsEntryLargerThanPerFileLimit(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "irrelevant here, per-file cap trips first",
		"big.txt":          strings.Repeat("A", 200),
	})
	limits := shared.ExtractionLimits{
		MaxEntryBytes:   100,
		MaxTotalBytes:   1 << 30,
		MaxRatio:        1 << 30,
		RatioFloorBytes: 1 << 30,
	}

	if _, _, err := extractAndValidateWithLimits(zipPath, t.TempDir(), limits); !errors.Is(err, shared.ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got: %v", err)
	}
}

func TestExtractAndValidateWithLimits_RejectsManyFilesSummingPastCumulativeLimit(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "irrelevant here, cumulative cap trips first",
		"a.txt":            strings.Repeat("A", 60),
		"b.txt":            strings.Repeat("B", 60),
		"c.txt":            strings.Repeat("C", 60),
	})
	limits := shared.ExtractionLimits{
		MaxEntryBytes:   1 << 30,
		MaxTotalBytes:   100,
		MaxRatio:        1 << 30,
		RatioFloorBytes: 1 << 30,
	}

	if _, _, err := extractAndValidateWithLimits(zipPath, t.TempDir(), limits); !errors.Is(err, shared.ErrCumulativeSizeTooLarge) {
		t.Fatalf("expected ErrCumulativeSizeTooLarge, got: %v", err)
	}
}

func TestExtractAndValidateWithLimits_RejectsHighDecompressionRatio(t *testing.T) {
	zipPath := writeRawZip(t, map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "irrelevant here, ratio cap trips first",
		"bomb.txt":         strings.Repeat("A", 5000),
	})
	limits := shared.ExtractionLimits{
		MaxEntryBytes:   1 << 30,
		MaxTotalBytes:   1 << 30,
		MaxRatio:        3,
		RatioFloorBytes: 50,
	}

	if _, _, err := extractAndValidateWithLimits(zipPath, t.TempDir(), limits); !errors.Is(err, shared.ErrDecompressionRatioTooHigh) {
		t.Fatalf("expected ErrDecompressionRatioTooHigh, got: %v", err)
	}
}

func TestExtractAndValidateWithLimits_AllowsLowRatioContentUnderFloor(t *testing.T) {
	// A real fixture snapshot's users.db decompresses to ~20 KiB — comfortably
	// under a 64 KiB floor, so even a deliberately low MaxRatio (3:1) must not
	// false-positive on it: the floor, not the ratio, is what lets it through.
	zipPath := buildFixtureSnapshot(t, "v1.2.3")
	limits := shared.ExtractionLimits{
		MaxEntryBytes:   1 << 30,
		MaxTotalBytes:   1 << 30,
		MaxRatio:        3,
		RatioFloorBytes: 64 * 1024,
	}

	if _, _, err := extractAndValidateWithLimits(zipPath, t.TempDir(), limits); err != nil {
		t.Fatalf("expected success for a real, small snapshot fixture under the ratio floor, got: %v", err)
	}
}

func TestRemoveStaleWALSidecars_RemovesWALAndSHMButNotTheMainFile(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "users.db")
	test_utils.WriteFile(t, dir, "users.db", "irrelevant content, never opened as sqlite here")
	test_utils.WriteFile(t, dir, "users.db-wal", "stale wal content")
	test_utils.WriteFile(t, dir, "users.db-shm", "stale shm content")

	if err := removeStaleWALSidecars(dbPath); err != nil {
		t.Fatalf("removeStaleWALSidecars: %v", err)
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Errorf("expected %s%s to be removed, stat err=%v", dbPath, suffix, err)
		}
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Errorf("expected dbPath itself to remain untouched: %v", err)
	}
}

func TestRemoveStaleWALSidecars_NoSidecarsPresentIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "users.db")
	test_utils.WriteFile(t, dir, "users.db", "irrelevant content, never opened as sqlite here")

	if err := removeStaleWALSidecars(dbPath); err != nil {
		t.Fatalf("removeStaleWALSidecars with no sidecars present: %v", err)
	}
}

func TestSwapper_SwapAll_ReplacesLiveContentAndKeepsPreRestoreCopyUntilCommit(t *testing.T) {
	zipPath := buildFixtureSnapshot(t, "v1.0.0")
	dataDir := t.TempDir()

	test_utils.WriteFile(t, dataDir, "root/live-only-page.md", "# Live content, not in the snapshot\n")

	stagingDir, _, err := extractAndValidate(zipPath, dataDir)
	if err != nil {
		t.Fatalf("extractAndValidate failed: %v", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	sw := newSwapper(dataDir, stagingDir)
	if err := sw.SwapAll(); err != nil {
		t.Fatalf("SwapAll failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "root", "welcome.md")); err != nil {
		t.Errorf("expected restored root/welcome.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "root", "live-only-page.md")); !os.IsNotExist(err) {
		t.Errorf("expected pre-swap live content to be moved aside, got err=%v", err)
	}
	if !hasPreRestoreEntries(t, dataDir) {
		t.Error("expected .pre-restore-* backup entries to exist after SwapAll (before CommitAll)")
	}

	sw.CommitAll()
	if hasPreRestoreEntries(t, dataDir) {
		t.Error("expected .pre-restore-* entries to be gone after CommitAll")
	}
}

func TestSwapper_SwapAll_PermissionDeniedMovingAside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission-bit semantics differ on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses permission checks")
	}

	zipPath := buildFixtureSnapshot(t, "v1.0.0")
	dataDir := t.TempDir()
	test_utils.WriteFile(t, dataDir, "root/live-page.md", "# Live content\n")

	// Build the staging dir before dataDir is made read-only: extractAndValidate
	// itself needs to create a directory inside dataDir, which is a separate
	// concern from the rename-permission failure this test targets.
	stagingDir, _, err := extractAndValidate(zipPath, dataDir)
	if err != nil {
		t.Fatalf("extractAndValidate failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(stagingDir) })

	if err := os.Chmod(dataDir, 0o555); err != nil {
		t.Fatalf("chmod failed: %v", err)
	}
	// Must run before t.TempDir()'s own cleanup, which needs dataDir writable
	// to remove it; t.Cleanup runs LIFO, so registering this after t.TempDir()
	// (called above) puts it first.
	t.Cleanup(func() { _ = os.Chmod(dataDir, 0o755) })

	sw := newSwapper(dataDir, stagingDir)
	if err := sw.SwapAll(); err == nil {
		t.Fatal("expected SwapAll to fail with a permission error")
	}

	if _, statErr := os.Stat(filepath.Join(dataDir, "root", "live-page.md")); statErr != nil {
		t.Errorf("expected live content to remain untouched, got: %v", statErr)
	}
	if rbErr := sw.RollbackAll(); rbErr != nil {
		t.Errorf("expected RollbackAll to be a safe no-op after a failed move-aside, got: %v", rbErr)
	}
}

func TestSwapper_SwapAll_LeavesItemUntouchedWhenNotCapturedBySnapshot(t *testing.T) {
	// A minimal snapshot (no branding.json/schema.json/branding assets).
	src := t.TempDir()
	rootDir := filepath.Join(src, "root")
	usersDBPath := filepath.Join(src, "users.db")
	test_utils.WriteFile(t, rootDir, "page.md", "# hi\n")
	createTestUsersDB(t, usersDBPath, "a@example.com")

	m := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:  filepath.Join(src, "backups"),
		RootDir:     rootDir,
		UsersDBPath: usersDBPath,
		WikiVersion: "v1",
	})
	entries, id := mustRunOnce(t, m)
	_ = entries
	zipPath, err := m.SnapshotZipPath(id)
	if err != nil {
		t.Fatalf("SnapshotZipPath failed: %v", err)
	}

	dataDir := t.TempDir()
	const liveBranding = `{"siteName":"Existing Live Branding"}`
	test_utils.WriteFile(t, dataDir, "branding.json", liveBranding)

	stagingDir, _, err := extractAndValidate(zipPath, dataDir)
	if err != nil {
		t.Fatalf("extractAndValidate failed: %v", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	sw := newSwapper(dataDir, stagingDir)
	if err := sw.SwapAll(); err != nil {
		t.Fatalf("SwapAll failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dataDir, "branding.json"))
	if err != nil {
		t.Fatalf("expected branding.json to still exist: %v", err)
	}
	if string(got) != liveBranding {
		t.Errorf("expected branding.json to be left untouched (not captured by this snapshot), got %q", got)
	}
}

// TestSwapper_RollbackAll_RestoresItemWhenMoveInNeverHappened is the
// regression test for a real bug found in review: when SwapAll's move-aside
// step succeeds but the following move-in step fails, the item was
// previously left with swapped=false even though its live path had already
// been renamed away — RollbackAll then skipped it entirely (it only checked
// swapped), permanently losing that item's data while reporting a clean
// rollback. This constructs that exact intermediate state directly (movedAside
// true, swapped false, live path missing, pre-restore copy present) and
// verifies RollbackAll now restores it.
func TestSwapper_RollbackAll_RestoresItemWhenMoveInNeverHappened(t *testing.T) {
	dataDir := t.TempDir()
	livePath := filepath.Join(dataDir, "users.db")
	preRestore := livePath + ".pre-restore-test"
	const original = "original users.db content"
	if err := os.WriteFile(preRestore, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	sw := &swapper{items: []*swapItem{{
		name:       "users.db",
		livePath:   livePath,
		stagedPath: filepath.Join(dataDir, "staged-users.db-never-existed"),
		preRestore: preRestore,
		movedAside: true,
		swapped:    false,
	}}}

	if err := sw.RollbackAll(); err != nil {
		t.Fatalf("RollbackAll failed: %v", err)
	}

	got, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatalf("expected original content restored at livePath: %v", err)
	}
	if string(got) != original {
		t.Errorf("got %q, want %q", got, original)
	}
	if _, err := os.Stat(preRestore); !os.IsNotExist(err) {
		t.Errorf("expected pre-restore copy to be consumed, got err=%v", err)
	}
}

// TestSwapper_SwapAll_MoveInFailureAfterMoveAside_IsRecoverableByRollback
// reproduces the same bug end-to-end through SwapAll itself: the move-aside
// rename (within dataDir) succeeds, but the move-in rename fails. The staged
// path is the live path itself: SwapAll finds it (the staged-item check
// passes), moves it aside, and then has nothing left to move in, which fails
// the same way on every OS without relying on permission bits (#1698).
func TestSwapper_SwapAll_MoveInFailureAfterMoveAside_IsRecoverableByRollback(t *testing.T) {
	dataDir := t.TempDir()
	const liveContent = "original live users.db"
	test_utils.WriteFile(t, dataDir, "users.db", liveContent)

	sw := &swapper{items: []*swapItem{{
		name:       "users.db",
		livePath:   filepath.Join(dataDir, "users.db"),
		stagedPath: filepath.Join(dataDir, "users.db"),
		preRestore: filepath.Join(dataDir, "users.db.pre-restore-test"),
	}}}

	if err := sw.SwapAll(); err == nil {
		t.Fatal("expected SwapAll to fail when the staged source is gone by the move-in step")
	}

	if err := sw.RollbackAll(); err != nil {
		t.Fatalf("RollbackAll failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dataDir, "users.db"))
	if err != nil {
		t.Fatalf("expected original live content restored after rollback, got err: %v", err)
	}
	if string(got) != liveContent {
		t.Errorf("got %q, want %q", got, liveContent)
	}
}

func TestSwapper_RollbackAll_RestoresPreRestoreCopy(t *testing.T) {
	zipPath := buildFixtureSnapshot(t, "v1.0.0")
	dataDir := t.TempDir()
	test_utils.WriteFile(t, dataDir, "root/original.md", "# original live content\n")

	stagingDir, _, err := extractAndValidate(zipPath, dataDir)
	if err != nil {
		t.Fatalf("extractAndValidate failed: %v", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	sw := newSwapper(dataDir, stagingDir)
	if err := sw.SwapAll(); err != nil {
		t.Fatalf("SwapAll failed: %v", err)
	}

	if err := sw.RollbackAll(); err != nil {
		t.Fatalf("RollbackAll failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "root", "original.md")); err != nil {
		t.Errorf("expected original live content restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "root", "welcome.md")); !os.IsNotExist(err) {
		t.Errorf("expected restored snapshot content to be gone after rollback, got err=%v", err)
	}
	if hasPreRestoreEntries(t, dataDir) {
		t.Error("expected .pre-restore-* entries to be consumed by RollbackAll")
	}
}

func hasPreRestoreEntries(t *testing.T, dataDir string) bool {
	t.Helper()
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".pre-restore-") {
			return true
		}
	}
	return false
}

func mustRunOnce(t *testing.T, m *snapshotSvc.Manager) ([]snapshotSvc.SnapshotEntry, string) {
	t.Helper()
	if err := m.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	entries, err := m.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 snapshot, got %v (err=%v)", entries, err)
	}
	return entries, entries[0].ID
}

// writeRawZip writes a zip file with exactly the given entries (name ->
// content) for tests that need to control the zip's contents precisely
// (missing/corrupt entries) rather than going through a real snapshot build.
func writeRawZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "fixture.zip")

	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("failed to create zip: %v", err)
	}
	w := zip.NewWriter(f)
	for name, content := range entries {
		zw, err := w.Create(name)
		if err != nil {
			t.Fatalf("failed to create zip entry %s: %v", name, err)
		}
		if _, err := zw.Write([]byte(content)); err != nil {
			t.Fatalf("failed to write zip entry %s: %v", name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("failed to close zip file: %v", err)
	}
	return zipPath
}

// swapNames order is the swap order, and every state database must be in it,
// in walSidecarDBNames, and in StateDBFiles — pinned so the table-derived
// lists can't silently drop or reorder a database.
func TestSwapNames_StateDBsDerivedInOrder(t *testing.T) {
	wantSwap := []string{"root", "assets", "branding", "avatars", "branding.json", "public-access.json", "toc-display.json", "share-links.json", "schema.json", "users.db", "api_keys.db", "favorites.db", "usersettings.db", "share_links.db"}
	if fmt.Sprint(swapNames) != fmt.Sprint(wantSwap) {
		t.Errorf("swapNames = %v, want %v", swapNames, wantSwap)
	}
	wantWAL := []string{"users.db", "api_keys.db", "favorites.db", "usersettings.db", "share_links.db"}
	if fmt.Sprint(walSidecarDBNames) != fmt.Sprint(wantWAL) {
		t.Errorf("walSidecarDBNames = %v, want %v", walSidecarDBNames, wantWAL)
	}
	wantFiles := []string{"api_keys.db", "favorites.db", "usersettings.db", "share_links.db"}
	if fmt.Sprint(StateDBFiles()) != fmt.Sprint(wantFiles) {
		t.Errorf("StateDBFiles() = %v, want %v", StateDBFiles(), wantFiles)
	}
	for _, db := range stateDBs {
		if db.Table == "" || len(db.Columns) == 0 {
			t.Errorf("stateDBs entry %s has empty table or columns (package init order)", db.File)
		}
	}
}

func TestExtractAndValidateWithLimits_RejectsTooManyEntriesBeforeExtracting(t *testing.T) {
	entries := map[string]string{
		"backup-meta.json": `{"id":"x","version":"v1"}`,
		"users.db":         "irrelevant here, the entry cap trips first",
	}
	for i := 0; i < 9; i++ {
		entries[fmt.Sprintf("data/page%d.md", i)] = ""
	}
	zipPath := writeRawZip(t, entries)
	limits := shared.DefaultZipExtractionLimits
	limits.MaxEntries = 10
	dataDir := t.TempDir()

	if _, _, err := extractAndValidateWithLimits(zipPath, dataDir, limits); !errors.Is(err, shared.ErrTooManyEntries) {
		t.Fatalf("expected ErrTooManyEntries, got: %v", err)
	}
	left, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("ReadDir(dataDir) error: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("rejected archive left %d entries in the data dir, want none", len(left))
	}
}

func TestUploadExtractionLimits_RaisesOnlyTheEntryCap(t *testing.T) {
	want := shared.DefaultZipExtractionLimits
	want.MaxEntries = uploadExtractionLimits.MaxEntries
	if uploadExtractionLimits != want {
		t.Fatalf("uploadExtractionLimits = %+v, want DefaultZipExtractionLimits with only MaxEntries changed", uploadExtractionLimits)
	}
	if uploadExtractionLimits.MaxEntries <= shared.DefaultZipExtractionLimits.MaxEntries {
		t.Fatalf("restore upload entry cap %d must exceed the import cap %d: a backup holds every asset of a wiki",
			uploadExtractionLimits.MaxEntries, shared.DefaultZipExtractionLimits.MaxEntries)
	}
}

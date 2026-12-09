package restore

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/settings"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/sharing"
	snapshotSvc "github.com/perber/wiki/internal/snapshot"
	"github.com/perber/wiki/internal/test_utils"
)

// anyPage accepts every page ID, so share links can be created without a tree.
type anyPage struct{}

func (anyPage) FindPageByID(id string) (*tree.PageNode, error) {
	return &tree.PageNode{ID: id}, nil
}

func newShareLinkService(t *testing.T, dataDir string) *sharing.ShareLinkService {
	t.Helper()
	store, err := sharing.NewShareLinkStore(dataDir, nil)
	if err != nil {
		t.Fatalf("NewShareLinkStore failed: %v", err)
	}
	svc := sharing.NewShareLinkService(store, anyPage{}, settings.NewFixedToggle(true), sharing.NewViewRecorder(store, time.Hour, nil), nil)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(svc.Close, t) })
	return svc
}

func createShareLink(t *testing.T, svc *sharing.ShareLinkService, pageID string) string {
	t.Helper()
	_, token, err := svc.Create(context.Background(), sharing.CreateShareLinkInput{PageID: pageID, CreatedBy: "editor-1"})
	if err != nil {
		t.Fatalf("Create share link failed: %v", err)
	}
	return token
}

// newSnapshotSource returns a data directory with one page and the snapshot
// admin, for buildSnapshot.
func newSnapshotSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	test_utils.WriteFile(t, src, "root/welcome.md", "# Snapshot content\n")
	createRealUsersDB(t, src, "snapshot-admin", "snapshot-admin@example.com", "snapshot-password-123")
	return src
}

// buildSnapshot snapshots src, its root and users.db plus whatever cfg adds,
// and returns the manager and the snapshot's ID.
func buildSnapshot(t *testing.T, src string, cfg snapshotSvc.Config) (*snapshotSvc.Manager, string) {
	t.Helper()
	cfg.BackupsDir = filepath.Join(src, "backups")
	cfg.RootDir = filepath.Join(src, "root")
	cfg.UsersDBPath = filepath.Join(src, "users.db")
	cfg.WikiVersion = "v1.0.0"
	m := snapshotSvc.NewManager(cfg)
	if err := m.RunOnce(context.Background()); err != nil {
		t.Fatalf("failed to build fixture snapshot: %v", err)
	}
	entries, err := m.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 fixture snapshot, got %v (err=%v)", entries, err)
	}
	return m, entries[0].ID
}

// shareLinksSnapshot builds a snapshot whose share_links.db holds one link to
// snapshot-page, and returns the link's token too.
func shareLinksSnapshot(t *testing.T) (m *snapshotSvc.Manager, id, token string) {
	t.Helper()
	src := newSnapshotSource(t)
	token = createShareLink(t, newShareLinkService(t, src), "snapshot-page")
	m, id = buildSnapshot(t, src, snapshotSvc.Config{StateDBPaths: []string{filepath.Join(src, "share_links.db")}})
	return m, id, token
}

// shareLinksSwitchSnapshot builds a snapshot whose share-links.json holds
// content; "" leaves the file out, as in a snapshot taken before the switch
// existed.
func shareLinksSwitchSnapshot(t *testing.T, content string) (*snapshotSvc.Manager, string) {
	t.Helper()
	src := newSnapshotSource(t)
	if content != "" {
		test_utils.WriteFile(t, src, "share-links.json", content)
	}
	return buildSnapshot(t, src, snapshotSvc.Config{SettingsFiles: []string{filepath.Join(src, "share-links.json")}})
}

// newLiveDataDir returns the live data directory a test restores into, with
// the live admin.
func newLiveDataDir(t *testing.T) string {
	t.Helper()
	dataDir := t.TempDir()
	createRealUsersDB(t, dataDir, "live-admin", "live-admin@example.com", "live-password-123")
	return dataDir
}

// restoreSnapshot restores id into cfg.DataDir with cfg's stores and
// reloadables, and fails the test unless the restore succeeds.
func restoreSnapshot(t *testing.T, m *snapshotSvc.Manager, id string, cfg Config) {
	t.Helper()
	cfg.SnapshotManager = m
	cfg.WikiVersion = "v1.0.0"
	cfg.WriteGate = NewWriteGate()
	manager := NewManager(cfg)
	if err := manager.TriggerRestore(id); err != nil {
		t.Fatalf("TriggerRestore failed: %v", err)
	}
	if status := waitForRestoreDone(t, manager); status.Error != "" {
		t.Fatalf("expected successful restore, got error: %s", status.Error)
	}
}

// runtimeShareLinksSwitch is the share links switch an admin set to enabled
// in dataDir.
func runtimeShareLinksSwitch(t *testing.T, dataDir string, enabled bool) *settings.Toggle {
	t.Helper()
	toggle, err := settings.NewToggle(dataDir, "share-links.json")
	if err != nil {
		t.Fatalf("NewToggle: %v", err)
	}
	if err := toggle.Set(enabled); err != nil {
		t.Fatalf("Set: %v", err)
	}
	return toggle
}

// A snapshot captures share_links.db and a live restore swaps it in: links
// from the snapshot work afterwards (same tokens), links created only on the
// live instance are gone, as with every other state store (ADR-0015).
func TestManager_Restore_HappyPath_PreservesShareLinks(t *testing.T) {
	m, id, snapshotToken := shareLinksSnapshot(t)
	dataDir := newLiveDataDir(t)
	liveLinks := newShareLinkService(t, dataDir)
	liveToken := createShareLink(t, liveLinks, "live-page")

	restoreSnapshot(t, m, id, Config{DataDir: dataDir, Stores: []LiveStore{{File: "share_links.db", Store: liveLinks}}})

	grant, err := liveLinks.Resolve(context.Background(), snapshotToken)
	if err != nil {
		t.Fatalf("snapshot link must resolve after restore: %v", err)
	}
	if grant.PageID != "snapshot-page" {
		t.Errorf("grant.PageID = %q, want snapshot-page", grant.PageID)
	}
	if _, err := liveLinks.Resolve(context.Background(), liveToken); err == nil {
		t.Error("a link that only existed on the live instance must be gone after restore")
	}
}

// The views of the snapshot's links come back with their links (AC-B1);
// views counted on the live instance and not stored yet are dropped.
func TestManager_Restore_HappyPath_PreservesShareLinkViews(t *testing.T) {
	src := newSnapshotSource(t)
	srcLinks := newShareLinkService(t, src)
	token := createShareLink(t, srcLinks, "snapshot-page")
	grant, err := srcLinks.Resolve(context.Background(), token)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	srcLinks.RecordView(grant.ShareID)
	srcLinks.RecordView(grant.ShareID)
	if err := srcLinks.Close(); err != nil { // stores the views
		t.Fatalf("Close: %v", err)
	}
	m, id := buildSnapshot(t, src, snapshotSvc.Config{StateDBPaths: []string{filepath.Join(src, "share_links.db")}})
	dataDir := newLiveDataDir(t)
	liveLinks := newShareLinkService(t, dataDir)
	liveLinks.RecordView(grant.ShareID) // pending when the restore starts

	restoreSnapshot(t, m, id, Config{DataDir: dataDir, Stores: []LiveStore{{File: "share_links.db", Store: liveLinks}}})
	if err := liveLinks.Close(); err != nil { // stores whatever is still pending
		t.Fatalf("Close: %v", err)
	}

	links, err := newShareLinkService(t, dataDir).ListAll(context.Background())
	if err != nil || len(links) != 1 {
		t.Fatalf("ListAll = %v, %v; want the snapshot's link", links, err)
	}
	if links[0].Views != 2 || links[0].LastAccessedAt == nil {
		t.Errorf("restored link = %d views, last access %v; want the snapshot's 2 views and a last access", links[0].Views, links[0].LastAccessedAt)
	}
}

// The live instance runs with share links pinned off (no store registered, no
// share_links.db) but the snapshot has the file: the restore must still put it
// on disk, so allowing share links later finds the snapshot's links.
func TestManager_Restore_ShareLinksPinnedOffLive_StillSwapsFileOnDisk(t *testing.T) {
	m, id, snapshotToken := shareLinksSnapshot(t)
	dataDir := newLiveDataDir(t)

	restoreSnapshot(t, m, id, Config{DataDir: dataDir})

	restored := newShareLinkService(t, dataDir)
	if _, err := restored.Resolve(context.Background(), snapshotToken); err != nil {
		t.Fatalf("snapshot link must resolve from the swapped-in file: %v", err)
	}
}

// The share links switch is part of the snapshot: a runtime switch takes the
// snapshot's value right after the restore, a pinned one keeps its value (and
// a pinned-off switch in Reloadables is a real, non-nil toggle that reloads
// as a no-op).
func TestManager_Restore_ShareLinksSwitch_FollowsTheSnapshotUnlessPinned(t *testing.T) {
	tests := []struct {
		name        string
		snapshot    string // share-links.json in the snapshot; "" = {"enabled":true}
		live        func(t *testing.T, dataDir string) *settings.Toggle
		wantEnabled bool
	}{
		{name: "runtime switch takes the snapshot's value", live: func(t *testing.T, dataDir string) *settings.Toggle {
			return runtimeShareLinksSwitch(t, dataDir, false)
		}, wantEnabled: true},
		{name: "runtime switch on takes the snapshot's off", snapshot: `{"enabled": false}`, live: func(t *testing.T, dataDir string) *settings.Toggle {
			return runtimeShareLinksSwitch(t, dataDir, true)
		}},
		{name: "pinned off stays off", live: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(false) }},
		{name: "pinned on stays on", live: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(true) }, wantEnabled: true},
		{name: "pinned on stays on over a snapshot's off", snapshot: `{"enabled":false}`, live: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(true) }, wantEnabled: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := tc.snapshot
			if snapshot == "" {
				snapshot = `{"enabled":true}`
			}
			m, id := shareLinksSwitchSnapshot(t, snapshot)
			dataDir := newLiveDataDir(t)
			toggle := tc.live(t, dataDir)

			restoreSnapshot(t, m, id, Config{DataDir: dataDir, Reloadables: []settings.Reloadable{toggle}})

			if toggle.Enabled() != tc.wantEnabled {
				t.Errorf("Enabled() = %v, want %v", toggle.Enabled(), tc.wantEnabled)
			}
		})
	}
}

// A snapshot without share-links.json leaves the live file alone, like every
// item a snapshot did not capture: the switch keeps its live value.
// cmd/leafwiki writes the file at startup, so every snapshot taken since
// carries it and this only applies to older snapshots.
func TestManager_Restore_SnapshotWithoutShareLinksSwitch_KeepsTheLiveSwitch(t *testing.T) {
	m, id := shareLinksSwitchSnapshot(t, "")
	dataDir := newLiveDataDir(t)
	toggle := runtimeShareLinksSwitch(t, dataDir, true)

	restoreSnapshot(t, m, id, Config{DataDir: dataDir, Reloadables: []settings.Reloadable{toggle}})

	if !toggle.Enabled() {
		t.Error("Enabled() = false, want the live value true")
	}
	if data, err := os.ReadFile(filepath.Join(dataDir, "share-links.json")); err != nil || string(data) == "" {
		t.Errorf("live share-links.json = %q (err %v), want it kept", data, err)
	}
}

// A snapshot whose share-links.json can't be parsed fails the restore on
// reload and rolls back: the live switch keeps its value and its file, so a
// broken backup can't silently switch share links on or off.
func TestManager_Restore_CorruptShareLinksSwitch_RollsBackAndKeepsTheLiveSwitch(t *testing.T) {
	for _, corrupt := range []string{`{"enabled":`, `not json`, `{"enabled":"yes"}`} {
		t.Run(corrupt, func(t *testing.T) {
			m, id := shareLinksSwitchSnapshot(t, corrupt)
			dataDir := newLiveDataDir(t)
			toggle := runtimeShareLinksSwitch(t, dataDir, true)
			path := filepath.Join(dataDir, "share-links.json")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}

			manager := NewManager(Config{
				SnapshotManager: m, DataDir: dataDir, WikiVersion: "v1.0.0", WriteGate: NewWriteGate(),
				Reloadables: []settings.Reloadable{toggle},
			})
			if err := manager.TriggerRestore(id); err != nil {
				t.Fatalf("TriggerRestore failed: %v", err)
			}
			status := waitForRestoreDone(t, manager)
			if status.Error == "" {
				t.Fatal("restore of a corrupt share-links.json succeeded, want a failure")
			}
			if status.NeedsIntervention {
				t.Errorf("restore needs intervention, want a clean rollback: %s", status.Error)
			}
			if !toggle.Enabled() {
				t.Error("Enabled() = false, want the live value true")
			}
			if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
				t.Errorf("live share-links.json = %q (err %v), want %q", after, err, before)
			}
		})
	}
}

// A snapshot taken before view statistics has a share_links.db without their
// tables: it restores, its link lists without views, and views recorded after
// the restore are stored into the swapped-in file.
func TestManager_Restore_SnapshotWithoutViewTables_CountsViewsAfterwards(t *testing.T) {
	src := newSnapshotSource(t)
	db, err := sql.Open("sqlite", filepath.Join(src, "share_links.db"))
	if err != nil {
		t.Fatalf("open old share_links.db: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE share_links (
			id                  TEXT PRIMARY KEY,
			token_hash          TEXT NOT NULL UNIQUE,
			page_id             TEXT NOT NULL,
			include_descendants INTEGER NOT NULL,
			expires_at          TIMESTAMP NULL,
			created_by          TEXT NOT NULL,
			created_at          TIMESTAMP NOT NULL
		);
		CREATE INDEX share_links_page_id_idx ON share_links(page_id);
		INSERT INTO share_links VALUES ('old-link', 'hash-old', 'snapshot-page', 0, NULL, 'editor-1', '2026-10-01 12:00:00+00:00');`)
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("write old share_links.db: %v", err)
	}
	m, id := buildSnapshot(t, src, snapshotSvc.Config{StateDBPaths: []string{filepath.Join(src, "share_links.db")}})
	dataDir := newLiveDataDir(t)
	liveLinks := newShareLinkService(t, dataDir)

	restoreSnapshot(t, m, id, Config{DataDir: dataDir, Stores: []LiveStore{{File: "share_links.db", Store: liveLinks}}})
	links, err := liveLinks.ListAll(context.Background())
	if err != nil || len(links) != 1 || links[0].ID != "old-link" || links[0].Views != 0 || links[0].LastAccessedAt != nil {
		t.Fatalf("ListAll after restore = %+v, %v; want old-link without views", links, err)
	}
	liveLinks.RecordView("old-link")
	if err := liveLinks.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	links, err = newShareLinkService(t, dataDir).ListAll(context.Background())
	if err != nil || len(links) != 1 || links[0].Views != 1 || links[0].LastAccessedAt == nil {
		t.Errorf("ListAll after a view = %+v, %v; want old-link with 1 view and a last access", links, err)
	}
}

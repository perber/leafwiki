package restore

import (
	"context"
	"os"
	"path/filepath"
	"testing"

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
	svc := sharing.NewShareLinkService(store, anyPage{}, settings.NewFixedToggle(true), nil)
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

// A snapshot captures share_links.db and a live restore swaps it in: links
// from the snapshot work afterwards (same tokens), links created only on the
// live instance are gone, as with every other state store (ADR-0015).
func TestManager_Restore_HappyPath_PreservesShareLinks(t *testing.T) {
	src := t.TempDir()
	test_utils.WriteFile(t, src, "root/welcome.md", "# Snapshot content\n")
	createRealUsersDB(t, src, "snapshot-admin", "snapshot-admin@example.com", "snapshot-password-123")
	snapshotLinks := newShareLinkService(t, src)
	snapshotToken := createShareLink(t, snapshotLinks, "snapshot-page")

	snapshotMgr := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:   filepath.Join(src, "backups"),
		RootDir:      filepath.Join(src, "root"),
		UsersDBPath:  filepath.Join(src, "users.db"),
		StateDBPaths: []string{filepath.Join(src, "share_links.db")},
		WikiVersion:  "v1.0.0",
	})
	if err := snapshotMgr.RunOnce(context.Background()); err != nil {
		t.Fatalf("failed to build fixture snapshot: %v", err)
	}
	entries, err := snapshotMgr.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 fixture snapshot, got %v (err=%v)", entries, err)
	}

	dataDir := t.TempDir()
	createRealUsersDB(t, dataDir, "live-admin", "live-admin@example.com", "live-password-123")
	liveLinks := newShareLinkService(t, dataDir)
	liveToken := createShareLink(t, liveLinks, "live-page")

	manager := NewManager(Config{
		SnapshotManager: snapshotMgr,
		DataDir:         dataDir,
		WikiVersion:     "v1.0.0",
		WriteGate:       NewWriteGate(),
		Stores:          []LiveStore{{File: "share_links.db", Store: liveLinks}},
	})
	if err := manager.TriggerRestore(entries[0].ID); err != nil {
		t.Fatalf("TriggerRestore failed: %v", err)
	}
	if status := waitForRestoreDone(t, manager); status.Error != "" {
		t.Fatalf("expected successful restore, got error: %s", status.Error)
	}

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

// The live instance runs with share links off (no store registered, no
// share_links.db) but the snapshot has the file: the restore must still put it
// on disk, so enabling the flag later finds the snapshot's links.
func TestManager_Restore_ShareLinksFlagOffLive_StillSwapsFileOnDisk(t *testing.T) {
	src := t.TempDir()
	test_utils.WriteFile(t, src, "root/welcome.md", "# Snapshot content\n")
	createRealUsersDB(t, src, "snapshot-admin", "snapshot-admin@example.com", "snapshot-password-123")
	snapshotLinks := newShareLinkService(t, src)
	snapshotToken := createShareLink(t, snapshotLinks, "snapshot-page")

	snapshotMgr := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:   filepath.Join(src, "backups"),
		RootDir:      filepath.Join(src, "root"),
		UsersDBPath:  filepath.Join(src, "users.db"),
		StateDBPaths: []string{filepath.Join(src, "share_links.db")},
		WikiVersion:  "v1.0.0",
	})
	if err := snapshotMgr.RunOnce(context.Background()); err != nil {
		t.Fatalf("failed to build fixture snapshot: %v", err)
	}
	entries, err := snapshotMgr.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 fixture snapshot, got %v (err=%v)", entries, err)
	}

	dataDir := t.TempDir()
	createRealUsersDB(t, dataDir, "live-admin", "live-admin@example.com", "live-password-123")
	manager := NewManager(Config{
		SnapshotManager: snapshotMgr,
		DataDir:         dataDir,
		WikiVersion:     "v1.0.0",
		WriteGate:       NewWriteGate(),
	})
	if err := manager.TriggerRestore(entries[0].ID); err != nil {
		t.Fatalf("TriggerRestore failed: %v", err)
	}
	if status := waitForRestoreDone(t, manager); status.Error != "" {
		t.Fatalf("expected successful restore, got error: %s", status.Error)
	}

	restored := newShareLinkService(t, dataDir)
	if _, err := restored.Resolve(context.Background(), snapshotToken); err != nil {
		t.Fatalf("snapshot link must resolve from the swapped-in file: %v", err)
	}
}

// shareLinksSwitchSnapshot builds a snapshot whose share-links.json holds
// content; "" leaves the file out, as in a snapshot taken before the switch
// existed.
func shareLinksSwitchSnapshot(t *testing.T, content string) (*snapshotSvc.Manager, string) {
	t.Helper()
	src := t.TempDir()
	test_utils.WriteFile(t, src, "root/welcome.md", "# Snapshot content\n")
	createRealUsersDB(t, src, "snapshot-admin", "snapshot-admin@example.com", "snapshot-password-123")
	switchFile := filepath.Join(src, "share-links.json")
	if content != "" {
		test_utils.WriteFile(t, src, "share-links.json", content)
	}
	m := snapshotSvc.NewManager(snapshotSvc.Config{
		BackupsDir:    filepath.Join(src, "backups"),
		RootDir:       filepath.Join(src, "root"),
		UsersDBPath:   filepath.Join(src, "users.db"),
		SettingsFiles: []string{switchFile},
		WikiVersion:   "v1.0.0",
	})
	if err := m.RunOnce(context.Background()); err != nil {
		t.Fatalf("failed to build fixture snapshot: %v", err)
	}
	entries, err := m.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 fixture snapshot, got %v (err=%v)", entries, err)
	}
	return m, entries[0].ID
}

// restoreWithReloadables restores id into dataDir with reloadables
// registered and fails the test unless the restore succeeds.
func restoreWithReloadables(t *testing.T, m *snapshotSvc.Manager, id, dataDir string, reloadables ...settings.Reloadable) {
	t.Helper()
	manager := NewManager(Config{
		SnapshotManager: m,
		DataDir:         dataDir,
		WikiVersion:     "v1.0.0",
		WriteGate:       NewWriteGate(),
		Reloadables:     reloadables,
	})
	if err := manager.TriggerRestore(id); err != nil {
		t.Fatalf("TriggerRestore failed: %v", err)
	}
	if status := waitForRestoreDone(t, manager); status.Error != "" {
		t.Fatalf("expected successful restore, got error: %s", status.Error)
	}
}

// The share links switch is part of the snapshot: a runtime switch takes the
// snapshot's value right after the restore, a pinned one keeps its value (and
// a pinned-off switch in Reloadables is a real, non-nil toggle that reloads
// as a no-op).
func TestManager_Restore_ShareLinksSwitch_FollowsTheSnapshotUnlessPinned(t *testing.T) {
	tests := []struct {
		name        string
		live        func(t *testing.T, dataDir string) *settings.Toggle
		wantEnabled bool
	}{
		{name: "runtime switch takes the snapshot's value", live: func(t *testing.T, dataDir string) *settings.Toggle {
			toggle, err := settings.NewToggle(dataDir, "share-links.json")
			if err != nil {
				t.Fatalf("NewToggle: %v", err)
			}
			if err := toggle.Set(false); err != nil {
				t.Fatalf("Set: %v", err)
			}
			return toggle
		}, wantEnabled: true},
		{name: "pinned off stays off", live: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(false) }},
		{name: "pinned on stays on", live: func(*testing.T, string) *settings.Toggle { return settings.NewFixedToggle(true) }, wantEnabled: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, id := shareLinksSwitchSnapshot(t, `{"enabled":true}`)
			dataDir := t.TempDir()
			createRealUsersDB(t, dataDir, "live-admin", "live-admin@example.com", "live-password-123")
			toggle := tc.live(t, dataDir)

			restoreWithReloadables(t, m, id, dataDir, toggle)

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
	dataDir := t.TempDir()
	createRealUsersDB(t, dataDir, "live-admin", "live-admin@example.com", "live-password-123")
	toggle, err := settings.NewToggle(dataDir, "share-links.json")
	if err != nil {
		t.Fatalf("NewToggle: %v", err)
	}
	if err := toggle.Set(true); err != nil {
		t.Fatalf("Set: %v", err)
	}

	restoreWithReloadables(t, m, id, dataDir, toggle)

	if !toggle.Enabled() {
		t.Error("Enabled() = false, want the live value true")
	}
	if data, err := os.ReadFile(filepath.Join(dataDir, "share-links.json")); err != nil || string(data) == "" {
		t.Errorf("live share-links.json = %q (err %v), want it kept", data, err)
	}
}

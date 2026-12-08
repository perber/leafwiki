package snapshot

import (
	"testing"
	"time"

	"github.com/perber/wiki/internal/test_utils"
)

func waitForSnapshotSuccess(t *testing.T, m *Manager, timeout time.Duration) time.Time {
	t.Helper()
	deadline := time.After(timeout)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			last := m.Status().LastSnapshotAt
			if last != nil && !last.IsZero() {
				return *last
			}
		case <-deadline:
			t.Fatal("timeout waiting for snapshot")
		}
	}
}

func TestScheduler_TriggerNow(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 10 * time.Minute
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	initial := waitForSnapshotSuccess(t, m, 2*time.Second)

	scheduler.TriggerNow()

	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if last := m.Status().LastSnapshotAt; last != nil && !last.IsZero() && !last.Equal(initial) {
				return
			}
		case <-deadline:
			t.Fatal("timeout waiting for TriggerNow")
		}
	}
}

func TestScheduler_Stop(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 10 * time.Minute
	m := NewManager(cfg)

	scheduler := NewScheduler(m)

	// Stop should block until goroutine finishes, and be safe to call twice.
	scheduler.Stop()
	scheduler.Stop()
}

func TestScheduler_NegativeInterval_ManualOnly(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = -5 * time.Minute
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	if m.cfg.Interval != 0 {
		t.Errorf("expected cfg.Interval to be clamped to 0, got %v", m.cfg.Interval)
	}
	if scheduler.ticker != nil {
		t.Error("expected no ticker in manual-only mode")
	}
}

func TestScheduler_SubMinuteInterval_ClampedToMinimum(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 10 * time.Second
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	if m.cfg.Interval != minSnapshotInterval {
		t.Errorf("expected cfg.Interval to be clamped to %v, got %v", minSnapshotInterval, m.cfg.Interval)
	}
	if scheduler.ticker == nil {
		t.Error("expected ticker to be running at minimum interval")
	}
}

func TestScheduler_RunsOnStart(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 600 * time.Minute
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	waitForSnapshotSuccess(t, m, 2*time.Second)
}

func TestScheduler_ManualOnlyStillRunsOnStart(t *testing.T) {
	cfg := newTestConfig(t) // Interval defaults to 0 (manual-only)
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	if scheduler.ticker != nil {
		t.Error("expected no ticker in manual-only mode")
	}
	waitForSnapshotSuccess(t, m, 2*time.Second)
}

// Regression for #1920: a restart must not take a snapshot when the newest one
// is younger than the interval, or count-based retention prunes older
// snapshots on every restart.
func TestScheduler_NewestWithinInterval_SkipsStartupRun(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 72 * time.Hour
	if err := NewManager(cfg).RunOnce(t.Context()); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}

	m := NewManager(cfg)
	scheduler := NewScheduler(m)
	time.Sleep(300 * time.Millisecond)
	scheduler.Stop()

	entries, err := m.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected the seeded snapshot only, got %d snapshots", len(entries))
	}
}

func TestFirstRunDelay_NewestSnapshotAge_ReturnsRemainingInterval(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	interval := 72 * time.Hour

	tests := []struct {
		name   string
		newest []SnapshotEntry
		want   time.Duration
	}{
		{name: "no snapshot yet runs now", newest: nil, want: 0},
		{name: "newest older than interval runs now", newest: []SnapshotEntry{{CreatedAt: now.Add(-73 * time.Hour)}}, want: 0},
		{name: "newest exactly one interval old runs now", newest: []SnapshotEntry{{CreatedAt: now.Add(-interval)}}, want: 0},
		{name: "recent snapshot waits for the rest of the interval", newest: []SnapshotEntry{{CreatedAt: now.Add(-24 * time.Hour)}}, want: 48 * time.Hour},
		{name: "uses the first entry as the newest", newest: []SnapshotEntry{{CreatedAt: now.Add(-24 * time.Hour)}, {CreatedAt: now.Add(-100 * time.Hour)}}, want: 48 * time.Hour},
		{name: "snapshot from the future waits one interval", newest: []SnapshotEntry{{CreatedAt: now.Add(time.Hour)}}, want: interval},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := firstRunDelay(tt.newest, interval, now); got != tt.want {
				t.Errorf("firstRunDelay() = %v, want %v", got, tt.want)
			}
		})
	}
}

// The deferred first run fires once the newest snapshot is one interval old.
func TestScheduler_NewestWithinInterval_RunsWhenIntervalElapses(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = minSnapshotInterval
	writeSidecarFixture(t, cfg.BackupsDir, SnapshotEntry{
		ID:        "seeded",
		CreatedAt: time.Now().UTC().Add(-minSnapshotInterval + 300*time.Millisecond),
	})
	m := NewManager(cfg)

	scheduler := NewScheduler(m)
	defer scheduler.Stop()

	if scheduler.firstRun == nil {
		t.Fatal("expected the startup run to be deferred")
	}
	// Generous: creating a snapshot alone can take over 10s on the Windows CI
	// runner; the test only needs the deferred run to happen at all.
	waitForSnapshotSuccess(t, m, 30*time.Second)
}

// The full #1920 scenario: with the retention limit reached, restarts within
// the interval must keep every existing snapshot. Asserts on the queued work
// right after NewScheduler instead of sleeping, so a slow runner cannot hide a
// startup run.
func TestScheduler_RestartsWithinInterval_KeepEverySnapshotUnderRetention(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 72 * time.Hour
	cfg.RetentionCount = 7
	want := seedSnapshotFiles(t, cfg.BackupsDir, 7, time.Now().UTC().Add(-time.Hour), cfg.Interval)

	for restart := 1; restart <= 3; restart++ {
		m := NewManager(cfg)
		scheduler := NewScheduler(m)
		queued := len(scheduler.manual)
		deferred := scheduler.firstRun != nil
		scheduler.Stop()

		if queued != 0 || !deferred {
			t.Fatalf("restart %d: expected the startup run to be deferred, got queued=%d deferred=%v", restart, queued, deferred)
		}
		if last := m.Status().LastSnapshotAt; last != nil {
			t.Fatalf("restart %d: expected no snapshot, got one at %v", restart, last)
		}
	}

	assertSnapshotFilesOnDisk(t, cfg.BackupsDir, want)
}

// When the snapshots cannot be listed, the scheduler still runs at startup,
// but pruning fails on the same unreadable listing and deletes nothing.
func TestScheduler_UnreadableSidecar_RunsAtStartupWithoutPruning(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Interval = 72 * time.Hour
	cfg.RetentionCount = 1
	seeded := seedSnapshotFiles(t, cfg.BackupsDir, 2, time.Now().UTC().Add(-time.Hour), time.Hour)
	test_utils.WriteFile(t, cfg.BackupsDir, "snapshot-broken.json", "{not json")

	m := NewManager(cfg)
	scheduler := NewScheduler(m)
	waitForSnapshotSuccess(t, m, 30*time.Second)
	scheduler.Stop()

	if m.Status().LastPruneError == "" {
		t.Error("expected the prune error to be reported in the status")
	}
	assertSnapshotFilesOnDisk(t, cfg.BackupsDir, seeded)
}

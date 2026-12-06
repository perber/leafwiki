package snapshot

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// minSnapshotInterval is the smallest allowed non-zero periodic interval.
const minSnapshotInterval = 1 * time.Minute

// Scheduler runs periodic snapshots.
// When created with interval == 0 it operates in manual-only mode: no
// automatic ticker fires, but TriggerNow() and the initial startup run still work.
// With an interval, the startup run only happens when the newest snapshot is
// at least one interval old; otherwise the first run waits for the rest of
// the interval (#1920).
type Scheduler struct {
	manager   *Manager
	interval  time.Duration // clamped; 0 in manual-only mode
	ticker    *time.Ticker  // nil in manual-only mode
	firstRun  *time.Timer   // nil unless the startup run was deferred
	manual    chan struct{}
	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// NewScheduler creates and starts the background goroutine.
// The interval is taken from manager.cfg.Interval; 0 = manual-only mode.
func NewScheduler(manager *Manager) *Scheduler {
	interval := manager.cfg.Interval

	if interval < 0 {
		slog.Warn("snapshot scheduler interval is negative, switching to manual-only mode", "requested", interval)
		interval = 0
		manager.cfg.Interval = 0
	}

	s := &Scheduler{
		manager: manager,
		manual:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}

	if interval > 0 {
		if interval < minSnapshotInterval {
			slog.Warn("snapshot scheduler interval too small, using minimum", "requested", interval, "using", minSnapshotInterval)
			interval = minSnapshotInterval
			manager.cfg.Interval = minSnapshotInterval
		}
		s.ticker = time.NewTicker(interval)
	}
	s.interval = interval

	delay := time.Duration(0)
	if interval > 0 {
		entries, err := manager.List()
		if err != nil {
			slog.Warn("snapshot scheduler could not list snapshots, running one now", "error", err)
		} else {
			delay = firstRunDelay(entries, interval, time.Now().UTC())
		}
	}
	if delay > 0 {
		// The first run follows the timer, not the ticker: the timer resets
		// the ticker so later runs follow on from it, and a tick that comes
		// first (newest snapshot dated in the future) cancels the timer so
		// the two never run back to back.
		s.firstRun = time.NewTimer(delay)
	} else {
		s.manual <- struct{}{} // pre-seed: fires an immediate run on startup
	}

	s.wg.Add(1)
	go s.run()
	return s
}

func (s *Scheduler) run() {
	defer s.wg.Done()

	// A nil channel blocks forever, so tickerC is never selected in manual-only mode.
	var tickerC <-chan time.Time
	if s.ticker != nil {
		tickerC = s.ticker.C
	}
	var firstRunC <-chan time.Time
	if s.firstRun != nil {
		firstRunC = s.firstRun.C
	}

	for {
		var done bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("snapshot scheduler recovered from panic, will retry on next tick", "panic", r)
				}
			}()
			select {
			case <-firstRunC:
				firstRunC = nil
				s.ticker.Reset(s.interval)
				if err := s.manager.RunOnce(context.Background()); err != nil {
					slog.Error("snapshot failed", "error", err)
				}
			case <-tickerC:
				if firstRunC != nil {
					s.firstRun.Stop()
					firstRunC = nil
				}
				if err := s.manager.RunOnce(context.Background()); err != nil {
					slog.Error("snapshot failed", "error", err)
				}
			case <-s.manual:
				if err := s.manager.RunOnce(context.Background()); err != nil {
					slog.Error("snapshot failed", "error", err)
				}
			case <-s.done:
				done = true
			}
		}()
		if done {
			return
		}
	}
}

// TriggerNow signals the scheduler to run a snapshot immediately,
// regardless of the interval. Non-blocking. Returns false without blocking
// if a manual trigger is already pending (or a run is in progress and the
// buffered signal from a prior trigger hasn't been picked up yet), so the
// caller can tell the difference between "queued" and "dropped" instead of
// assuming every call succeeds.
func (s *Scheduler) TriggerNow() bool {
	select {
	case s.manual <- struct{}{}:
		return true
	default:
		return false
	}
}

// Stop shuts down the goroutine cleanly.
func (s *Scheduler) Stop() {
	if s.firstRun != nil {
		s.firstRun.Stop()
	}
	if s.ticker != nil {
		s.ticker.Stop()
	}
	s.closeOnce.Do(func() {
		close(s.done)
	})
	s.wg.Wait()
}

// firstRunDelay returns how long the scheduler waits before its first run,
// given the snapshots newest first as List returns them: zero when there is
// no snapshot yet or the newest is at least one interval old, otherwise the
// rest of the interval since the newest snapshot. A newest snapshot dated in
// the future (clock moved back) waits one full interval.
func firstRunDelay(entries []SnapshotEntry, interval time.Duration, now time.Time) time.Duration {
	if len(entries) == 0 {
		return 0
	}
	delay := entries[0].CreatedAt.Add(interval).Sub(now)
	if delay <= 0 {
		return 0
	}
	if delay > interval {
		return interval
	}
	return delay
}

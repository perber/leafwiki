package sharing

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// viewStore stores counted views. *ShareLinkStore implements it.
type viewStore interface {
	FlushViews(ctx context.Context, views map[string]LinkViews) error
}

// ViewRecorder counts share link views in memory and stores them in batches,
// so a page read through a link never performs a database write (ADR-0028).
// It keeps nothing about the visitor. ShareLinkService owns it.
type ViewRecorder struct {
	store     viewStore
	now       func() time.Time
	log       *slog.Logger
	stopTicks func()

	mu      sync.Mutex // guards pending, paused, closed; never held during I/O
	pending map[string]*LinkViews
	paused  bool
	closed  bool

	flushMu   sync.Mutex // held for a whole flush, so Pause can wait for one
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// NewViewRecorder returns a recorder that stores counted views every interval
// until Close.
func NewViewRecorder(store *ShareLinkStore, interval time.Duration, log *slog.Logger) *ViewRecorder {
	ticker := time.NewTicker(interval)
	return newViewRecorder(store, ticker.C, ticker.Stop, time.Now, log)
}

func newViewRecorder(store viewStore, ticks <-chan time.Time, stopTicks func(), now func() time.Time, log *slog.Logger) *ViewRecorder {
	if log == nil {
		log = slog.Default()
	}
	r := &ViewRecorder{
		store:     store,
		now:       now,
		log:       log.With("component", "ViewRecorder"),
		stopTicks: stopTicks,
		pending:   map[string]*LinkViews{},
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}
	go r.run(ticks)
	return r
}

// Record counts one view of the link id now, on its UTC day.
func (r *ViewRecorder) Record(id string) {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	v := r.pending[id]
	if v == nil {
		v = &LinkViews{PerDay: map[string]int64{}}
		r.pending[id] = v
	}
	v.PerDay[now.Format(time.DateOnly)]++
	if now.After(v.LastAccessedAt) {
		v.LastAccessedAt = now
	}
}

// Drop forgets the pending views of the revoked link id.
func (r *ViewRecorder) Drop(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.pending, id)
}

// Pause waits for a flush in progress, drops the pending views and skips
// flushes until Resume, while a restore swaps the store's file.
func (r *ViewRecorder) Pause() {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paused = true
	r.pending = map[string]*LinkViews{}
}

// Resume flushes again after Pause.
func (r *ViewRecorder) Resume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paused = false
}

// Close stops the ticker, waits for its goroutine and stores the pending
// views. Views recorded afterwards are ignored. Idempotent.
func (r *ViewRecorder) Close() {
	r.closeOnce.Do(func() {
		r.stopTicks()
		close(r.stop)
		<-r.done
		r.flush()
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
	})
}

// run flushes on every tick until Close.
func (r *ViewRecorder) run(ticks <-chan time.Time) {
	defer close(r.done)
	for {
		select {
		case <-r.stop:
			return
		case <-ticks:
			r.flush()
		}
	}
}

// flush stores the pending views. A failure is logged here, the end of the
// line for a background write, and the views are kept for the next flush.
func (r *ViewRecorder) flush() {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()

	r.mu.Lock()
	if r.paused || len(r.pending) == 0 {
		r.mu.Unlock()
		return
	}
	batch := make(map[string]LinkViews, len(r.pending))
	for id, v := range r.pending {
		batch[id] = *v
	}
	r.pending = map[string]*LinkViews{}
	r.mu.Unlock()

	if err := r.store.FlushViews(context.Background(), batch); err != nil {
		r.log.Warn("failed to store share link views, keeping them for the next try",
			"links", len(batch), "views", totalViews(batch), "error", err)
		r.keep(batch)
	}
}

// keep merges an unstored batch back into the pending views.
func (r *ViewRecorder) keep(batch map[string]LinkViews) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, b := range batch {
		v := r.pending[id]
		if v == nil {
			r.pending[id] = &LinkViews{PerDay: b.PerDay, LastAccessedAt: b.LastAccessedAt}
			continue
		}
		for day, n := range b.PerDay {
			v.PerDay[day] += n
		}
		if b.LastAccessedAt.After(v.LastAccessedAt) {
			v.LastAccessedAt = b.LastAccessedAt
		}
	}
}

func totalViews(batch map[string]LinkViews) int64 {
	var n int64
	for _, v := range batch {
		for _, c := range v.PerDay {
			n += c
		}
	}
	return n
}

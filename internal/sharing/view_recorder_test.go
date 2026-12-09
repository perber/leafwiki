package sharing

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is the recorder's clock; tests move it between records.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// fakeViewStore records the batches it is asked to store. err fails every
// flush; with block set, a flush signals entered (buffered) and waits until
// block is closed.
type fakeViewStore struct {
	mu      sync.Mutex
	err     error
	batches []map[string]LinkViews
	flushed chan struct{} // receives once per successful flush, if set

	block   chan struct{}
	entered chan struct{}
}

func (s *fakeViewStore) FlushViews(_ context.Context, views map[string]LinkViews) error {
	if s.block != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.batches = append(s.batches, views)
	if s.flushed != nil {
		s.flushed <- struct{}{}
	}
	return nil
}

func (s *fakeViewStore) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// stored sums the views per "link/day" over every stored batch.
func (s *fakeViewStore) stored() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := map[string]int64{}
	for _, b := range s.batches {
		for id, v := range b {
			for day, n := range v.PerDay {
				sum[id+"/"+day] += n
			}
		}
	}
	return sum
}

func (s *fakeViewStore) flushes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

// testRecorder is a recorder over store whose ticks the test sends.
type testRecorder struct {
	*ViewRecorder
	ticks chan time.Time
	clock *fakeClock
	log   *bytes.Buffer
}

func newTestRecorder(t *testing.T, store viewStore) *testRecorder {
	t.Helper()
	tr := &testRecorder{ticks: make(chan time.Time), clock: &fakeClock{t: testNow}, log: &bytes.Buffer{}}
	log := slog.New(slog.NewTextHandler(&lockedWriter{w: tr.log}, nil))
	tr.ViewRecorder = newViewRecorder(store, tr.ticks, func() {}, tr.clock.now, log)
	t.Cleanup(tr.Close)
	return tr
}

// recordAt records a view of id at the given time.
func (r *testRecorder) recordAt(id string, at time.Time) {
	r.clock.set(at)
	r.Record(id)
}

// lockedWriter lets the recorder's goroutine and the test share a log buffer.
type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// waitFor fails the test unless ch receives within a generous deadline.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// Views are counted per link and UTC day, and the last access is the latest
// view (AC-T1); a view after midnight UTC starts a new day.
func TestViewRecorder_Flush_CountsViewsPerDayAndLastAccess(t *testing.T) {
	type view struct {
		id string
		at time.Time
	}
	tests := []struct {
		name     string
		views    []view
		wantRows map[string]int64
		wantLast map[string]time.Time
	}{
		{
			name:     "views of two links on one day",
			views:    []view{{"a", testNow}, {"a", testNow.Add(time.Hour)}, {"b", testNow.Add(2 * time.Hour)}},
			wantRows: map[string]int64{"a/2026-10-22": 2, "b/2026-10-22": 1},
			wantLast: map[string]time.Time{"a": testNow.Add(time.Hour), "b": testNow.Add(2 * time.Hour)},
		},
		{
			name: "views around midnight UTC fall on two days",
			views: []view{
				{"a", time.Date(2026, 10, 22, 23, 59, 59, 0, time.UTC)},
				{"a", time.Date(2026, 10, 23, 0, 0, 1, 0, time.UTC)},
			},
			wantRows: map[string]int64{"a/2026-10-22": 1, "a/2026-10-23": 1},
			wantLast: map[string]time.Time{"a": time.Date(2026, 10, 23, 0, 0, 1, 0, time.UTC)},
		},
		{
			name:     "a view just before midnight UTC stays on its day, last access in whole seconds",
			views:    []view{{"a", time.Date(2026, 10, 22, 23, 59, 59, 999999999, time.UTC)}},
			wantRows: map[string]int64{"a/2026-10-22": 1},
			wantLast: map[string]time.Time{"a": time.Date(2026, 10, 22, 23, 59, 59, 0, time.UTC)},
		},
		{
			name:     "a view in another zone counts on its UTC day",
			views:    []view{{"a", time.Date(2026, 10, 23, 1, 0, 0, 0, time.FixedZone("UTC+2", 2*3600))}},
			wantRows: map[string]int64{"a/2026-10-22": 1},
			wantLast: map[string]time.Time{"a": time.Date(2026, 10, 22, 23, 0, 0, 0, time.UTC)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			for _, id := range []string{"a", "b"} {
				if err := store.Insert(context.Background(), testLink(id, "page-1", "hash-"+id)); err != nil {
					t.Fatalf("Insert %s: %v", id, err)
				}
			}
			r := newTestRecorder(t, store)
			for _, v := range tc.views {
				r.recordAt(v.id, v.at)
			}

			r.flush()

			got := dailyViewRows(t, store)
			if len(got) != len(tc.wantRows) {
				t.Errorf("daily rows = %v, want %v", got, tc.wantRows)
			}
			for key, want := range tc.wantRows {
				if got[key] != want {
					t.Errorf("views %s = %d, want %d", key, got[key], want)
				}
			}
			listed := listedByID(t, store)
			for id, want := range tc.wantLast {
				if last := listed[id].LastAccessedAt; last == nil || !last.Equal(want) {
					t.Errorf("last access of %s = %v, want %v", id, last, want)
				}
			}
		})
	}
}

// Close stops the ticker goroutine and stores what is pending (AC-T2);
// nothing is recorded after it, and closing again is a no-op.
func TestViewRecorder_Close_FlushesPendingViews(t *testing.T) {
	store := newTestStore(t)
	if err := store.Insert(context.Background(), testLink("a", "page-1", "hash-a")); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	r := newTestRecorder(t, store)
	r.Record("a")
	r.Record("a")

	r.Close()
	r.Record("a")
	r.Close()

	if got := listedByID(t, store)["a"].Views; got != 2 {
		t.Errorf("views after Close = %d, want 2", got)
	}
	if n := len(r.pending); n != 0 {
		t.Errorf("pending after Close = %d links, want none", n)
	}
}

// A tick flushes in the recorder's own goroutine.
func TestViewRecorder_Tick_FlushesInTheBackground(t *testing.T) {
	store := &fakeViewStore{flushed: make(chan struct{}, 1)}
	r := newTestRecorder(t, store)
	r.Record("a")

	r.ticks <- testNow
	waitFor(t, store.flushed, "the flush of a tick")

	if got := store.stored(); got["a/2026-10-22"] != 1 {
		t.Errorf("stored = %v, want one view of a", got)
	}
}

// A failed flush warns with the number of views and keeps them for the next
// flush, which stores them together with the newer ones.
func TestViewRecorder_FailedFlush_KeepsCountsForTheNextTry(t *testing.T) {
	store := &fakeViewStore{err: errors.New("disk I/O error")}
	r := newTestRecorder(t, store)
	r.recordAt("a", testNow)
	r.recordAt("a", testNow.Add(time.Minute))

	r.flush()
	if !strings.Contains(r.log.String(), "level=WARN") || !strings.Contains(r.log.String(), "views=2") ||
		!strings.Contains(r.log.String(), "disk I/O error") {
		t.Errorf("log = %q, want a warning with views=2 and the error", r.log.String())
	}

	store.setErr(nil)
	r.recordAt("a", testNow.Add(2*time.Minute))
	r.flush()

	if got := store.stored(); len(got) != 1 || got["a/2026-10-22"] != 3 {
		t.Errorf("stored = %v, want the 3 views of a", got)
	}
	if last := store.batches[0]["a"].LastAccessedAt; !last.Equal(testNow.Add(2 * time.Minute)) {
		t.Errorf("last access = %v, want the latest view", last)
	}
}

// Record only touches memory: it returns while a flush is stuck on the disk.
func TestViewRecorder_Record_NeverWaitsForAFlush(t *testing.T) {
	store := &fakeViewStore{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newTestRecorder(t, store)
	r.Record("a")
	go r.flush()
	waitFor(t, store.entered, "the flush to reach the store")

	recorded := make(chan struct{})
	go func() {
		r.Record("a")
		close(recorded)
	}()
	waitFor(t, recorded, "Record during a flush")
	close(store.block)
}

// Drop forgets a revoked link's pending views; other links keep theirs.
func TestViewRecorder_Drop_ForgetsTheLinksPendingViews(t *testing.T) {
	store := &fakeViewStore{}
	r := newTestRecorder(t, store)
	r.Record("revoked")
	r.Record("kept")

	r.Drop("revoked")
	r.flush()

	if got := store.stored(); len(got) != 1 || got["kept/2026-10-22"] != 1 {
		t.Errorf("stored = %v, want only kept's view", got)
	}
}

// Pause waits for a flush in progress, so the store is never written while
// a restore swaps its file, and drops the views counted for the old file.
func TestViewRecorder_Pause_WaitsForAnInFlightFlushAndDropsPending(t *testing.T) {
	store := &fakeViewStore{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newTestRecorder(t, store)
	r.Record("in-flight")
	flushed := make(chan struct{})
	go func() {
		r.flush()
		close(flushed)
	}()
	waitFor(t, store.entered, "the flush to reach the store")
	r.Record("pending")

	paused := make(chan struct{})
	go func() {
		r.Pause()
		close(paused)
	}()
	select {
	case <-paused:
		t.Fatal("Pause returned while a flush was still writing")
	case <-time.After(50 * time.Millisecond):
	}
	close(store.block)
	waitFor(t, flushed, "the in-flight flush")
	waitFor(t, paused, "Pause")

	r.Resume()
	r.flush()
	if got := store.stored(); len(got) != 1 || got["in-flight/2026-10-22"] != 1 {
		t.Errorf("stored = %v, want only the in-flight view", got)
	}
}

// While paused no flush reaches the suspended store, so there is no warning
// every interval; after Resume the next tick stores what was counted since.
func TestViewRecorder_Paused_SkipsFlushesWithoutWarningUntilResumed(t *testing.T) {
	store := &fakeViewStore{flushed: make(chan struct{}, 1)}
	r := newTestRecorder(t, store)
	r.Pause()
	store.setErr(errors.New("share link store is suspended"))
	r.Record("a")

	for i := 0; i < 3; i++ {
		r.flush()
	}
	if store.flushes() != 0 || r.log.Len() != 0 {
		t.Fatalf("paused: %d flushes, log %q; want none", store.flushes(), r.log.String())
	}

	store.setErr(nil)
	r.Resume()
	r.ticks <- testNow
	waitFor(t, store.flushed, "the flush after Resume")
	if got := store.stored(); got["a/2026-10-22"] != 1 {
		t.Errorf("stored = %v, want the view counted while paused", got)
	}
}

// Records from many goroutines racing with ticks and flushes are all stored
// exactly once. Meaningful under go test -race.
func TestViewRecorder_ConcurrentRecordsAndFlushes_LoseNoView(t *testing.T) {
	store := &fakeViewStore{}
	r := newTestRecorder(t, store)
	const workers, perWorker = 8, 200

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				r.Record("a")
			}
		}()
	}
	stop := make(chan struct{})
	flusherDone := make(chan struct{})
	go func() {
		defer close(flusherDone)
		for {
			select {
			case <-stop:
				return
			case r.ticks <- testNow:
			}
			r.flush()
		}
	}()
	wg.Wait()
	close(stop)
	<-flusherDone
	r.Close()

	if got := store.stored()["a/2026-10-22"]; got != workers*perWorker {
		t.Errorf("stored %d views, want %d", got, workers*perWorker)
	}
}

// doneWithin fails the test unless fn returns within a generous deadline, so
// a lifecycle deadlock fails instead of hanging the suite.
func doneWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	waitFor(t, done, what)
}

// Close during a flush waits for it, then stores the views counted while it
// was writing: nothing is lost and nothing is written twice.
func TestViewRecorder_CloseDuringAFlush_WaitsThenStoresTheRest(t *testing.T) {
	store := &fakeViewStore{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	r := newTestRecorder(t, store)
	r.Record("in-flight")
	flushed := make(chan struct{})
	go func() {
		r.flush()
		close(flushed)
	}()
	waitFor(t, store.entered, "the flush to reach the store")
	r.Record("during")

	closed := make(chan struct{})
	go func() {
		r.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a flush was still writing")
	case <-time.After(50 * time.Millisecond):
	}
	close(store.block)
	waitFor(t, flushed, "the in-flight flush")
	waitFor(t, closed, "Close")

	if got := store.stored(); len(got) != 2 || got["in-flight/2026-10-22"] != 1 || got["during/2026-10-22"] != 1 {
		t.Errorf("stored = %v, want one view each of in-flight and during", got)
	}
}

// Every ordering of Pause, Resume and Close returns, and stores exactly the
// views that were counted while the recorder was live: Close while paused
// (a shutdown during a restore) stores nothing, the store being suspended.
func TestViewRecorder_LifecycleOrderings_ReturnAndStoreOnlyLiveViews(t *testing.T) {
	tests := []struct {
		name  string
		steps func(r *testRecorder)
		want  int64
	}{
		{name: "close twice at once", want: 1, steps: func(r *testRecorder) {
			r.Record("a")
			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); r.Close() }()
			}
			wg.Wait()
		}},
		{name: "close while paused", want: 0, steps: func(r *testRecorder) {
			r.Record("a")
			r.Pause()
			r.Record("a")
			r.Close()
		}},
		{name: "pause, resume, close", want: 1, steps: func(r *testRecorder) {
			r.Record("dropped-by-pause")
			r.Pause()
			r.Resume()
			r.Record("a")
			r.Close()
		}},
		{name: "pause and resume after close", want: 1, steps: func(r *testRecorder) {
			r.Record("a")
			r.Close()
			r.Pause()
			r.Resume()
			r.Record("a")
			r.flush()
		}},
		{name: "resume without pause", want: 1, steps: func(r *testRecorder) {
			r.Resume()
			r.Record("a")
			r.Close()
		}},
		{name: "pause twice, resume once", want: 1, steps: func(r *testRecorder) {
			r.Pause()
			r.Pause()
			r.Resume()
			r.Record("a")
			r.Close()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeViewStore{}
			r := newTestRecorder(t, store)
			doneWithin(t, tc.name, func() { tc.steps(r) })

			var total int64
			for key, n := range store.stored() {
				if key != "a/2026-10-22" {
					t.Errorf("stored %s = %d, want only a's views", key, n)
				}
				total += n
			}
			if total != tc.want {
				t.Errorf("stored %d views of a, want %d", total, tc.want)
			}
		})
	}
}

// Records, flushes, pauses and resumes from many goroutines never deadlock,
// and Close returns. Meaningful under go test -race; run with -count.
func TestViewRecorder_ConcurrentPauseResumeAndFlushes_NeverDeadlock(t *testing.T) {
	store := &fakeViewStore{}
	r := newTestRecorder(t, store)
	var wg sync.WaitGroup
	for _, op := range []func(){
		func() { r.Record("a") },
		func() { r.flush() },
		func() { r.Pause() },
		func() { r.Resume() },
		func() { r.Drop("a") },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				op()
			}
		}()
	}
	doneWithin(t, "concurrent lifecycle calls", wg.Wait)
	doneWithin(t, "Close", r.Close)
}

// A flush whose transaction fails part way stores nothing of it; the retry
// stores every view once, together with the newer ones.
func TestViewRecorder_FailedTransaction_RetryStoresEachViewOnce(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "poison"} {
		if err := store.Insert(ctx, testLink(id, "page-1", "hash-"+id)); err != nil {
			t.Fatalf("Insert %s: %v", id, err)
		}
	}
	exec := func(q string) {
		t.Helper()
		if err := store.withDB(func(db *sql.DB) error { _, err := db.Exec(q); return err }); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TRIGGER fail_poison BEFORE INSERT ON share_link_stats WHEN NEW.link_id = 'poison'
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	r := newTestRecorder(t, store)
	for _, id := range []string{"a", "a", "b", "poison"} {
		r.Record(id)
	}

	r.flush()
	if got := dailyViewRows(t, store); len(got) != 0 {
		t.Fatalf("daily rows after a failed flush = %v, want none (rolled back)", got)
	}
	exec(`DROP TRIGGER fail_poison`)
	r.Record("a")
	r.flush()

	want := map[string]int64{"a/2026-10-22": 3, "b/2026-10-22": 1, "poison/2026-10-22": 1}
	if got := dailyViewRows(t, store); len(got) != len(want) || got["a/2026-10-22"] != 3 || got["b/2026-10-22"] != 1 || got["poison/2026-10-22"] != 1 {
		t.Errorf("daily rows after the retry = %v, want %v", got, want)
	}
	if n := statsRows(t, store); n != 3 {
		t.Errorf("share_link_stats rows = %d, want 3", n)
	}
}

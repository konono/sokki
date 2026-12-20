package translation

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type interimRecorder struct {
	mu      sync.Mutex
	results []InterimResult
}

func (r *interimRecorder) add(x InterimResult) {
	r.mu.Lock()
	r.results = append(r.results, x)
	r.mu.Unlock()
}

func (r *interimRecorder) all() []InterimResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]InterimResult(nil), r.results...)
}

func (f *fakeProvider) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeProvider) target(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.requests[i][1], "/")
}

func withGap(t *testing.T, d time.Duration) {
	t.Helper()
	old := interimGap
	interimGap = d
	t.Cleanup(func() { interimGap = old })
}

func newInterimWorker(t *testing.T, p *fakeProvider) (*Worker, *recorder, *interimRecorder, string) {
	t.Helper()
	rec, ir := &recorder{}, &interimRecorder{}
	path := filepath.Join(t.TempDir(), "m.txt")
	w := startWorker(p, StrategyLine, path, rec.add, nil, Options{OnInterim: ir.add})
	<-w.ReadyDone()
	return w, rec, ir, path
}

func TestInterimDeliversFinishedTextAndNeverSavesIt(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{}
	w, rec, ir, path := newInterimWorker(t, p)
	w.Interim(1, "draft one")
	waitFor(t, func() bool { return len(ir.all()) == 1 })
	w.Interim(1, "  draft   one ") // 正規化後に同じ文は再送しない
	w.Interim(1, "draft one two")
	waitFor(t, func() bool { return len(ir.all()) == 2 })
	got := ir.all()
	if got[0].Segment != 1 || got[0].Version != 1 || got[0].Japanese != "訳:draft one" || got[1].Version != 2 {
		t.Fatalf("results = %+v", got)
	}
	if p.count() != 2 {
		t.Fatalf("requests = %d", p.count())
	}
	w.EndInterim()
	w.Accept(0, "[00:00:01] Confirmed sentence.")
	finishWorker(t, w)
	rec.mu.Lock()
	for _, u := range rec.updates {
		if strings.Contains(u.Japanese, "draft") {
			t.Errorf("interim text reached a unit: %+v", u)
		}
	}
	rec.mu.Unlock()
	for _, name := range []string{"m.translation.jsonl", "m.ja.txt"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "draft") || !strings.Contains(string(data), "Confirmed sentence") {
			t.Fatalf("%s:\n%s", name, data)
		}
	}
}

// A running interim request is not cancelled by the next interim line; only
// the newest waiting line is kept.
func TestInterimKeepsRunningRequestAndOnlyNewestPending(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{gate: make(chan struct{})}
	w, _, ir, _ := newInterimWorker(t, p)
	defer w.Close()
	w.Interim(1, "one")
	waitFor(t, func() bool { return p.count() == 1 })
	w.Interim(1, "one two")
	w.Interim(1, "one two three")
	p.gate <- struct{}{} // finish "one"
	waitFor(t, func() bool { return p.count() == 2 })
	p.gate <- struct{}{}
	waitFor(t, func() bool { return len(ir.all()) == 2 })
	if p.target(1) != "one two three" {
		t.Fatalf("second request = %q", p.target(1))
	}
	got := ir.all()
	if got[0].Japanese != "訳:one" || got[1].Japanese != "訳:one two three" || got[1].Version != 3 {
		t.Fatalf("results = %+v", got)
	}
}

// A confirmed line cancels the running interim request; its late result is
// never shown, and the final translation goes first.
func TestAcceptCancelsInterimAndDropsLateResult(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{gate: make(chan struct{})}
	w, rec, ir, _ := newInterimWorker(t, p)
	w.Interim(1, "partial words")
	waitFor(t, func() bool { return p.count() == 1 })
	w.EndInterim()
	w.Accept(0, "[00:00:01] Partial words, confirmed.")
	waitFor(t, func() bool { return p.count() == 2 }) // the final request starts after the cancel
	p.gate <- struct{}{}
	waitFor(t, func() bool { return len(rec.states(1)) > 0 && rec.states(1)[len(rec.states(1))-1] == "final" })
	finishWorker(t, w)
	if len(ir.all()) != 0 {
		t.Fatalf("late interim delivered: %+v", ir.all())
	}
	if st := w.InterimStats(); st.Cancelled != 1 || st.Delivered != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// New interim lines are not started while a final translation is waiting or running.
func TestInterimWaitsForFinalTranslation(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{gate: make(chan struct{})}
	w, rec, ir, _ := newInterimWorker(t, p)
	w.Accept(0, "[00:00:01] First confirmed line.")
	waitFor(t, func() bool { return p.count() == 1 })
	w.Interim(2, "second speech")
	if st := w.InterimStats(); st.Skipped != 1 {
		t.Fatalf("stats = %+v", st)
	}
	p.gate <- struct{}{}
	waitFor(t, func() bool { st := rec.states(1); return len(st) > 0 && st[len(st)-1] == "final" })
	w.Interim(2, "second speech goes on") // final done: this one may start
	waitFor(t, func() bool { return p.count() == 2 })
	p.gate <- struct{}{}
	waitFor(t, func() bool { return len(ir.all()) == 1 })
	finishWorker(t, w)
	if got := ir.all()[0]; got.Segment != 2 || got.Source != "second speech goes on" {
		t.Fatalf("result = %+v", got)
	}
}

// A new speech segment cancels the previous segment's request (that speech has
// ended; its confirmed line will follow) and never shows its result.
func TestNewSegmentDropsOldInterim(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{gate: make(chan struct{})}
	w, _, ir, _ := newInterimWorker(t, p)
	defer w.Close()
	w.Interim(1, "old speech")
	waitFor(t, func() bool { return p.count() == 1 })
	w.Interim(2, "new speech")
	waitFor(t, func() bool { return p.count() == 2 })
	p.gate <- struct{}{}
	waitFor(t, func() bool { return len(ir.all()) == 1 })
	if got := ir.all()[0]; got.Segment != 2 || got.Version != 1 || got.Source != "new speech" {
		t.Fatalf("result = %+v", got)
	}
	if st := w.InterimStats(); st.Cancelled != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestInterimStartsAtMostOncePerGap(t *testing.T) {
	withGap(t, 150*time.Millisecond)
	p := &fakeProvider{}
	w, _, ir, _ := newInterimWorker(t, p)
	defer w.Close()
	start := time.Now()
	w.Interim(1, "a")
	waitFor(t, func() bool { return len(ir.all()) == 1 })
	w.Interim(1, "a b")
	waitFor(t, func() bool { return len(ir.all()) == 2 })
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Fatalf("second interim started after %v", d)
	}
}

func TestInterimIsOffWithoutCallback(t *testing.T) {
	p := &fakeProvider{}
	w := newWorker(p, StrategyLine, filepath.Join(t.TempDir(), "m.txt"), nil, nil)
	<-w.ReadyDone()
	w.Interim(1, "hello")
	time.Sleep(30 * time.Millisecond)
	finishWorker(t, w)
	if p.count() != 0 {
		t.Fatalf("requests = %d", p.count())
	}
}

// Stopping drops interim work so shutdown never waits for it.
func TestCloseSourceDropsInterim(t *testing.T) {
	withGap(t, 0)
	p := &fakeProvider{gate: make(chan struct{})}
	w, _, ir, _ := newInterimWorker(t, p)
	w.Interim(1, "still talking")
	waitFor(t, func() bool { return p.count() == 1 })
	done := make(chan Status, 1)
	go func() { done <- w.Wait(w.CloseSource()) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown waited for the interim request")
	}
	w.Close()
	if len(ir.all()) != 0 {
		t.Fatalf("results = %+v", ir.all())
	}
}

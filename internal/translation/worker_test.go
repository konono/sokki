package translation

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProvider answers "訳:<target>" and records each request.
type fakeProvider struct {
	mu       sync.Mutex
	requests [][2][]string // context, target
	gate     chan struct{} // if non-nil, each translate waits for one value
	closed   bool
}

func (f *fakeProvider) preload(context.Context) error { return nil }
func (f *fakeProvider) translate(ctx context.Context, c, t []string, partial func(string)) (string, error) {
	f.mu.Lock()
	f.requests = append(f.requests, [2][]string{append([]string(nil), c...), append([]string(nil), t...)})
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "訳:" + strings.Join(t, "/"), nil
}
func (f *fakeProvider) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

type recorder struct {
	mu      sync.Mutex
	updates []Unit
}

func (r *recorder) add(u Unit) {
	r.mu.Lock()
	r.updates = append(r.updates, u)
	r.mu.Unlock()
}

func (r *recorder) states(id int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var s []string
	for _, u := range r.updates {
		if u.ID == id {
			s = append(s, u.State)
		}
	}
	return s
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func finishWorker(t *testing.T, w *Worker) Status {
	t.Helper()
	<-w.ReadyDone() // closing the source while loading is "stopped_before_ready" by design
	s := w.Wait(w.CloseSource())
	w.Close()
	return s
}

func TestLineStrategyTranslatesEachLineOnItsOwn(t *testing.T) {
	p := &fakeProvider{}
	rec := &recorder{}
	w := newWorker(p, StrategyLine, filepath.Join(t.TempDir(), "m.txt"), rec.add, nil)
	lines := []string{"[00:00:01] one", "[00:00:02] two", "[00:00:03] three", "[00:00:04] four"}
	for i, l := range lines {
		w.Accept(i, l)
	}
	s := finishWorker(t, w)
	if s.Units != 4 || s.Pending != 0 || len(s.Failed) != 0 || len(s.Untranslated) != 0 {
		t.Fatalf("status = %s", s)
	}
	if len(p.requests) != 4 {
		t.Fatalf("requests = %d, want 4 (no re-translation)", len(p.requests))
	}
	// Target is only the new line; up to two previous lines are context only.
	want := [][2]string{{"", "one"}, {"one", "two"}, {"one|two", "three"}, {"two|three", "four"}}
	for i, r := range p.requests {
		if got := strings.Join(r[0], "|"); got != want[i][0] {
			t.Errorf("req %d context = %q, want %q", i, got, want[i][0])
		}
		if got := strings.Join(r[1], "|"); got != want[i][1] {
			t.Errorf("req %d target = %q, want %q", i, got, want[i][1])
		}
	}
	for id := 1; id <= 4; id++ {
		w.mu.Lock()
		u := w.units[id-1]
		w.mu.Unlock()
		if u.State != "final" || u.Version != 1 || !u.Closed || u.CloseReason != "line" || len(u.SourceIndices) != 1 || u.SourceIndices[0] != id-1 {
			t.Errorf("unit %d = %+v", id, *u)
		}
		if u.Japanese != "訳:"+speechText(lines[id-1]) {
			t.Errorf("unit %d japanese = %q", id, u.Japanese)
		}
	}
}

func TestLineStrategyNextLineKeepsEarlierTranslation(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{})}
	rec := &recorder{}
	w := newWorker(p, StrategyLine, filepath.Join(t.TempDir(), "m.txt"), rec.add, nil)
	w.Accept(0, "[00:00:01] one")
	p.gate <- struct{}{} // finish line 1
	waitFor(t, func() bool { s := rec.states(1); return len(s) > 0 && s[len(s)-1] == "final" })
	w.Accept(1, "[00:00:02] two")
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.requests) == 2 })
	w.mu.Lock()
	first := *w.units[0]
	w.mu.Unlock()
	if first.Japanese != "訳:one" || first.State != "final" {
		t.Fatalf("line 1 changed after line 2 arrived: %+v", first)
	}
	p.gate <- struct{}{}
	if s := finishWorker(t, w); s.Pending != 0 {
		t.Fatalf("status = %s", s)
	}
	if got := rec.states(1); got[len(got)-1] != "final" {
		t.Fatalf("unit 1 states = %v", got)
	}
}

func TestPairStrategyStillRegroups(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}, 4)}
	w := newWorker(p, StrategyPair, filepath.Join(t.TempDir(), "m.txt"), nil, nil)
	w.Accept(0, "[00:00:01] one")
	w.Accept(1, "[00:00:02] two")
	for i := 0; i < 4; i++ {
		p.gate <- struct{}{}
	}
	s := finishWorker(t, w)
	if s.Units != 1 {
		t.Fatalf("units = %d, want 1 (two lines in one unit)", s.Units)
	}
	w.mu.Lock()
	u := *w.units[0]
	w.mu.Unlock()
	if u.Version != 2 || u.Japanese != "訳:one/two" || u.CloseReason != "second_source" {
		t.Fatalf("unit = %+v", u)
	}
}

func TestUnknownStrategyRejected(t *testing.T) {
	if _, err := NewWithOptions(Options{Provider: "ollama", Model: "m", URL: "http://127.0.0.1:11434", Strategy: "word"}, filepath.Join(t.TempDir(), "m.txt"), nil, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestLaunchProviderStopsServerOnClose(t *testing.T) {
	var stopped int
	var mu sync.Mutex
	srvURL := "http://127.0.0.1:1/v1" // never contacted: preload is replaced below
	p := &launchProvider{model: "m", launch: func(context.Context) (string, func(), error) {
		return srvURL, func() { mu.Lock(); stopped++; mu.Unlock() }, nil
	}}
	// preload fails to reach the server, but the server must still be owned and stopped.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = p.preload(ctx)
	p.close()
	p.close()
	mu.Lock()
	defer mu.Unlock()
	if stopped != 1 {
		t.Fatalf("stop called %d times, want 1", stopped)
	}
}

func TestLaunchProviderClosedBeforeLaunchFinishes(t *testing.T) {
	release := make(chan struct{})
	stopped := make(chan struct{}, 1)
	p := &launchProvider{model: "m", launch: func(context.Context) (string, func(), error) {
		<-release
		return "http://127.0.0.1:1/v1", func() { stopped <- struct{}{} }, nil
	}}
	done := make(chan error, 1)
	go func() { done <- p.preload(context.Background()) }()
	p.close()
	close(release)
	if err := <-done; err == nil {
		t.Fatal("want error when closed before ready")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("server started after close was not stopped")
	}
}

func TestLaunchProviderLaunchError(t *testing.T) {
	p := &launchProvider{model: "m", launch: func(context.Context) (string, func(), error) { return "", nil, errors.New("no omlx") }}
	if err := p.preload(context.Background()); err == nil || err.Error() != "no omlx" {
		t.Fatalf("err = %v", err)
	}
	if _, err := p.translate(context.Background(), nil, []string{"x"}, nil); err == nil {
		t.Fatal("translate before ready: want error")
	}
	p.close()
}

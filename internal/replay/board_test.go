package replay

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konono/sokki/internal/summarizer"
)

// fakeSummarizer records each input and answers with reply(i, in).
type fakeSummarizer struct {
	mu     sync.Mutex
	inputs []summarizer.Input
	reply  func(i int, in summarizer.Input) (summarizer.Output, error)
}

func (f *fakeSummarizer) Name() string { return "fake" }
func (f *fakeSummarizer) Summarize(ctx context.Context, in summarizer.Input) (summarizer.Output, error) {
	f.mu.Lock()
	i := len(f.inputs)
	f.inputs = append(f.inputs, in)
	f.mu.Unlock()
	return f.reply(i, in)
}

// growing returns a board that lists every line it has seen so far.
func growing(i int, in summarizer.Input) (summarizer.Output, error) {
	var b strings.Builder
	b.WriteString(in.Summary)
	for _, l := range in.NewLines {
		fmt.Fprintf(&b, "・%s\n", l.Text)
	}
	return summarizer.Output{Title: fmt.Sprintf("title%d", i+1), Topic: fmt.Sprintf("topic%d", i+1), Summary: b.String()}, nil
}

func fixtureA(t *testing.T) (Transcript, []Version) {
	t.Helper()
	base := filepath.Join(fixtures, "2030-01-02_100000_Fictional release review")
	tr, err := ReadTranscript(base + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	h, err := ReadHistory(base + ".history.md")
	if err != nil {
		t.Fatal(err)
	}
	return tr, h
}

func TestReplayBoardFollowsHistoryRanges(t *testing.T) {
	tr, h := fixtureA(t)
	f := &fakeSummarizer{reply: growing}
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: f, Config: summarizer.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if run.Mode != BoardModeHistory || len(run.Steps) != 2 || run.Unapplied != 0 || run.Partial {
		t.Fatalf("run = %+v", run)
	}
	// Each call gets only the model's own previous board and the next lines.
	if len(f.inputs[0].NewLines) != 3 || f.inputs[0].Summary != "" || f.inputs[0].Final {
		t.Fatalf("first input = %+v", f.inputs[0])
	}
	second := f.inputs[1]
	if len(second.NewLines) != 3 || second.NewLines[0].Index != 3 || second.Summary != run.Steps[0].Summary || second.Title != "title1" || !second.Final {
		t.Fatalf("second input = %+v", second)
	}
	if second.MaxChars != 2000 {
		t.Fatalf("max chars = %d", second.MaxChars)
	}
	if run.Reference.Summary != h[len(h)-1].Summary || run.Reference.Applied != 6 || run.Local.Applied != 6 {
		t.Fatalf("boards = %+v / %+v", run.Local, run.Reference)
	}
	if run.FinalMS < 0 {
		t.Fatalf("final ms = %v", run.FinalMS)
	}
}

// A failed update does not advance; its lines go to the next call.
func TestReplayBoardCarriesLinesAfterFailure(t *testing.T) {
	tr, h := fixtureA(t)
	f := &fakeSummarizer{reply: func(i int, in summarizer.Input) (summarizer.Output, error) {
		if i == 0 {
			return summarizer.Output{}, errors.New("broken json")
		}
		return growing(i, in)
	}}
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: f, Config: summarizer.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if run.Steps[0].Error == "" || run.Steps[0].Applied != 0 || len(f.inputs[1].NewLines) != 6 || run.Unapplied != 0 {
		t.Fatalf("steps = %+v", run.Steps)
	}
	if st := run.Summarize(); st.Failed != 1 || st.Steps != 2 {
		t.Fatalf("stats = %+v", st)
	}
}

// The same shrink guard as recording: a much shorter summary is not applied.
func TestReplayBoardRejectsShrinkLikeRecording(t *testing.T) {
	tr, h := fixtureA(t)
	f := &fakeSummarizer{reply: func(i int, in summarizer.Input) (summarizer.Output, error) {
		if i == 0 {
			return summarizer.Output{Title: "t", Topic: "x", Summary: strings.Repeat("長い要約。", 40)}, nil
		}
		return summarizer.Output{Topic: "y", Summary: "短い"}, nil
	}}
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: f, Config: summarizer.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run.Steps[1].Error, "短く") || run.Local.Applied != 3 || run.Unapplied != 3 || run.Local.Title != "t" {
		t.Fatalf("run = %+v", run)
	}
}

func TestReplayBoardFinalTimeout(t *testing.T) {
	tr, h := fixtureA(t)
	cfg := summarizer.DefaultConfig()
	cfg.FinalTimeout = 20 * time.Millisecond
	f := &fakeSummarizer{reply: func(i int, in summarizer.Input) (summarizer.Output, error) {
		if in.Final {
			time.Sleep(50 * time.Millisecond)
			return summarizer.Output{}, context.DeadlineExceeded
		}
		return growing(i, in)
	}}
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: f, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if run.Steps[1].Error == "" || run.Unapplied != 3 || run.FinalMS < 20 {
		t.Fatalf("run = %+v", run)
	}
}

// Claude's board stopped before the end: compare the same range, flagged as partial.
func TestReplayBoardPartialHistory(t *testing.T) {
	tr, h := fixtureA(t)
	h = h[:1] // only the first version (3 of 6 lines)
	f := &fakeSummarizer{reply: growing}
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: f, Config: summarizer.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if !run.Partial || len(run.Steps) != 1 || run.Steps[0].Final || run.Local.Applied != 3 || run.Unapplied != 0 || run.FinalMS != -1 {
		t.Fatalf("run = %+v", run)
	}
}

// Without applied-line records, the recording rules decide when to update.
func TestBoardScheduleRules(t *testing.T) {
	var lines []Line
	for i := 0; i < 30; i++ {
		lines = append(lines, Line{Index: i, Offset: time.Duration(i*20) * time.Second, Text: fmt.Sprintf("l%d", i)})
	}
	tr := Transcript{Lines: lines, Completed: true}
	cfg := summarizer.DefaultConfig()
	targets, mode, final := BoardSchedule(tr, []Version{{Version: 1}}, cfg)
	if mode != BoardModeRules || !final {
		t.Fatalf("mode = %s final = %v", mode, final)
	}
	// A line every 20 s: 8 lines are there at 140 s (>= 90 s since start), then
	// 8 more at 300 s and 460 s. The last 6 lines (< 8, < 180 s) wait for the final update.
	want := []int{8, 16, 24, 30}
	if fmt.Sprint(targets) != fmt.Sprint(want) {
		t.Fatalf("targets = %v, want %v", targets, want)
	}
	// The first update waits for 3 lines even past the maximum interval.
	slow := Transcript{Lines: []Line{{Offset: 0}, {Offset: 300 * time.Second}, {Offset: 600 * time.Second}}, Completed: true}
	if got, _, _ := BoardSchedule(slow, nil, cfg); fmt.Sprint(got) != "[3]" {
		t.Fatalf("slow targets = %v", got)
	}
}

func TestBlindPairHidesSourceAndIsStable(t *testing.T) {
	tr, h := fixtureA(t)
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: &fakeSummarizer{reply: growing}, Config: summarizer.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	id := "2030-01-02_100000"
	md, aIsLocal := BlindPair(id, run)
	again, aAgain := BlindPair(id, run)
	if md != again || aIsLocal != aAgain {
		t.Fatal("pair is not stable")
	}
	// The title itself is compared, so it is shown; dates, versions and file names are not.
	for _, leak := range []string{id, "2030", "版", "更新", "history"} {
		if strings.Contains(md, leak) {
			t.Fatalf("pair leaks %q:\n%s", leak, md)
		}
	}
	a := md[strings.Index(md, "## A"):strings.Index(md, "## B")]
	local := strings.Contains(a, run.Local.Summary[:10])
	if local != aIsLocal || !strings.Contains(md, strings.TrimSpace(run.Reference.Summary)) {
		t.Fatalf("A is local = %v, key = %v\n%s", local, aIsLocal, md)
	}
	if BlindID(id) == BlindID("2030-01-03_140000") || len(BlindID(id)) != 8 {
		t.Fatal("blind ids")
	}
}

// Two versions at the same applied line (e.g. a manual publish) cannot be
// replayed one call per version, so the rules decide instead.
func TestBoardScheduleSamePositionFallsBackToRules(t *testing.T) {
	tr, h := fixtureA(t)
	dup := append([]Version(nil), h...)
	dup = append(dup, Version{Version: 3, AppliedThrough: h[len(h)-1].AppliedThrough, Summary: "手で直した版"})
	if _, mode, _ := BoardSchedule(tr, dup, summarizer.DefaultConfig()); mode != BoardModeRules {
		t.Fatalf("mode = %s", mode)
	}
	if targets, mode, _ := BoardSchedule(tr, h, summarizer.DefaultConfig()); mode != BoardModeHistory || fmt.Sprint(targets) != "[3 6]" {
		t.Fatalf("targets = %v mode = %s", targets, mode)
	}
}

func TestBoardComparable(t *testing.T) {
	tr, h := fixtureA(t)
	cfg := summarizer.DefaultConfig()
	ok, _ := mustReplay(t, tr, h, cfg, growing).Comparable()
	if !ok {
		t.Fatal("a full replay must be comparable")
	}
	failFinal := func(i int, in summarizer.Input) (summarizer.Output, error) {
		if in.Final {
			return summarizer.Output{}, errors.New("timeout")
		}
		return growing(i, in)
	}
	if ok, why := mustReplay(t, tr, h, cfg, failFinal).Comparable(); ok || !strings.Contains(why, "反映できません") {
		t.Fatalf("failed final: %v %q", ok, why)
	}
	if ok, why := mustReplay(t, tr, nil, cfg, growing).Comparable(); ok || !strings.Contains(why, "対照") {
		t.Fatalf("no history: %v %q", ok, why)
	}
	unfinished := tr
	unfinished.Completed = false
	noRecord := []Version{{Version: 1, Summary: "Claude の版"}}
	if ok, why := mustReplay(t, unfinished, noRecord, cfg, growing).Comparable(); ok || !strings.Contains(why, "未完了") {
		t.Fatalf("rules on an unfinished meeting: %v %q", ok, why)
	}
	if ok, _ := mustReplay(t, tr, noRecord, cfg, growing).Comparable(); !ok {
		t.Fatal("rules on a completed meeting must be comparable")
	}
}

func mustReplay(t *testing.T, tr Transcript, h []Version, cfg summarizer.Config, reply func(int, summarizer.Input) (summarizer.Output, error)) BoardRun {
	t.Helper()
	run, err := ReplayBoard(context.Background(), tr, h, BoardOptions{Provider: &fakeSummarizer{reply: reply}, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

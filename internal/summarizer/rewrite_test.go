package summarizer

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// transcriptSource は会議全体の発言も返す fakeSource。
type transcriptSource struct{ fakeSource }

func (s *transcriptSource) SummaryTranscript() []Line {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Line(nil), s.lines...)
}

// recordingProvider は受け取った Input を記録する。
type recordingProvider struct {
	fakeProvider
	mu2 sync.Mutex
	got []Input
}

func (p *recordingProvider) Summarize(ctx context.Context, in Input) (Output, error) {
	p.mu2.Lock()
	p.got = append(p.got, in)
	p.mu2.Unlock()
	return p.fakeProvider.Summarize(ctx, in)
}

func TestRewriteReadsWholeMeeting(t *testing.T) {
	src := &transcriptSource{}
	src.addLines(10)
	// 会議中の要約が 8 行目まで反映済みの状態。
	src.title, src.topic, src.summary, src.applied, src.version = "速報", "話題", strings.Repeat("長い速報版。", 100), 8, 3
	final := &recordingProvider{fakeProvider: fakeProvider{out: Output{Title: "完成版", Topic: "まとめ", Summary: "短い完成版"}}}
	w := New(src, &fakeProvider{}, testConfig())
	w.SetFinalProvider(final, time.Second)

	if got := w.Rewrite(context.Background()); got != StateDone {
		t.Fatalf("Rewrite = %q (%s)", got, w.Status().RewriteError)
	}
	if len(final.got) != 1 {
		t.Fatalf("最終モデルの呼び出し回数 = %d", len(final.got))
	}
	in := final.got[0]
	if len(in.NewLines) != 10 || !in.Final || !in.Rewrite || in.Summary != "" || in.Topic != "" {
		t.Errorf("会議全体を空のボードから読み直していない: lines=%d final=%v rewrite=%v summary=%q", len(in.NewLines), in.Final, in.Rewrite, in.Summary)
	}
	topic, summary, applied, version, _ := src.snapshotState()
	// 速報版より大幅に短くても反映する (直前の版は履歴に残る)。
	if summary != "短い完成版" || topic != "まとめ" || applied != 10 || version != 4 || src.title != "完成版" {
		t.Errorf("反映結果: topic=%q summary=%q applied=%d version=%d title=%q", topic, summary, applied, version, src.title)
	}
	st := w.Status()
	if st.FinalProvider != "fake" || st.RewriteState != StateDone {
		t.Errorf("status = %+v", st)
	}
}

func TestRewriteFailureKeepsDraft(t *testing.T) {
	for name, tc := range map[string]struct {
		p    *fakeProvider
		want State
	}{
		"error":   {&fakeProvider{err: errors.New("壊れた")}, StateFailed},
		"empty":   {&fakeProvider{out: Output{Topic: "t", Summary: "  "}}, StateFailed},
		"timeout": {&fakeProvider{delay: time.Second, out: Output{Summary: "x"}}, StateTimeout},
	} {
		src := &transcriptSource{}
		src.addLines(3)
		src.summary, src.applied, src.version = "速報版", 3, 1
		w := New(src, &fakeProvider{}, testConfig())
		w.SetFinalProvider(tc.p, 50*time.Millisecond)
		if got := w.Rewrite(context.Background()); got != tc.want {
			t.Errorf("%s: Rewrite = %q, want %q", name, got, tc.want)
		}
		if _, summary, _, version, _ := src.snapshotState(); summary != "速報版" || version != 1 {
			t.Errorf("%s: 失敗時に速報版を変えた: %q v%d", name, summary, version)
		}
		if w.Status().RewriteError == "" {
			t.Errorf("%s: 失敗理由が status に無い", name)
		}
	}
}

func TestRewriteWithoutFinalProvider(t *testing.T) {
	src := &transcriptSource{}
	src.addLines(3)
	w := New(src, &fakeProvider{}, testConfig())
	if got := w.Rewrite(context.Background()); got != "" {
		t.Errorf("最終モデルなしで Rewrite = %q", got)
	}
	if st := w.Status(); st.FinalProvider != "" || st.RewriteState != "" {
		t.Errorf("最終モデルなしで status に値: %+v", st)
	}
}

func TestRewriteNeedsTranscriptSource(t *testing.T) {
	src := &fakeSource{}
	src.addLines(3)
	w := New(src, &fakeProvider{}, testConfig())
	w.SetFinalProvider(&fakeProvider{out: Output{Summary: "x"}}, time.Second)
	if got := w.Rewrite(context.Background()); got != StateFailed {
		t.Errorf("会議全体を読めない Source で Rewrite = %q", got)
	}
}

func TestRewriteNoLines(t *testing.T) {
	src := &transcriptSource{}
	p := &fakeProvider{out: Output{Summary: "x"}}
	w := New(src, &fakeProvider{}, testConfig())
	w.SetFinalProvider(p, time.Second)
	if got := w.Rewrite(context.Background()); got != StateDone || p.callCount() != 0 {
		t.Errorf("発言なしで Rewrite = %q calls=%d", got, p.callCount())
	}
}

// 最終要約だけ長い上限を使い、会議中の更新は従来の上限で打ち切る。
func TestExecProviderFinalTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh を使う")
	}
	p := &ExecProvider{
		Command:      []string{"sh", "-c", `cat >/dev/null; sleep 0.5; echo '{"topic":"t","summary":"s"}'`},
		Timeout:      100 * time.Millisecond,
		FinalTimeout: 5 * time.Second,
	}
	if _, err := p.Summarize(context.Background(), Input{}); err == nil {
		t.Error("会議中の更新が Timeout を超えても成功した")
	}
	if _, err := p.Summarize(context.Background(), Input{Final: true}); err != nil {
		t.Errorf("最終要約が FinalTimeout 内なのに失敗: %v", err)
	}
}

func TestLocalOptionsFinalLimit(t *testing.T) {
	if o := applyLocalOptions(nil); o.finalLimit != localRequestLimit || o.clientTimeout() != localStartupLimit {
		t.Errorf("既定: %+v client=%v", o, o.clientTimeout())
	}
	o := applyLocalOptions([]LocalOption{WithFinalLimit(10 * time.Minute)})
	if o.finalLimit != 10*time.Minute || o.clientTimeout() != 10*time.Minute {
		t.Errorf("延長: %+v client=%v", o, o.clientTimeout())
	}
}

// loadingProvider は準備に時間のかかるローカルモデルの代わり。
type loadingProvider struct {
	fakeProvider
	mu3     sync.Mutex
	state   string
	done    chan struct{}
	stopped bool
}

func (p *loadingProvider) Readiness() (string, error) {
	p.mu3.Lock()
	defer p.mu3.Unlock()
	if p.state != "ready" {
		return p.state, errors.New("準備中")
	}
	return p.state, nil
}
func (p *loadingProvider) ReadyDone() <-chan struct{} { return p.done }
func (p *loadingProvider) CancelPreloadIfLoading()    {}
func (p *loadingProvider) StopBackground() {
	p.mu3.Lock()
	p.stopped = true
	p.mu3.Unlock()
}
func (p *loadingProvider) Close() {}

func TestRewriteWaitsForFinalModel(t *testing.T) {
	src := &transcriptSource{}
	src.addLines(2)
	p := &loadingProvider{fakeProvider: fakeProvider{out: Output{Topic: "t", Summary: "完成版"}}, state: "loading", done: make(chan struct{})}
	w := New(src, &fakeProvider{}, testConfig())
	w.SetFinalProvider(p, time.Second)
	go func() {
		time.Sleep(30 * time.Millisecond)
		p.mu3.Lock()
		p.state = "ready"
		p.mu3.Unlock()
		close(p.done)
	}()
	if got := w.Rewrite(context.Background()); got != StateDone {
		t.Fatalf("準備完了を待たずに失敗: %q (%s)", got, w.Status().RewriteError)
	}
	if !p.stopped {
		t.Error("書き直しの前に保持更新を止めていない")
	}
	// 上限までに準備が終わらなければ timeout。
	p2 := &loadingProvider{state: "loading", done: make(chan struct{})}
	w2 := New(src, &fakeProvider{}, testConfig())
	w2.SetFinalProvider(p2, 30*time.Millisecond)
	if got := w2.Rewrite(context.Background()); got != StateTimeout {
		t.Errorf("準備が終わらないのに %q", got)
	}
}

// 利用者が書き直しを中止したら canceled にし、速報版を残す。
func TestRewriteCanceled(t *testing.T) {
	src := &transcriptSource{}
	src.addLines(3)
	src.summary, src.applied, src.version = "速報版", 3, 1
	w := New(src, &fakeProvider{}, testConfig())
	w.SetFinalProvider(&fakeProvider{delay: 5 * time.Second, out: Output{Summary: "x"}}, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	start := time.Now()
	if got := w.Rewrite(ctx); got != StateCanceled {
		t.Fatalf("Rewrite = %q", got)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("中止してもすぐ戻らない")
	}
	if _, summary, _, version, _ := src.snapshotState(); summary != "速報版" || version != 1 {
		t.Errorf("中止で速報版を変えた: %q v%d", summary, version)
	}
}

// summary.update: topic でも、会議終了時の書き直しは今の話題だけでなく会議全体から作り直すこと。
func TestRewriteIgnoresTopicUpdate(t *testing.T) {
	src := &transcriptSource{}
	src.addLines(10)
	src.title, src.topic, src.summary, src.applied, src.version = "速報", "話題", "■ 話題A\n・A1\n\n■ 話題B\n・B1\n\n■ 話題C\n・C1", 10, 3
	final := &recordingProvider{fakeProvider: fakeProvider{out: Output{Title: "完成版", Topic: "まとめ", Summary: "■ 全体\n・完成版の項目"}}}
	cfg := testConfig()
	cfg.TopicUpdate = true
	w := New(src, &fakeProvider{}, cfg)
	w.SetFinalProvider(final, time.Second)

	if got := w.Rewrite(context.Background()); got != StateDone {
		t.Fatalf("Rewrite = %q (%s)", got, w.Status().RewriteError)
	}
	if len(final.got) != 1 {
		t.Fatalf("最終モデルの呼び出し回数 = %d", len(final.got))
	}
	in := final.got[0]
	if in.TopicUpdate || !in.Rewrite || !in.Final || in.Summary != "" || len(in.NewLines) != 10 {
		t.Fatalf("会議全体からの書き直しになっていない: topic=%v rewrite=%v final=%v summary=%q lines=%d",
			in.TopicUpdate, in.Rewrite, in.Final, in.Summary, len(in.NewLines))
	}
	if p := BuildPrompt(in); !strings.Contains(p, "## 完成版の書き方") || strings.Contains(p, "## 編集中の話題") {
		t.Fatal("書き直しに完成版のプロンプトが使われていない")
	}
	// 確定した話題につながず、応答のボードをそのまま反映する。
	if _, summary, _, _, _ := src.snapshotState(); summary != "■ 全体\n・完成版の項目" {
		t.Fatalf("summary = %q", summary)
	}
}

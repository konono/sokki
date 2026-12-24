package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/summarizer"
	"github.com/konono/sokki/internal/ui"
)

// countingTranscriber は呼ばれるたびに「<prefix>発言N。」を返す。
type countingTranscriber struct {
	mu     sync.Mutex
	prefix string
	calls  int
	err    error
}

func (c *countingTranscriber) Transcribe(ctx context.Context, pcm []int16, sr int) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.err != nil {
		return "", c.err
	}
	return fmt.Sprintf("%s発言%d。", c.prefix, c.calls), nil
}

func (c *countingTranscriber) Close() error { return nil }

func (c *countingTranscriber) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// fakeSource は決まった PCM を返す入力。
type fakeSource struct {
	pcm       []int16
	pos       int
	finishErr error
	onRead    func(pos int)
}

func (s *fakeSource) Read(n int) ([]int16, error) {
	if s.onRead != nil {
		s.onRead(s.pos)
	}
	if s.pos >= len(s.pcm) {
		return nil, io.EOF
	}
	end := s.pos + n
	if end > len(s.pcm) {
		end = len(s.pcm)
	}
	out := s.pcm[s.pos:end]
	s.pos = end
	return out, nil
}
func (s *fakeSource) Duration() time.Duration { return sampleTime(int64(len(s.pcm))) }
func (s *fakeSource) Finish() error           { return s.finishErr }
func (s *fakeSource) Close()                  {}

type testEnv struct {
	t      *testing.T
	in     string
	out    string
	client *countingTranscriber
	cfg    config.Config
	// source は入力ごとの PCM を作る (既定は 2 区間)。
	source func(path string) *fakeSource
	starts int
	// modelPath は指紋に使う認識モデルの場所。
	modelPath string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.FinalStrategy = config.FinalWhole
	cfg.Backend = config.BackendCohere
	e := &testEnv{t: t, in: filepath.Join(root, "in"), out: filepath.Join(root, "out"), client: &countingTranscriber{}, cfg: cfg, modelPath: "/models/test"}
	e.source = func(string) *fakeSource { return &fakeSource{pcm: offlinePCM(2)} }
	if err := os.MkdirAll(e.in, 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

// media は入力ファイルを作る (内容は content、中身はテストでは読まない)。
func (e *testEnv) media(name, content string) string {
	e.t.Helper()
	p := filepath.Join(e.in, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *testEnv) run(ctx context.Context, opts FileOptions) (FileReport, error) {
	return e.runner(opts).run(ctx)
}

func (e *testEnv) runner(opts FileOptions) *fileRunner {
	if opts.OutDir == "" {
		opts.OutDir = e.out
	}
	if opts.Inputs == nil {
		opts.Inputs = []string{e.in}
	}
	con := ui.NewWith(io.Discard, false)
	con.Redirect(&warnCollector{}) // 警告を標準エラーに出さない
	r := &fileRunner{
		cfg: e.cfg, opts: opts, con: con, modelPath: e.modelPath,
		newClient: func(context.Context) (transcriber, string, error) {
			e.starts++
			return e.client, "/models/test", nil
		},
		open: func(ctx context.Context, path string) (pcmSource, error) { return e.source(path), nil },
		startSummary: func(cfg config.Config, lv *live) (*summarizer.Worker, error) {
			return summarizer.New(lv, fakeSummaryProvider{}, summaryConfig(cfg)), nil
		},
	}
	return r
}

func (e *testEnv) read(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.out, name))
	if err != nil {
		e.t.Fatalf("%s を読めません: %v", name, err)
	}
	return string(b)
}

func (e *testEnv) entry(path string) *jobEntry {
	e.t.Helper()
	s, err := loadManifest(e.out)
	if err != nil {
		e.t.Fatal(err)
	}
	return s.get(path)
}

func (e *testEnv) mustNotExist(name string) {
	e.t.Helper()
	if exists(filepath.Join(e.out, name)) {
		e.t.Fatalf("%s があってはいけない", name)
	}
}

func TestTranscribeFilesWritesTxtSrtAndSkipsDone(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.mp4", "A")
	e.media("b.wav", "B")
	e.media("notes.txt", "not media")
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 2 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	txt := e.read("a.txt")
	if !strings.HasPrefix(txt, "# 文字起こし  元ファイル: a.mp4") || !strings.Contains(txt, "[00:00:00] 発言1。") ||
		!strings.Contains(txt, "[00:00:01] 発言2。") || !strings.Contains(txt, "# 終了  (2 行") {
		t.Fatalf("a.txt:\n%s", txt)
	}
	srt := e.read("a.srt")
	if !strings.HasPrefix(srt, "1\n00:00:00,") || !strings.Contains(srt, "\n2\n00:00:01,") {
		t.Fatalf("a.srt:\n%s", srt)
	}
	e.read("b.txt")
	e.mustNotExist("a.partial.txt")
	e.mustNotExist("notes.txt.txt")
	if got := e.entry(filepath.Join(e.in, "a.mp4")); got == nil || got.Status != jobDone || got.Name != "a" {
		t.Fatalf("記録: %+v", got)
	}

	calls := e.client.count()
	rep, err = e.run(context.Background(), FileOptions{})
	if err != nil || rep.Skipped != 2 || rep.Done != 0 {
		t.Fatalf("2 回目 rep=%+v err=%v", rep, err)
	}
	if e.client.count() != calls {
		t.Fatal("処理済みなのに認識した")
	}

	rep, err = e.run(context.Background(), FileOptions{Force: true})
	if err != nil || rep.Done != 2 {
		t.Fatalf("--force rep=%+v err=%v", rep, err)
	}
}

// 処理済みでも、成果物を消したら作り直す。
func TestMissingOutputIsRedone(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(e.out, "a.srt"))
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.read("a.srt")
}

// 結果に効く設定を変えたら作り直し、要約を求めたら要約の無い完了版は作り直す。
func TestSettingChangeRedoes(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	e.cfg.Language = "en"
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Done != 1 {
		t.Fatalf("言語を変えたのに作り直さない: %+v", rep)
	}
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Done != 1 {
		t.Fatalf("要約を求めたのに作り直さない: %+v", rep)
	}
	if md := e.read("a.md"); !strings.Contains(md, "発言") || !strings.HasPrefix(md, "# a 会議ボード") {
		t.Fatalf("要約:\n%s", e.read("a.md"))
	}
	// 要約付きの完了版は、要約を求めない実行でも飛ばす。
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Skipped != 1 {
		t.Fatalf("要約付きの完了版を飛ばさない: %+v", rep)
	}
	e.media("a.wav", "A changed")
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Done != 1 {
		t.Fatalf("内容が変わったのに作り直さない: %+v", rep)
	}
}

// 要約プロンプトの文面を変えた版では、完了済みの要約を作り直す。同じ文面なら飛ばす。
func TestSummaryPromptChangeRedoes(t *testing.T) {
	orig := summaryPromptRevision
	t.Cleanup(func() { summaryPromptRevision = orig })
	summaryPromptRevision = func() string { return "old" }

	e := newTestEnv(t)
	e.media("a.wav", "A")
	if rep, err := e.run(context.Background(), FileOptions{Summary: true}); err != nil || rep.Done != 1 {
		t.Fatalf("旧プロンプトでの初回 rep=%+v err=%v", rep, err)
	}
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Skipped != 1 {
		t.Fatalf("同じプロンプトなのに作り直した: %+v", rep)
	}

	summaryPromptRevision = orig
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Done != 1 {
		t.Fatalf("プロンプトが変わったのに作り直さない: %+v", rep)
	}
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Skipped != 1 {
		t.Fatalf("今のプロンプトで完了済みなのに作り直した: %+v", rep)
	}
	// 要約を求めない実行では、要約付きの完了版をそのまま飛ばす。
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Skipped != 1 {
		t.Fatalf("要約を求めない実行で作り直した: %+v", rep)
	}
}

// 認識に失敗したファイルは完了にせず、次の実行で飛ばさない。
func TestFailedRecognitionIsNotSkipped(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	e.client.err = errors.New("backend down")
	rep, err := e.run(context.Background(), FileOptions{})
	if err == nil || rep.Failed != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.mustNotExist("a.txt")
	e.mustNotExist("a.partial.txt") // 1 行も書けていないので残さない
	if got := e.entry(src); got == nil || got.Status != jobFailed {
		t.Fatalf("記録: %+v", got)
	}

	e.client.err = nil
	rep, err = e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("再実行 rep=%+v err=%v", rep, err)
	}
	e.read("a.txt")
	e.mustNotExist("a.partial.txt")
}

// ffmpeg が途中で失敗したら完了にしない。
func TestDecoderFailureFails(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	e.source = func(string) *fakeSource {
		return &fakeSource{pcm: offlinePCM(1), finishErr: errors.New("ffmpeg で読み込めませんでした: exit status 1")}
	}
	rep, err := e.run(context.Background(), FileOptions{})
	if err == nil || rep.Failed != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.mustNotExist("a.txt")
	if !strings.Contains(e.read("a.partial.txt"), "# 失敗") {
		t.Fatal("失敗の印が無い")
	}
}

// 同じ内容で名前が違うファイルは別々に作る。名前が重なれば -2 を付け、
// 次回も同じ名前を使う。既存の (sokki が作っていない) ファイルは上書きしない。
func TestNamingAndSameContent(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.mp4", "same")
	e.media("a.wav", "same")
	e.media("c.wav", "same")
	if err := os.MkdirAll(e.out, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.out, "c.txt"), []byte("user's own file"), 0o644)
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 3 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if !strings.Contains(e.read("a.txt"), "元ファイル: a.mp4") || !strings.Contains(e.read("a-2.txt"), "元ファイル: a.wav") {
		t.Fatal("名前の割り当てが違う")
	}
	if e.read("c.txt") != "user's own file" || !strings.Contains(e.read("c-2.txt"), "元ファイル: c.wav") {
		t.Fatal("既存のファイルを上書きした")
	}
	rep, _ = e.run(context.Background(), FileOptions{Force: true})
	if rep.Done != 3 {
		t.Fatalf("rep=%+v", rep)
	}
	if !strings.Contains(e.read("a-2.txt"), "元ファイル: a.wav") {
		t.Fatal("2 回目で名前が変わった")
	}
	e.mustNotExist("a-3.txt")
}

// Ctrl-C で止めたら、そこまでを .partial に残し、以前の完了版には触れない。
func TestInterruptKeepsPartialAndPreviousDone(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	before := e.read("a.txt")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.client.prefix = "新"
	e.source = func(string) *fakeSource {
		s := &fakeSource{pcm: offlinePCM(3)}
		third := len(offlinePCM(2)) // 2 区間を読んだら止める
		s.onRead = func(pos int) {
			if pos >= third {
				cancel()
			}
		}
		return s
	}
	rep, err := e.run(ctx, FileOptions{Force: true})
	if err != nil || rep.Interrupted != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if e.read("a.txt") != before {
		t.Fatal("中断で完了版が変わった")
	}
	partial := e.read("a.partial.txt")
	if !strings.Contains(partial, "新発言") || !strings.Contains(partial, "# 中断") {
		t.Fatalf("partial:\n%s", partial)
	}
	if got := e.entry(src); got.Status != jobDone || !strings.Contains(got.Error, "partial") {
		t.Fatalf("記録: %+v", got)
	}
}

// 初回の中断は partial として記録し、次の実行で処理し直す。
func TestInterruptedFirstRunIsRedone(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep, err := e.run(ctx, FileOptions{})
	if err != nil || rep.Done != 0 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if got := e.entry(src); got != nil && got.Status == jobDone {
		t.Fatalf("記録: %+v", got)
	}
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Done != 1 {
		t.Fatalf("rep=%+v", rep)
	}
}

// 以前の完了版 (要約なし) を、要約ありで作り直すときの公開失敗。
// 旧版がある成果物 (txt/srt) と今回初めての成果物 (md) が同じジョブにある。
func setupRepublish(t *testing.T) (*testEnv, string, string, string) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	e.client.prefix = "新"
	return e, src, e.read("a.txt"), e.read("a.srt")
}

func checkRolledBack(t *testing.T, e *testEnv, src, oldTxt, oldSrt string) {
	t.Helper()
	if e.read("a.txt") != oldTxt || e.read("a.srt") != oldSrt {
		t.Fatal("旧版に戻っていない")
	}
	e.mustNotExist("a.md")
	e.mustNotExist("a.history.md")
	e.mustNotExist(".a.board.json")
	got := e.entry(src)
	if got == nil || got.Status != jobDone || got.Summary || len(got.Publish) != 0 || got.Name != "a" {
		t.Fatalf("記録が旧版に戻っていない: %+v", got)
	}
	entries, _ := os.ReadDir(e.out)
	for _, de := range entries {
		if strings.Contains(de.Name(), ".sokki-old-") {
			t.Fatalf("退避ファイルが残っている: %s", de.Name())
		}
	}
	// 再実行では要約が無いので飛ばさず、作り直して整合する。
	restore()
	rep, err := e.run(context.Background(), FileOptions{Summary: true})
	if err != nil || rep.Done != 1 {
		t.Fatalf("再実行 rep=%+v err=%v", rep, err)
	}
	if !strings.Contains(e.read("a.txt"), "新発言") || !exists(filepath.Join(e.out, "a.md")) {
		t.Fatal("再実行の成果物が揃っていない")
	}
	if got := e.entry(src); got.Status != jobDone || !got.Summary {
		t.Fatalf("記録: %+v", got)
	}
}

var restoreHooks []func()

func restore() {
	for _, f := range restoreHooks {
		f()
	}
	restoreHooks = nil
}

func hookRename(t *testing.T, fn func(oldpath, newpath string) error) {
	orig := renameFile
	renameFile = fn
	restoreHooks = append(restoreHooks, func() { renameFile = orig })
	t.Cleanup(restore)
}

func hookManifest(t *testing.T, fn func(path string, data []byte) error) {
	orig := writeFileAtomic
	writeFileAtomic = fn
	restoreHooks = append(restoreHooks, func() { writeFileAtomic = orig })
	t.Cleanup(restore)
}

// 2 個目の成果物の公開に失敗したら、その場で旧版へ戻す。
func TestPublishFailureOnSecondOutputRollsBack(t *testing.T) {
	e, src, oldTxt, oldSrt := setupRepublish(t)
	placed := 0
	hookRename(t, func(oldpath, newpath string) error {
		if strings.Contains(oldpath, ".partial.") {
			placed++
			if placed == 2 {
				return errors.New("injected rename failure")
			}
		}
		return os.Rename(oldpath, newpath)
	})
	rep, err := e.run(context.Background(), FileOptions{Summary: true})
	if err == nil || rep.Failed != 1 || !strings.Contains(err.Error(), "失敗") {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	checkRolledBack(t, e, src, oldTxt, oldSrt)
}

// 記録を done にする書き込みに失敗したら、成果物を旧版へ戻す。
func TestManifestDoneWriteFailureRollsBack(t *testing.T) {
	e, src, oldTxt, oldSrt := setupRepublish(t)
	hookManifest(t, func(path string, data []byte) error {
		if strings.Contains(string(data), `"status": "done"`) && strings.Contains(string(data), `"summary": true`) {
			return errors.New("injected manifest failure")
		}
		return writeFileAtomicOS(path, data)
	})
	rep, err := e.run(context.Background(), FileOptions{Summary: true})
	if err == nil || rep.Failed != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	checkRolledBack(t, e, src, oldTxt, oldSrt)
}

// 公開の途中でプロセスが止まった (成果物を 1 つ公開した後) 状態から、
// 次回の実行の最初に旧版へ戻し、そのうえで処理し直す。
func TestRecoverAfterCrashDuringPublish(t *testing.T) {
	e, src, oldTxt, oldSrt := setupRepublish(t)
	errCrash := errors.New("crash")
	// 公開は名前順: 要約の成果物 (新規、退避なし) を公開 → a.srt を退避 →
	// a.srt の公開で止まる。巻き戻しが走らないよう panic で抜ける (強制終了の代わり)。
	hookRename(t, crashAtSRT(errCrash))
	func() {
		defer func() {
			if r := recover(); r != errCrash {
				t.Fatalf("想定外: %v", r)
			}
		}()
		_, _ = e.run(context.Background(), FileOptions{Summary: true})
	}()
	restore()

	// 止まった直後: md は新しいものが公開済み、srt は退避済みで最終名が無い。
	if !exists(filepath.Join(e.out, "a.md")) || exists(filepath.Join(e.out, "a.srt")) {
		t.Fatal("想定した途中状態になっていない")
	}
	if got := e.entry(src); got.Status != jobPublishing {
		t.Fatalf("記録: %+v", got)
	}
	store, err := loadManifest(e.out)
	if err != nil {
		t.Fatal(err)
	}
	if err := recoverPublishing(store, src); err != nil {
		t.Fatal(err)
	}
	checkRolledBack(t, e, src, oldTxt, oldSrt)
}

// crashAtSRT は a.partial.srt を公開する瞬間に止まる rename を返す。
func crashAtSRT(crash error) func(oldpath, newpath string) error {
	return func(oldpath, newpath string) error {
		if filepath.Base(oldpath) == "a.partial.srt" {
			panic(crash)
		}
		return os.Rename(oldpath, newpath)
	}
}

// 公開中の記録が残っていれば、run の最初に戻す (処理するかの判定より前)。
func TestRunRecoversPublishingFirst(t *testing.T) {
	e, src, _, oldSrt := setupRepublish(t)
	hookRename(t, crashAtSRT(errors.New("crash")))
	func() {
		defer func() { _ = recover() }()
		_, _ = e.run(context.Background(), FileOptions{Summary: true})
	}()
	restore()
	// 要約を求めない実行: 戻した旧版 (done) と一致するので飛ばす。
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Skipped != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if e.read("a.srt") != oldSrt {
		t.Fatal("srt が戻っていない")
	}
	e.mustNotExist("a.md")
	if got := e.entry(src); got.Status != jobDone {
		t.Fatalf("記録: %+v", got)
	}
}

func TestCollectInputs(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"b.MP4", "a/x.wav", "a/y.txt", ".hidden/z.wav", "a/.dot.wav", "c.flac"} {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte("x"), 0o644)
	}
	direct := filepath.Join(root, "a", "y.txt")
	got, err := collectInputs([]string{root, direct, filepath.Join(root, "c.flac")})
	if err != nil {
		t.Fatal(err)
	}
	var rel []string
	for _, g := range got {
		r, _ := filepath.Rel(root, g)
		rel = append(rel, filepath.ToSlash(r))
	}
	want := "a/x.wav b.MP4 c.flac a/y.txt"
	if strings.Join(rel, " ") != want {
		t.Fatalf("got %q, want %q", rel, want)
	}
	if _, err := collectInputs([]string{filepath.Join(root, "missing.mp4")}); err == nil {
		t.Fatal("存在しない入力でエラーにならない")
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"  Duration: 01:02:03.50, start: 0.000000, bitrate: 128 kb/s": time.Hour + 2*time.Minute + 3500*time.Millisecond,
		"  Duration: N/A, start: 0":                                   0,
		"no info":                                                     0,
	}
	for in, want := range cases {
		if got := parseDuration(in); got != want {
			t.Errorf("%q → %v, want %v", in, got, want)
		}
	}
}

func TestProgressLine(t *testing.T) {
	got := progressLine("[1/2] a.mp4", 15*time.Minute, time.Hour, 3*time.Minute)
	if got != "[1/2] a.mp4  25%  00:15:00 / 01:00:00  残り約 9 分" {
		t.Fatalf("got %q", got)
	}
	if got := progressLine("x", 90*time.Second, 0, time.Minute); got != "x  00:01:30 まで処理" {
		t.Fatalf("長さ不明: %q", got)
	}
}

func TestFinalName(t *testing.T) {
	cases := map[string]string{
		"a.partial.txt":               "a.txt",
		"a.partial.ja.txt":            "a.ja.txt",
		".a.partial.board.json":       ".a.board.json",
		"a.partial.history.md":        "a.history.md",
		"a.partial.translation.jsonl": "a.translation.jsonl",
	}
	for in, want := range cases {
		if got := finalName(in, "a.partial", "a"); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

func TestDecodeErrorMessages(t *testing.T) {
	err := errors.New("exit status 234")
	if got := decodeError(err, "Failed to set value '0:a:0' for option 'map': Invalid argument").Error(); got != "音声が入っていないファイルです" {
		t.Errorf("音声なし: %q", got)
	}
	if got := decodeError(err, "Error opening input: Invalid data found when processing input").Error(); !strings.Contains(got, "読めないファイル") {
		t.Errorf("壊れたファイル: %q", got)
	}
	if got := decodeError(err, "line1\nline2\nsomething else\nlast").Error(); !strings.Contains(got, "exit status 234") || !strings.HasSuffix(got, "last") {
		t.Errorf("その他: %q", got)
	}
}

// fakeSource の Finish に処理を差し込む (ファイルを読み終えた直後)。
type finishHookSource struct {
	*fakeSource
	onFinish func()
}

func (s *finishHookSource) Finish() error {
	s.onFinish()
	return s.fakeSource.Finish()
}

// 出力先に利用者が置いた a.md / a.ja.txt があっても上書きしない (新しい名前を使う)。
func TestUnownedOutputsAreNotOverwritten(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	os.MkdirAll(e.out, 0o755)
	os.WriteFile(filepath.Join(e.out, "a.md"), []byte("my notes"), 0o644)
	os.WriteFile(filepath.Join(e.out, "a.ja.txt"), []byte("my translation"), 0o644)
	rep, err := e.run(context.Background(), FileOptions{Summary: true})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if e.read("a.md") != "my notes" || e.read("a.ja.txt") != "my translation" {
		t.Fatal("利用者のファイルを上書きした")
	}
	if !strings.HasPrefix(e.read("a-2.md"), "# a-2 会議ボード") {
		t.Fatal("別の名前で作っていない")
	}
	e.mustNotExist("a.txt")
}

// 処理済みのジョブの名前に、後から記録に無い同名ファイルが置かれた場合も上書きしない。
func TestUnownedFileAppearingLaterIsNotOverwritten(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.out, "a.md"), []byte("my notes"), 0o644)
	rep, err := e.run(context.Background(), FileOptions{Summary: true})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if e.read("a.md") != "my notes" {
		t.Fatal("利用者のファイルを上書きした")
	}
	got := e.entry(src)
	if got.Name != "a-2" || !containsStr(got.Outputs, "a-2.md") {
		t.Fatalf("記録: %+v", got)
	}
	// 前回の名前の成果物 (このジョブのもの) は新しい名前に置き換わる。
	e.mustNotExist("a.txt")
	e.read("a-2.txt")
}

// 公開の時点で記録に無い同名ファイルがあれば、何にも触れずに中止する。
func TestPublishRefusesUnownedFile(t *testing.T) {
	dir := t.TempDir()
	store, _ := loadManifest(dir)
	os.WriteFile(filepath.Join(dir, "a.partial.txt"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("user"), 0o644)
	err := publishOutputs(store, "/src/a.wav", &jobEntry{Name: "a"}, map[string]string{filepath.Join(dir, "a.partial.txt"): "a.txt"})
	if err == nil || !strings.Contains(err.Error(), "上書きせず") {
		t.Fatalf("err=%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "user" {
		t.Fatal("上書きした")
	}
	if store.get("/src/a.wav") != nil || exists(filepath.Join(dir, manifestName)) {
		t.Fatal("記録を書いた")
	}
}

// 大きさも更新時刻も同じまま内容だけ変わったファイルも作り直す。
func TestSameSizeAndMtimeButNewContentIsRedone(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "AAAA")
	info, _ := os.Stat(src)
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(src, []byte("BBBB"), 0o644)
	os.Chtimes(src, info.ModTime(), info.ModTime())
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

// 結果に効く解決後の設定 (whisper の接続先・実行環境・モデルの入れ替え) は指紋に入る。
func TestRecognitionFingerprintCoversRuntime(t *testing.T) {
	base := config.Default()
	base.Backend = config.BackendWhisper
	base.ServerURL = "http://127.0.0.1:8080"
	fp := recognitionFingerprint(base, "/m")
	other := base
	other.ServerURL = "http://127.0.0.1:9090"
	if recognitionFingerprint(other, "/m") == fp {
		t.Error("server-url の変更が指紋に入らない")
	}
	model := filepath.Join(t.TempDir(), "model.bin")
	os.WriteFile(model, []byte("v1"), 0o644)
	before := recognitionFingerprint(base, model)
	os.WriteFile(model, []byte("v2-longer"), 0o644)
	if recognitionFingerprint(base, model) == before {
		t.Error("同じ場所でのモデルの入れ替えが指紋に入らない")
	}
	py := filepath.Join(t.TempDir(), "python")
	os.WriteFile(py, []byte("x"), 0o755)
	c1 := config.Default()
	c1.Backend, c1.CoherePython = config.BackendCohere, py
	c2 := c1
	c2.CoherePython = py + "-other"
	if recognitionFingerprint(c1, "/m") == recognitionFingerprint(c2, "/m") {
		t.Error("Python 環境の変更が指紋に入らない")
	}
	c3 := base
	c3.Terms = append(slices.Clone(base.Terms), glossary.Term{Term: "sokki", Readings: []string{"ソッキ"}})
	if recognitionFingerprint(c3, "/m") == fp {
		t.Error("用語集の変更が指紋に入らない")
	}
}

// 翻訳のプロンプト形式を変えたら作り直す。既定の chat は追加前の指紋のまま。
func TestRecognitionFingerprintCoversPromptFormat(t *testing.T) {
	base := config.Default()
	base.Language, base.TranslateMode = "en", "en-ja"
	base.TranslateProvider, base.TranslateBaseURL = config.ProviderOMLX, "http://127.0.0.1:8000/v1"
	base.TranslateModel, base.TranslateModelSet = "m", true
	fp := recognitionFingerprint(base, "/m")
	chat := base
	chat.TranslatePromptFormat = config.TranslatePromptChat
	if recognitionFingerprint(chat, "/m") != fp {
		t.Error("明示した chat で既存の指紋が変わる")
	}
	plamo := base
	plamo.TranslatePromptFormat = config.TranslatePromptPLaMo
	if recognitionFingerprint(plamo, "/m") == fp {
		t.Error("プロンプト形式の変更が指紋に入らない")
	}
}

// 自分で取得したモデル (translation.model_dir) を変えたら作り直す。同じ名前の別の場所も別物。
func TestRecognitionFingerprintCoversModelDir(t *testing.T) {
	mk := func(name string) string {
		d := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "config.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		return d
	}
	base := config.Default()
	base.Language, base.TranslateMode, base.TranslateProvider = "en", "en-ja", config.ProviderOMLX
	managed := recognitionFingerprint(base, "/m")
	a := base
	a.TranslateModelDir = mk("plamo")
	fa := recognitionFingerprint(a, "/m")
	if fa == managed {
		t.Error("model_dir が指紋に入らない")
	}
	b := base
	b.TranslateModelDir = mk("plamo")
	if recognitionFingerprint(b, "/m") == fa {
		t.Error("同じ名前の別のモデルで指紋が変わらない")
	}
}

// 読み込み中の Ctrl-C で ffmpeg が止められ EOF と失敗が返っても、中断として扱う。
func TestCancelDuringReadIsInterrupt(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.source = func(string) *fakeSource {
		s := &fakeSource{pcm: offlinePCM(3), finishErr: errors.New("ffmpeg で読み込めませんでした: signal: killed")}
		cut := len(offlinePCM(1))
		s.onRead = func(pos int) {
			if pos >= cut {
				cancel()
				s.pos = len(s.pcm) // ffmpeg が止められて以降は EOF
			}
		}
		return s
	}
	rep, err := e.run(ctx, FileOptions{})
	if err != nil || rep.Interrupted != 1 || rep.Failed != 0 || !rep.Stopped {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if got := e.entry(src); got.Status != jobPartial {
		t.Fatalf("記録: %+v", got)
	}
	if !strings.Contains(e.read("a.partial.txt"), "# 中断") {
		t.Fatal("中断の印が無い")
	}
}

// ファイルの間で Ctrl-C されたら、残りを処理せず「途中でやめた」と報告する。
func TestCancelBetweenFilesIsReported(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	b := e.media("b.wav", "B")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := e.runner(FileOptions{OutDir: e.out, Inputs: []string{e.in}})
	r.open = func(ctx context.Context, path string) (pcmSource, error) {
		return &finishHookSource{fakeSource: &fakeSource{pcm: offlinePCM(1)}, onFinish: cancel}, nil
	}
	rep, err := r.run(ctx)
	if err != nil || rep.Done != 1 || rep.Interrupted != 0 || !rep.Stopped {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.read("a.txt")
	e.mustNotExist("b.txt")
	if e.entry(b) != nil {
		t.Fatal("未処理のファイルを記録した")
	}
}

// 処理済みのジョブの名前で、利用者が置いた a.partial.txt があっても消さない
// (作り直しの最初に作業用ファイルを消すため、記録に無ければ別の名前を使う)。
func TestUnownedPartialIsNotDeleted(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.out, "a.partial.txt"), []byte("my draft"), 0o644)
	rep, err := e.run(context.Background(), FileOptions{Force: true})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if e.read("a.partial.txt") != "my draft" {
		t.Fatal("利用者の a.partial.txt を消した")
	}
	if got := e.entry(src); got.Name != "a-2" {
		t.Fatalf("記録: %+v", got)
	}
	e.read("a-2.txt")
}

// 自分が残した作業用ファイルは記録してあるので、次回も同じ名前で処理し直す。
func TestOwnPartialKeepsName(t *testing.T) {
	e := newTestEnv(t)
	src := e.media("a.wav", "A")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.source = func(string) *fakeSource {
		s := &fakeSource{pcm: offlinePCM(3)}
		cut := len(offlinePCM(2))
		s.onRead = func(pos int) {
			if pos >= cut {
				cancel()
			}
		}
		return s
	}
	if rep, _ := e.run(ctx, FileOptions{}); rep.Interrupted != 1 {
		t.Fatalf("rep=%+v", rep)
	}
	got := e.entry(src)
	if got.Status != jobPartial || !containsStr(got.Partials, "a.partial.txt") || !containsStr(got.Partials, "a.partial.srt") {
		t.Fatalf("作業用ファイルを記録していない: %+v", got)
	}
	e.source = func(string) *fakeSource { return &fakeSource{pcm: offlinePCM(2)} }
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.read("a.txt")
	e.mustNotExist("a-2.txt")
	e.mustNotExist("a.partial.txt")
	if got := e.entry(src); len(got.Partials) != 0 {
		t.Fatalf("完了後も作業用ファイルが記録に残る: %+v", got)
	}
}

// モデルがディレクトリ (Cohere・Qwen) のとき、中の重みを同じ名前で書き換えたら作り直す。
func TestModelDirectoryUpdateIsRedone(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	model := t.TempDir()
	weights := filepath.Join(model, "sub", "model.safetensors")
	os.MkdirAll(filepath.Dir(weights), 0o755)
	os.WriteFile(weights, []byte("weights-v1"), 0o644)
	os.WriteFile(filepath.Join(model, "config.json"), []byte("{}"), 0o644)
	e.modelPath = model
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Skipped != 1 {
		t.Fatalf("変更なしで飛ばさない: %+v", rep)
	}
	dirInfo, _ := os.Stat(model)
	subInfo, _ := os.Stat(filepath.Dir(weights))
	os.WriteFile(weights, []byte("weights-v2-different"), 0o644)
	// ディレクトリ自身の更新時刻は変わっていない状態にする。
	os.Chtimes(filepath.Dir(weights), subInfo.ModTime(), subInfo.ModTime())
	os.Chtimes(model, dirInfo.ModTime(), dirInfo.ModTime())
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("中の重みを書き換えたのに作り直さない: rep=%+v err=%v", rep, err)
	}
}

// 決まった種類以外の a.partial.* (利用者の a.partial.notes 等) も消さない。
// 新規のジョブでも、処理済みのジョブの作り直しでも別の名前を使う。
func TestUnownedPartialPrefixFileIsKept(t *testing.T) {
	e := newTestEnv(t)
	os.MkdirAll(e.out, 0o755)
	notes := filepath.Join(e.out, "a.partial.notes")
	os.WriteFile(notes, []byte("my notes"), 0o644)
	src := e.media("a.wav", "A")
	rep, err := e.run(context.Background(), FileOptions{})
	if err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	if got := e.entry(src); got.Name != "a-2" {
		t.Fatalf("新規: 記録 %+v", got)
	}

	b := e.media("b.wav", "B")
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.out, ".b.partial.cache"), []byte("mine"), 0o644)
	if rep, err := e.run(context.Background(), FileOptions{Force: true}); err != nil || rep.Done != 2 {
		t.Fatalf("--force rep=%+v err=%v", rep, err)
	}
	if got := e.entry(b); got.Name != "b-2" {
		t.Fatalf("作り直し: 記録 %+v", got)
	}
	if e.read("a.partial.notes") != "my notes" || e.read(".b.partial.cache") != "mine" {
		t.Fatal("利用者のファイルを消した")
	}
}

// モデルをディレクトリへのシンボリックリンクで指定しても、リンク先の中の更新で作り直す
// (中のリンクされたディレクトリもたどる)。
func TestSymlinkedModelDirectoryUpdateIsRedone(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	root := t.TempDir()
	real := filepath.Join(root, "real")
	blobs := filepath.Join(root, "blobs")
	os.MkdirAll(real, 0o755)
	os.MkdirAll(blobs, 0o755)
	weights := filepath.Join(real, "model.safetensors")
	blob := filepath.Join(blobs, "tokenizer.bin")
	os.WriteFile(weights, []byte("v1"), 0o644)
	os.WriteFile(blob, []byte("t1"), 0o644)
	if err := os.Symlink(blobs, filepath.Join(real, "extra")); err != nil {
		t.Skipf("シンボリックリンクを作れません: %v", err)
	}
	link := filepath.Join(root, "model-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("シンボリックリンクを作れません: %v", err)
	}
	e.modelPath = link
	if _, err := e.run(context.Background(), FileOptions{}); err != nil {
		t.Fatal(err)
	}
	if rep, _ := e.run(context.Background(), FileOptions{}); rep.Skipped != 1 {
		t.Fatalf("変更なしで飛ばさない: %+v", rep)
	}
	keep := func(dir string) func() {
		info, _ := os.Stat(dir)
		return func() { os.Chtimes(dir, info.ModTime(), info.ModTime()) }
	}
	restoreReal, restoreBlobs := keep(real), keep(blobs)
	os.WriteFile(weights, []byte("v2-longer"), 0o644)
	restoreReal()
	if rep, err := e.run(context.Background(), FileOptions{}); err != nil || rep.Done != 1 {
		t.Fatalf("リンク先の重みの更新で作り直さない: rep=%+v err=%v", rep, err)
	}
	os.WriteFile(blob, []byte("t2-longer"), 0o644)
	restoreBlobs()
	if rep, err := e.run(context.Background(), FileOptions{}); err != nil || rep.Done != 1 {
		t.Fatalf("中のリンク先の更新で作り直さない: rep=%+v err=%v", rep, err)
	}
}

// 今の話題だけ更新する方式は要約の結果が変わるので、完了済みの要約を作り直す。
// 既定の whole では指紋を変えない (既存の完了版を作り直さない)。
func TestSummaryUpdateModeChangesFingerprint(t *testing.T) {
	cfg := config.Default()
	whole := summaryFingerprint(cfg)
	cfg.SummaryUpdate = config.SummaryUpdateWhole
	if summaryFingerprint(cfg) != whole {
		t.Fatal("whole を明示しただけで指紋が変わった")
	}
	cfg.SummaryUpdate = config.SummaryUpdateTopic
	if summaryFingerprint(cfg) == whole {
		t.Fatal("topic でも指紋が同じ")
	}
	if !summaryConfig(cfg).TopicUpdate || summaryConfig(config.Default()).TopicUpdate {
		t.Fatal("summary.update が要約の設定に渡っていない")
	}
}

// summary.final (最終モデル) を足したり変えたりしたら、要約付きの完了版も作り直す。
// 最終モデルを使わない設定の指紋は従来と同じ (既存の完了版を作り直さない)。
func TestSummaryFinalChangeRedoes(t *testing.T) {
	e := newTestEnv(t)
	e.media("a.wav", "A")
	if rep, err := e.run(context.Background(), FileOptions{Summary: true}); err != nil || rep.Done != 1 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	e.cfg.SummaryFinalProvider, e.cfg.SummaryFinalModel = config.ProviderOMLX, "glimmer"
	e.cfg.SummaryFinalURL = "http://127.0.0.1:8000/v1"
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Done != 1 {
		t.Fatalf("最終モデルを足したのに作り直さない: %+v", rep)
	}
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Skipped != 1 {
		t.Fatalf("同じ設定なのに飛ばさない: %+v", rep)
	}
	e.cfg.SummaryFinalModel = "other"
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Done != 1 {
		t.Fatalf("最終モデルを変えたのに作り直さない: %+v", rep)
	}
	e.cfg.SummaryFinalTimeout = 3 * time.Minute
	if rep, _ := e.run(context.Background(), FileOptions{Summary: true}); rep.Done != 1 {
		t.Fatalf("最終モデルの上限を変えたのに作り直さない: %+v", rep)
	}
}

func TestSummaryFingerprintUnchangedWithoutFinal(t *testing.T) {
	cfg := config.Default()
	cfg.SummaryProvider, cfg.SummaryModel, cfg.SummaryBaseURL = config.ProviderOMLX, "qwen", "http://127.0.0.1:8000/v1"
	legacy := hashJSON(struct {
		Provider, Model, URL string
		Command              []string
		MaxChars             int
		Prompt               string
	}{Provider: cfg.SummaryProvider, Model: cfg.SummaryModel, URL: cfg.SummaryBaseURL, MaxChars: cfg.SummaryMaxChars,
		Prompt: summaryPromptRevision()})
	if got := summaryFingerprint(cfg); got != legacy {
		t.Error("最終モデルを使わない設定の指紋が変わった (既存の完了版を作り直してしまう)")
	}
	// timeout だけ (最終モデルなし) も従来の指紋のまま。
	cfg.SummaryFinalTimeout = 5 * time.Minute
	if got := summaryFingerprint(cfg); got != legacy {
		t.Error("timeout だけで指紋が変わった")
	}
}

// 書き直しの文面を変えた版では、最終モデルを使う設定の完了版だけを作り直す。
func TestRewritePromptChangeOnlyAffectsFinal(t *testing.T) {
	orig := summaryRewriteRevision
	t.Cleanup(func() { summaryRewriteRevision = orig })

	plain := config.Default()
	withFinal := config.Default()
	withFinal.SummaryFinalProvider, withFinal.SummaryFinalModel = config.ProviderOMLX, "glimmer"
	withFinal.SummaryFinalURL = "http://127.0.0.1:8000/v1"
	if !withFinal.HasSummaryFinal() {
		t.Fatal("最終モデルの設定になっていない")
	}
	p0, f0 := summaryFingerprint(plain), summaryFingerprint(withFinal)
	summaryRewriteRevision = func() string { return "changed" }
	if summaryFingerprint(plain) != p0 {
		t.Error("最終モデルを使わない設定の指紋が書き直しの文面で変わった")
	}
	if summaryFingerprint(withFinal) == f0 {
		t.Error("書き直しの文面を変えても最終モデルを使う設定の指紋が変わらない")
	}
}

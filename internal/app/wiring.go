package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/konono/sokki/internal/board"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/ipc"
	"github.com/konono/sokki/internal/session"
	"github.com/konono/sokki/internal/summarizer"
	"github.com/konono/sokki/internal/ui"
)

// newView は画面出力を決める。
//
// TTY で会議ボードを表示する場合 (ShowBoard) か翻訳する場合に上下分割にする。
// 非 TTY とボードなしの実行は従来どおりの行出力を保つ。
func newView(con *ui.Console, cfg config.Config) *view {
	v := &view{con: con, autoSummary: cfg.AutoSummary}
	if cfg.TranslateMode != "" {
		v.display = newAsyncTranslationView()
	}
	// ShowBoard は呼び出し側で確定済み (--board か config.DefaultShowBoard)。
	if !con.IsTTY() || cfg.TranslateMode == "" && !cfg.ShowBoard {
		return v
	}
	rows, cols := ui.TermSize()
	v.split = ui.NewSplit(os.Stdout, rows, cols, con.Color())
	if cfg.TranslateMode != "" && !cfg.ShowBoard {
		v.split.SetLogOnly(true)
	}
	return v
}

// Start は分割表示を開始し、端末サイズの変化を追従し始める。
func (v *view) Start() {
	if v.split == nil {
		if v.display != nil {
			v.plain = v.con.Fork()
			v.con.Redirect(asyncConsoleSink{a: v.display, plain: v.plain})
		}
		return
	}
	v.split.Start()
	// 分割表示中は Console の直接出力を画面へ流さない
	// (画面全体がスクロールし、差分描画では位置を戻せないため)。
	if v.display != nil {
		v.con.Redirect(asyncSplitSink{a: v.display, split: v.split})
	} else {
		v.con.Redirect(v.split)
	}
	v.split.SetAutoSummary(v.autoSummary)
	v.split.SetBoard((&board.Board{}).LinesFor(v.autoSummary))
	v.watchResize()
	v.watchKeys()
}

// watchResize は端末の大きさの変化を受けて画面を作り直す。
//
// 起動時の大きさのまま固定すると、pane を広げたときに
// 下の領域が画面外に残り、発言ログも元の幅で折り返されてしまう。
func (v *view) watchResize() {
	ch, stop := resizeEvents()
	v.stopResize = stop
	go func() {
		for range ch {
			rows, cols := ui.TermSize()
			if v.display != nil {
				v.display.enqueue(func() { v.split.Resize(rows, cols) })
			} else {
				v.split.Resize(rows, cols)
			}
		}
	}()
}

// watchKeys は発言ログ・会議ボードのスクロールをキーで操作できるようにする。
//
// 端末の入力モードを変更するので、Stop で必ず元へ戻す。
// 読み取れない端末ではキー操作だけ諦め、文字起こしは続ける。
func (v *view) watchKeys() {
	keys, err := ui.StartKeys(os.Stdin, v.onKey)
	if err != nil {
		return
	}
	v.keys = keys
}

// onKey はキー入力を画面操作へ割り当てる。
//
// 操作対象は Tab で切り替え、移動はその領域に効く。
func (v *view) onKey(k ui.Key) {
	if v.display != nil {
		v.display.enqueue(func() { v.onKeyNow(k) })
		return
	}
	v.onKeyNow(k)
}
func (v *view) onKeyNow(k ui.Key) {
	if v.split == nil {
		return
	}
	switch k {
	case ui.KeyFocusNext:
		v.split.FocusNext()
	case ui.KeyUp:
		v.split.Scroll(-1)
	case ui.KeyDown:
		v.split.Scroll(1)
	case ui.KeyPageUp:
		v.split.ScrollPage(-1)
	case ui.KeyPageDown:
		v.split.ScrollPage(1)
	case ui.KeyHalfUp:
		v.split.ScrollHalf(-1)
	case ui.KeyHalfDown:
		v.split.ScrollHalf(1)
	case ui.KeyHome:
		v.split.ScrollHome()
	case ui.KeyEnd:
		v.split.ScrollEnd()
	}
}

// displayDrainLimit bounds terminal output at process exit. A healthy terminal
// finishes the final status and TTY restoration; a held writer cannot hang Stop.
const displayDrainLimit = 2 * time.Second

// Stop は分割表示を解除する。
func (v *view) Stop() {
	// 入力モードの復元を最優先にする (以降の処理が失敗しても端末を戻す)。
	if v.keys != nil {
		v.keys.Stop()
		v.keys = nil
	}
	if v.stopResize != nil {
		v.stopResize()
		v.stopResize = nil
	}
	if v.display != nil {
		v.display.closeAfter(func() {
			v.con.Redirect(nil)
			if v.split != nil {
				v.split.Stop()
			}
		})
		timer := time.NewTimer(displayDrainLimit)
		defer timer.Stop()
		select {
		case <-v.display.done:
		case <-timer.C:
		}
		return
	}
	if v.split != nil {
		v.con.Redirect(nil)
		v.split.Stop()
	}
}

// startEarlyRecord は初期化前に会議記録を作る。
//
// モデル不在・デバイス不在・whisper 起動失敗・保存先作成失敗のように
// 文字起こしが始まる前に終わる場合でも、AI が原因を取得できるようにする。
func startEarlyRecord(cfg config.Config, now time.Time) (*session.Record, error) {
	if !cfg.EnableAI {
		return nil, nil
	}
	id := cfg.SessionID
	if id == "" {
		id = session.NewID(now)
	}
	rec := &session.Record{
		ID:          id,
		PID:         os.Getpid(),
		State:       session.StateStarting,
		PaneRole:    cfg.PaneRole,
		MuxSession:  cfg.MuxSession,
		BoardFormat: session.BoardFormatSummaryV2,
		StartedAt:   now,
	}
	if err := session.Save(rec); err != nil {
		return nil, fmt.Errorf("セッション記録を作成できません: %w", err)
	}
	return rec, nil
}

// startIPC はセッション記録を仕上げ、IPC サーバーを用意する。
//
// AI 連携が不要な場合 (--session-id も --pane-role も無い手動実行) は
// 何もせず nil を返し、従来どおりの動作にする。
func startIPC(cfg config.Config, lv *live, rec *session.Record, start time.Time,
	transcriptPath string, boards *board.Store) (*ipc.Server, *session.Record, error) {

	if !cfg.EnableAI || rec == nil {
		return nil, nil, nil
	}
	lv.id = rec.ID

	sock, err := session.SocketPathFor(rec.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("IPC ソケットのパスを決められません: %w", err)
	}
	srv, err := ipc.Listen(sock, lv)
	if err != nil {
		return nil, nil, err
	}

	// 保存先は全て絶対パスで記録する (pane の作業ディレクトリに左右されない)。
	rec.State = session.StateLoading
	rec.TranscriptPath = absPath(transcriptPath)
	rec.BoardPath = absPath(boards.MarkdownPath())
	rec.HistoryPath = absPath(boards.HistoryPath())
	rec.SocketPath = sock
	if err := session.Save(rec); err != nil {
		srv.Close()
		return nil, nil, err
	}
	return srv, rec, nil
}

// absPath は絶対パスに直す (失敗時は元の値)。
func absPath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// setAutoSummary は自動要約の実状態を表示へ反映する。
//
// 起動に失敗した場合に「自動更新」と約束しないため、
// ワーカーの起動結果が出てから呼ぶ。
func (v *view) setAutoSummary(on bool) {
	v.autoSummary = on
	if v.split != nil {
		if v.display != nil {
			v.display.enqueue(func() { v.split.SetAutoSummary(on); v.split.SetBoard((&board.Board{}).LinesFor(on)) })
		} else {
			v.split.SetAutoSummary(on)
			v.split.SetBoard((&board.Board{}).LinesFor(on))
		}
	}
}

// startSummarizer は自動要約ワーカーを用意する。
//
// 無効なら nil, nil。プロバイダーを用意できない場合はエラーを返すが、
// 録音は続ける (黙って無効化しない)。最終モデル (summary.final) を用意
// できない場合も同様に起動しない (完成版を作るつもりで速報版だけになるのを防ぐ)。
func startSummarizer(cfg config.Config, lv *live) (*summarizer.Worker, error) {
	if !cfg.AutoSummary {
		lv.SetSummaryStatus(func() summarizer.Status {
			return summarizer.DisabledStatus("自動要約は無効です (--auto-summary で有効化)")
		})
		return nil, nil
	}
	scfg := summaryConfig(cfg)
	// CLI の provider の会議中 1 回の上限 (従来どおり最終要約の既定値と同じ)。
	liveTimeout := scfg.FinalTimeout
	// 最終モデルを使わない場合だけ、summary.final.timeout を会議中と同じ AI の最終要約に使う。
	liveFinal := time.Duration(0)
	if !cfg.HasSummaryFinal() {
		liveFinal = cfg.SummaryFinalLimit()
		if liveFinal > 0 {
			scfg.FinalTimeout = liveFinal
		}
	}
	p, err := buildSummaryProvider(summaryProviderSpec{
		provider: cfg.SummaryProvider, model: cfg.SummaryModel, command: cfg.SummaryCommand,
		url: summaryLiveURL(cfg), timeout: liveTimeout, finalTimeout: liveFinal,
		key: "summary", hint: "--summary-provider",
	})
	if err != nil {
		lv.SetSummaryStatus(func() summarizer.Status { return summarizer.DisabledStatus(err.Error()) })
		return nil, err
	}
	var final summarizer.Provider
	if cfg.HasSummaryFinal() {
		provider, model, url := cfg.SummaryFinalLLM()
		limit := cfg.SummaryFinalLimit()
		final, err = buildSummaryProvider(summaryProviderSpec{
			provider: provider, model: model, command: cfg.SummaryFinalCommand,
			url: url, timeout: limit, finalTimeout: limit, key: "summary.final", hint: "summary.final.provider",
		})
		if err != nil {
			closeSummaryProvider(p)
			err = fmt.Errorf("最終モデル: %w", err)
			lv.SetSummaryStatus(func() summarizer.Status { return summarizer.DisabledStatus(err.Error()) })
			return nil, err
		}
	}
	w := summarizer.New(lv, p, scfg)
	if final != nil {
		w.SetFinalProvider(final, cfg.SummaryFinalLimit())
	}
	lv.SetSummaryStatus(w.Status)
	return w, nil
}

// summaryProviderSpec は要約 provider 1 つ分の設定。
type summaryProviderSpec struct {
	provider, model, url string
	command              []string
	// timeout は CLI の provider の 1 回の上限、finalTimeout は最終要約 1 回の上限
	// (0 なら各 provider の既定)。
	timeout, finalTimeout time.Duration
	// key はエラーに出す設定の場所 (summary / summary.final)、hint は変更方法の案内。
	key, hint string
}

func summaryLiveURL(cfg config.Config) string {
	if cfg.SummaryProvider == config.ProviderOMLX {
		return cfg.SummaryBaseURL
	}
	return cfg.OllamaURL
}

// buildSummaryProvider は会議中の要約と最終モデルに共通の provider を作る。
func buildSummaryProvider(s summaryProviderSpec) (summarizer.Provider, error) {
	if s.provider == config.ProviderOllama || s.provider == config.ProviderOMLX {
		if len(s.command) != 0 {
			return nil, fmt.Errorf("%s.provider=%s と %s.command は同時に指定できません", s.key, s.provider, s.key)
		}
		opts := []summarizer.LocalOption{summarizer.WithFinalLimit(s.finalTimeout)}
		if s.provider == config.ProviderOMLX {
			return summarizer.NewOMLXProvider(s.model, s.url, opts...)
		}
		return summarizer.NewOllamaProvider(s.model, s.url, opts...)
	}
	command := s.command
	if len(command) == 0 {
		var err error
		command, err = summarizer.Preset(s.provider, s.model)
		if err != nil {
			return nil, err
		}
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return nil, fmt.Errorf("要約に使う %s が見つかりません\n対処: インストールするか %s で変更してください", command[0], s.hint)
	}
	label := s.provider
	if label == "" {
		label = command[0]
	}
	return &summarizer.ExecProvider{Command: command, Label: label, Timeout: s.timeout, FinalTimeout: s.finalTimeout}, nil
}

func closeSummaryProvider(p summarizer.Provider) {
	if c, ok := p.(interface{ Close() }); ok {
		c.Close()
	}
}

func summaryConfig(cfg config.Config) summarizer.Config {
	scfg := summarizer.DefaultConfig()
	if cfg.SummaryMinLines > 0 {
		scfg.MinNewLines = cfg.SummaryMinLines
	}
	if cfg.SummaryMinWait > 0 {
		scfg.MinInterval = cfg.SummaryMinWait
	}
	if cfg.SummaryMaxWait > 0 {
		scfg.MaxInterval = cfg.SummaryMaxWait
	}
	if cfg.SummaryMaxChars > 0 {
		scfg.MaxChars = cfg.SummaryMaxChars
	}
	scfg.TopicUpdate = cfg.SummaryUpdate == config.SummaryUpdateTopic
	return scfg
}

// updateRecord は記録の状態を更新する。
func updateRecord(rec *session.Record, st session.State, lv *live) {
	if rec == nil {
		return
	}
	rec.State = st
	if lv != nil {
		cur := lv.boards.Current()
		rec.SummaryVersion = cur.Version
		rec.SummaryAt = cur.UpdatedAt
	}
	_ = session.Save(rec)
}

// markFailed は起動失敗を記録する (AI がエラーを受け取れるように)。
func markFailed(rec *session.Record, err error) {
	if rec == nil || err == nil {
		return
	}
	rec.State = session.StateFailed
	rec.Error = err.Error()
	_ = session.Save(rec)
}

// finishRecord は終了状態を記録する。
//
// 失敗として記録済みの場合は上書きしない (原因を残す)。
func finishRecord(rec *session.Record, lv *live) {
	if rec == nil {
		return
	}
	if rec.State == session.StateFailed {
		return
	}
	rec.State = session.StateStopped
	if lv != nil {
		cur := lv.boards.Current()
		rec.SummaryVersion = cur.Version
		rec.SummaryAt = cur.UpdatedAt
	}
	_ = session.Save(rec)
}

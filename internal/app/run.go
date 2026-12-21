// Package app は各コンポーネントを結線して実行する。
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/konono/sokki/internal/audio"
	"github.com/konono/sokki/internal/board"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/session"
	"github.com/konono/sokki/internal/summarizer"
	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/translation"
	"github.com/konono/sokki/internal/ui"
	"github.com/konono/sokki/internal/vad"
	"github.com/konono/sokki/internal/whisper"
)

// drainTimeout は終了時に未処理の確定区間を書き切るまで待つ上限。
const drainTimeout = 30 * time.Second

// shuttingDown は終了処理に入ったかどうか。
// 終了後は暫定結果を捨て、確定区間の保存だけを行う。
var shuttingDown atomic.Bool

// Run は文字起こしを開始し、ctx がキャンセルされるまで動作する。
func Run(ctx context.Context, cfg config.Config, con *ui.Console) error {
	shuttingDown.Store(false)
	traceDir := asrTraceDir()

	// 起動直後に会議記録を作る。これより前で失敗すると AI が
	// 原因を取得できないため、初期化のどの段階で失敗しても
	// failed として理由を残せるようにする。
	early, earlyErr := startEarlyRecord(cfg, time.Now())
	if earlyErr != nil {
		return earlyErr
	}
	fail := func(err error) error {
		markFailed(early, err)
		return err
	}

	if err := cfg.ValidateRecognition(); err != nil {
		return fail(err)
	}
	if err := cfg.ValidateLLM(); err != nil {
		return fail(err)
	}
	if err := cfg.ValidateSummaryFinal(); err != nil {
		return fail(err)
	}
	if err := cfg.ValidateTranslation(); err != nil {
		return fail(err)
	}
	if _, err := cfg.NewReplacer(); err != nil {
		return fail(err)
	}
	if cfg.Backend == config.BackendWhisper {
		if err := whisper.ValidateLocalURL(cfg.ServerURL); err != nil {
			return fail(err)
		}
	}
	modelPath, err := cfg.ResolveRecognitionModel()
	if err != nil {
		return fail(err)
	}
	dev, err := audio.ResolveDevice(ctx, cfg.FFmpegBin, cfg.Device)
	if err != nil {
		return fail(err)
	}

	con.Info("入力デバイス : [%d] %s", dev.Index, dev.Name)
	con.Info("認識 backend : %s", cfg.Backend)
	con.Info("確定処理     : %s", cfg.FinalStrategy)
	con.Info("モデル       : %s", modelPath)
	con.Info("言語         : %s", cfg.Language)
	con.Info("%s 起動中 (モデル読み込みに時間がかかります)...", cfg.Backend)

	client, err := startBackend(ctx, cfg, modelPath)
	if err != nil {
		return fail(err)
	}
	defer client.Close()

	start := time.Now()
	writer, err := transcript.New(cfg.OutputDir, start)
	if err != nil {
		return fail(err)
	}

	// 会議ボードと AI 連携 (MCP) のための状態・IPC を用意する。
	boards := board.NewStore(writer.Path())
	v := newView(con, cfg)
	defer v.Stop() // also closes the async display on every early return
	lv := newLive(cfg.SessionID, cfg.PaneRole, writer.Path(), start, boards, v)
	stopAI, cancelAI := context.WithCancel(context.Background())
	lv.stopOnce = cancelAI

	ipcSrv, rec, err := startIPC(cfg, lv, early, start, writer.Path(), boards)
	if err != nil {
		_ = writer.Close(time.Now())
		return fail(err)
	}
	if ipcSrv != nil {
		defer ipcSrv.Close()
	}
	if rec != nil {
		defer finishRecord(rec, lv)
	}

	initialCap, err := audio.StartCapture(ctx, cfg.FFmpegBin, dev, config.SampleRate)
	if err != nil {
		markFailed(rec, err)
		_ = writer.Close(time.Now())
		return err
	}
	var cap captureReader = initialCap
	defer func() { _ = cap.Close() }()
	rawTrace, traceErr := startRawASRTrace(traceDir)
	if traceErr != nil {
		con.Warn("ASR 診断の開始に失敗しました: %v", traceErr)
	} else if rawTrace != nil {
		rawTrace.onIssue = func(err error) { con.Warn("ASR 診断の音声保存: %v", err) }
		cap = &tracedCaptureReader{captureReader: cap, trace: rawTrace}
		defer func() {
			if err := rawTrace.Close(); err != nil {
				con.Warn("ASR 診断の音声保存に失敗しました: %v", err)
			}
		}()
	}

	con.Info("保存先       : %s", writer.Path())
	if rec != nil {
		con.Info("会議 ID      : %s", rec.ID)
		con.Info("会議ボード   : %s", boards.MarkdownPath())
	}
	con.Info("LLM 設定     : %s / model=%q / summary=%t / translation=%t", cfg.SummaryProvider, cfg.SummaryModel, cfg.AutoSummary, cfg.TranslateMode != "")
	if cfg.TranslateMode != "" {
		p, m, _ := cfg.TranslationLLM()
		con.Info("翻訳 AI      : %s", translatorLabel(p, m, cfg.TranslateStrategy))
	}
	con.Info("録音を開始しました。Ctrl-C で終了します。")
	con.Info("%s", "----------------------------------------")

	v.Start()
	var translator *translation.Worker
	if cfg.TranslateMode != "" {
		var label string
		var onInterim func(translation.InterimResult)
		if cfg.TranslateInterim {
			switch problem := cfg.InterimTranslationProblem(); {
			case problem != "":
				v.Warn("暫定訳: 無効 (%s)。確定訳は続けます", problem)
			case v.split == nil:
				v.Warn("暫定訳: 無効 (分割画面のときだけ使えます)。確定訳は続けます")
			default:
				onInterim = v.InterimTranslation
				v.Info("暫定訳: 有効 (実験的。仮訳は画面にだけ出し、保存しません)")
			}
		}
		translator, label, err = newTranslator(cfg, writer.Path(), v.Translation, func(err error) {
			v.Warn("翻訳sidecarの保存に失敗しました: %v (原文保存は継続)", err)
		}, onInterim)
		if err != nil {
			v.Warn("翻訳の準備に失敗しました: %v (録音は継続)", err)
			failure := err.Error()
			lv.mu.Lock()
			lv.translationStatus = func() translation.Status { return translation.Status{Readiness: "failed", ReadinessError: failure} }
			lv.mu.Unlock()
		} else {
			lv.mu.Lock()
			lv.translationStatus = translator.Status
			lv.mu.Unlock()
			v.Info("翻訳: en-ja / %s を背景準備中 (原文保存と録音は継続)", label)
			go func() {
				<-translator.ReadyDone()
				s := translator.Status()
				if s.Readiness == "ready" {
					v.Info("翻訳モデル: ready (%s)", label)
				} else {
					v.Warn("翻訳モデル: failed: %s (原文は保持)", s.ReadinessError)
				}
			}()
		}
	}

	// 自動要約ワーカー。AI クライアントの接続とは独立して動き、
	// 確定発言がたまったら会議ボードを更新する。
	worker, werr := startSummarizer(cfg, lv)
	// 表示は「実際に動いているか」に揃える。
	// 起動できていないのに「自動更新」と約束しない。
	v.setAutoSummary(worker != nil)

	// recording への遷移は要約の起動結果が決まってから、1 回の保存で行う。
	// 先に recording を保存すると、起動を待っている AI が
	// 「要約は失敗」と誤って受け取る (waitForRecord は recording で返る)。
	lv.setState(session.StateRecording)
	markRecording(rec, lv, worker != nil, werr)

	if werr != nil {
		con.Warn("自動要約を開始できません: %v", werr)
		con.Info("自動要約     : 無効 (文字起こしは続行します)")
	}
	if worker != nil {
		con.Info("自動要約     : %s (%d 行 / %v ごと)", cfg.SummaryProvider, cfg.SummaryMinLines, cfg.SummaryMinWait)
		if ready := worker.ReadyDone(); ready != nil {
			con.Info("要約モデル   : %s を背景準備中 (録音は継続)", cfg.SummaryModel)
			go func() {
				<-ready
				status := worker.Status()
				if status.Readiness == "ready" {
					con.Info("要約モデル   : ready (%s)", cfg.SummaryModel)
				} else {
					con.Warn("要約モデル   : failed: %s (未反映発言を保持)", status.ReadinessError)
				}
			}()
		}
		if cfg.HasSummaryFinal() {
			fp, fm, _ := cfg.SummaryFinalLLM()
			if fp == "" {
				fp = "command"
			}
			con.Info("最終モデル   : %s %s (会議終了時に会議全体を書き直す、上限 %v)", fp, fm, cfg.SummaryFinalLimit())
			if ready := worker.FinalReadyDone(); ready != nil {
				go func() {
					<-ready
					if st := worker.Status(); st.FinalReadiness == "ready" {
						con.Info("最終モデル   : ready (%s)", fm)
					} else {
						con.Warn("最終モデル   : failed: %s (会議終了時に会議中の要約を保持)", st.FinalReadinessError)
					}
				}()
			}
		}
		workerCtx, cancelWorker := context.WithCancel(context.Background())
		defer cancelWorker()
		go worker.Run(workerCtx)
	}

	seg := segmenterFor(cfg)

	// 推論は 1 本のワーカーで直列化する。確定を優先し、
	// 滞留中は暫定結果を捨てて取り込みを止めないようにする。
	//
	// ワーカーの context は Ctrl-C (ctx) とは分離する。終了時に
	// 残っている確定区間を取りこぼさず保存するため。
	workCtx, cancelWork := context.WithCancel(context.Background())
	defer cancelWork()

	disp := newDispatcher(32, drainTimeout)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		transcribeLoopTranslated(workCtx, cfg, client, writer, v, disp.events, lv, translator, traceDir)
	}()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	// 終了の合図を受けたら、残りの処理を待たずにすぐ知らせる。
	// 終了処理中の Ctrl-C にも応える (終了処理は中断しない)。
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	shutdownDone := make(chan struct{})
	defer close(shutdownDone)
	// 完成版の書き直し中だけ、Ctrl-C で書き直しを中止できるようにする。
	skip := &skipHook{}
	go announceShutdownSkippable(shutdownNotice, shutdownWaiting, runCtx.Done(), sigs, shutdownDone, shutdownReminderGap, skip, func(msg string) {
		v.ClearInterim()
		con.Info("%s", msg)
	})
	go func() {
		select {
		case <-stopAI.Done(): // AI からの停止依頼
			cancelRun()
		case <-runCtx.Done():
		}
	}()

	cap, readErr := captureWithRecovery(runCtx, cap, func() (captureReader, error) {
		next, err := audio.StartCapture(runCtx, cfg.FFmpegBin, dev, config.SampleRate)
		if err != nil || rawTrace == nil {
			return next, err
		}
		return &tracedCaptureReader{captureReader: next, trace: rawTrace}, nil
	}, seg, disp, func() {
		v.ClearInterim()
		lv.clearInterim()
		con.Warn("音声入力が止まったため、取り込みを再接続します")
	})

	// 取り込みを直ちに止めて音声デバイスを解放する。
	// (Loopback の "Mute when capturing" 下では、解放が遅れるほど
	//  会議音声が聞こえない時間が延びる)
	_ = cap.Close()

	// 終了処理: 残りの区間を確定させてからワーカーを閉じる。
	// 以降は暫定結果を出さず、確定分だけを処理する。
	shuttingDown.Store(true)
	if ev, ok := seg.Flush(); ok {
		disp.SendFinal(ev)
	}
	disp.Close()

	// 未処理の確定区間を書き切るのを待つ。
	// 推論が詰まっても終了できるよう上限を設ける。
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(drainTimeout):
		con.Warn("未処理の音声が残ったまま終了します (%v 待機)", drainTimeout)
		cancelWork()
		<-done
	}

	v.ClearInterim()
	end := time.Now()
	closeErr := writer.Close(end)
	// 保存完了を stop_session の待ち側へ知らせる。
	// 最終要約はこの後に行い、結果は記録と get_status で確認する。
	lv.markFinished(closeErr)
	var translationDone chan translation.Status
	if translator != nil {
		deadline := translator.CloseSource() // absolute deadline starts at source EOF
		translationDone = make(chan translation.Status, 1)
		go func() { translationDone <- translator.Wait(deadline) }()
	}

	if worker != nil {
		worker.Stop()
		if worker.Status().Readiness == "" || worker.Status().Readiness == "ready" {
			con.Info("最後の要約を作成しています...")
		}
		state := worker.Final(context.Background())
		con.Info("最終要約     : %s", state)
		if state == "failed" {
			con.Warn("最終要約理由 : %s (未反映発言を保持)", worker.Status().LastError)
		}
		var rewrite summarizer.State
		if worker.Status().FinalProvider != "" {
			// 書き直しには数分かかることがある。裏で動かし続けることはせず、
			// もう一度の Ctrl-C で書き直しだけを中止して速報版を残せるようにする。
			con.Info("保存済み     : %s / %s (速報版)", writer.Path(), boards.MarkdownPath())
			con.Info("完成版を作成中です (%s で会議全体を読み直し、上限 %v)。もう一度 Ctrl-C で中止し、速報版を残して終了します", worker.Status().FinalProvider, cfg.SummaryFinalLimit())
			rewriteCtx, cancelRewrite := context.WithCancel(context.Background())
			// 終了の合図が Ctrl-C (ctx は signal.NotifyContext) だったなら、その 1 件は
			// sigs にも届いている。遅れて読まれても中止に使わない。
			initial := 0
			if ctx.Err() != nil {
				initial = 1
			}
			skip.set(cancelRewrite, "完成版の作成を中止しました。速報版を残して終了します。", initial)
			rewrite = worker.Rewrite(rewriteCtx)
			skip.clear()
			cancelRewrite()
		}
		if rewrite != "" {
			con.Info("最終モデル   : %s", rewrite)
			if rewrite != summarizer.StateDone {
				con.Warn("最終モデル理由: %s (会議中の要約を保持)", worker.Status().RewriteError)
			}
		}
		worker.CloseProvider()
		if rec != nil {
			rec.FinalSummary = string(state)
			rec.FinalRewrite = string(rewrite)
		}
	}
	if translator != nil {
		s := <-translationDone
		v.Info("翻訳終了: %s", s.String())
		if len(s.Unsaved) > 0 {
			v.Warn("翻訳sidecar未保存 unit IDs: %v (原文.txtは保存済み)", s.Unsaved)
		}
		translator.Close()
	}

	// 自動要約が付けた会議タイトルを保存ファイル名に加える
	// (日付だけでは中身が分からないため)。書き出しが全て終わってから行う。
	savedPath := writer.Path()
	if closeErr == nil {
		newPath, err := lv.renameByTitle()
		if err != nil {
			con.Warn("会議タイトルをファイル名に付けられませんでした: %v", err)
		}
		if newPath != savedPath {
			savedPath = newPath
			if rec != nil {
				rec.TranscriptPath = absPath(newPath)
				rec.BoardPath = absPath(boards.MarkdownPath())
				rec.HistoryPath = absPath(boards.HistoryPath())
			}
		}
	}

	con.Info("%s", "----------------------------------------")
	con.Info("録音を終了しました (%s)", transcript.FormatOffset(end.Sub(start)))
	con.Info("確定行数     : %d", writer.Count())
	if n := disp.Dropped(); n > 0 {
		con.Warn("期限内に処理できず保存できなかった区間: %d 件", n)
	}
	if traceDir != "" {
		for _, discarded := range seg.Discarded() {
			if err := appendASRTrace(traceDir, asrTraceRecord{
				Kind: "vad_discard", StartMS: discarded.Start.Milliseconds(), EndMS: discarded.End.Milliseconds(),
				AudioSamps: discarded.Samples, SpeechSamples: discarded.SpeechSamples,
			}, nil); err != nil && asrTraceWarned.CompareAndSwap(false, true) {
				con.Warn("ASR 診断の保存に失敗しました: %v", err)
			}
		}
		if err := traceASRStats(traceDir, disp.Dropped()); err != nil && asrTraceWarned.CompareAndSwap(false, true) {
			con.Warn("ASR 診断の保存に失敗しました: %v", err)
		}
	}
	con.Info("保存先       : %s", savedPath)

	if closeErr != nil {
		return fmt.Errorf("保存先ファイルを閉じられませんでした: %w", closeErr)
	}
	return readErr
}

// captureWithRecovery は ffmpeg が生きたまま PCM を返さなくなったとき、
// 未確定の発話を保存経路へ渡し、音声入力だけを開き直す。
// 入力サンプルが途切れない通常時は captureLoop と同じ動作になる。
func captureWithRecovery(ctx context.Context, cap captureReader,
	open func() (captureReader, error), seg *vad.Segmenter,
	disp *dispatcher, onStall func()) (captureReader, error) {
	for {
		err := captureLoop(ctx, cap, seg, disp)
		if ctx.Err() != nil {
			return cap, nil
		}
		if !errors.Is(err, audio.ErrStalled) {
			return cap, err
		}
		var traced *tracedCaptureReader
		if r, ok := cap.(*tracedCaptureReader); ok {
			traced = r
		}
		_ = cap.Close()
		if ev, ok := seg.Flush(); ok {
			disp.SendFinal(ev)
		}
		if onStall != nil {
			onStall()
		}
		next, openErr := open()
		if openErr != nil {
			return cap, fmt.Errorf("音声入力を再接続できません: %w", openErr)
		}
		if traced != nil {
			gap := time.Duration(0)
			if !traced.lastRead.IsZero() {
				gap = time.Since(traced.lastRead)
			}
			traced.trace.recoveries++
			if err := traceASRRecovery(traced.trace.dir, traced.trace.samples, gap); err != nil {
				traced.trace.report(err)
			}
		}
		cap = next
	}
}

// markRecording は録音開始を 1 回の保存で記録する。
//
// 状態と自動要約の結果を同時に書き、中途半端な記録を外へ見せない。
func markRecording(rec *session.Record, lv *live, summarizing bool, err error) {
	if rec == nil {
		return
	}
	rec.AutoSummary = summarizing
	switch {
	case err != nil:
		rec.SummaryNote = err.Error()
	case !summarizing:
		rec.SummaryNote = "自動要約は無効です (--auto-summary で有効化)"
	default:
		rec.SummaryNote = ""
	}
	updateRecord(rec, session.StateRecording, lv)
}

// captureLoop は PCM を読み続け、検出したイベントを dispatcher へ送る。
//
// ctx (Ctrl-C) は「取り込みを止めるか」だけに使う。既に検出した確定区間の
// 送信は ctx で中断しない (中断すると終了間際の発話を取りこぼす)。
func captureLoop(ctx context.Context, cap frameReader, seg *vad.Segmenter,
	disp *dispatcher) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		frame, err := cap.Read(config.FrameSamples)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) && ctx.Err() != nil {
				return nil
			}
			return err
		}
		for _, ev := range seg.Push(frame) {
			if ev.Kind == vad.Final {
				disp.SendFinal(ev)
				continue
			}
			disp.SendInterim(ev)
		}
	}
}

// transcribeLoop は区間を順に文字起こしして表示・保存する。
func transcribeLoop(ctx context.Context, cfg config.Config, client transcriber,
	writer *transcript.Writer, con *view, events <-chan vad.Event, lv *live, traceDirs ...string) {
	transcribeLoopTranslated(ctx, cfg, client, writer, con, events, lv, nil, traceDirs...)
}

func transcribeLoopTranslated(ctx context.Context, cfg config.Config, client transcriber,
	writer *transcript.Writer, con *view, events <-chan vad.Event, lv *live, translator *translation.Worker, traceDirs ...string) {
	traceDir := asrTraceDir()
	if len(traceDirs) > 0 {
		traceDir = traceDirs[0]
	}
	// 置換辞書は設定読込時と Run の開始時に検証済み。
	rep, _ := cfg.NewReplacer()
	for ev := range events {
		if ctx.Err() != nil {
			continue
		}
		// 終了処理中は暫定結果を捨て、確定区間だけを保存する。
		if ev.Kind == vad.Interim && shuttingDown.Load() {
			continue
		}
		// 暫定が溜まっている場合は最新だけを使う。
		if ev.Kind == vad.Interim && len(events) > 0 {
			continue
		}
		handleEventTranslated(ctx, client, writer, con, lv, ev, traceDir, cfg.FinalStrategy, translator, rep)
	}
}

// handleEvent は 1 区間を文字起こしして表示・保存する。
//
// 確定区間は、この時点で発話が終わっている。雑音・推論失敗・保存失敗の
// どの経路で抜けても暫定行を残さない (残すと、古い暫定と確定行が
// 画面に並び、AI 側も消えた発話を読み続ける)。
func handleEvent(ctx context.Context, client transcriber, writer *transcript.Writer,
	con *view, lv *live, ev vad.Event) {
	handleEventWithTrace(ctx, client, writer, con, lv, ev, asrTraceDir())
}

func handleEventWithTrace(ctx context.Context, client transcriber, writer *transcript.Writer,
	con *view, lv *live, ev vad.Event, traceDir string) {
	handleEventWithStrategy(ctx, client, writer, con, lv, ev, traceDir, config.FinalHybrid)
}

func handleEventWithStrategy(ctx context.Context, client transcriber, writer *transcript.Writer,
	con *view, lv *live, ev vad.Event, traceDir, finalStrategy string) {
	handleEventTranslated(ctx, client, writer, con, lv, ev, traceDir, finalStrategy, nil, nil)
}

func handleEventTranslated(ctx context.Context, client transcriber, writer *transcript.Writer,
	con *view, lv *live, ev vad.Event, traceDir, finalStrategy string, translator *translation.Worker,
	rep *transcript.Replacer) {
	if ev.Kind != vad.Interim {
		defer clearInterim(con, lv)
		// 発話が確定した: 仮訳の生成を止め、確定訳を優先する (遅れた仮訳は出さない)。
		if translator != nil {
			translator.EndInterim()
		}
	}

	var text string
	var err error
	startedInference := time.Now()
	var observation finalObservation
	if ev.Kind == vad.Final {
		if finalStrategy == config.FinalWhole {
			text, err = client.Transcribe(ctx, ev.Audio, config.SampleRate)
			observation = finalObservation{Whole: text, ReconcileWhole: transcript.Clean(text),
				RangeCount: 1, ReconcileMode: "whole", Result: text}
		} else if traceDir == "" {
			text, err = transcribeFinal(ctx, client, ev.Audio)
		} else {
			text, err = transcribeFinalObserved(ctx, client, ev.Audio, func(obs finalObservation) {
				observation = obs
			})
		}
	} else {
		text, err = client.Transcribe(ctx, ev.Audio, config.SampleRate)
	}
	if traceDir != "" {
		latency := time.Since(startedInference)
		var traceErr error
		if ev.Kind == vad.Final {
			traceErr = traceASRFinal(traceDir, ev, observation, err, latency)
		} else {
			traceErr = traceASRInterim(traceDir, ev, text, latency)
		}
		if traceErr != nil && asrTraceWarned.CompareAndSwap(false, true) {
			con.Warn("ASR 診断の保存に失敗しました: %v", traceErr)
		}
	}
	if err != nil {
		if ctx.Err() == nil {
			con.Warn("文字起こしに失敗しました: %v", err)
		}
		if ev.Kind == vad.Interim {
			return
		}
	}
	// 置換は整形の後、雑音判定・重複抑制の前に当てる (置換後の表記で重複を判定するため)。
	text = rep.Apply(transcript.Clean(text))
	if text == "" || transcript.IsNoise(text) {
		clearInterim(con, lv)
		return
	}

	if ev.Kind == vad.Interim {
		at := transcript.FormatOffset(ev.Start)
		if lv != nil {
			lv.setInterim(at, text)
		}
		con.InterimSegment(int64(ev.Start), fmt.Sprintf("[%s] %s", at, text))
		if translator != nil {
			translator.Interim(int64(ev.Start), text) // 暫定訳が無効なら何もしない
		}
		return
	}

	line, err := writer.Append(ev.Start, ev.End, text)
	if err != nil {
		con.Warn("保存に失敗しました: %v", err)
		return
	}
	if line == "" {
		return
	}
	if lv != nil {
		at, body := splitLine(line)
		lv.addLine(at, body)
	}
	if translator != nil {
		// 仮訳をこの行の翻訳枠へ引き継いでから Accept する (枠が一度空かないように)。
		con.CarryInterim(int64(ev.Start), writer.Count()-1)
		translator.Accept(writer.Count()-1, line)
	} else {
		con.Log(line)
	}
}

// clearInterim は画面と AI 向けの暫定行を消す。
func clearInterim(con *view, lv *live) {
	if lv != nil {
		lv.clearInterim()
	}
	con.ClearInterim()
}

// frameReader は PCM を供給する入力源 (テスト差し替え用)。
type frameReader interface {
	Read(n int) ([]int16, error)
}

type captureReader interface {
	frameReader
	Close() error
}

// transcriber は推論バックエンドの最小インタフェース (テスト差し替え用)。
type transcriber interface {
	Transcribe(ctx context.Context, pcm []int16, sampleRate int) (string, error)
	Close() error
}

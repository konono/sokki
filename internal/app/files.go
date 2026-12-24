package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/konono/sokki/internal/board"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/summarizer"
	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/translation"
	"github.com/konono/sokki/internal/ui"
	"github.com/konono/sokki/internal/vad"
	"github.com/konono/sokki/internal/whisper"
)

// FileOptions は `sokki transcribe` の指定。
type FileOptions struct {
	Inputs  []string // ファイルまたはディレクトリ
	OutDir  string   // 保存先 (空なら cfg.OutputDir)
	Summary bool     // 最後に要約 (会議ボード) を作る
	Force   bool     // 処理済みでも作り直す
}

// FileReport は処理結果の件数。
type FileReport struct {
	Done, Skipped, Failed, Interrupted int
	// Stopped は Ctrl-C で途中でやめたか (未処理のファイルが残っている)。
	Stopped bool
}

// ファイルの文字起こし中の Ctrl-C で出す文言。
const (
	fileShutdownNotice  = "中断しています。ここまでの文字起こしを保存します (完了扱いにはしません)。"
	fileShutdownWaiting = "保存中です。終わると自動で終了します (Ctrl-C を押し続ける必要はありません)。"
)

// progressInterval は進捗表示を書き換える間隔。
const progressInterval = 500 * time.Millisecond

// progressLogInterval は端末でないときに進捗を行で出す間隔。
const progressLogInterval = time.Minute

// fileRunner はテストで backend と入力を差し替えるための部品。
type fileRunner struct {
	cfg   config.Config
	opts  FileOptions
	con   *ui.Console
	store *manifestStore

	// newClient は backend を起動する (最初に処理が必要になった時に 1 回だけ)。
	newClient func(ctx context.Context) (transcriber, string, error)
	// open は入力の PCM を読み始める。
	open func(ctx context.Context, path string) (pcmSource, error)
	// startSummary は要約ワーカーを用意する。
	startSummary func(cfg config.Config, lv *live) (*summarizer.Worker, error)

	client    transcriber
	modelPath string
	fp, sfp   string
}

// TranscribeFiles は動画・音声ファイルを録音時と同じ経路で文字起こしし、
// <保存先>/<元の名前>.txt と .srt (指定時は翻訳・要約も) を作る。
// 処理済みのファイル (同じ内容・同じ設定) は飛ばす。
func TranscribeFiles(ctx context.Context, cfg config.Config, opts FileOptions, con *ui.Console) (FileReport, error) {
	if err := cfg.ValidateRecognition(); err != nil {
		return FileReport{}, err
	}
	if err := cfg.ValidateLLM(); err != nil {
		return FileReport{}, err
	}
	if err := cfg.ValidateSummaryFinal(); err != nil {
		return FileReport{}, err
	}
	if err := cfg.ValidateTranslation(); err != nil {
		return FileReport{}, err
	}
	if _, err := cfg.NewReplacer(); err != nil {
		return FileReport{}, err
	}
	if cfg.Backend == config.BackendWhisper {
		if err := whisper.ValidateLocalURL(cfg.ServerURL); err != nil {
			return FileReport{}, err
		}
	}
	modelPath, err := cfg.ResolveRecognitionModel()
	if err != nil {
		return FileReport{}, err
	}
	r := &fileRunner{
		cfg: cfg, opts: opts, con: con, modelPath: modelPath,
		newClient: func(ctx context.Context) (transcriber, string, error) {
			con.Info("%s 起動中 (モデル読み込みに時間がかかります)...", cfg.Backend)
			c, err := startBackend(ctx, cfg, modelPath)
			return c, modelPath, err
		},
		open: func(ctx context.Context, path string) (pcmSource, error) {
			return startDecode(ctx, cfg.FFmpegBin, path)
		},
		startSummary: startSummarizer,
	}
	return r.run(ctx)
}

func (r *fileRunner) run(ctx context.Context) (FileReport, error) {
	var rep FileReport
	inputs, err := collectInputs(r.opts.Inputs)
	if err != nil {
		return rep, err
	}
	if len(inputs) == 0 {
		return rep, fmt.Errorf("文字起こしするファイルが見つかりません (対応する拡張子: mp4 mov mkv webm avi m4v mp3 m4a wav flac ogg opus aac wma)")
	}
	outDir := r.opts.OutDir
	if outDir == "" {
		outDir = r.cfg.OutputDir
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return rep, fmt.Errorf("保存先ディレクトリを作成できません (%s): %w", outDir, err)
	}
	if r.store, err = loadManifest(outDir); err != nil {
		return rep, err
	}
	// 前回、公開の途中で止まったものを先に戻す (処理するかどうかの判定より前)。
	for key, e := range r.store.m.Jobs {
		if e.Status == jobPublishing {
			if err := recoverPublishing(r.store, key); err != nil {
				return rep, fmt.Errorf("前回途中だった成果物を元に戻せません (%s): %w", e.Source, err)
			}
			r.con.Warn("前回途中で止まった成果物の入れ替えを元に戻しました: %s", e.Source)
		}
	}
	r.fp = recognitionFingerprint(r.cfg, r.modelPath)
	if r.opts.Summary {
		r.sfp = summaryFingerprint(r.cfg)
	}

	r.con.Info("保存先       : %s", outDir)
	r.con.Info("対象         : %d ファイル", len(inputs))

	// Ctrl-C は処理中のファイルで止め、そこまでを .partial として保存する。
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	shutdownDone := make(chan struct{})
	defer close(shutdownDone)
	go announceShutdownWith(fileShutdownNotice, fileShutdownWaiting, ctx.Done(), sigs, shutdownDone, shutdownReminderGap, func(msg string) {
		r.con.ClearInterim()
		r.con.Info("%s", msg)
	})

	defer func() {
		if r.client != nil {
			_ = r.client.Close()
		}
	}()
	taken := map[string]bool{}
	for key, e := range r.store.m.Jobs {
		if !contains(inputs, key) {
			taken[e.Name] = true
		}
	}
	for i, path := range inputs {
		if ctx.Err() != nil {
			r.con.Info("中断したため、残り %d ファイルは処理していません", len(inputs)-i)
			break
		}
		label := fmt.Sprintf("[%d/%d] %s", i+1, len(inputs), filepath.Base(path))
		status, err := r.processOne(ctx, path, label, taken)
		switch status {
		case jobDone:
			rep.Done++
		case "skipped":
			rep.Skipped++
		case jobPartial:
			rep.Interrupted++
		default:
			rep.Failed++
			r.con.Warn("%s: %v", label, err)
		}
		if errors.Is(err, errBackend) && ctx.Err() == nil {
			return rep, err // backend が無ければ残りも処理できない
		}
	}
	rep.Stopped = ctx.Err() != nil
	r.con.Info("%s", "----------------------------------------")
	r.con.Info("完了 %d / 処理済みで省略 %d / 失敗 %d / 中断 %d", rep.Done, rep.Skipped, rep.Failed, rep.Interrupted)
	if rep.Failed > 0 {
		return rep, fmt.Errorf("%d ファイルの文字起こしに失敗しました", rep.Failed)
	}
	return rep, nil
}

var errBackend = errors.New("音声認識を開始できません")

// processOne は 1 ファイルを処理し、状態 (done / skipped / partial / failed) を返す。
func (r *fileRunner) processOne(ctx context.Context, path, label string, taken map[string]bool) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return jobFailed, err
	}
	prev := r.store.get(path)
	// 内容が変わっていないかは、毎回中身のハッシュで確かめる
	// (大きさと更新時刻が同じまま書き換えられることもあるため)。
	sum, err := fileHash(ctx, path)
	if ctx.Err() != nil {
		return jobPartial, nil
	}
	if err != nil {
		return jobFailed, fmt.Errorf("読み込めません: %w", err)
	}
	if !r.opts.Force && r.isDone(prev, sum) {
		r.con.Info("%s: 処理済みのため省略 (%s.txt)", label, prev.Name)
		taken[prev.Name] = true
		return "skipped", nil
	}
	// 前回の名前を使い続ける。ただし記録に無い同名のファイル (利用者が置いた a.md 等) が
	// できていたら、それを上書きしないよう別の名前にする。
	name := ""
	if prev != nil && prev.Name != "" && !taken[prev.Name] && nameFree(r.store.dir, prev.Name, ownedFiles(prev)) {
		name = prev.Name
	} else {
		name = allocateName(r.store.dir, outputBase(path), taken, ownedFiles(prev))
	}
	taken[name] = true

	if r.client == nil {
		c, _, err := r.newClient(ctx)
		if ctx.Err() != nil {
			if c != nil {
				_ = c.Close()
			}
			return jobPartial, nil
		}
		if err != nil {
			return jobFailed, fmt.Errorf("%w: %v", errBackend, err)
		}
		r.client = c
	}

	entry := &jobEntry{
		Source: path, Size: info.Size(), ModTime: info.ModTime(), SHA256: sum, Name: name,
		Fingerprint: r.fp, Summary: r.opts.Summary, SummaryFP: r.sfp,
	}
	r.con.Info("%s → %s.txt", label, name)
	res := r.transcribe(ctx, path, label, name)
	entry.At = time.Now()
	if res.err == nil && !res.interrupted {
		if err := publishOutputs(r.store, path, entry, res.partials); err != nil {
			res.err = err
		} else {
			r.con.Info("%s: 完了 (%d 行、字幕 %d 枚%s)", label, res.lines, res.cues, res.extra)
			return jobDone, nil
		}
	}
	status := jobFailed
	if res.err == nil {
		status = jobPartial
		res.err = errors.New("中断しました")
	}
	if status == jobFailed && res.lines == 0 {
		// 1 行も書けていなければ、作業用ファイルを残しても役に立たない。
		removePartials(r.store.dir, name+".partial")
	}
	r.recordUnfinished(path, entry, status, res.err)
	if status == jobPartial {
		r.con.Info("%s: 中断しました。ここまでを %s.partial.txt / .partial.srt に保存しました", label, name)
		return status, nil
	}
	return status, res.err
}

// isDone は前回の記録どおりで、作り直す必要が無いかを返す。
func (r *fileRunner) isDone(e *jobEntry, sum string) bool {
	if e == nil || e.Status != jobDone || e.SHA256 != sum || e.Fingerprint != r.fp {
		return false
	}
	if r.opts.Summary && (!e.Summary || e.SummaryFP != r.sfp) {
		return false
	}
	// 翻訳・要約は指紋と Summary で確認済み。発言が無ければそれらのファイルは
	// できないため、必ずある .txt と .srt に加え、公開した成果物が全て残っているかを見る。
	if !containsStr(e.Outputs, e.Name+".txt") || !containsStr(e.Outputs, e.Name+".srt") {
		return false
	}
	for _, f := range e.Outputs {
		if !exists(filepath.Join(r.store.dir, f)) {
			return false
		}
	}
	return true
}

// recordUnfinished は完了しなかったことを記録する。
// 前回の完了版があればそれを残し (成果物にも触れていない)、今回の失敗だけを書き添える。
func (r *fileRunner) recordUnfinished(key string, entry *jobEntry, status string, cause error) {
	prev := r.store.get(key)
	var e jobEntry
	if prev != nil && prev.Status == jobDone {
		e = *prev
		e.Error = fmt.Sprintf("%s (%s): %v", status, entry.At.Format(time.RFC3339), cause)
	} else {
		e = *entry
		e.Status = status
		e.Error = cause.Error()
	}
	// 残した作業用ファイルを記録する (次回、利用者のファイルと区別して消せるように)。
	e.Partials = listPartials(r.store.dir, entry.Name+".partial")
	if err := r.store.put(key, &e); err != nil {
		r.con.Warn("処理済みの記録を更新できません: %v", err)
	}
}

// fileResult は 1 ファイルの文字起こし結果。
type fileResult struct {
	partials    map[string]string // partial のパス → 最終名
	lines, cues int
	extra       string
	interrupted bool
	err         error
}

// transcribe は 1 ファイルを <name>.partial.* に書き出す。
// 全て成功したときだけ err が nil で interrupted が false になる。
func (r *fileRunner) transcribe(ctx context.Context, path, label, name string) (res fileResult) {
	dir := r.store.dir
	partialBase := name + ".partial"
	removePartials(dir, partialBase)

	// 翻訳の保存失敗は別の goroutine から届くため、排他して集める。
	var problemsMu sync.Mutex
	var problems []string
	fail := func(format string, args ...any) {
		problemsMu.Lock()
		problems = append(problems, fmt.Sprintf(format, args...))
		problemsMu.Unlock()
	}
	failed := func() bool {
		problemsMu.Lock()
		defer problemsMu.Unlock()
		return len(problems) > 0
	}
	defer func() {
		problemsMu.Lock()
		defer problemsMu.Unlock()
		if res.err == nil && len(problems) > 0 {
			res.err = errors.New(strings.Join(dedupe(problems), "; "))
		}
	}()

	writer, err := transcript.Create(filepath.Join(dir, partialBase+".txt"),
		fmt.Sprintf("# 文字起こし  元ファイル: %s  作成: %s", filepath.Base(path), time.Now().Format("2006-01-02 15:04:05")))
	if err != nil {
		res.err = err
		return
	}
	srt, err := transcript.CreateSRT(filepath.Join(dir, partialBase+".srt"))
	if err != nil {
		_ = writer.CloseWith("# 失敗")
		res.err = err
		return
	}

	// 要約 (指定時のみ)。録音と同じワーカーで、確定行がたまるたびに会議ボードを更新する。
	var lv *live
	var worker *summarizer.Worker
	var workerCancel context.CancelFunc = func() {}
	if r.opts.Summary {
		boards := board.NewStore(writer.Path())
		boards.SetName(name) // 見出しは作業用の名前でなく公開名にする
		lv = newLive("", "", writer.Path(), time.Now(), boards, &view{con: r.con})
		cfg := r.cfg
		cfg.AutoSummary = true
		worker, err = r.startSummary(cfg, lv)
		if err != nil || worker == nil {
			_ = writer.CloseWith("# 失敗")
			_ = srt.Close()
			if err == nil {
				err = errors.New("要約を開始できません")
			}
			res.err = fmt.Errorf("要約を開始できません: %w", err)
			return
		}
		var wctx context.Context
		wctx, workerCancel = context.WithCancel(context.Background())
		go worker.Run(wctx)
	}
	defer workerCancel()

	var translator *translation.Worker
	if r.cfg.TranslateMode != "" {
		translator, _, err = newTranslator(r.cfg, writer.Path(), func(translation.Unit) {}, func(err error) {
			fail("翻訳の保存に失敗しました: %v", err)
		}, nil) // ファイルの文字起こしには暫定行が無い
		if err != nil {
			_ = writer.CloseWith("# 失敗")
			_ = srt.Close()
			res.err = fmt.Errorf("翻訳を開始できません: %w", err)
			return
		}
	}

	src, err := r.open(ctx, path)
	if err != nil {
		_ = writer.CloseWith("# 失敗")
		_ = srt.Close()
		if translator != nil {
			translator.Close()
		}
		res.err = err
		return
	}

	// 推論は Ctrl-C とは別の context で行う (区切った分を最後まで書き切るため)。
	workCtx, cancelWork := context.WithCancel(context.Background())
	defer cancelWork()
	rep, _ := r.cfg.NewReplacer() // 検証済み
	cfg := r.cfg
	cfg.ShowInterim = false
	seg := segmenterFor(cfg)

	var recogFailures int
	handle := func(ev vad.Event) {
		var text string
		var err error
		if r.cfg.FinalStrategy == config.FinalWhole {
			text, err = r.client.Transcribe(workCtx, ev.Audio, config.SampleRate)
		} else {
			text, err = transcribeFinal(workCtx, r.client, ev.Audio)
		}
		if err != nil {
			recogFailures++
			r.con.ClearInterim()
			r.con.Warn("%s: %s の区間を文字にできませんでした: %v", label, transcript.FormatOffset(ev.Start), err)
			return
		}
		text = rep.Apply(transcript.Clean(text))
		if text == "" || transcript.IsNoise(text) {
			return
		}
		line, err := writer.Append(ev.Start, ev.End, text)
		if err != nil {
			fail("文字起こしを保存できません: %v", err)
			return
		}
		if line == "" {
			return
		}
		at, body := splitLine(line)
		if err := srt.Add(ev.Start, ev.End, body); err != nil {
			fail("字幕を保存できません: %v", err)
		}
		if lv != nil {
			lv.addLine(at, body)
		}
		if translator != nil {
			translator.Accept(writer.Count()-1, line)
		}
		r.con.ClearInterim()
		r.con.Final(line)
	}

	started := time.Now()
	var samples int64
	lastShown := time.Time{}
	var readErr error
	for {
		if ctx.Err() != nil {
			res.interrupted = true
			break
		}
		frame, err := src.Read(config.FrameSamples)
		if len(frame) > 0 {
			if len(frame) < config.FrameSamples {
				frame = append(frame, make([]int16, config.FrameSamples-len(frame))...)
			}
			samples += int64(len(frame))
			for _, ev := range seg.Push(frame) {
				if ev.Kind == vad.Final {
					handle(ev)
				}
			}
		}
		// 読んでいる間に Ctrl-C された場合、ffmpeg が止められて EOF や
		// 読み込みエラーが返る。失敗ではなく中断として扱う。
		if ctx.Err() != nil {
			res.interrupted = true
			break
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
		if now := time.Now(); r.con.IsTTY() && now.Sub(lastShown) >= progressInterval {
			lastShown = now
			r.con.Interim(progressLine(label, sampleTime(samples), src.Duration(), now.Sub(started)))
		} else if !r.con.IsTTY() && now.Sub(lastShown) >= progressLogInterval {
			// 端末でなければ上書き表示ができないので、間隔を空けて行で出す。
			if !lastShown.IsZero() {
				r.con.Info("%s", progressLine(label, sampleTime(samples), src.Duration(), now.Sub(started)))
			}
			lastShown = now
		}
	}
	if ev, ok := seg.Flush(); ok && ev.Kind == vad.Final {
		handle(ev)
	}
	processed := sampleTime(samples)
	if res.interrupted {
		src.Close()
	} else if err := src.Finish(); err != nil {
		fail("%v", err)
	} else if readErr != nil {
		fail("音声を読み込めませんでした: %v", readErr)
	}
	r.con.ClearInterim()
	if recogFailures > 0 {
		fail("%d 区間を文字にできませんでした", recogFailures)
	}

	footer := fmt.Sprintf("# 終了  (%d 行、音声 %s)", writer.Count(), transcript.FormatOffset(processed))
	if res.interrupted {
		footer = fmt.Sprintf("# 中断: 音声 %s まで  (%d 行)", transcript.FormatOffset(processed), writer.Count())
	} else if failed() {
		footer = fmt.Sprintf("# 失敗: 音声 %s まで  (%d 行)", transcript.FormatOffset(processed), writer.Count())
	}
	if err := writer.CloseWith(footer); err != nil {
		fail("文字起こしを保存できません: %v", err)
	}
	if err := srt.Close(); err != nil {
		fail("字幕を保存できません: %v", err)
	}
	res.lines, res.cues = writer.Count(), srt.Count()

	if translator != nil {
		r.con.Info("%s: 翻訳を仕上げています...", label)
		s := translator.Wait(translator.CloseSource())
		translator.Close()
		if s.Readiness == "failed" {
			fail("翻訳モデルを使えません: %s", s.ReadinessError)
		}
		if len(s.Failed) > 0 || len(s.Untranslated) > 0 || len(s.Unsaved) > 0 || s.StorageError != "" {
			fail("翻訳が完了しませんでした (%s)", s.String())
		}
		res.extra += "、翻訳あり"
	}
	if worker != nil {
		worker.Stop()
		if !res.interrupted && !failed() {
			r.con.Info("%s: 最後の要約を作成しています...", label)
			state := worker.Final(context.Background())
			if worker.Status().FinalProvider != "" {
				r.con.Info("%s: 最終モデル (%s) で会議全体を読み直しています...", label, worker.Status().FinalProvider)
			}
			// Ctrl-C (ctx の取消) で書き直しも止める。そのファイルは完了扱いにしない。
			rewrite := worker.Rewrite(ctx)
			switch {
			case rewrite == "" && state != summarizer.StateDone:
				fail("要約を作成できませんでした (%s): %s", state, worker.Status().LastError)
			case rewrite != "" && rewrite != summarizer.StateDone:
				fail("最終モデルで要約を作成できませんでした (%s): %s", rewrite, worker.Status().RewriteError)
			default:
				res.extra += "、要約あり"
			}
		}
		worker.CloseProvider()
	}

	res.partials = map[string]string{}
	for _, f := range listPartials(dir, partialBase) {
		res.partials[filepath.Join(dir, f)] = finalName(f, partialBase, name)
	}
	return res
}

// progressLine は進捗表示 (処理した位置・割合・残り時間の目安) を作る。
func progressLine(label string, done, total, elapsed time.Duration) string {
	if total <= 0 {
		return fmt.Sprintf("%s  %s まで処理", label, transcript.FormatOffset(done))
	}
	if done > total {
		done = total
	}
	pct := int(float64(done) / float64(total) * 100)
	line := fmt.Sprintf("%s  %d%%  %s / %s", label, pct, transcript.FormatOffset(done), transcript.FormatOffset(total))
	if done > 0 && elapsed > 2*time.Second {
		remain := time.Duration(float64(elapsed) * float64(total-done) / float64(done))
		line += "  残り約 " + roughDuration(remain)
	}
	return line
}

func roughDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds())+1)
	case d < time.Hour:
		return fmt.Sprintf("%d 分", int(d.Minutes()+0.5))
	default:
		return fmt.Sprintf("%d 時間 %d 分", int(d.Hours()), int(d.Minutes())%60)
	}
}

func sampleTime(n int64) time.Duration {
	return time.Duration(n) * time.Second / time.Duration(config.SampleRate)
}

// listPartials は作業用の成果物 (<base>.* と .<base>.*) を返す。
func listPartials(dir, partialBase string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			continue
		}
		if isPartialOf(n, partialBase) {
			out = append(out, n)
		}
	}
	return out
}

// removePartials は前回の作業用ファイルを消す (追記型の翻訳ログ等が混ざらないように)。
func removePartials(dir, partialBase string) {
	for _, f := range listPartials(dir, partialBase) {
		_ = os.Remove(filepath.Join(dir, f))
	}
}

// finalName は作業用ファイル名を公開名にする (<name>.partial.srt → <name>.srt)。
func finalName(partial, partialBase, name string) string {
	if strings.HasPrefix(partial, ".") {
		return "." + name + strings.TrimPrefix(partial, "."+partialBase)
	}
	return name + strings.TrimPrefix(partial, partialBase)
}

// ownedOutputs は記録上そのジョブが公開した成果物を返す (完了版だけが持つ)。
func ownedOutputs(e *jobEntry) []string {
	if e == nil || e.Status != jobDone {
		return nil
	}
	return e.Outputs
}

// ownedFiles は記録上そのジョブのもの (公開した成果物と、残した作業用ファイル) を返す。
func ownedFiles(e *jobEntry) []string {
	if e == nil {
		return nil
	}
	return append(append([]string(nil), ownedOutputs(e)...), e.Partials...)
}

func contains(list []string, s string) bool { return containsStr(list, s) }

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

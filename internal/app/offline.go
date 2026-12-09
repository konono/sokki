package app

import (
	"bufio"
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/ui"
	"github.com/konono/sokki/internal/vad"
)

// segmenterFor は録音時と同じ設定で区間検出器を作る。
func segmenterFor(cfg config.Config) *vad.Segmenter {
	return vad.New(vad.Options{
		SampleRate:      config.SampleRate,
		FrameSamples:    config.FrameSamples,
		SilenceHangover: cfg.SilenceHangover,
		MinSpeech:       cfg.MinSpeech,
		MaxSegment:      cfg.MaxSegment,
		SplitSearch:     cfg.SplitSearch,
		Preroll:         cfg.Preroll,
		FloorRatio:      cfg.VADFloorRatio,
		AbsThreshold:    cfg.VADAbsThreshold,
		ReleaseRatio:    cfg.VADReleaseRatio,
		MinVoiced:       cfg.VADMinVoiced,
		InitialFloor:    cfg.VADInitialFloor,
		VoicedOnset:     cfg.VADVoicedOnset,
		ShowInterim:     cfg.ShowInterim,
		InterimAfter:    cfg.InterimAfter,
		InterimInterval: cfg.InterimInterval,
	})
}

// OfflineResult は TranscribeOffline の結果。
type OfflineResult struct {
	Lines    []string // 保存された行の本文 (時刻を除く)
	Segments int      // 区間検出が出した確定区間の数
	Warnings []string // 推論失敗などの警告
}

// offlineMu は transcribeLoop が参照するプロセス全体の状態
// (shuttingDown 等) を、並行実行で共有しないための排他。
var offlineMu sync.Mutex

// TranscribeOffline は録音済みの PCM (16 kHz mono) を、録音時と同じ経路
// (区間検出 → 確定処理 (cfg.FinalStrategy) → 整形・雑音除去 → 重複抑制) で
// 文字起こしする。`sokki eval run --long` から使う。
//
// 暫定表示は確定文に影響しないため使わない。保存は一時ディレクトリに行い、
// 終了時に削除する。
func TranscribeOffline(ctx context.Context, cfg config.Config, client Transcriber, pcm []int16) (OfflineResult, error) {
	offlineMu.Lock()
	defer offlineMu.Unlock()

	cfg.ShowInterim = false
	seg := segmenterFor(cfg)
	var events []vad.Event
	for off := 0; off+config.FrameSamples <= len(pcm); off += config.FrameSamples {
		for _, ev := range seg.Push(pcm[off : off+config.FrameSamples]) {
			if ev.Kind == vad.Final {
				events = append(events, ev)
			}
		}
	}
	if ev, ok := seg.Flush(); ok && ev.Kind == vad.Final {
		events = append(events, ev)
	}
	ch := make(chan vad.Event, len(events))
	for _, ev := range events {
		ch <- ev
	}
	close(ch)

	dir, err := os.MkdirTemp("", "sokki-offline-")
	if err != nil {
		return OfflineResult{}, err
	}
	defer os.RemoveAll(dir)
	writer, err := transcript.New(dir, offlineStart)
	if err != nil {
		return OfflineResult{}, err
	}
	var warn warnCollector
	con := ui.NewWith(io.Discard, false)
	con.Redirect(&warn) // 警告は標準エラーではなく結果に集める
	transcribeLoop(ctx, cfg, client, writer, &view{con: con}, ch, nil, "")
	if err := writer.Close(offlineStart); err != nil {
		return OfflineResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return OfflineResult{}, err
	}
	lines, err := readTranscriptBodies(writer.Path())
	if err != nil {
		return OfflineResult{}, err
	}
	return OfflineResult{Lines: lines, Segments: len(events), Warnings: warn.lines()}, nil
}

// readTranscriptBodies は保存されたファイルから発言行の本文だけを取り出す。
func readTranscriptBodies(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "[") {
			continue // ヘッダ・フッタ・空行
		}
		_, body := splitLine(line)
		if body = strings.TrimSpace(body); body != "" {
			out = append(out, body)
		}
	}
	return out, sc.Err()
}

// warnCollector はコンソール出力のうち警告だけを集める ui.Sink。
type warnCollector struct {
	mu    sync.Mutex
	warns []string
}

func (w *warnCollector) Log(line string) {
	if msg, ok := strings.CutPrefix(line, "警告: "); ok {
		w.mu.Lock()
		w.warns = append(w.warns, msg)
		w.mu.Unlock()
	}
}
func (w *warnCollector) Interim(string) {}
func (w *warnCollector) ClearInterim()  {}

func (w *warnCollector) lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.warns...)
}

// offlineStart は一時ファイルの見出しに使う固定時刻 (内容には影響しない)。
var offlineStart = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

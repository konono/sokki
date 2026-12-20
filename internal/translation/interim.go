package translation

import (
	"context"
	"strings"
	"time"
)

// 暫定訳 (確定前の暫定行の仮の訳)。
//
// 画面に出すだけの値で、Unit・保存 (.translation.jsonl / .ja.txt)・要約・MCP には
// 一切流さない。確定訳を常に優先する:
//   - 確定訳の待ち (キュー) があれば、新しい暫定訳は始めない。
//   - 確定行が来たら (Accept / EndInterim)、実行中の暫定訳を取り消し、待ちも捨てる。
//   - 暫定訳の実行は同時に 1 件、待ちは最新の 1 件まで。次の暫定行が来ても実行中のものは
//     止めない (完成した仮訳を出してから最新の待ちに進む)。
//   - 同じ区間で正規化後に同じ文は再送しない。開始の間隔は interimGap 以上あける。

// interimGap は暫定訳を始める最小の間隔。
var interimGap = time.Second

// InterimResult は 1 つの暫定行の仮の訳 (完成したものだけを渡す)。
type InterimResult struct {
	// Segment は呼び出し側が付けた発話区間の識別子 (Interim に渡した値)。
	Segment int64
	// Version は区間の中で暫定行ごとに 1 から増える番号。
	Version  int
	Source   string
	Japanese string
}

type interimJob struct {
	segment int64
	version int
	epoch   uint64
	text    string
}

// interimState は Worker.mu で守る。
type interimState struct {
	segment    int64
	hasSegment bool
	version    int
	lastText   string
	pending    *interimJob
	active     *interimJob
	cancel     context.CancelFunc
	epoch      uint64 // EndInterim / Accept で増える。古い結果を捨てる目印
	lastStart  time.Time
	timer      *time.Timer
	stats      InterimStats
}

// InterimStats は暫定訳の件数 (評価用)。
type InterimStats struct {
	Requests  int // 始めた暫定訳
	Delivered int // 画面へ渡した仮訳
	Cancelled int // 確定行などで取り消した暫定訳
	Skipped   int // 確定訳の待ちがあり見送った暫定行
}

// Interim は確定前の暫定行を受け取る。暫定訳が無効 (Options.OnInterim が nil) なら何もしない。
// Accept と同じく状態のロックだけを取り、HTTP や画面を待たない。
func (w *Worker) Interim(segment int64, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.onInterim == nil || w.sourceClosed || w.ctx.Err() != nil {
		return
	}
	norm := strings.Join(strings.Fields(text), " ")
	if norm == "" {
		return
	}
	s := &w.interim
	if !s.hasSegment || s.segment != segment {
		// 別の発話になった: 前の区間の仮訳はもう出さない。
		w.dropInterimLocked()
		s.segment, s.hasSegment, s.version, s.lastText = segment, true, 0, ""
	}
	if norm == s.lastText {
		return
	}
	if len(w.jobs) > 0 || w.activeID != 0 { // 確定訳を待っている・生成中
		s.stats.Skipped++
		return
	}
	s.version++
	s.lastText = norm
	s.pending = &interimJob{segment: segment, version: s.version, epoch: s.epoch, text: norm}
	signal(w.wake)
}

// EndInterim は発話が確定した (または捨てられた) ことを伝える。実行中の暫定訳を取り消し、
// 待ちを捨てる。以後、その区間の仮訳は届かない。
func (w *Worker) EndInterim() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dropInterimLocked()
	w.interim.hasSegment = false
}

// InterimEnabled は暫定訳が有効か (Options.OnInterim を渡したか)。
func (w *Worker) InterimEnabled() bool { return w.onInterim != nil }

// InterimStats は暫定訳の件数を返す。
func (w *Worker) InterimStats() InterimStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.interim.stats
}

// dropInterimLocked は実行中の暫定訳を取り消し、待ちを捨て、遅れて届く結果を無効にする。
func (w *Worker) dropInterimLocked() {
	s := &w.interim
	s.epoch++
	s.pending = nil
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.active != nil && s.cancel != nil {
		s.cancel()
		s.stats.Cancelled++
		s.cancel = nil
	}
}

// nextInterimLocked は今始めてよい暫定訳を返す。間隔が足りなければタイマーで起こす。
func (w *Worker) nextInterimLocked(now time.Time) *interimJob {
	s := &w.interim
	if s.pending == nil || w.onInterim == nil || w.sourceClosed {
		return nil
	}
	if wait := s.lastStart.Add(interimGap).Sub(now); wait > 0 {
		if s.timer == nil {
			s.timer = time.AfterFunc(wait, func() {
				w.mu.Lock()
				w.interim.timer = nil
				w.mu.Unlock()
				signal(w.wake)
			})
		}
		return nil
	}
	j := s.pending
	s.pending = nil
	return j
}

// runInterimLocked は暫定訳を 1 件実行する。ロックを持って呼び、持ったまま戻る
// (翻訳中はロックを外す)。完成して、まだ有効なら OnInterim へ渡す。
func (w *Worker) runInterimLocked(j *interimJob) {
	s := &w.interim
	ctx, cancel := context.WithTimeout(w.ctx, requestLimit)
	s.active, s.cancel, s.lastStart = j, cancel, time.Now()
	s.stats.Requests++
	ctxLines := w.contextLocked()
	for i, line := range ctxLines {
		ctxLines[i] = speechText(line)
	}
	w.mu.Unlock()
	result, err := w.client.translate(ctx, ctxLines, []string{j.text}, nil)
	cancel()
	w.mu.Lock()
	s.active, s.cancel = nil, nil
	result = strings.TrimSpace(result)
	if err != nil || result == "" || j.epoch != s.epoch || w.sourceClosed || w.ctx.Err() != nil {
		return
	}
	s.stats.Delivered++
	r := InterimResult{Segment: j.segment, Version: j.version, Source: j.text, Japanese: result}
	onInterim := w.onInterim
	// 画面側はキューに積むだけなので、ロックを持ったまま呼んでも待たない。
	// ロック中に渡すことで、EndInterim の後に古い仮訳が届く隙間をなくす。
	onInterim(r)
}

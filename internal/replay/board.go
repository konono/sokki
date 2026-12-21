package replay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/konono/sokki/internal/summarizer"
	"github.com/konono/sokki/internal/transcript"
)

// 会議ボードの再生。保存済みの Claude の履歴 (対照) と同じ区間で、ローカルの AI に
// 会議ボードを作り直させる。各回に渡すのは、そのモデル自身の直前のボードと次の原文だけ。
//
// 区間の決め方:
//   - history: 履歴の各版に反映行の記録があれば、その位置ごとに 1 回ずつ更新する。
//   - rules:   記録が無ければ、録音時と同じ時間・行数の規則 (summarizer.DefaultConfig)
//     で更新位置を決め、最終版だけを比べる。

// BoardMode は区間の決め方。
const (
	BoardModeHistory = "history"
	BoardModeRules   = "rules"
)

// BoardOptions は再生の条件。
type BoardOptions struct {
	Provider summarizer.Provider
	// Config は更新の規則 (MaxChars・MinShrinkRatio・rules の間隔と行数・最終更新の上限)。
	Config summarizer.Config
}

// BoardStep は 1 回の更新。
type BoardStep struct {
	Step     int  `json:"step"`
	Target   int  `json:"target"`    // この回で反映したい行数 (次の行番号)
	From     int  `json:"from"`      // 渡した最初の行 (0 始まり)
	NewLines int  `json:"new_lines"` // 渡した行数 (前回までの失敗分を含む)
	Final    bool `json:"final"`
	// DurationMS は Summarize の所要時間。
	DurationMS float64 `json:"duration_ms"`
	// Error は失敗 (応答の不正・タイムアウト・短くなりすぎ) の理由。失敗時は反映位置を進めない。
	Error   string `json:"error,omitempty"`
	Applied int    `json:"applied"` // この回の後の反映済み行数
	Title   string `json:"title"`
	Topic   string `json:"topic"`
	Summary string `json:"summary"`
	Chars   int    `json:"summary_chars"`
}

// Board は比べる会議ボード 1 枚 (タイトル・今の話題・要約)。
type Board struct {
	Title   string `json:"title"`
	Topic   string `json:"topic"`
	Summary string `json:"summary"`
	// Applied は反映済みの行数。
	Applied int `json:"applied"`
}

// BoardRun は 1 会議の再生結果。
type BoardRun struct {
	Mode  string      `json:"mode"`
	Lines int         `json:"lines"`
	Steps []BoardStep `json:"steps"`
	// Local はローカルの AI の最終版、Reference は同じ区間の Claude の版 (履歴の最後)。
	Local     Board `json:"local"`
	Reference Board `json:"reference"`
	// Partial は Claude の反映が会議の途中まで (全件完了の評価と分けて数える)。
	Partial bool `json:"partial"`
	// Unapplied は最後まで反映できなかった行数 (0 が合格条件)。
	Unapplied int `json:"unapplied"`
	// FinalMS は最終更新の所要時間 (最終更新が無ければ -1)。
	FinalMS float64 `json:"final_ms"`
	// Completed は文字起こしに終了行があるか。
	Completed bool `json:"completed"`
}

// Comparable は、同じ範囲の有効な対照 (Claude の版) と比べられるかを返す。
// 比べられないときは理由を返す (比較用ファイルは作らず、採点対象から外す)。
func (r BoardRun) Comparable() (bool, string) {
	switch {
	case strings.TrimSpace(r.Reference.Summary) == "":
		return false, "対照 (Claude の履歴) がありません"
	case r.Unapplied > 0:
		return false, fmt.Sprintf("ローカルの AI が %d 行を反映できませんでした", r.Unapplied)
	case r.Mode == BoardModeHistory && r.Local.Applied != r.Reference.Applied:
		return false, fmt.Sprintf("反映位置が違います (%d / %d 行)", r.Local.Applied, r.Reference.Applied)
	case r.Mode == BoardModeRules && (!r.Completed || r.Local.Applied != r.Lines):
		return false, "反映位置の記録が無く、会議全体の最終版としても比べられません (未完了または未反映)"
	}
	return true, ""
}

// BoardSchedule は更新位置 (反映したい行数) の列と区間の決め方を返す。
// 最後の位置が最終更新 (final) かどうかも返す。
func BoardSchedule(t Transcript, history []Version, cfg summarizer.Config) (targets []int, mode string, lastIsFinal bool) {
	n := len(t.Lines)
	if historyUsable(history, n) {
		for _, v := range history {
			targets = append(targets, v.AppliedThrough)
		}
		return targets, BoardModeHistory, t.Completed && targets[len(targets)-1] == n
	}
	targets = ruleTargets(t.Lines, cfg)
	last := 0
	if len(targets) > 0 {
		last = targets[len(targets)-1]
	}
	// 終了時は未反映分がある場合だけ更新する (録音時と同じ)。
	if last < n {
		targets = append(targets, n)
		return targets, BoardModeRules, true
	}
	return targets, BoardModeRules, false
}

// historyUsable は履歴の反映行で区間を再現できるか (全版に記録があり、版ごとに必ず増え、
// 行数以内)。同じ反映行の版 (手動公開など) があれば、版ごとに 1 回の再生と回数が合わないので使わない。
func historyUsable(history []Version, n int) bool {
	if len(history) == 0 {
		return false
	}
	prev := 0
	for _, v := range history {
		if v.AppliedThrough <= prev || v.AppliedThrough > n {
			return false
		}
		prev = v.AppliedThrough
	}
	return true
}

// ruleTargets は録音時の規則 (summarizer.Worker.shouldRun) を会議の時刻で再現する。
// 生成時間とバックオフは含めない (失敗した行は次の回にまとめて渡す)。
func ruleTargets(lines []Line, cfg summarizer.Config) []int {
	if len(lines) == 0 {
		return nil
	}
	var targets []int
	end := lines[len(lines)-1].Offset
	var lastRun time.Duration
	applied, version, total := 0, 0, 0
	for t := time.Duration(0); t <= end; t += time.Second {
		for total < len(lines) && lines[total].Offset <= t {
			total++
		}
		newLines := total - applied
		if newLines <= 0 || version == 0 && newLines < 3 {
			continue
		}
		since := t - lastRun
		if since < cfg.MinInterval {
			continue
		}
		if newLines >= cfg.MinNewLines || since >= cfg.MaxInterval {
			targets = append(targets, total)
			applied, lastRun = total, t
			version++
		}
	}
	return targets
}

// ReplayBoard は会議ボードを作り直す。history は対照 (Claude) の履歴。
func ReplayBoard(ctx context.Context, t Transcript, history []Version, o BoardOptions) (BoardRun, error) {
	if o.Provider == nil {
		return BoardRun{}, fmt.Errorf("要約の provider が必要です")
	}
	cfg := o.Config
	targets, mode, lastIsFinal := BoardSchedule(t, history, cfg)
	run := BoardRun{Mode: mode, Lines: len(t.Lines), FinalMS: -1, Completed: t.Completed}
	var cur Board
	for i, target := range targets {
		if err := ctx.Err(); err != nil {
			return run, err
		}
		final := lastIsFinal && i == len(targets)-1
		step := BoardStep{Step: i + 1, Target: target, From: cur.Applied, NewLines: target - cur.Applied, Final: final}
		in := summarizer.Input{Title: cur.Title, Topic: cur.Topic, Summary: cur.Summary, MaxChars: cfg.MaxChars, Final: final}
		for _, l := range t.Lines[cur.Applied:target] {
			in.NewLines = append(in.NewLines, summarizer.Line{Index: l.Index, At: transcript.FormatOffset(l.Offset), Text: l.Text})
		}
		callCtx, cancel := ctx, context.CancelFunc(func() {})
		if final && cfg.FinalTimeout > 0 {
			callCtx, cancel = context.WithTimeout(ctx, cfg.FinalTimeout)
		}
		began := time.Now()
		out, err := o.Provider.Summarize(callCtx, in)
		cancel()
		step.DurationMS = float64(time.Since(began).Microseconds()) / 1000
		if err == nil {
			err = summarizer.CheckOutput(cur.Summary, out, cfg.MinShrinkRatio)
		}
		if err != nil {
			step.Error = err.Error()
		} else {
			// 返らなかった項目は前の値を保つ (録音時と同じ)。
			if s := strings.TrimSpace(out.Title); s != "" {
				cur.Title = s
			}
			if s := strings.TrimSpace(out.Topic); s != "" {
				cur.Topic = s
			}
			cur.Summary = strings.TrimSpace(out.Summary)
			cur.Applied = target
		}
		if final {
			run.FinalMS = step.DurationMS
		}
		step.Applied, step.Title, step.Topic, step.Summary = cur.Applied, cur.Title, cur.Topic, cur.Summary
		step.Chars = len([]rune(cur.Summary))
		run.Steps = append(run.Steps, step)
	}
	run.Local = cur
	if len(history) > 0 {
		last := history[len(history)-1]
		run.Reference = Board{Title: last.Title, Topic: last.Topic, Summary: last.Summary, Applied: last.AppliedThrough}
		if mode == BoardModeHistory && last.AppliedThrough < len(t.Lines) {
			run.Partial = true
		}
	}
	// 比べる範囲の終わり (history は Claude の最終反映位置、rules は全行)。
	want := len(t.Lines)
	if mode == BoardModeHistory && len(targets) > 0 {
		want = targets[len(targets)-1]
	}
	run.Unapplied = want - cur.Applied
	return run, nil
}

// BoardStats は件数と所要時間 (会議の中身を含まない)。
type BoardStats struct {
	Steps, Failed        int
	CallP50MS            float64
	CallP95MS            float64
	CallMaxMS            float64
	FinalMS              float64
	Unapplied            int
	LocalChars, RefChars int
}

// Summarize は件数と所要時間をまとめる。
func (r BoardRun) Summarize() BoardStats {
	st := BoardStats{Steps: len(r.Steps), FinalMS: r.FinalMS, Unapplied: r.Unapplied,
		LocalChars: len([]rune(r.Local.Summary)), RefChars: len([]rune(r.Reference.Summary))}
	var ms []float64
	for _, s := range r.Steps {
		if s.Error != "" {
			st.Failed++
		}
		ms = append(ms, s.DurationMS)
	}
	sort.Float64s(ms)
	st.CallP50MS, st.CallP95MS, st.CallMaxMS = pct(ms, 50), pct(ms, 95), pct(ms, 100)
	return st
}

// BlindID は会議 ID から比較用の匿名 ID を作る (日時やファイル名を採点者に見せない)。
func BlindID(meetingID string) string {
	sum := sha256.Sum256([]byte("sokki-replay-blind-v1:" + meetingID))
	return hex.EncodeToString(sum[:4])
}

// BlindPair は左右 (A/B) をランダムにした比較用の Markdown と、正解 (A がどちらか) を返す。
// 呼び出し側は Comparable で比べられることを確かめてから使う。
// 版・更新日時・ファイル名は含めない。左右は会議 ID のハッシュで決める (再実行しても同じ)。
func BlindPair(meetingID string, r BoardRun) (md string, aIsLocal bool) {
	sum := sha256.Sum256([]byte("sokki-replay-side-v1:" + meetingID))
	aIsLocal = sum[0]&1 == 1
	a, b := r.Reference, r.Local
	if aIsLocal {
		a, b = r.Local, r.Reference
	}
	var w strings.Builder
	fmt.Fprintf(&w, "# 会議ボードの比較 %s\n\n", BlindID(meetingID))
	if r.Mode == BoardModeHistory {
		fmt.Fprintf(&w, "同じ発言の範囲 (先頭から %d 行) から作った 2 つの会議ボードです。どちらが作ったかは伏せています。\n", r.Local.Applied)
	} else {
		fmt.Fprintf(&w, "会議全体 (%d 行) から作った 2 つの会議ボードの最終版です。どちらが作ったかは伏せています。\n", r.Lines)
	}
	for _, side := range []struct {
		name string
		b    Board
	}{{"A", a}, {"B", b}} {
		fmt.Fprintf(&w, "\n## %s\n\n- タイトル: %s\n- 今の話題: %s\n\n### 要約\n\n%s\n", side.name, oneLine(side.b.Title), oneLine(side.b.Topic), strings.TrimSpace(side.b.Summary))
	}
	return w.String(), aIsLocal
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

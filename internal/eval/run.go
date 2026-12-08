package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/konono/sokki/internal/proc"
)

// SampleRate は backend に渡す PCM のサンプルレート。
const SampleRate = 16000

// Transcriber は採点する backend (app の transcriber と同じ形)。
type Transcriber interface {
	Transcribe(ctx context.Context, pcm []int16, sampleRate int) (string, error)
}

// Result は 1 発話の採点結果。JSONL の 1 行になる。
type Result struct {
	ID         string   `json:"id"`
	Reference  string   `json:"ref"`
	Hypothesis string   `json:"hyp"`
	RefNorm    string   `json:"ref_norm"`
	HypNorm    string   `json:"hyp_norm"`
	RefChars   int      `json:"ref_chars"`
	Edits      Edits    `json:"edits"`
	AudioSec   float64  `json:"audio_sec"`
	ProcSec    float64  `json:"proc_sec"`
	Segments   int      `json:"segments,omitempty"` // 長い音声で区間検出が出した区間数
	Warnings   []string `json:"warnings,omitempty"` // 長い音声で一部の区間の推論が失敗した等
	Error      string   `json:"error,omitempty"`
}

// Options は Run の設定。
type Options struct {
	Backend   string // 表示用のラベル
	FFmpegBin string
	Out       io.Writer // 発話ごとの JSONL (nil なら書かない)
	Progress  io.Writer // 進捗表示 (nil なら表示しない)
	// RawLevel は --long で発話の音量をそろえず、録音時の音量のまま
	// つなぐ。小さい声を区間検出が拾えるかを測るために使う。
	RawLevel bool
	// Background は --long の音声全体に重ねる背景雑音 (16 kHz mono)。
	// 会議室の空調やキーボードなど、マイク収録時の雑音を模す。nil なら重ねない。
	Background []int16
	// BackgroundRMS は背景雑音の実効値 (0..1)。
	BackgroundRMS float64
	// BackgroundTag は背景雑音の条件名。条件が違う結果を対にしないよう ID に付ける。
	BackgroundTag string
}

// Run は items を順に認識して採点する。
//
// 音声の読込または認識に失敗した発話は Error 付きで記録し、仮説を空文字として
// 採点に含める (失敗を除外すると、落ちやすい backend ほど有利になるため)。
// 中断 (ctx の取消) と出力の書込失敗だけはエラーで止まる。
func Run(ctx context.Context, t Transcriber, items []Item, opt Options) (Summary, error) {
	units := make([]unit, len(items))
	for i, it := range items {
		units[i] = unit{ID: it.ID, Reference: it.Reference, Load: func(ctx context.Context) ([]int16, error) {
			return DecodeAudio(ctx, opt.FFmpegBin, it.AudioPath)
		}}
	}
	return runUnits(ctx, units, func(ctx context.Context, pcm []int16) (LongResult, error) {
		text, err := t.Transcribe(ctx, pcm, SampleRate)
		return LongResult{Text: text}, err
	}, opt)
}

// unit は採点の 1 単位 (発話、または発話をつないだ長い音声)。
type unit struct {
	ID        string
	Reference string
	Load      func(ctx context.Context) ([]int16, error)
}

// recognizeFunc は PCM を認識する。
type recognizeFunc func(ctx context.Context, pcm []int16) (LongResult, error)

func runUnits(ctx context.Context, units []unit, recognize recognizeFunc, opt Options) (Summary, error) {
	var results []Result
	enc := json.NewEncoder(io.Discard)
	if opt.Out != nil {
		enc = json.NewEncoder(opt.Out)
	}
	for i, u := range units {
		if err := ctx.Err(); err != nil {
			return Summarize(opt.Backend, results), err
		}
		r := Result{ID: u.ID, Reference: u.Reference}
		var hyp string
		pcm, err := u.Load(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return Summarize(opt.Backend, results), ctx.Err()
			}
			// 音声の読込失敗も backend の失敗と同じく全削除として数える
			// (読めない発話を除外すると母数が backend ごとにずれるため)。
			r.Error = "audio: " + err.Error()
		} else {
			r.AudioSec = float64(len(pcm)) / SampleRate
			start := time.Now()
			var got LongResult
			got, err = recognize(ctx, pcm)
			r.ProcSec = time.Since(start).Seconds()
			hyp, r.Segments, r.Warnings = got.Text, got.Segments, got.Warnings
			if err != nil {
				if ctx.Err() != nil {
					return Summarize(opt.Backend, results), ctx.Err()
				}
				r.Error = err.Error()
				hyp = ""
			}
		}
		r.score(hyp)
		results = append(results, r)
		if err := enc.Encode(r); err != nil {
			return Summarize(opt.Backend, results), err
		}
		if opt.Progress != nil {
			fmt.Fprintf(opt.Progress, "\r[%d/%d] %s", i+1, len(units), opt.Backend)
		}
	}
	if opt.Progress != nil {
		fmt.Fprintln(opt.Progress)
	}
	return Summarize(opt.Backend, results), nil
}

// score は仮説を正規化して正解と突き合わせる。
func (r *Result) score(hyp string) {
	r.Hypothesis = strings.TrimSpace(hyp)
	r.RefNorm = Normalize(r.Reference)
	r.HypNorm = Normalize(r.Hypothesis)
	r.RefChars = len([]rune(r.RefNorm))
	r.Edits = Align(r.RefNorm, r.HypNorm)
}

// External は sokki 外のツールが出した 1 発話分の認識結果 (JSONL の 1 行)。
type External struct {
	ID         string  `json:"id"`
	Hypothesis string  `json:"hyp"`
	AudioSec   float64 `json:"audio_sec"`
	ProcSec    float64 `json:"proc_sec"`
	Error      string  `json:"error,omitempty"`
}

// ScoreExternal は外部ツールの認識結果を Run と同じ規則で採点する。
//
// items の全発話がちょうど 1 回ずつ揃っていることを要求する
// (欠けた発話を黙って除くと、比較の母数が backend ごとにずれるため)。
// Error 付きの発話は Run と同じく全削除として数える。
func ScoreExternal(items []Item, ext []External) ([]Result, error) {
	byID := make(map[string]External, len(ext))
	for _, e := range ext {
		if e.ID == "" {
			return nil, fmt.Errorf("id のない認識結果があります")
		}
		if _, dup := byID[e.ID]; dup {
			return nil, fmt.Errorf("id %q の認識結果が重複しています", e.ID)
		}
		byID[e.ID] = e
	}
	results := make([]Result, 0, len(items))
	for _, it := range items {
		e, ok := byID[it.ID]
		if !ok {
			return nil, fmt.Errorf("id %q の認識結果がありません (%d/%d 件)", it.ID, len(ext), len(items))
		}
		delete(byID, it.ID)
		r := Result{ID: it.ID, Reference: it.Reference, AudioSec: e.AudioSec, ProcSec: e.ProcSec, Error: e.Error}
		hyp := e.Hypothesis
		if e.Error != "" {
			hyp = ""
		}
		r.score(hyp)
		results = append(results, r)
	}
	if len(byID) > 0 {
		for id := range byID {
			return nil, fmt.Errorf("データセットに無い id %q の認識結果があります", id)
		}
	}
	return results, nil
}

// ReadExternal は外部ツールの認識結果 JSONL を読む。
func ReadExternal(path string) ([]External, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []External
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e External
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// DecodeAudio は任意の音声ファイルを ffmpeg で 16 kHz mono s16le にする。
func DecodeAudio(ctx context.Context, ffmpegBin, path string) ([]int16, error) {
	cmd := proc.Command(ctx, ffmpegBin, "-nostdin", "-v", "error",
		"-i", path, "-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(SampleRate), "pipe:1")
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("音声を読み込めません (%s): %w %s", path, err, strings.TrimSpace(errBuf.String()))
	}
	pcm := make([]int16, out.Len()/2)
	if err := binary.Read(&out, binary.LittleEndian, pcm); err != nil {
		return nil, err
	}
	if len(pcm) == 0 {
		return nil, fmt.Errorf("音声が空です: %s", path)
	}
	return pcm, nil
}

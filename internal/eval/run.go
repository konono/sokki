package eval

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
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
	ID         string  `json:"id"`
	Reference  string  `json:"ref"`
	Hypothesis string  `json:"hyp"`
	RefNorm    string  `json:"ref_norm"`
	HypNorm    string  `json:"hyp_norm"`
	RefChars   int     `json:"ref_chars"`
	Edits      Edits   `json:"edits"`
	AudioSec   float64 `json:"audio_sec"`
	ProcSec    float64 `json:"proc_sec"`
	Error      string  `json:"error,omitempty"`
}

// Options は Run の設定。
type Options struct {
	Backend   string // 表示用のラベル
	FFmpegBin string
	Out       io.Writer // 発話ごとの JSONL (nil なら書かない)
	Progress  io.Writer // 進捗表示 (nil なら表示しない)
}

// Run は items を順に認識して採点する。
//
// 音声の読込または認識に失敗した発話は Error 付きで記録し、仮説を空文字として
// 採点に含める (失敗を除外すると、落ちやすい backend ほど有利になるため)。
// 中断 (ctx の取消) と出力の書込失敗だけはエラーで止まる。
func Run(ctx context.Context, t Transcriber, items []Item, opt Options) (Summary, error) {
	var results []Result
	enc := json.NewEncoder(io.Discard)
	if opt.Out != nil {
		enc = json.NewEncoder(opt.Out)
	}
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return Summarize(opt.Backend, results), err
		}
		r := Result{ID: it.ID, Reference: it.Reference}
		var hyp string
		pcm, err := DecodeAudio(ctx, opt.FFmpegBin, it.AudioPath)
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
			hyp, err = t.Transcribe(ctx, pcm, SampleRate)
			r.ProcSec = time.Since(start).Seconds()
			if err != nil {
				if ctx.Err() != nil {
					return Summarize(opt.Backend, results), ctx.Err()
				}
				r.Error = err.Error()
				hyp = ""
			}
		}
		r.Hypothesis = strings.TrimSpace(hyp)
		r.RefNorm = Normalize(r.Reference)
		r.HypNorm = Normalize(r.Hypothesis)
		r.RefChars = len([]rune(r.RefNorm))
		r.Edits = Align(r.RefNorm, r.HypNorm)
		results = append(results, r)
		if err := enc.Encode(r); err != nil {
			return Summarize(opt.Backend, results), err
		}
		if opt.Progress != nil {
			fmt.Fprintf(opt.Progress, "\r[%d/%d] %s", i+1, len(items), opt.Backend)
		}
	}
	if opt.Progress != nil {
		fmt.Fprintln(opt.Progress)
	}
	return Summarize(opt.Backend, results), nil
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

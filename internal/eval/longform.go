package eval

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Group は発話をつないで作る長い音声 1 本分。会議のように話の途中で
// 短い間や長い間が入る音声を、正解付きのまま自動で作るために使う。
type Group struct {
	ID    string
	Parts []Item
	Gaps  []time.Duration // Gaps[i] は Parts[i+1] の前に入れる無音
}

// gapChoices は発話間の間 (ま)。既定の無音判定 (0.7 秒) より短い間を含め、
// 区間検出が複数の発話を 1 区間にまとめる場合と分ける場合の両方を作る。
var gapChoices = []time.Duration{
	300 * time.Millisecond, 500 * time.Millisecond,
	1000 * time.Millisecond, 2000 * time.Millisecond,
}

const (
	leadSilence  = 500 * time.Millisecond
	trailSilence = 1500 * time.Millisecond
	// noiseAmp は全体に足す白色雑音の振幅 (約 -60 dBFS)。完全な無音は実機に無く、
	// 区間検出の雑音床推定が実機と違う動きになるのを避ける。
	noiseAmp = 32
	// rawNoiseAmp は音量をそろえないとき (RawLevel) の白色雑音の振幅 (約 -85 dBFS)。
	// 小さい声の録音は自身の背景雑音も小さい (FLEURS の小さい発話は約 -88 dBFS)。
	// noiseAmp を足すと小さい声が雑音に埋もれ、Loopback 経由の会議音声とかけ離れる。
	rawNoiseAmp = 2
	// targetLevel は発話の音量をそろえる目標 (フレーム RMS の 90 パーセンタイル、
	// FLEURS 日本語 test の中央値に相当)。FLEURS には録音レベルが極端に低い
	// 発話 (約 -55 dBFS) が 1 割ほどあり、そのままつなぐと区間検出の閾値を
	// 下回って丸ごと落ちる。会議アプリは話者の音量を自動調整するため、
	// 評価では音量をそろえてから区間検出・確定処理・後処理の違いを見る。
	targetLevel = 0.1
	maxGain     = 100.0 // 40 dB
)

// BuildGroups は items を先頭から size 件ずつつなぐ。末尾の端数も 1 本にする。
// 間の長さは seed から決まるため、同じ入力なら毎回同じ音声になる。
//
// 正解文が同じ発話は最初の 1 件だけ使う。FLEURS は同じ文を複数の話者が
// 読んでおり、続けてつなぐと「同じ文の繰り返し」になって、sokki の重複抑制が
// 正しく消した分まで誤りとして数えてしまうため。
func BuildGroups(items []Item, size int, seed uint64) ([]Group, error) {
	if size < 2 {
		return nil, fmt.Errorf("つなぐ発話数は 2 以上にしてください: %d", size)
	}
	seen := make(map[string]bool, len(items))
	unique := make([]Item, 0, len(items))
	for _, it := range items {
		key := Normalize(it.Reference)
		// 正解が空の音声 (雑音だけの素材) は文が重複しているわけではないので残す。
		if key != "" && seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, it)
	}
	items = unique
	rng := rand.New(rand.NewPCG(seed, 0x736f6b6b69))
	var groups []Group
	for start := 0; start < len(items); start += size {
		end := min(start+size, len(items))
		g := Group{Parts: items[start:end]}
		for i := 1; i < len(g.Parts); i++ {
			g.Gaps = append(g.Gaps, gapChoices[rng.IntN(len(gapChoices))])
		}
		g.ID = groupID(len(groups), size, seed, g.Parts)
		groups = append(groups, g)
	}
	return groups, nil
}

// Reference は発話の正解を順につないだもの。
func (g Group) Reference() string {
	refs := make([]string, len(g.Parts))
	for i, p := range g.Parts {
		refs[i] = p.Reference
	}
	return strings.Join(refs, " ")
}

// Assemble は発話の音声を間の無音とともにつなぎ、弱い雑音を足す。
func (g Group) Assemble(load func(Item) ([]int16, error), seed uint64, raw bool) ([]int16, error) {
	samples := func(d time.Duration) int { return int(d.Seconds() * SampleRate) }
	pcm := make([]int16, samples(leadSilence))
	for i, p := range g.Parts {
		if i > 0 {
			pcm = append(pcm, make([]int16, samples(g.Gaps[i-1]))...)
		}
		audio, err := load(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.ID, err)
		}
		if !raw {
			audio = normalizeLevel(audio)
		}
		pcm = append(pcm, audio...)
	}
	pcm = append(pcm, make([]int16, samples(trailSilence))...)
	rng := rand.New(rand.NewPCG(seed, uint64(len(pcm))))
	amp := noiseAmp
	if raw {
		amp = rawNoiseAmp
	}
	for i, v := range pcm {
		n := int(v) + rng.IntN(2*amp+1) - amp
		pcm[i] = int16(max(-32768, min(32767, n)))
	}
	return pcm, nil
}

// LongResult は長い音声 1 本の認識結果。
type LongResult struct {
	Text     string
	Segments int      // 区間検出が出した区間数
	Warnings []string // 一部区間の推論失敗など (Text は成功した区間だけで作る)
}

// LongRecognizer は長い音声を録音時と同じ経路で認識する。
type LongRecognizer func(ctx context.Context, pcm []int16) (LongResult, error)

// RunLong は groups をつないだ音声で採点する。採点規則は Run と同じ。
func RunLong(ctx context.Context, recognize LongRecognizer, groups []Group, seed uint64, opt Options) (Summary, error) {
	units := make([]unit, len(groups))
	for i, g := range groups {
		id := g.ID
		if opt.RawLevel {
			// 音量をそろえた結果とは音声が違うので、対にして比べられないよう ID を分ける。
			id += "-raw"
		}
		if len(opt.Background) > 0 {
			id += "-bg" + opt.BackgroundTag
		}
		units[i] = unit{ID: id, Reference: g.Reference(), Load: func(ctx context.Context) ([]int16, error) {
			pcm, err := g.Assemble(func(it Item) ([]int16, error) {
				return DecodeAudio(ctx, opt.FFmpegBin, it.AudioPath)
			}, seed+uint64(i), opt.RawLevel)
			if err != nil || len(opt.Background) == 0 {
				return pcm, err
			}
			return MixBackground(pcm, opt.Background, opt.BackgroundRMS, i*7919*SampleRate/10), nil
		}}
	}
	return runUnits(ctx, units, recognizeFunc(recognize), opt)
}

// normalizeLevel は発話のフレーム RMS の 90 パーセンタイルが targetLevel に
// なるよう音量をそろえる。増幅は maxGain まで、ピークが飽和しない範囲に抑える。
func normalizeLevel(audio []int16) []int16 {
	const frame = 320
	var levels []float64
	peak := 0.0
	for off := 0; off+frame <= len(audio); off += frame {
		sum := 0.0
		for _, v := range audio[off : off+frame] {
			f := float64(v) / 32768
			sum += f * f
		}
		levels = append(levels, math.Sqrt(sum/frame))
	}
	for _, v := range audio {
		peak = math.Max(peak, math.Abs(float64(v)/32768))
	}
	if len(levels) == 0 || peak == 0 {
		return audio
	}
	slices.Sort(levels)
	p90 := levels[int(0.9*float64(len(levels)-1))]
	if p90 <= 0 {
		return audio
	}
	gain := math.Min(targetLevel/p90, maxGain)
	gain = math.Min(gain, 0.98/peak)
	out := make([]int16, len(audio))
	for i, v := range audio {
		out[i] = int16(math.Round(float64(v) * gain))
	}
	return out
}

// groupID は組み立て条件 (つなぐ数・種・元発話の並び) を含む ID を作る。
// report は ID でペアを作るため、条件が違う (= 音声が違う) 結果どうしは
// 発話集合の不一致として既定では比較されない。
func groupID(index, size int, seed uint64, parts []Item) string {
	h := fnv.New32a()
	for _, p := range parts {
		h.Write([]byte(p.ID))
		h.Write([]byte{0})
	}
	return fmt.Sprintf("long%03d-n%d-s%d-%08x", index, size, seed, h.Sum32())
}

// MixBackground は bg を繰り返しながら pcm 全体に重ねる。bg は実効値が rms に
// なるよう音量を合わせる。offset は bg の読み始め位置 (音声ごとに変えて同じ
// 雑音の区間ばかり重ならないようにする)。
func MixBackground(pcm, bg []int16, rms float64, offset int) []int16 {
	if len(bg) == 0 || rms <= 0 {
		return pcm
	}
	var sum float64
	for _, v := range bg {
		f := float64(v) / 32768
		sum += f * f
	}
	cur := math.Sqrt(sum / float64(len(bg)))
	if cur == 0 {
		return pcm
	}
	gain := rms / cur
	out := make([]int16, len(pcm))
	for i, v := range pcm {
		n := float64(v) + gain*float64(bg[(offset+i)%len(bg)])
		out[i] = int16(max(-32768, min(32767, math.Round(n))))
	}
	return out
}

// BackgroundTag は背景雑音の条件を結果の ID に付ける名前にする (ファイル名・内容のハッシュ・音量)。
// 別のディレクトリにある同じ名前のファイルでも、内容が違えば別の ID になり、
// 違う音声どうしを対にして比べないようにする。
func BackgroundTag(name string, pcm []int16, levelDBFS float64) string {
	h := sha256.New()
	buf := make([]byte, 2)
	for _, v := range pcm {
		binary.LittleEndian.PutUint16(buf, uint16(v))
		h.Write(buf)
	}
	return fmt.Sprintf("%s-%x%g", name, h.Sum(nil)[:4], levelDBFS)
}

package eval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"sort"
	"strings"
)

// Summary は 1 backend の集計。
type Summary struct {
	Backend  string
	N        int
	Failed   int
	Warned   int // 警告 (一部区間の推論失敗等) のあった単位の数
	RefChars int
	Edits    Edits
	AudioSec float64
	ProcSec  float64
}

// CER はコーパス全体の文字誤り率 (編集数の合計 / 正解文字数の合計)。
func (s Summary) CER() float64 {
	if s.RefChars == 0 {
		return 0
	}
	return float64(s.Edits.Total()) / float64(s.RefChars)
}

// RTF は処理時間 / 音声長。1 未満なら実時間より速い。
func (s Summary) RTF() float64 {
	if s.AudioSec == 0 {
		return 0
	}
	return s.ProcSec / s.AudioSec
}

// Summarize は発話ごとの結果を集計する。
func Summarize(backend string, results []Result) Summary {
	s := Summary{Backend: backend, N: len(results)}
	for _, r := range results {
		if r.Error != "" {
			s.Failed++
		}
		if len(r.Warnings) > 0 {
			s.Warned++
		}
		s.RefChars += r.RefChars
		s.Edits.Substitutions += r.Edits.Substitutions
		s.Edits.Deletions += r.Edits.Deletions
		s.Edits.Insertions += r.Edits.Insertions
		s.AudioSec += r.AudioSec
		s.ProcSec += r.ProcSec
	}
	return s
}

// FormatSummaries は集計を表にする。
func FormatSummaries(sums []Summary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-20s %5s %6s %6s %8s %7s %7s %7s %7s\n",
		"backend", "N", "failed", "warned", "CER", "sub", "del", "ins", "RTF")
	for _, s := range sums {
		fmt.Fprintf(&b, "%-20s %5d %6d %6d %7.2f%% %7d %7d %7d %7.3f\n",
			s.Backend, s.N, s.Failed, s.Warned, 100*s.CER(),
			s.Edits.Substitutions, s.Edits.Deletions, s.Edits.Insertions, s.RTF())
	}
	return b.String()
}

// ReadResults は Run が書いた JSONL を読む。
func ReadResults(path string) ([]Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return decodeResults(f, path)
}

func decodeResults(r io.Reader, name string) ([]Result, error) {
	var out []Result
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var res Result
		if err := json.Unmarshal(sc.Bytes(), &res); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, line, err)
		}
		if res.ID == "" {
			return nil, fmt.Errorf("%s:%d: id がありません", name, line)
		}
		out = append(out, res)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s に結果がありません", name)
	}
	if id := duplicateID(out); id != "" {
		return nil, fmt.Errorf("%s: id %q が重複しています", name, id)
	}
	return out, nil
}

func duplicateID(rs []Result) string {
	seen := make(map[string]bool, len(rs))
	for _, r := range rs {
		if seen[r.ID] {
			return r.ID
		}
		seen[r.ID] = true
	}
	return ""
}

// Comparison は 2 backend の対応のある比較。
type Comparison struct {
	A, B       Summary
	Paired     int // 両方にある発話数
	OnlyA      int // A にだけある発話数 (partial 指定時のみ 0 以外)
	OnlyB      int
	Incomplete bool    // 途中で止まった結果 (.partial) を含む
	Diff       float64 // CER(B) - CER(A)。負なら B が良い
	Low, High  float64 // Diff の 95% ブートストラップ区間
	BetterB    int     // B の編集数が少ない発話数
	BetterA    int
	Iterations int
}

// Significant は 95% 区間が 0 をまたがないか。
func (c Comparison) Significant() bool { return c.Low > 0 || c.High < 0 }

// Compare は同じ発話の組で、CER の差とその 95% 区間 (発話単位の paired bootstrap) を求める。
//
// 発話ごとの難しさの差を打ち消すため、同じ発話の組を一緒に再標本化する。
// 両者の発話集合が一致しない場合はエラーにする (途中で止まった結果の一部だけで
// 「有意」と判定するのを防ぐ)。partial が true のときだけ共通部分で比べる。
func Compare(nameA string, a []Result, nameB string, b []Result, iterations int, seed uint64, partial bool) (Comparison, error) {
	if iterations < 100 {
		return Comparison{}, fmt.Errorf("ブートストラップ回数は 100 以上にしてください: %d", iterations)
	}
	for name, rs := range map[string][]Result{nameA: a, nameB: b} {
		if id := duplicateID(rs); id != "" {
			return Comparison{}, fmt.Errorf("%s: id %q が重複しています", name, id)
		}
	}
	byID := make(map[string]Result, len(b))
	for _, r := range b {
		byID[r.ID] = r
	}
	var pa, pb []Result
	for _, r := range a {
		if rb, ok := byID[r.ID]; ok {
			if rb.RefNorm != r.RefNorm {
				return Comparison{}, fmt.Errorf("%s の正解が一致しません (別のデータセットの結果ではありませんか)", r.ID)
			}
			pa, pb = append(pa, r), append(pb, rb)
		}
	}
	if len(pa) == 0 {
		return Comparison{}, fmt.Errorf("共通の発話がありません")
	}
	onlyA, onlyB := len(a)-len(pa), len(b)-len(pb)
	if !partial && (onlyA > 0 || onlyB > 0) {
		return Comparison{}, fmt.Errorf(
			"発話集合が一致しません (%s %d 件 / %s %d 件 / 共通 %d 件)。途中で止まった結果ではありませんか。"+
				"共通部分だけで比べる場合は --partial を指定してください", nameA, len(a), nameB, len(b), len(pa))
	}
	c := Comparison{
		A: Summarize(nameA, pa), B: Summarize(nameB, pb),
		Paired: len(pa), OnlyA: onlyA, OnlyB: onlyB, Iterations: iterations,
	}
	c.Diff = c.B.CER() - c.A.CER()
	for i := range pa {
		switch ea, eb := pa[i].Edits.Total(), pb[i].Edits.Total(); {
		case eb < ea:
			c.BetterB++
		case ea < eb:
			c.BetterA++
		}
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	diffs := make([]float64, iterations)
	for k := range diffs {
		var chars, ea, eb int
		for range pa {
			j := rng.IntN(len(pa))
			chars += pa[j].RefChars
			ea += pa[j].Edits.Total()
			eb += pb[j].Edits.Total()
		}
		if chars > 0 {
			diffs[k] = float64(eb-ea) / float64(chars)
		}
	}
	sort.Float64s(diffs)
	at := func(q float64) float64 { return diffs[int(q*float64(iterations-1))] }
	c.Low, c.High = at(0.025), at(0.975)
	return c, nil
}

// FormatComparison は比較結果を文章にする。
func FormatComparison(c Comparison) string {
	verdict := "差は誤差の範囲 (95% 区間が 0 をまたぐ)"
	if c.Significant() {
		better := c.A.Backend
		if c.Diff < 0 {
			better = c.B.Backend
		}
		verdict = better + " が有意に良い (95% 区間が 0 をまたがない)"
	}
	partial := ""
	if c.OnlyA > 0 || c.OnlyB > 0 || c.Incomplete {
		partial = fmt.Sprintf("  注意: 部分比較 (%s のみ %d 件、%s のみ %d 件を除外", c.A.Backend, c.OnlyA, c.B.Backend, c.OnlyB)
		if c.Incomplete {
			partial += "。途中で止まった結果を含む"
		}
		partial += ")\n"
	}
	return partial + fmt.Sprintf(
		"%s vs %s (共通 %d 発話)\n  CER: %.2f%% vs %.2f%%  差(B-A) %+.2f pt  95%%区間 [%+.2f, %+.2f] pt\n  発話ごとに良かった方: %s %d / %s %d / 同点 %d\n  判定: %s\n",
		c.A.Backend, c.B.Backend, c.Paired,
		100*c.A.CER(), 100*c.B.CER(), 100*c.Diff, 100*c.Low, 100*c.High,
		c.A.Backend, c.BetterA, c.B.Backend, c.BetterB, c.Paired-c.BetterA-c.BetterB,
		verdict)
}

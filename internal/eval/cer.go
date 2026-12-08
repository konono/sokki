// Package eval は認識 backend を正解付き音声で採点する。
//
// 指標は文字誤り率 (CER)。日本語は単語境界が無いため、
// 正規化した文字列どうしの編集距離を正解の文字数で割る。
package eval

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Normalize は採点前の表記ゆれを揃える。
//
// NFKC で全角英数・半角カナを統一し、英字を小文字にし、
// 句読点・記号・空白を除く。backend によって句読点の有無が違う
// (ReazonSpeech は句読点を出さない) ため、文字の中身だけを比べる。
// 漢数字と算用数字、漢字とかなの違いは揃えない。
func Normalize(s string) string {
	s = norm.NFKC.String(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// Edits は ref を hyp に直すのに必要な操作数。
type Edits struct {
	Substitutions int `json:"sub"`
	Deletions     int `json:"del"`
	Insertions    int `json:"ins"`
}

// Total は編集距離。
func (e Edits) Total() int { return e.Substitutions + e.Deletions + e.Insertions }

// Align は rune 単位の編集距離と、その内訳を返す。
func Align(ref, hyp string) Edits {
	r, h := []rune(ref), []rune(hyp)
	type cell struct {
		cost          int
		sub, del, ins int
	}
	prev := make([]cell, len(h)+1)
	cur := make([]cell, len(h)+1)
	for j := range prev {
		prev[j] = cell{cost: j, ins: j}
	}
	for i := 1; i <= len(r); i++ {
		cur[0] = cell{cost: i, del: i}
		for j := 1; j <= len(h); j++ {
			if r[i-1] == h[j-1] {
				cur[j] = prev[j-1]
				continue
			}
			best := prev[j-1]
			best.cost++
			best.sub++
			if d := prev[j]; d.cost+1 < best.cost {
				best = d
				best.cost++
				best.del++
			}
			if in := cur[j-1]; in.cost+1 < best.cost {
				best = in
				best.cost++
				best.ins++
			}
			cur[j] = best
		}
		prev, cur = cur, prev
	}
	last := prev[len(h)]
	return Edits{Substitutions: last.sub, Deletions: last.del, Insertions: last.ins}
}

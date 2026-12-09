package transcript

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Replacement は認識結果の表記を置き換える 1 件 (From → To)。
type Replacement struct {
	From string
	To   string
}

// Replacer は確定・暫定の文字列に置換辞書を当てる。nil の Replacer は何もしない。
//
//   - 置換は 1 回の走査で行い、置換後の文字列をさらに置換しない (A→B, B→C でも A は B のまま)。
//   - 同じ位置で複数の From が当てはまる場合は長い方を優先する
//     (「クバネティスクラスタ」と「クバネティス」の両方があれば前者)。
//   - 大文字・小文字や全角・半角は区別する (書いたとおりに一致したときだけ置換する)。
type Replacer struct {
	r *strings.Replacer
}

// NewReplacer は置換辞書を検証して Replacer を作る。空の辞書なら nil を返す。
func NewReplacer(entries []Replacement) (*Replacer, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(entries))
	sorted := slices.Clone(entries)
	for i, e := range sorted {
		if strings.TrimSpace(e.From) == "" {
			return nil, fmt.Errorf("置換辞書の %d 件目: from が空です", i+1)
		}
		if seen[e.From] {
			return nil, fmt.Errorf("置換辞書の from %q が重複しています", e.From)
		}
		seen[e.From] = true
	}
	// strings.Replacer は同じ位置では引数の順に照合するため、長い From を先にする。
	slices.SortStableFunc(sorted, func(a, b Replacement) int {
		return cmp.Compare(len(b.From), len(a.From))
	})
	pairs := make([]string, 0, 2*len(sorted))
	for _, e := range sorted {
		pairs = append(pairs, e.From, e.To)
	}
	return &Replacer{r: strings.NewReplacer(pairs...)}, nil
}

// Apply は置換辞書を当てた文字列を返す。
func (r *Replacer) Apply(text string) string {
	if r == nil {
		return text
	}
	return r.r.Replace(text)
}

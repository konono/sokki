package transcript

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/konono/sokki/internal/glossary"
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
//   - 用語集 (glossary) があれば、置換のあとに当てる (読みが近い用語も直す)。
type Replacer struct {
	r *strings.Replacer
	g *glossary.Glossary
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

// NewReplacerWithGlossary は NewReplacer と同じで、置換のあとに用語集 g (nil 可) も当てる。
// 置換辞書も用語集も空なら nil を返す。
func NewReplacerWithGlossary(entries []Replacement, g *glossary.Glossary) (*Replacer, error) {
	r, err := NewReplacer(entries)
	if err != nil || g == nil {
		return r, err
	}
	if r == nil {
		r = &Replacer{}
	}
	r.g = g
	return r, nil
}

// Apply は置換辞書と用語集を当てた文字列を返す。
func (r *Replacer) Apply(text string) string {
	if r == nil {
		return text
	}
	if r.r != nil {
		text = r.r.Replace(text)
	}
	return r.g.Correct(text)
}

// Package glossary は用語集 (表記と読みの一覧) を使って、認識結果の用語を正しい表記に直す。
//
// 置換辞書 (from → to の完全一致) と違い、読みが少しずれた認識結果も直せる
// (「クバネティス」「クーバネティス」→ Kubernetes、「メタルエルビー」→ MetalLB)。
//
// 方式:
//   - 認識結果を「カタカナ・英数字のかたまり」に分ける (ひらがな・漢字・記号で区切る)。
//     英数字とカタカナの間の空白 1 つはつなげる (「Red Hat ブース」)。
//   - 英数字はアルファベットの読みに直して比べる (LB → エルビー)。用語の表記そのもの
//     (NVIDIA など) が出てきたら、その用語の読みを使う。
//   - 読みを拍に分け、重み付きの編集距離で比べる。シ/チ、フ/プ のような近い音、
//     長音・促音の有無は安く数える。先頭の拍の違いは高く数える (エンディング → ペンディング を防ぐ)。
//   - 読みの拍数で許す距離を決める: 3 拍以下は完全一致のみ、4 拍は 0.5、5〜7 拍は 1.0、8 拍以上は 2.0。
//   - 略語 (英大文字・数字だけの用語) と、英単語を含むかたまりは完全一致のみ。
//   - 実在の語 (guard。「スケジュール」「パイロット」など) は読みが近くても置き換えない。
//     keep に書いた語は、読みと完全に一致しても置き換えない (利用者が止めたい語)。
//   - かたまりの先頭・途中が 5 拍以上の読みと完全に一致すれば、そこだけ置き換える
//     (「クバネティスクラスター」→「Kubernetesクラスター」、「ウィズレッドハット」→「ウィズRed Hat」)。
//     4 拍以下の読みは普通の語の一部と重なりやすいので、かたまり全体との一致だけに使う。
package glossary

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Term は用語集の 1 語: 正しい表記と、その読み (カタカナ・ひらがな・英数字混じり)。
type Term struct {
	Term     string
	Readings []string
}

// Change は Correct が行った置き換え 1 件 (テスト・調査用)。
type Change struct {
	From, To, How string
}

type entry struct {
	term  string
	morae []string
}

// Glossary は用語集から作った照合用の索引。nil の Glossary は何もしない。
type Glossary struct {
	guard        map[string]bool   // 読みが近いだけなら置き換えない語
	keep         map[string]bool   // どの方法でも置き換えない語
	termsNorm    map[string]bool   // 表記 (小文字・空白なし)。そのまま出てきたら触らない
	alnum        map[string]string // 英数字だけの表記 → 用語 (LLMD → llm-d)
	asciiReading map[string]string // 英単語の用語 (小文字) → 読み (nvidia → エヌビディア)
	exact        map[string]string // 読み → 用語
	hiraKeys     map[string]bool   // ひらがなで書いた読み (カタカナにしたもの)
	entries      []entry
	byBigram     map[[2]string][]int
	maxMorae     int // 読みの最大拍数 (途中一致の探索範囲)
}

// minInnerMorae は、かたまりの途中で読みと完全に一致した部分だけを直すときの、読みの最短拍数。
// 4 拍以下の読みは別の語の一部と重なりやすい (「ワークロード」の中の「クロード」、
// 「スモールスタート」の中の「ルスター」) ので使わない。
const minInnerMorae = 5

var (
	reAcronym     = regexp.MustCompile(`^[A-Z0-9\-]{2,8}$`)
	reASCIIWord   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{3,}$`)
	reTermParts   = regexp.MustCompile(`[ァ-ヴー]+|[A-Za-z0-9][A-Za-z0-9.]*`)
	reToken       = regexp.MustCompile(`(?s)[ァ-ヴー]+|[A-Za-z0-9](?:[A-Za-z0-9.]*[A-Za-z0-9])?|[ぁ-ゖー]+| |.`)
	reNotAlnum    = regexp.MustCompile(`[^a-z0-9]`)
	reNotLetters  = regexp.MustCompile(`[^A-Za-z]`)
	reSpace       = regexp.MustCompile(`\s`)
	reAlnum       = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9.]*`)
	reDigitOrMark = regexp.MustCompile(`[^A-Za-z]`)
)

// New は用語集を作る。同じ読みが複数の用語にあれば、先に書いた用語を使う。
// guard は読みが近くても置き換えない実在の語、keep は読みと完全に一致しても置き換えない語。
// 用語が無ければ nil を返す。2 拍以下の読みは誤りが多いので使わない。
// 読みの中の英字はアルファベットの読みにして比べる (ハイパーV → ハイパーブイ)。
func New(terms []Term, guard, keep []string) *Glossary {
	if len(terms) == 0 {
		return nil
	}
	g := &Glossary{
		guard:        make(map[string]bool, len(guard)),
		keep:         make(map[string]bool, len(keep)),
		termsNorm:    map[string]bool{},
		alnum:        map[string]string{},
		asciiReading: map[string]string{},
		exact:        map[string]string{},
		hiraKeys:     map[string]bool{},
		byBigram:     map[[2]string][]int{},
	}
	for _, w := range guard {
		g.guard[w] = true
	}
	for _, w := range keep {
		g.keep[normalizeWidth(w)] = true
	}
	setDefault := func(m map[string]string, k, v string) {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	for _, t := range terms {
		term := t.Term
		g.termsNorm[reSpace.ReplaceAllString(strings.ToLower(term), "")] = true
		if isASCII(term) {
			setDefault(g.alnum, reNotAlnum.ReplaceAllString(strings.ToLower(term), ""), term)
		}
		if reASCIIWord.MatchString(term) && len(t.Readings) > 0 {
			setDefault(g.asciiReading, strings.ToLower(term), toKatakana(normalize(t.Readings[0])))
		}
		// 英数字を含む表記は、表記をアルファベット読みにしたものも読みとして使う (KVキャッシュ → ケーブイキャッシュ)
		if parts := reTermParts.FindAllString(norm.NFKC.String(term), -1); hasAlnumPart(parts) {
			var b strings.Builder
			for _, p := range parts {
				if isASCII(p[:1]) {
					b.WriteString(letterReading(p))
				} else {
					b.WriteString(p)
				}
			}
			if dk := b.String(); !isASCII(dk) && len(morae(dk)) >= 3 {
				setDefault(g.exact, dk, term)
			}
		}
		// カタカナの用語そのものも読みとして持つ (途中一致で、短い読みが用語の一部に当たるのを防ぐ。
		// 「テレメトリーデータ」のテレメトリーを、読み「テレメトリ」で直さない)
		// カタカナの用語は、読みが近い認識結果も直す (「リサインメント」→「リファインメント」)
		if nt := normalize(term); isAllKatakana(nt) {
			setDefault(g.exact, nt, term)
			ms := morae(nt)
			g.maxMorae = max(g.maxMorae, len(ms))
			g.entries = append(g.entries, entry{term, ms})
		}
		for _, r := range t.Readings {
			r = reAlnum.ReplaceAllStringFunc(normalize(r), func(c string) string {
				if strings.ContainsFunc(c, unicode.IsLetter) {
					return letterReading(c)
				}
				return c
			})
			k := toKatakana(r)
			ms := morae(k)
			if len(ms) <= 2 {
				continue
			}
			if k != r {
				g.hiraKeys[k] = true
			}
			setDefault(g.exact, k, term)
			g.maxMorae = max(g.maxMorae, len(ms))
			if !reAcronym.MatchString(term) {
				g.entries = append(g.entries, entry{term, ms})
			}
		}
	}
	for idx, e := range g.entries {
		for _, bg := range bigrams(e.morae) {
			g.byBigram[bg] = append(g.byBigram[bg], idx)
		}
	}
	return g
}

// Correct は text の用語を用語集の表記に直す。
func (g *Glossary) Correct(text string) string {
	out, _ := g.correct(text, false)
	return out
}

// CorrectWithChanges は Correct と同じで、行った置き換えも返す。
func (g *Glossary) CorrectWithChanges(text string) (string, []Change) {
	return g.correct(text, true)
}

func (g *Glossary) correct(text string, logging bool) (string, []Change) {
	if g == nil || text == "" {
		return text, nil
	}
	var log *[]Change
	var changes []Change
	if logging {
		log = &changes
	}
	toks := reToken.FindAllString(normalizeWidth(text), -1)
	var out strings.Builder
	for i := 0; i < len(toks); {
		t := toks[i]
		switch kindOf(t) {
		case 'h':
			out.WriteString(g.correctHiragana(t, log))
			i++
			continue
		case 'o':
			out.WriteString(t)
			i++
			continue
		}
		// カタカナ・英数字の連続 (英数字とカタカナの間の空白 1 つはつなげる)
		j := i
		var parts []string
		for j < len(toks) {
			tj := toks[j]
			if k := kindOf(tj); k == 'k' || k == 'a' {
				parts = append(parts, tj)
				j++
			} else if tj == " " && j+1 < len(toks) && len(parts) > 0 {
				next := kindOf(toks[j+1])
				last := kindOf(parts[len(parts)-1])
				if (next == 'k' || next == 'a') && (last == 'k') != (next == 'k') {
					parts = append(parts, " ")
					j++
				} else {
					break
				}
			} else {
				break
			}
		}
		out.WriteString(g.correctRun(parts, log))
		i = j
	}
	return out.String(), changes
}

func (g *Glossary) correctHiragana(t string, log *[]Change) string {
	if g.keep[t] {
		return t
	}
	k := []rune(toKatakana(t))
	for n := len(k); n > 2; n-- {
		r := []rune(t)
		if head := string(k[:n]); g.hiraKeys[head] && !g.keep[string(r[:n])] {
			return rep(log, string(r[:n]), g.exact[head], "hira") + string(r[n:])
		}
	}
	return t
}

func (g *Glossary) correctRun(parts []string, log *[]Change) string {
	raw := strings.Join(parts, "")
	if g.keep[raw] {
		return raw
	}
	if isASCII(raw) {
		// 英数字だけのかたまりは、記号・大小文字だけが違う用語なら直す (LLMD → llm-d、NFSV4 → NFSv4)。
		// 大文字・小文字だけが違う普通の英単語 (teams → Teams) は、英語の文を変えないよう直さない。
		k := reNotAlnum.ReplaceAllString(strings.ToLower(raw), "")
		term, ok := g.alnum[k]
		if !ok || len(k) < 4 || term == raw {
			return raw
		}
		if strings.EqualFold(raw, term) && !reDigitOrMark.MatchString(raw) {
			return raw
		}
		return rep(log, raw, term, "alnum")
	}
	if g.termsNorm[reSpace.ReplaceAllString(strings.ToLower(raw), "")] {
		return raw
	}
	var b strings.Builder
	hasASCIIWord := false
	for _, p := range parts {
		switch {
		case p == " ":
		case isASCII(p):
			if r, ok := g.asciiReading[strings.ToLower(p)]; ok {
				b.WriteString(r)
			} else {
				b.WriteString(letterReading(p))
			}
			if len(reNotLetters.ReplaceAllString(p, "")) >= 2 {
				hasASCIIWord = true
			}
		default:
			b.WriteString(p)
		}
	}
	normed := b.String()
	ms := morae(normed)
	if term, ok := g.exact[normed]; ok {
		return rep(log, raw, term, "exact")
	}
	// 先頭部分が読みと完全に一致するなら、全体を読みの近さで寄せるより優先する (レッドハットブース → Red Hatブース)
	if len(parts) == 1 {
		for n := len(ms) - 1; n > 4; n-- {
			head := strings.Join(ms[:n], "")
			term, ok := g.innerMatch(head, ms[n])
			if term == head {
				break // 用語そのもの
			}
			if ok {
				return rep(log, head, term, "prefix") + strings.Join(ms[n:], "")
			}
		}
	}
	// 実在の語は読みが近くても置き換えない。英単語を含むかたまりは完全一致のみ。
	if !g.guard[raw] && !hasASCIIWord {
		if term, d, ok := g.bestFuzzy(ms); ok {
			return rep(log, raw, term, "fuzzy "+formatDist(d))
		}
	}
	// カタカナの部分の途中に、読みと完全に一致する部分があれば、そこだけ直す
	// (「ウィズレッドハット」→「ウィズRed Hat」、「レタートAI」→「Red HatAI」)。
	var out strings.Builder
	changed := false
	for _, p := range parts {
		if kindOf(p) != 'k' {
			out.WriteString(p)
			continue
		}
		q, c := g.correctInner(p, log)
		out.WriteString(q)
		changed = changed || c
	}
	if changed {
		return out.String()
	}
	return raw
}

// innerMatch は、かたまりの一部 key (次の拍は next、無ければ "") が読みと完全に一致するときの用語を返す。
// 略語・keep の語・長音の途中で切れる一致 (次が「ー」) は使わない。用語そのものなら term == key を返す。
func (g *Glossary) innerMatch(key, next string) (string, bool) {
	term, ok := g.exact[key]
	if !ok || reAcronym.MatchString(term) || g.keep[key] || next == "ー" {
		return "", false
	}
	return term, true
}

// correctInner はカタカナ 1 続きの中を左から見て、minInnerMorae 拍以上の読みと完全に一致する部分を
// (長い一致を優先して) 用語に直す。
func (g *Glossary) correctInner(part string, log *[]Change) (string, bool) {
	ms := morae(part)
	var out strings.Builder
	changed := false
	for i := 0; i < len(ms); {
		matched := false
		for n := min(len(ms)-i, g.maxMorae); n >= minInnerMorae; n-- {
			key := strings.Join(ms[i:i+n], "")
			next := ""
			if i+n < len(ms) {
				next = ms[i+n]
			}
			term, ok := g.innerMatch(key, next)
			if !ok {
				continue
			}
			if term == key {
				out.WriteString(key) // 用語そのもの。短い読みで直さない
			} else {
				out.WriteString(rep(log, key, term, "inner"))
				changed = true
			}
			i += n
			matched = true
			break
		}
		if !matched {
			out.WriteString(ms[i])
			i++
		}
	}
	return out.String(), changed
}

func (g *Glossary) bestFuzzy(ms []string) (string, float64, bool) {
	cnt := map[int]int{}
	for _, bg := range bigrams(ms) {
		for _, idx := range g.byBigram[bg] {
			cnt[idx]++
		}
	}
	bestIdx, bestD := -1, 0.0
	for idx, c := range cnt {
		rm := g.entries[idx].morae
		lim := allowed(min(len(rm), len(ms)))
		if lim == 0 || abs(len(rm)-len(ms)) > 2 || c < len(rm)-3 {
			continue
		}
		d := dist(ms, rm, lim)
		if d <= lim && (bestIdx < 0 || d < bestD || (d == bestD && idx < bestIdx)) {
			bestIdx, bestD = idx, d
		}
	}
	if bestIdx < 0 {
		return "", 0, false
	}
	return g.entries[bestIdx].term, bestD, true
}

func rep(log *[]Change, from, to, how string) string {
	if log != nil {
		*log = append(*log, Change{from, to, how})
	}
	return to
}

// ---- 文字の扱い ----

// kindOf はトークンの種類: k カタカナ、a 英数字、h ひらがな、o その他。
func kindOf(t string) byte {
	r := []rune(t)[0]
	switch {
	case isKatakana(r):
		return 'k'
	case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
		return 'a'
	case r >= 'ぁ' && r <= 'ゖ':
		return 'h'
	}
	return 'o'
}

func isAllKatakana(s string) bool {
	for _, r := range s {
		if !isKatakana(r) {
			return false
		}
	}
	return s != ""
}

func isKatakana(r rune) bool { return (r >= 'ァ' && r <= 'ヴ') || r == 'ー' }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasAlnumPart(parts []string) bool {
	for _, p := range parts {
		if isASCII(p[:1]) {
			return true
		}
	}
	return false
}

// normalize は読みを NFKC にする (全角数字・半角カナを揃える)。
func normalize(s string) string { return norm.NFKC.String(s) }

// normalizeWidth は認識結果の全角英数字を半角に、半角カナを全角にする。
// ほかの文字 (全角の括弧・空白など) は変えない (出力の見た目を保つ)。
func normalizeWidth(s string) string {
	var b strings.Builder
	var kana []rune
	flush := func() {
		if len(kana) > 0 {
			b.WriteString(norm.NFKC.String(string(kana)))
			kana = kana[:0]
		}
	}
	for _, r := range s {
		switch {
		case r >= 0xFF66 && r <= 0xFF9F: // 半角カナ (濁点は前の字と合わせる)
			kana = append(kana, r)
			continue
		case (r >= '０' && r <= '９') || (r >= 'Ａ' && r <= 'Ｚ') || (r >= 'ａ' && r <= 'ｚ'):
			flush()
			b.WriteRune(r - 0xFEE0)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

func toKatakana(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'ぁ' && r <= 'ゖ' {
			return r + 0x60
		}
		return r
	}, s)
}

var letterNames = map[rune]string{
	'a': "エー", 'b': "ビー", 'c': "シー", 'd': "ディー", 'e': "イー", 'f': "エフ", 'g': "ジー",
	'h': "エイチ", 'i': "アイ", 'j': "ジェー", 'k': "ケー", 'l': "エル", 'm': "エム", 'n': "エヌ",
	'o': "オー", 'p': "ピー", 'q': "キュー", 'r': "アール", 's': "エス", 't': "ティー", 'u': "ユー",
	'v': "ブイ", 'w': "ダブリュー", 'x': "エックス", 'y': "ワイ", 'z': "ゼット",
}

// letterReading は英数字のかたまりを読みに直す。大文字だけ・英字 3 文字以下・数字混じりなら
// アルファベットの読み (VS → ブイエス、H100 → エイチ100)、ほかは小文字にするだけ。
func letterReading(chunk string) string {
	letters := reNotLetters.ReplaceAllString(chunk, "")
	upper := letters != "" && letters == strings.ToUpper(letters)
	if !upper && len(letters) > 3 && !strings.ContainsAny(chunk, "0123456789") {
		return strings.ToLower(chunk)
	}
	var b strings.Builder
	for _, r := range strings.ToLower(chunk) {
		if n, ok := letterNames[r]; ok {
			b.WriteString(n)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 拍と距離 ----

const smallKana = "ァィゥェォャュョヮ"

// morae は読みを拍に分ける (小書きの仮名は前の字と 1 拍にする)。英数字は 1 字 1 拍。
func morae(s string) []string {
	var out []string
	for _, r := range s {
		if strings.ContainsRune(smallKana, r) && len(out) > 0 && !isASCII(out[len(out)-1]) {
			out[len(out)-1] += string(r)
		} else {
			out = append(out, string(r))
		}
	}
	return out
}

func bigrams(ms []string) [][2]string {
	out := make([][2]string, len(ms))
	prev := "^"
	for i, m := range ms {
		out[i] = [2]string{prev, m}
		prev = m
	}
	return out
}

type cv struct{ c, v byte }

// rowOf は仮名 1 字の (子音, 母音)。
var rowOf = func() map[rune]cv {
	m := map[rune]cv{}
	rows := []struct {
		c    byte
		kana string
	}{
		{0, "アイウエオ"}, {'k', "カキクケコ"}, {'g', "ガギグゲゴ"}, {'s', "サシスセソ"}, {'z', "ザジズゼゾ"},
		{'t', "タチツテト"}, {'d', "ダヂヅデド"}, {'n', "ナニヌネノ"}, {'h', "ハヒフヘホ"}, {'b', "バビブベボ"},
		{'p', "パピプペポ"}, {'m', "マミムメモ"}, {'y', "ヤ_ユ_ヨ"}, {'r', "ラリルレロ"}, {'w', "ワ___ヲ"},
	}
	for _, row := range rows {
		for i, r := range []rune(row.kana) {
			if r != '_' {
				m[r] = cv{row.c, "aiueo"[i]}
			}
		}
	}
	m['ヴ'] = cv{'v', 'u'}
	return m
}()

var smallVowel = map[rune]byte{'ァ': 'a', 'ィ': 'i', 'ゥ': 'u', 'ェ': 'e', 'ォ': 'o', 'ャ': 'a', 'ュ': 'u', 'ョ': 'o'}

// nearConsonants は近い子音 (清濁・半濁など) の組。
var nearConsonants = []string{"kg", "sz", "td", "hbpv", "bpv", "tsz"}

func sound(m string) (cv, bool) {
	r := []rune(m)
	s, ok := rowOf[r[0]]
	if !ok {
		return cv{}, false
	}
	if len(r) > 1 {
		if v, ok := smallVowel[r[len(r)-1]]; ok {
			s.v = v
		}
	}
	return s, true
}

func near(a, b byte) bool {
	if a == b {
		return true
	}
	for _, g := range nearConsonants {
		if strings.IndexByte(g, a) >= 0 && strings.IndexByte(g, b) >= 0 {
			return true
		}
	}
	return false
}

func subCost(a, b string) float64 {
	if a == b {
		return 0
	}
	if isASCII(a) || isASCII(b) {
		return 9 // 数字・英字は完全一致のみ
	}
	sa, oka := sound(a)
	sb, okb := sound(b)
	if oka && okb {
		if sa.v == sb.v && near(sa.c, sb.c) {
			return 0.4 // 同じ母音で近い子音 (シ/チ、フ/プ、キャ/キ)
		}
		if sa.c == sb.c {
			return 0.7 // 同じ子音で母音違い
		}
	}
	return 1
}

func indelCost(m string) float64 {
	switch {
	case isASCII(m):
		return 9
	case m == "ー" || m == "ッ":
		return 0.3
	case m == "ン":
		return 0.5
	}
	return 1
}

// dist は重み付き編集距離 (a: 候補、b: 読み)。limit を超えると分かった時点で 99 を返す。
func dist(a, b []string, limit float64) float64 {
	n, m := len(a), len(b)
	prev := make([]float64, m+1)
	cur := make([]float64, m+1)
	for j := 1; j <= m; j++ {
		prev[j] = prev[j-1] + indelCost(b[j-1])
	}
	for i := 1; i <= n; i++ {
		cur[0] = prev[0] + indelCost(a[i-1])
		best := cur[0]
		for j := 1; j <= m; j++ {
			s := subCost(a[i-1], b[j-1])
			if i == 1 && j == 1 {
				s *= 1.5 // 先頭の拍の違いは重く数える
			}
			cur[j] = min(prev[j-1]+s, prev[j]+indelCost(a[i-1]), cur[j-1]+indelCost(b[j-1]))
			best = min(best, cur[j])
		}
		if best > limit {
			return 99
		}
		prev, cur = cur, prev
	}
	return prev[m]
}

// allowed は拍数に対して許す距離。
func allowed(n int) float64 {
	switch {
	case n <= 3:
		return 0
	case n == 4:
		return 0.5
	case n <= 7:
		return 1.0
	}
	return 2.0
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func formatDist(d float64) string { return fmt.Sprintf("%.1f", d) }

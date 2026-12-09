package transcript

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
)

// 字幕 1 枚 (cue) あたりの最大文字数と、最短の表示時間。
const (
	srtMaxRunes = 42
	srtMinCue   = 300 * time.Millisecond
)

// SRT は字幕ファイル (.srt) を書き出す。
//
// 認識は区間単位で行うため、文ごとの正確な時刻は分からない。区間の文を
// 句読点で字幕 1 枚分に分け、区間の長さを文字数の比で割り振った推定時刻を使う。
// 字幕は時刻順に並び、重ならず、どれも srtMinCue 以上表示される。
type SRT struct {
	path    string
	file    *os.File
	buf     *bufio.Writer
	n       int
	lastEnd time.Duration
}

// CreateSRT は path に新しく字幕ファイルを作る (既存のファイルは置き換える)。
func CreateSRT(path string) (*SRT, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("字幕ファイルを作成できません (%s): %w", path, err)
	}
	return &SRT{path: path, file: f, buf: bufio.NewWriter(f)}, nil
}

// Path は保存先パスを返す。
func (s *SRT) Path() string { return s.path }

// Count は書き込んだ字幕の枚数を返す。
func (s *SRT) Count() int { return s.n }

// Add は start〜end の区間で話された text を字幕として書き込む。
func (s *SRT) Add(start, end time.Duration, text string) error {
	for _, c := range PlanCues(start, end, text, s.lastEnd) {
		s.n++
		if _, err := fmt.Fprintf(s.buf, "%d\n%s --> %s\n%s\n\n", s.n, srtTime(c.Start), srtTime(c.End), c.Text); err != nil {
			return err
		}
		s.lastEnd = c.End
	}
	return s.buf.Flush()
}

// Close は書き出しを終えてファイルを閉じる。
func (s *SRT) Close() error {
	if s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil
	if err := s.buf.Flush(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Cue は字幕 1 枚。
type Cue struct {
	Start, End time.Duration
	Text       string
}

// PlanCues は区間の文を字幕に分け、時刻を割り振る。
//
// 字幕は区間 [start, end] の中に収める。短すぎる字幕 (srtMinCue 未満) ができる
// ときは隣の字幕とまとめる。区間そのものが srtMinCue より短いときだけ、
// 1 枚にまとめて srtMinCue 表示する (区間の終わりを最大 srtMinCue 超える)。
// notBefore より前には置かない (直前の字幕と重ねないため)。
func PlanCues(start, end time.Duration, text string, notBefore time.Duration) []Cue {
	parts := splitCueText(text)
	if len(parts) == 0 {
		return nil
	}
	if start < notBefore {
		start = notBefore
	}
	if end < start {
		end = start
	}
	span := end - start
	if span < srtMinCue {
		return []Cue{{Start: start, End: start + srtMinCue, Text: strings.Join(parts, "\n")}}
	}
	total := 0
	for _, p := range parts {
		total += len([]rune(p))
	}
	cues := make([]Cue, 0, len(parts))
	acc := 0
	for _, p := range parts {
		from := start + time.Duration(int64(span)*int64(acc)/int64(total))
		acc += len([]rune(p))
		to := start + time.Duration(int64(span)*int64(acc)/int64(total))
		cues = append(cues, Cue{Start: from, End: to, Text: p})
	}
	// 短すぎる字幕は、短い方の隣とまとめる (区間は srtMinCue 以上あるので必ず収まる)。
	for len(cues) > 1 {
		i := shortestCue(cues)
		if cues[i].End-cues[i].Start >= srtMinCue {
			break
		}
		j := i + 1
		if i == len(cues)-1 || (i > 0 && cues[i-1].End-cues[i-1].Start < cues[i+1].End-cues[i+1].Start) {
			j = i - 1
		}
		lo, hi := min(i, j), max(i, j)
		merged := Cue{Start: cues[lo].Start, End: cues[hi].End, Text: mergeCueText(cues[lo].Text, cues[hi].Text)}
		cues = append(cues[:lo], append([]Cue{merged}, cues[hi+1:]...)...)
	}
	return cues
}

func shortestCue(cues []Cue) int {
	best := 0
	for i, c := range cues {
		if c.End-c.Start < cues[best].End-cues[best].Start {
			best = i
		}
	}
	return best
}

// mergeCueText は 2 枚の字幕の文をまとめる。1 行に収まらなければ改行する。
func mergeCueText(a, b string) string {
	if j := joinCue(a, b); len([]rune(j)) <= srtMaxRunes && !strings.Contains(a, "\n") {
		return j
	}
	return a + "\n" + b
}

// splitCueText は文を字幕 1 枚分 (srtMaxRunes 以下) に分ける。
// 文末 (。！？!? と語末の .) では必ず区切り、長い文は読点や空白で区切る。
func splitCueText(text string) []string {
	text = Clean(text)
	if text == "" {
		return nil
	}
	var out []string
	for _, sentence := range splitAfter(text, isSentenceEnd) {
		out = append(out, packPieces(splitAfter(sentence, isSoftBreak))...)
	}
	return out
}

func isSentenceEnd(r rune) bool { return strings.ContainsRune("。．！？!?.", r) }

func isSoftBreak(r rune) bool { return strings.ContainsRune("、，,;；：:", r) || r == ' ' }

// splitAfter は区切り文字の直後で text を分ける (区切り文字は前に残す)。
func splitAfter(text string, sep func(rune) bool) []string {
	var out []string
	rs := []rune(text)
	from := 0
	for i, r := range rs {
		// "3.14" や "e.g." のような語中の "." では区切らない。
		if r == '.' && i+1 < len(rs) && !unicode.IsSpace(rs[i+1]) {
			continue
		}
		if sep(r) {
			if p := strings.TrimSpace(string(rs[from : i+1])); p != "" {
				out = append(out, p)
			}
			from = i + 1
		}
	}
	if p := strings.TrimSpace(string(rs[from:])); p != "" {
		out = append(out, p)
	}
	return out
}

// packPieces は短い断片をつなぎ、srtMaxRunes を超える断片は分割する。
func packPieces(pieces []string) []string {
	var out []string
	cur := ""
	flush := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	for _, p := range pieces {
		for _, chunk := range hardSplit(p) {
			joined := joinCue(cur, chunk)
			if cur != "" && len([]rune(joined)) > srtMaxRunes {
				flush()
				joined = chunk
			}
			cur = joined
		}
	}
	flush()
	return out
}

// joinCue は 2 つの断片をつなぐ。英数字どうしの間にだけ空白を入れる。
func joinCue(a, b string) string {
	if a == "" {
		return b
	}
	ar, br := []rune(a), []rune(b)
	last, first := ar[len(ar)-1], br[0]
	if last < unicode.MaxASCII && first < unicode.MaxASCII && !unicode.IsSpace(last) {
		return a + " " + b
	}
	return a + b
}

// hardSplit は srtMaxRunes を超える断片を、ほぼ同じ長さに分ける。
// 区切りは目標位置の近くで、空白か、ひらがなの後に漢字・カタカナ等が続く
// 位置 (「…によって|成長」のような語の切れ目) を選ぶ。
func hardSplit(p string) []string {
	rs := []rune(p)
	if len(rs) <= srtMaxRunes {
		return []string{p}
	}
	parts := (len(rs) + srtMaxRunes - 1) / srtMaxRunes
	var out []string
	for parts > 1 {
		target := len(rs) / parts
		cut := bestCut(rs, target)
		if s := strings.TrimSpace(string(rs[:cut])); s != "" {
			out = append(out, s)
		}
		rs = []rune(strings.TrimSpace(string(rs[cut:])))
		parts--
	}
	if len(rs) > 0 {
		out = append(out, string(rs))
	}
	return out
}

// bestCut は target の近く (srtMaxRunes を超えない範囲) で最も自然な区切り位置を返す。
func bestCut(rs []rune, target int) int {
	const window = 8
	best, bestScore := target, -1
	for i := target - window; i <= target+window; i++ {
		if i <= 0 || i >= len(rs) || i > srtMaxRunes {
			continue
		}
		score := 0
		switch {
		case unicode.IsSpace(rs[i]) || unicode.IsSpace(rs[i-1]):
			score = 3
		case unicode.Is(unicode.Hiragana, rs[i-1]) && !unicode.Is(unicode.Hiragana, rs[i]):
			score = 2
		}
		if score == 0 {
			continue
		}
		// 同じ点数なら目標に近い方。
		score = score*100 - abs(i-target)
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best > srtMaxRunes {
		best = srtMaxRunes
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// srtTime は字幕の時刻表記 (HH:MM:SS,mmm) にする。
func srtTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

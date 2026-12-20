package replay

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/konono/sokki/internal/translation"
)

// ReadTranslationLog は翻訳ログ (.translation.jsonl) から、翻訳単位ごとの最後の状態を返す。
// 単位は最初の行の番号順に並べる。
func ReadTranslationLog(path string) ([]translation.Unit, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	last := map[int]translation.Unit{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var u translation.Unit
		if err := json.Unmarshal([]byte(line), &u); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		// 記録は時刻順に追記される。同じ単位は後のものが新しい。
		if prev, ok := last[u.ID]; !ok || u.Version > prev.Version || (u.Version == prev.Version && u.Seq >= prev.Seq) {
			last[u.ID] = u
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	units := make([]translation.Unit, 0, len(last))
	for _, u := range last {
		units = append(units, u)
	}
	slices.SortFunc(units, func(a, b translation.Unit) int { return first(a.SourceIndices) - first(b.SourceIndices) })
	return units, nil
}

func first(xs []int) int {
	if len(xs) == 0 {
		return -1
	}
	return xs[0]
}

// TranslationBlock は同じ英語の行を、対照 (Claude) とローカルの AI がそれぞれ訳したもの。
type TranslationBlock struct {
	Lines     []int
	English   []string
	Reference string
	Local     string
}

// BlockSkips は比べられなかった対照の単位の数 (理由ごと)。
type BlockSkips struct {
	RefUnfinished int `json:"ref_unfinished"` // 対照が訳し終わっていない・訳が空
	LocalMissing  int `json:"local_missing"`  // ローカルに訳し終わった訳が無い行がある
	RangeMismatch int `json:"range_mismatch"` // ローカルの単位が対照の範囲をはみ出す
	SourceDiffers int `json:"source_differs"` // 同じ番号の英語が一致しない (別の会議や行ずれ)
}

func (s BlockSkips) Total() int {
	return s.RefUnfinished + s.LocalMissing + s.RangeMismatch + s.SourceDiffers
}

// TranslationBlocks は対照の単位 (行の範囲) ごとに、同じ行を覆うローカルの訳を集める。
// ローカルの単位がちょうど同じ行の集まりを覆うときだけ比べる (line 方式なら常に揃う)。
// ローカルは単位ごとに最後に訳し終わった版を使う。
func TranslationBlocks(ref []translation.Unit, local []VersionResult) ([]TranslationBlock, BlockSkips) {
	type done struct {
		lines  []int
		source []string
		ja     string
	}
	latest := map[int]done{} // ローカルの単位 → 最後に訳し終わった版
	ver := map[int]int{}
	for _, v := range local {
		if v.DoneAt.IsZero() || strings.TrimSpace(v.Japanese) == "" || (v.State != "complete" && v.State != "final") {
			continue
		}
		if v.Version >= ver[v.Unit] {
			ver[v.Unit] = v.Version
			latest[v.Unit] = done{v.Lines, v.Source, v.Japanese}
		}
	}
	byLine := map[int]int{} // 行 → それを覆うローカルの単位
	for id, d := range latest {
		for _, l := range d.lines {
			byLine[l] = id
		}
	}

	var blocks []TranslationBlock
	var skip BlockSkips
	for _, u := range ref {
		if len(u.SourceIndices) == 0 || strings.TrimSpace(u.Japanese) == "" || (u.State != "complete" && u.State != "final") {
			skip.RefUnfinished++
			continue
		}
		want := map[int]bool{}
		for _, l := range u.SourceIndices {
			want[l] = true
		}
		var ids []int
		missing := false
		for _, l := range u.SourceIndices {
			id, ok := byLine[l]
			if !ok {
				missing = true
				break
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if missing {
			skip.LocalMissing++
			continue
		}
		fits := true
		var parts []string
		localSrc := map[int]string{}
		for _, id := range ids {
			d := latest[id]
			for i, l := range d.lines {
				if !want[l] {
					fits = false
				}
				if i < len(d.source) {
					localSrc[l] = d.source[i]
				}
			}
			parts = append(parts, strings.TrimSpace(d.ja))
		}
		if !fits {
			skip.RangeMismatch++
			continue
		}
		var english []string
		same := true
		for i, l := range u.SourceIndices {
			var s string
			if i < len(u.Source) {
				s = speech(u.Source[i])
			}
			if s == "" || speech(localSrc[l]) != s {
				same = false
				break
			}
			english = append(english, s)
		}
		if !same {
			skip.SourceDiffers++
			continue
		}
		blocks = append(blocks, TranslationBlock{
			Lines: append([]int(nil), u.SourceIndices...), English: english,
			Reference: strings.TrimSpace(u.Japanese), Local: strings.Join(parts, "\n"),
		})
	}
	return blocks, skip
}

// BlindTranslationPair は区間ごとに左右 (A/B) をランダムにした比較用の Markdown と、
// 区間ごとの正解 (A がローカルか) を返す。左右は会議 ID と区間の番号のハッシュで決める
// (再実行しても同じ)。行番号・時刻・会議名・モデル名は含めない。
func BlindTranslationPair(meetingID string, blocks []TranslationBlock) (md string, aIsLocal []bool) {
	var w strings.Builder
	fmt.Fprintf(&w, "# 翻訳の比較 %s\n\n", BlindID(meetingID))
	fmt.Fprintf(&w, "同じ英語の発言を 2 通りに訳したものです (%d 区間)。区間ごとに、どちらが作ったかと左右を伏せています。\n", len(blocks))
	w.WriteString("区間ごとに A / B / 同じくらい を選んでください (意味の正しさ、抜け、読みやすさ)。\n")
	for i, b := range blocks {
		sum := sha256.Sum256(fmt.Appendf(nil, "sokki-replay-translation-side-v1:%s:%d", meetingID, i+1))
		local := sum[0]&1 == 1
		aIsLocal = append(aIsLocal, local)
		a, bb := b.Reference, b.Local
		if local {
			a, bb = b.Local, b.Reference
		}
		fmt.Fprintf(&w, "\n## %d\n\n", i+1)
		for _, e := range b.English {
			fmt.Fprintf(&w, "> %s\n", e)
		}
		fmt.Fprintf(&w, "\nA: %s\n\nB: %s\n", oneLine(a), oneLine(bb))
	}
	return w.String(), aIsLocal
}

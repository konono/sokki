package replay

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/translation"
)

func refUnit(id int, lines []int, src []string, ja, state string) translation.Unit {
	return translation.Unit{ID: id, Version: 1, SourceIndices: lines, Source: src, Japanese: ja, State: state}
}

func localDone(unit, version int, lines []int, src []string, ja string) VersionResult {
	return VersionResult{Unit: unit, Version: version, Lines: lines, Source: src, Japanese: ja,
		State: "complete", DoneAt: time.Unix(1, 0)}
}

func TestReadTranslationLogKeepsLatestPerUnit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.translation.jsonl")
	log := `{"unit_id":2,"version":1,"source_indices":[2],"source":["[00:00:05] c"],"state":"pending","seq":3}
{"unit_id":1,"version":1,"source_indices":[0],"source":["[00:00:01] a"],"state":"pending","seq":1}
{"unit_id":1,"version":2,"source_indices":[0,1],"source":["[00:00:01] a","[00:00:03] b"],"state":"final","japanese":"AB","seq":4}
{"unit_id":1,"version":1,"source_indices":[0],"source":["[00:00:01] a"],"state":"complete","japanese":"A","seq":2}

{"unit_id":2,"version":1,"source_indices":[2],"source":["[00:00:05] c"],"state":"complete","japanese":"C","seq":5}
`
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	units, err := ReadTranslationLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 2 || units[0].ID != 1 || units[0].Version != 2 || units[0].Japanese != "AB" ||
		units[1].ID != 2 || units[1].Japanese != "C" {
		t.Fatalf("units = %+v", units)
	}
}

func TestTranslationBlocksAlignsByReferenceRanges(t *testing.T) {
	ref := []translation.Unit{
		refUnit(1, []int{0, 1}, []string{"[00:00:01] Hello there.", "[00:00:03] How are you?"}, "やあ。元気？", "final"),
		refUnit(2, []int{2}, []string{"[00:00:05] Fine."}, "", "failed"),               // 対照が未訳
		refUnit(3, []int{3}, []string{"[00:00:07] Thanks."}, "ありがとう。", "complete"),     // ローカルが未訳
		refUnit(4, []int{4}, []string{"[00:00:09] Bye."}, "さよなら。", "complete"),         // ローカルが 4-5 をまとめて訳した
		refUnit(5, []int{6}, []string{"[00:00:12] Other words."}, "別の言葉。", "complete"), // 英語が違う
		refUnit(6, []int{7}, []string{"[00:00:14] Last one."}, "最後。", "complete"),
	}
	local := []VersionResult{
		localDone(1, 1, []int{0}, []string{"Hello there."}, "こんにちは。"),
		localDone(2, 1, []int{1}, []string{"How are you?"}, "お元気ですか？"),
		localDone(3, 1, []int{2}, []string{"Fine."}, "元気です。"),
		{Unit: 4, Version: 1, Lines: []int{3}, Source: []string{"Thanks."}, State: "failed"},
		localDone(5, 1, []int{4, 5}, []string{"Bye.", "See you."}, "さようなら、またね。"),
		localDone(6, 1, []int{6}, []string{"Something else."}, "何か別のこと。"),
		localDone(7, 1, []int{7}, []string{"Last one."}, "最後の"),
		localDone(7, 2, []int{7}, []string{"Last one."}, "最後のもの。"), // 改訳は新しい版を使う
	}
	blocks, skip := TranslationBlocks(ref, local)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if b := blocks[0]; b.Reference != "やあ。元気？" || b.Local != "こんにちは。\nお元気ですか？" ||
		strings.Join(b.English, "|") != "Hello there.|How are you?" {
		t.Fatalf("block 0 = %+v", b)
	}
	if blocks[1].Local != "最後のもの。" {
		t.Fatalf("block 1 = %+v", blocks[1])
	}
	want := BlockSkips{RefUnfinished: 1, LocalMissing: 1, RangeMismatch: 1, SourceDiffers: 1}
	if skip != want || skip.Total() != 4 {
		t.Fatalf("skip = %+v", skip)
	}
}

func TestBlindTranslationPairHidesOriginAndIsStable(t *testing.T) {
	var blocks []TranslationBlock
	for i := range 12 {
		blocks = append(blocks, TranslationBlock{Lines: []int{i}, English: []string{"Line."},
			Reference: "REF-TEXT", Local: "LOCAL-TEXT"})
	}
	md, sides := BlindTranslationPair("2030-01-02_100000", blocks)
	md2, sides2 := BlindTranslationPair("2030-01-02_100000", blocks)
	if md != md2 || len(sides) != 12 || strings.Join(boolStrings(sides), "") != strings.Join(boolStrings(sides2), "") {
		t.Fatal("pair is not stable")
	}
	var local, ref int
	for _, s := range sides {
		if s {
			local++
		} else {
			ref++
		}
	}
	if local == 0 || ref == 0 {
		t.Fatalf("sides never vary: %v", sides)
	}
	for _, leak := range []string{"2030", "Claude", "claude", "ローカル", "omlx", "00:00"} {
		if strings.Contains(md, leak) {
			t.Fatalf("pair leaks %q:\n%s", leak, md)
		}
	}
	// 区間 1 の A は正解どおりの側。
	sec := md[strings.Index(md, "## 1\n"):]
	wantA := "A: REF-TEXT"
	if sides[0] {
		wantA = "A: LOCAL-TEXT"
	}
	if !strings.Contains(sec[:strings.Index(sec, "## 2\n")], wantA) {
		t.Fatalf("section 1 does not match key:\n%s", sec)
	}
}

func boolStrings(bs []bool) []string {
	var out []string
	for _, b := range bs {
		if b {
			out = append(out, "1")
		} else {
			out = append(out, "0")
		}
	}
	return out
}

package eval

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"技術決定論は、2つの「一般論」です。": "技術決定論は2つの一般論です",
		"ＡＢＣ　ｄｅｆ １２３":        "abcdef123",
		"ﾃｽﾄ!?":              "テスト",
		"Kubernetes の デプロイ":  "kubernetesのデプロイ",
		"":                   "",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAlign(t *testing.T) {
	cases := []struct {
		ref, hyp string
		want     Edits
	}{
		{"あいう", "あいう", Edits{}},
		{"あいう", "あいえ", Edits{Substitutions: 1}},
		{"あいう", "あう", Edits{Deletions: 1}},
		{"あう", "あいう", Edits{Insertions: 1}},
		{"あいう", "", Edits{Deletions: 3}},
		{"", "あい", Edits{Insertions: 2}},
		{"かきくけこ", "かくけこさ", Edits{Deletions: 1, Insertions: 1}},
	}
	for _, c := range cases {
		got := Align(c.ref, c.hyp)
		if got != c.want {
			t.Errorf("Align(%q,%q) = %+v, want %+v", c.ref, c.hyp, got, c.want)
		}
	}
}

func TestLoadFLEURS(t *testing.T) {
	dir := t.TempDir()
	tsv := "1\t111.wav\t原文です。\t原文です\tx\t16000\tMALE\n" +
		"2\t222.wav\t二つ目、です。\t二つ目 です\tx\t16000\tFEMALE\n"
	if err := os.WriteFile(filepath.Join(dir, "test.tsv"), []byte(tsv), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := LoadFLEURS(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "111" || items[1].Reference != "二つ目、です。" ||
		items[0].AudioPath != filepath.Join(dir, "test", "111.wav") {
		t.Fatalf("unexpected items: %+v", items)
	}
	bad := "1\t../x.wav\t文\n"
	if err := os.WriteFile(filepath.Join(dir, "bad.tsv"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFLEURS(dir, "bad"); err == nil {
		t.Fatal("path traversal in file name must be rejected")
	}
}

func TestLoadManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "m.tsv")
	abs := filepath.Join(dir, "abs", "b.wav") // OS ごとの絶対パス
	body := "# comment\n\na.wav\tこんにちは\n" + abs + "\tさようなら\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].AudioPath != filepath.Join(dir, "a.wav") || items[1].AudioPath != abs {
		t.Fatalf("unexpected items: %+v", items)
	}
	if err := os.WriteFile(path, []byte("no-tab-here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("line without tab must be rejected")
	}
}

func result(id string, refChars, edits int) Result {
	return Result{ID: id, RefNorm: id, RefChars: refChars, Edits: Edits{Substitutions: edits}}
}

func TestCompareDetectsClearDifference(t *testing.T) {
	var a, b []Result
	for i := 0; i < 200; i++ {
		id := strings.Repeat("x", i+1)
		a = append(a, result(id, 20, 4)) // 20%
		b = append(b, result(id, 20, 1)) // 5%
	}
	c, err := Compare("A", a, "B", b, 1000, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Significant() || c.Diff >= 0 || c.BetterB != 200 {
		t.Fatalf("expected B significantly better: %+v", c)
	}
	if !strings.Contains(FormatComparison(c), "B が有意に良い") {
		t.Fatalf("unexpected format: %s", FormatComparison(c))
	}
}

func TestCompareNoiseIsNotSignificant(t *testing.T) {
	var a, b []Result
	for i := 0; i < 100; i++ {
		id := strings.Repeat("y", i+1)
		ea, eb := 2, 2
		if i%2 == 0 {
			ea, eb = 3, 1
		} else {
			ea, eb = 1, 3
		}
		a = append(a, result(id, 20, ea))
		b = append(b, result(id, 20, eb))
	}
	c, err := Compare("A", a, "B", b, 1000, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Significant() {
		t.Fatalf("balanced wins must not be significant: %+v", c)
	}
}

func TestCompareRejectsMismatchedReference(t *testing.T) {
	a := []Result{{ID: "1", RefNorm: "あ"}}
	b := []Result{{ID: "1", RefNorm: "い"}}
	if _, err := Compare("A", a, "B", b, 100, 1, false); err == nil {
		t.Fatal("mismatched references must be rejected")
	}
}

func TestCompareRejectsIncompleteSet(t *testing.T) {
	var a []Result
	for i := 0; i < 650; i++ {
		a = append(a, result(strings.Repeat("z", i+1), 20, 4))
	}
	b := []Result{result("z", 20, 0)}
	if _, err := Compare("A", a, "B", b, 1000, 1, false); err == nil || !strings.Contains(err.Error(), "--partial") {
		t.Fatalf("650 vs 1 must be rejected without --partial: %v", err)
	}
	c, err := Compare("A", a, "B", b, 1000, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.Paired != 1 || c.OnlyA != 649 || !strings.Contains(FormatComparison(c), "部分比較") {
		t.Fatalf("partial comparison must be labelled: %+v\n%s", c, FormatComparison(c))
	}
}

func TestCompareRejectsDuplicateIDs(t *testing.T) {
	a := []Result{result("x", 10, 1), result("x", 10, 1)}
	b := []Result{result("x", 10, 1)}
	if _, err := Compare("A", a, "B", b, 100, 1, true); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
}

func TestReadResultsRejectsEmptyAndDuplicates(t *testing.T) {
	if _, err := decodeResults(strings.NewReader(""), "empty"); err == nil {
		t.Fatal("empty results must be rejected (not reported as CER 0%)")
	}
	dup := `{"id":"a","ref_chars":1}` + "\n" + `{"id":"a","ref_chars":1}` + "\n"
	if _, err := decodeResults(strings.NewReader(dup), "dup"); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
	if _, err := decodeResults(strings.NewReader(`{"ref_chars":1}`), "noid"); err == nil {
		t.Fatal("missing id must be rejected")
	}
	ok := `{"id":"a","ref_chars":3,"edits":{"sub":1}}` + "\n\n" + `{"id":"b","ref_chars":1}` + "\n"
	rs, err := decodeResults(strings.NewReader(ok), "ok")
	if err != nil || len(rs) != 2 || Summarize("x", rs).Edits.Total() != 1 {
		t.Fatalf("valid results: %+v, %v", rs, err)
	}
}

type fakeTranscriber struct {
	text string
	err  error
}

func (f fakeTranscriber) Transcribe(context.Context, []int16, int) (string, error) {
	return f.text, f.err
}

func writeSilence(t *testing.T, path string) {
	t.Helper()
	pcm := make([]byte, 2*SampleRate/2) // 0.5 秒の無音 (s16le)
	header := wavHeader(len(pcm))
	if err := os.WriteFile(path, append(header, pcm...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wavHeader(dataLen int) []byte {
	le32 := func(v int) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	le16 := func(v int) []byte { return []byte{byte(v), byte(v >> 8)} }
	var h []byte
	h = append(h, "RIFF"...)
	h = append(h, le32(36+dataLen)...)
	h = append(h, "WAVEfmt "...)
	h = append(h, le32(16)...)
	h = append(h, le16(1)...)
	h = append(h, le16(1)...)
	h = append(h, le32(SampleRate)...)
	h = append(h, le32(SampleRate*2)...)
	h = append(h, le16(2)...)
	h = append(h, le16(16)...)
	h = append(h, "data"...)
	h = append(h, le32(dataLen)...)
	return h
}

func TestRunScoresAndCountsFailures(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	wav := filepath.Join(dir, "a.wav")
	writeSilence(t, wav)
	items := []Item{{ID: "a", AudioPath: wav, Reference: "あいう。"}}

	sum, err := Run(context.Background(), fakeTranscriber{text: "あいえ"}, items, Options{Backend: "fake", FFmpegBin: "ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if sum.N != 1 || sum.RefChars != 3 || sum.Edits.Total() != 1 || sum.AudioSec < 0.49 || sum.AudioSec > 0.51 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	sum, err = Run(context.Background(), fakeTranscriber{err: errors.New("boom")}, items, Options{Backend: "fake", FFmpegBin: "ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Failed != 1 || sum.Edits.Deletions != 3 {
		t.Fatalf("failed utterance must count as all-deleted: %+v", sum)
	}
}

func TestRunContinuesPastBrokenAudio(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	good1, broken, good2 := filepath.Join(dir, "1.wav"), filepath.Join(dir, "2.wav"), filepath.Join(dir, "3.wav")
	writeSilence(t, good1)
	writeSilence(t, good2)
	if err := os.WriteFile(broken, []byte("not a wav"), 0o644); err != nil {
		t.Fatal(err)
	}
	items := []Item{
		{ID: "1", AudioPath: good1, Reference: "あい"},
		{ID: "2", AudioPath: broken, Reference: "うえお"},
		{ID: "3", AudioPath: good2, Reference: "かき"},
	}
	var out strings.Builder
	sum, err := Run(context.Background(), fakeTranscriber{text: "あい"}, items,
		Options{Backend: "fake", FFmpegBin: "ffmpeg", Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum.N != 3 || sum.Failed != 1 || sum.RefChars != 7 {
		t.Fatalf("broken audio must be scored and the run must continue: %+v", sum)
	}
	rs, err := decodeResults(strings.NewReader(out.String()), "out")
	if err != nil || len(rs) != 3 || !strings.HasPrefix(rs[1].Error, "audio:") || rs[1].Edits.Deletions != 3 {
		t.Fatalf("unexpected jsonl: %+v, %v", rs, err)
	}
	if rs[2].Edits.Total() != 2 { // かき vs あい
		t.Fatalf("utterance after broken audio must be scored: %+v", rs[2])
	}
}

func TestScoreExternal(t *testing.T) {
	items := []Item{{ID: "a", Reference: "あいう。"}, {ID: "b", Reference: "かき"}}
	ext := []External{
		{ID: "b", Hypothesis: "かく", AudioSec: 1, ProcSec: 0.1},
		{ID: "a", Hypothesis: "あいう", AudioSec: 2, ProcSec: 0.2},
	}
	rs, err := ScoreExternal(items, ext)
	if err != nil {
		t.Fatal(err)
	}
	s := Summarize("x", rs)
	if len(rs) != 2 || rs[0].ID != "a" || s.Edits.Total() != 1 || s.RefChars != 5 || s.AudioSec != 3 {
		t.Fatalf("unexpected: %+v %+v", rs, s)
	}
	failed, err := ScoreExternal(items[:1], []External{{ID: "a", Hypothesis: "あいう", Error: "oom"}})
	if err != nil || failed[0].Edits.Deletions != 3 || failed[0].Error != "oom" {
		t.Fatalf("errored utterance must be all-deleted: %+v, %v", failed, err)
	}
}

func TestScoreExternalRejectsIncompleteOrExtra(t *testing.T) {
	items := []Item{{ID: "a", Reference: "あ"}, {ID: "b", Reference: "い"}}
	cases := map[string][]External{
		"missing":   {{ID: "a"}},
		"duplicate": {{ID: "a"}, {ID: "a"}, {ID: "b"}},
		"extra":     {{ID: "a"}, {ID: "b"}, {ID: "c"}},
		"no id":     {{ID: "a"}, {ID: "b"}, {}},
	}
	for name, ext := range cases {
		if _, err := ScoreExternal(items, ext); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestBuildGroupsSkipsRepeatedSentencesAndIsDeterministic(t *testing.T) {
	items := []Item{
		{ID: "a", Reference: "一つ目。"}, {ID: "a2", Reference: "一つ目"}, // 句読点違いの同文
		{ID: "b", Reference: "二つ目。"}, {ID: "c", Reference: "三つ目。"},
		{ID: "d", Reference: "四つ目。"}, {ID: "e", Reference: "五つ目。"},
	}
	g1, err := BuildGroups(items, 2, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(g1) != 3 || len(g1[2].Parts) != 1 {
		t.Fatalf("want 3 groups (2,2,1) from 5 unique sentences, got %d", len(g1))
	}
	for _, g := range g1 {
		for _, p := range g.Parts {
			if p.ID == "a2" {
				t.Fatal("repeated sentence must be skipped")
			}
		}
		if len(g.Gaps) != len(g.Parts)-1 {
			t.Fatalf("gaps %d for %d parts", len(g.Gaps), len(g.Parts))
		}
	}
	if g1[0].Reference() != "一つ目。 二つ目。" {
		t.Fatalf("reference = %q", g1[0].Reference())
	}
	g2, _ := BuildGroups(items, 2, 7)
	for i := range g1 {
		for j := range g1[i].Gaps {
			if g1[i].Gaps[j] != g2[i].Gaps[j] {
				t.Fatal("same seed must give the same gaps")
			}
		}
	}
	if _, err := BuildGroups(items, 1, 7); err == nil {
		t.Fatal("size 1 must be rejected")
	}
}

func TestGroupAssembleLayoutAndNoise(t *testing.T) {
	g := Group{ID: "x", Parts: []Item{{ID: "p1"}, {ID: "p2"}}, Gaps: []time.Duration{time.Second}}
	speech := func(Item) ([]int16, error) {
		s := make([]int16, SampleRate/2)
		for i := range s {
			s[i] = 10000
		}
		return s, nil
	}
	pcm, err := g.Assemble(speech, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	want := int((leadSilence+trailSilence+time.Second).Seconds()*SampleRate) + SampleRate
	if len(pcm) != want {
		t.Fatalf("len = %d, want %d", len(pcm), want)
	}
	// 無音部分は弱い雑音のみ、発話部分はそのまま (雑音分のずれだけ)。
	for i := 0; i < int(leadSilence.Seconds()*SampleRate); i++ {
		if pcm[i] > noiseAmp || pcm[i] < -noiseAmp {
			t.Fatalf("lead silence sample %d = %d exceeds noise", i, pcm[i])
		}
	}
	// 発話部分は目標音量にそろう (一定振幅なので RMS = 振幅)。
	mid := int(leadSilence.Seconds()*SampleRate) + 10
	want16 := int(math.Round(targetLevel * 32768))
	if d := int(pcm[mid]) - want16; d > noiseAmp+1 || d < -noiseAmp-1 {
		t.Fatalf("speech sample = %d, want about %d", pcm[mid], want16)
	}
	if _, err := g.Assemble(func(Item) ([]int16, error) { return nil, errors.New("boom") }, 1, false); err == nil {
		t.Fatal("load error must propagate")
	}
}

func TestNormalizeLevel(t *testing.T) {
	quiet := make([]int16, 3200)
	for i := range quiet {
		quiet[i] = 50 // 約 -56 dBFS
	}
	out := normalizeLevel(quiet)
	if got := float64(out[0]) / 32768; got < 0.09 || got > 0.11 {
		t.Fatalf("quiet speech should be raised to about %.2f, got %.4f", targetLevel, got)
	}
	tiny := make([]int16, 3200)
	for i := range tiny {
		tiny[i] = 1
	}
	if out := normalizeLevel(tiny); out[0] != maxGain {
		t.Fatalf("gain must be capped at %v: got %d", maxGain, out[0])
	}
	loud := []int16{32000, -32000, 100, 100}
	for _, v := range normalizeLevel(append(loud, make([]int16, 316)...)) {
		if f := float64(v); f > 32768*0.98+1 || f < -32768*0.98-1 {
			t.Fatalf("peak must not saturate: %d", v)
		}
	}
	if out := normalizeLevel(make([]int16, 320)); out[0] != 0 {
		t.Fatal("silence must stay silent")
	}
}

func TestLongGroupsFromDifferentSeedsAreNotPaired(t *testing.T) {
	var items []Item
	for i := 0; i < 10; i++ {
		items = append(items, Item{ID: fmt.Sprintf("u%d", i), Reference: fmt.Sprintf("文%d。", i)})
	}
	g1, _ := BuildGroups(items, 5, 1)
	g2, _ := BuildGroups(items, 5, 2)
	g3, _ := BuildGroups(items, 2, 1)
	results := func(gs []Group) []Result {
		var rs []Result
		for _, g := range gs {
			r := Result{ID: g.ID, Reference: g.Reference()}
			r.score(g.Reference())
			rs = append(rs, r)
		}
		return rs
	}
	if _, err := Compare("s1", results(g1), "s2", results(g2), 100, 1, false); err == nil {
		t.Fatal("different seeds produce different audio and must not be paired")
	}
	if _, err := Compare("n5", results(g1), "n2", results(g3), 100, 1, false); err == nil {
		t.Fatal("different group sizes must not be paired")
	}
	again, _ := BuildGroups(items, 5, 1)
	if _, err := Compare("whole", results(g1), "hybrid", results(again), 100, 1, false); err != nil {
		t.Fatalf("same assembly conditions must be comparable: %v", err)
	}
}

func TestRunLongRecordsWarnings(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	var items []Item
	for i, ref := range []string{"あいう。", "かきく。"} {
		wav := filepath.Join(dir, fmt.Sprintf("%d.wav", i))
		writeSilence(t, wav)
		items = append(items, Item{ID: fmt.Sprintf("u%d", i), AudioPath: wav, Reference: ref})
	}
	groups, _ := BuildGroups(items, 2, 1)
	var out bytes.Buffer
	sum, err := RunLong(context.Background(), func(context.Context, []int16) (LongResult, error) {
		// 2 区間のうち 1 区間の推論が失敗し、成功した区間の文字列だけが残った。
		return LongResult{Text: "あいう", Segments: 2, Warnings: []string{"文字起こしに失敗しました: boom"}}, nil
	}, groups, 1, Options{Backend: "fake", FFmpegBin: "ffmpeg", Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Warned != 1 || sum.Failed != 0 || sum.Edits.Deletions != 3 {
		t.Fatalf("partial failure must be recorded as warned and scored as missing text: %+v", sum)
	}
	if !strings.Contains(FormatSummaries([]Summary{sum}), "warned") {
		t.Fatal("summary table must show warned")
	}
	rs, err := decodeResults(&out, "mem")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].Segments != 2 || len(rs[0].Warnings) != 1 {
		t.Fatalf("warnings and segments must be saved in JSONL: %+v", rs)
	}
}

func TestMixBackgroundLevelAndOffset(t *testing.T) {
	bg := make([]int16, 1000)
	for i := range bg {
		bg[i] = int16(1000 * math.Sin(float64(i)*0.1))
	}
	pcm := make([]int16, 16000)
	out := MixBackground(pcm, bg, 0.01, 0)
	var sum float64
	for _, v := range out {
		f := float64(v) / 32768
		sum += f * f
	}
	if rms := math.Sqrt(sum / float64(len(out))); math.Abs(rms-0.01) > 0.001 {
		t.Fatalf("背景雑音の実効値が目標と違う: %v", rms)
	}
	if out[0] == MixBackground(pcm, bg, 0.01, 250)[0] && out[1] == MixBackground(pcm, bg, 0.01, 250)[1] {
		t.Fatal("offset で読み始め位置が変わっていない")
	}
	if got := MixBackground(pcm, nil, 0.01, 0); &got[0] != &pcm[0] {
		t.Fatal("背景雑音なしなら元の音声をそのまま返す")
	}
}

// 同じ名前・音量でも内容が違う背景雑音は別の ID になる。
func TestBackgroundTagIncludesContent(t *testing.T) {
	a := BackgroundTag("noise", []int16{1, 2, 3}, -50)
	b := BackgroundTag("noise", []int16{1, 2, 4}, -50)
	if a == b {
		t.Fatalf("内容が違うのに同じタグ: %s", a)
	}
	if a != BackgroundTag("noise", []int16{1, 2, 3}, -50) {
		t.Fatal("同じ内容なら同じタグになるはず")
	}
	if !strings.HasPrefix(a, "noise-") || !strings.HasSuffix(a, "-50") {
		t.Fatalf("タグの形式: %s", a)
	}
}

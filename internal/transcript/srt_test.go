package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestSplitCueText(t *testing.T) {
	got := splitCueText("こんにちは。今日は晴れです！ Hello world. Version 3.14 is out")
	want := []string{"こんにちは。", "今日は晴れです！", "Hello world.", "Version 3.14 is out"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestSplitCueTextLongSentence(t *testing.T) {
	long := strings.Repeat("あ", 30) + "、" + strings.Repeat("い", 30) + "、" + strings.Repeat("う", 100)
	for _, c := range splitCueText(long) {
		if n := len([]rune(c)); n > srtMaxRunes || n == 0 {
			t.Fatalf("cue の長さ %d: %q", n, c)
		}
	}
	words := strings.Repeat("word ", 30)
	for _, c := range splitCueText(words) {
		if strings.HasPrefix(c, " ") || strings.HasSuffix(c, " ") || len([]rune(c)) > srtMaxRunes {
			t.Fatalf("英文の分割が不正: %q", c)
		}
	}
}

// 時刻は順に並び、重ならず、0 長にならない (短い区間・逆転した区間でも)。
func TestPlanCuesMonotonic(t *testing.T) {
	cases := []struct {
		start, end time.Duration
		text       string
	}{
		{0, 2 * time.Second, "一つ目。二つ目。三つ目。"},
		{1 * time.Second, 1*time.Second + 50*time.Millisecond, "とても短い区間。でも文は二つ。"},
		{3 * time.Second, 3 * time.Second, "長さゼロ。"},
		{5 * time.Second, 4 * time.Second, "終わりが前。"},
		{10 * time.Hour, 10*time.Hour + 3*time.Second, strings.Repeat("長い動画の後半です。", 5)},
	}
	var prev time.Duration
	for _, c := range cases {
		cues := PlanCues(c.start, c.end, c.text, prev)
		if len(cues) == 0 {
			t.Fatalf("cue が無い: %q", c.text)
		}
		// 区間 (直前の字幕と重なる分は後ろへずらす) の中に収まる。
		// 区間が srtMinCue より短いときだけ、最短表示の分だけ終わりを超えてよい。
		lo := max(c.start, prev)
		hi := max(c.end, lo+srtMinCue)
		for _, q := range cues {
			if q.Start < prev {
				t.Fatalf("重なり: %v < %v (%q)", q.Start, prev, q.Text)
			}
			if q.End-q.Start < srtMinCue {
				t.Fatalf("短すぎる cue: %v〜%v", q.Start, q.End)
			}
			if q.Start < lo || q.End > hi {
				t.Fatalf("区間 %v〜%v の外: %v〜%v (%q)", lo, hi, q.Start, q.End, q.Text)
			}
			prev = q.End
		}
	}
	if got := PlanCues(0, time.Second, "  ", 0); got != nil {
		t.Fatalf("空文に cue: %v", got)
	}
}

func TestSRTFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.srt")
	s, err := CreateSRT(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(1500*time.Millisecond, 4*time.Second, "はじめまして。よろしく。"); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(3661*time.Second, 3663*time.Second, "一時間後"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "1\n00:00:01,500 --> 00:00:02,958\nはじめまして。\n\n" +
		"2\n00:00:02,958 --> 00:00:04,000\nよろしく。\n\n" +
		"3\n01:01:01,000 --> 01:01:03,000\n一時間後\n\n"
	if string(b) != want {
		t.Fatalf("got:\n%s", b)
	}
}

// 日本語の長い文は語の切れ目で、ほぼ同じ長さに分ける。
func TestHardSplitJapaneseBoundary(t *testing.T) {
	got := splitCueText("または故意の虐待によって成長過程で大人によって社会への適応が阻まれた子供たちの数少ない不幸な事例を取り上げることです。")
	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	for _, c := range got {
		if n := len([]rune(c)); n > srtMaxRunes || n < 15 {
			t.Fatalf("偏った分割: %q", got)
		}
	}
	first := []rune(got[0])
	second := []rune(got[1])
	if !unicode.Is(unicode.Hiragana, first[len(first)-1]) || unicode.Is(unicode.Hiragana, second[0]) {
		t.Fatalf("語の途中で分けた: %q", got)
	}
}

// 短い区間に文が複数あっても、字幕は区間の外へ伸びない (まとめて表示する)。
func TestPlanCuesShortSegmentStaysInside(t *testing.T) {
	start, end := 10*time.Second, 10*time.Second+700*time.Millisecond
	cues := PlanCues(start, end, "はい。そうです。ありがとうございます。", 0)
	if cues[0].Start != start || cues[len(cues)-1].End != end {
		t.Fatalf("区間 %v〜%v に収まらない: %+v", start, end, cues)
	}
	for _, c := range cues {
		if c.End-c.Start < srtMinCue {
			t.Fatalf("短すぎる cue: %+v", cues)
		}
	}
	// 0.3 秒未満の区間は 1 枚にまとめる。
	one := PlanCues(start, start+100*time.Millisecond, "はい。いいえ。", 0)
	if len(one) != 1 || one[0].Text != "はい。\nいいえ。" || one[0].End != start+srtMinCue {
		t.Fatalf("極短区間: %+v", one)
	}
}

// 表示幅が 1 行の目安を超える字幕は、中ほどの読点や語の切れ目で 2 行に分ける。
func TestWrapCueText(t *testing.T) {
	cases := map[string]string{
		// 36 文字。中ほどの読点の後で分ける。
		"サンプル商事のえっと開発チームから、新しい機能を紹介させていただきます。": "サンプル商事のえっと開発チームから、\n新しい機能を紹介させていただきます。",
		// 読点が無ければ、ひらがなの後に漢字・カタカナが続く位置で分ける。
		"思ったより機械に任せる範囲が大きいなっていう印象を持ちました": "思ったより機械に任せる範囲が\n大きいなっていう印象を持ちました",
		// 短い行と、半角 42 桁以内の英文はそのまま。
		"ABC2026の発表としまして、":                          "ABC2026の発表としまして、",
		"Students can define their positions here.": "Students can define their positions here.",
		// 長い英文は中ほどの空白で分ける。
		"Appropriate use of blogs can empower students to think": "Appropriate use of blogs can\nempower students to think",
	}
	for in, want := range cases {
		if got := wrapCueText(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	// 1 枚の上限 (42 文字) の日本語は、どちらの行も 1 行の目安に近い長さになる。
	long := strings.Repeat("あいうえおかきくけこ", 4) + "まみ"
	for _, line := range strings.Split(wrapCueText(long), "\n") {
		if n := len([]rune(line)); n < 13 || n > 29 {
			t.Fatalf("偏った分け方: %q", wrapCueText(long))
		}
	}
	// 行頭に句読点や長音を置かない。
	for _, line := range strings.Split(wrapCueText("聞き間違いであったりだとかというところで、えっと、もっともらしく書いちゃうっていうところや"), "\n") {
		if isCueMark([]rune(line)[0]) {
			t.Fatalf("行頭に記号: %q", line)
		}
	}
}

// 2 行は偏らない (読点を優先しても目標から大きく離れない)。
func TestWrapCueTextBalanced(t *testing.T) {
	got := wrapCueText("この説明をするにあたって、なぜえっと思いついたかというところなんですけれども、")
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("got %q", got)
	}
	for _, l := range lines {
		if n := len([]rune(l)); n > 23 {
			t.Fatalf("偏った分け方: %q", got)
		}
	}
}

// 長い文を字幕に分けるときも、句読点や小さい仮名で始まる字幕を作らない。
func TestSplitCueTextNoLeadingMark(t *testing.T) {
	for _, text := range []string{
		"道具を作るっていう話になると開発の人件費や機械の代金っていうのはどんなものがかかるかっていうのが想像つくかと思います。",
		"新しい道具が出てくる前まではずっと人が担っていた、えっと、もともと人が担っていた作業として、えっと、やっぱりその、",
	} {
		for _, c := range splitCueText(text) {
			if isCueMark([]rune(c)[0]) {
				t.Fatalf("記号で始まる字幕: %q (%q)", c, splitCueText(text))
			}
		}
	}
}

// 発言が読点から始まっても、字幕は読点から始めない。
func TestSRTAddTrimsLeadingComma(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.srt")
	w, err := CreateSRT(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(0, 2*time.Second, "、えっと、もともと"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "\n、") {
		t.Fatalf("読点で始まる字幕: %q", b)
	}
}

// 読点に寄せても、長い方の行は半分 + srtLineSlack に収める。
func TestWrapCueTextLimitsWidth(t *testing.T) {
	for _, text := range []string{
		"よくある話だと思うんですけど、これって本当にそうなのかなっていうところで、えっと、",
		"試作品の確認を素早く何度も行うっていうところが、えっと、やっぱり大事な点としては、",
	} {
		total := textWidth(text)
		for _, l := range strings.Split(wrapCueText(text), "\n") {
			if textWidth(l) > max(srtLineWidth, (total+1)/2)+srtLineSlack {
				t.Fatalf("幅が広すぎる行: %q (%q)", l, wrapCueText(text))
			}
		}
	}
}

// 短い区間で複数の文を 1 枚にまとめても、SRT に書く字幕は 2 行以内にする。
func TestSRTAddAtMostTwoLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.srt")
	w, err := CreateSRT(path)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{
		strings.Repeat("あ", 30) + "。" + strings.Repeat("い", 30) + "。",
		"はい。" + strings.Repeat("う", 30) + "。そう。" + strings.Repeat("え", 20) + "。",
		"Yes. " + strings.Repeat("word ", 12) + "No. " + strings.Repeat("text ", 12),
	}
	for i, text := range texts {
		at := time.Duration(i) * time.Second
		if err := w.Add(at, at+400*time.Millisecond, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	blocks := strings.Split(strings.TrimSpace(string(b)), "\n\n")
	if len(blocks) != len(texts) {
		t.Fatalf("字幕 %d 枚 (want %d): %q", len(blocks), len(texts), b)
	}
	for _, blk := range blocks {
		if body := strings.Split(blk, "\n")[2:]; len(body) > 2 {
			t.Fatalf("3 行以上の字幕: %q", blk)
		}
	}
}

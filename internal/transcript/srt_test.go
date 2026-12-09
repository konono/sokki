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

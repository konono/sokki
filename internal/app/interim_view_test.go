package app

import (
	"strings"
	"testing"

	"github.com/konono/sokki/internal/translation"
	"github.com/konono/sokki/internal/ui"
)

func newInterimTestView(t *testing.T) *view {
	t.Helper()
	term := &syncBuffer{}
	v := &view{con: ui.NewWith(term, true), split: ui.NewSplit(term, 30, 80, false)}
	v.Start()
	t.Cleanup(v.Stop)
	return v
}

func screen(v *view) string { return strings.Join(v.split.Snapshot(), "\n") }

func unit(id, src int, state, ja string) translation.Unit {
	return translation.Unit{ID: id, Version: 1, Seq: uint64(id*100 + len(state) + len(ja)), SourceIndices: []int{src},
		Source: []string{"[00:00:01] We ship on Friday."}, State: state, Japanese: ja}
}

func TestInterimTranslationShownUnderInterimLine(t *testing.T) {
	v := newInterimTestView(t)
	v.InterimSegment(7, "[00:00:01] We ship")
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 1, Japanese: "出荷します"})
	out := screen(v)
	if !strings.Contains(out, "We ship") || !strings.Contains(out, "JA（仮）: 出荷します") {
		t.Fatalf("screen:\n%s", out)
	}
	// The next interim line keeps the previous provisional text until a newer one is done.
	v.InterimSegment(7, "[00:00:01] We ship on Friday")
	if out := screen(v); !strings.Contains(out, "on Friday") || !strings.Contains(out, "出荷します") {
		t.Fatalf("provisional text was blanked:\n%s", out)
	}
	// Older versions and other segments are ignored right before drawing.
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 1, Japanese: "古い"})
	v.InterimTranslation(translation.InterimResult{Segment: 8, Version: 2, Japanese: "別の発話"})
	if out := screen(v); strings.Contains(out, "古い") || strings.Contains(out, "別の発話") {
		t.Fatalf("stale result shown:\n%s", out)
	}
	// A new segment starts without the previous provisional text.
	v.InterimSegment(8, "[00:00:05] Next")
	if out := screen(v); strings.Contains(out, "出荷します") {
		t.Fatalf("previous segment's text kept:\n%s", out)
	}
}

// When the segment is confirmed, the provisional text moves to the line's slot
// and stays until the final translation is complete, then is replaced at once.
func TestCarriedInterimStaysUntilFinalTranslation(t *testing.T) {
	v := newInterimTestView(t)
	v.InterimSegment(7, "[00:00:01] We ship on Friday")
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 2, Japanese: "金曜に出荷"})
	v.CarryInterim(7, 0)
	v.ClearInterim() // the English interim line goes away; the carried text must not
	for _, u := range []translation.Unit{unit(1, 0, "queued", ""), unit(1, 0, "generating", ""), unit(1, 0, "provisional", "金曜")} {
		v.Translation(u)
		out := screen(v)
		if !strings.Contains(out, "JA（仮）: 金曜に出荷") || strings.Contains(out, "翻訳中") {
			t.Fatalf("state %s:\n%s", u.State, out)
		}
	}
	v.Translation(unit(1, 0, "final", "金曜日に出荷します。"))
	out := screen(v)
	if !strings.Contains(out, "JA: 金曜日に出荷します。") || strings.Contains(out, "仮") {
		t.Fatalf("final not shown:\n%s", out)
	}
}

func TestCarriedInterimGivesWayToFailure(t *testing.T) {
	v := newInterimTestView(t)
	v.InterimSegment(7, "[00:00:01] We ship")
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 1, Japanese: "出荷"})
	v.CarryInterim(7, 0)
	v.ClearInterim()
	u := unit(1, 0, "failed", "")
	u.Error = "timeout"
	v.Translation(u)
	if out := screen(v); !strings.Contains(out, "未訳: timeout") || strings.Contains(out, "出荷") {
		t.Fatalf("screen:\n%s", out)
	}
}

// A discarded confirmation (noise, duplicate, save failure) clears the
// provisional text, and a late result never brings it back.
func TestClearedInterimIsNotRevived(t *testing.T) {
	v := newInterimTestView(t)
	v.InterimSegment(7, "[00:00:01] uh")
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 1, Japanese: "えー"})
	v.ClearInterim()
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 2, Japanese: "遅れた仮訳"})
	v.CarryInterim(7, 0) // nothing to carry
	v.Translation(unit(1, 0, "queued", ""))
	out := screen(v)
	if strings.Contains(out, "えー") || strings.Contains(out, "遅れた仮訳") || !strings.Contains(out, "翻訳中") {
		t.Fatalf("screen:\n%s", out)
	}
}

// Without the split screen (non-TTY output), provisional text is never written.
func TestInterimTranslationNotWrittenWithoutSplit(t *testing.T) {
	var buf syncBuffer
	v := &view{con: ui.NewWith(&buf, false)}
	v.InterimSegment(7, "[00:00:01] We ship")
	v.InterimTranslation(translation.InterimResult{Segment: 7, Version: 1, Japanese: "出荷します"})
	v.CarryInterim(7, 0)
	v.Translation(unit(1, 0, "queued", ""))
	if out := buf.String(); strings.Contains(out, "出荷します") {
		t.Fatalf("non-TTY output has provisional text:\n%s", out)
	}
}

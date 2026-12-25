package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixtures = "testdata/meetings" // 架空の会議だけ

func TestReadTranscriptAndHistory(t *testing.T) {
	base := filepath.Join(fixtures, "2030-01-02_100000_Fictional release review")
	tr, err := ReadTranscript(base + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Lines) != 6 || !tr.Completed || tr.Start.IsZero() {
		t.Fatalf("transcript = %d lines, completed=%v, start=%v", len(tr.Lines), tr.Completed, tr.Start)
	}
	if l := tr.Lines[4]; l.Index != 4 || l.Offset != 20*time.Second || !strings.Contains(l.Text, "April 13th") {
		t.Fatalf("line 4 = %+v", l)
	}
	hist, err := ReadHistory(base + ".history.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("versions = %d", len(hist))
	}
	if hist[0].Version != 1 || hist[0].AppliedThrough != 3 || hist[0].Topic != "Release date" {
		t.Fatalf("v1 = %+v", hist[0])
	}
	v2 := hist[1]
	if v2.AppliedThrough != 6 || v2.Title != "Fictional release review" || v2.UpdatedAt.IsZero() {
		t.Fatalf("v2 = %+v", v2)
	}
	// A horizontal rule inside the summary stays; the version separator does not.
	if !strings.Contains(v2.Summary, "Wednesday.\n\n---\n\n- Release moves") || strings.HasSuffix(v2.Summary, "---") {
		t.Fatalf("v2 summary = %q", v2.Summary)
	}
	if strings.Contains(hist[0].Summary, "---") {
		t.Fatalf("v1 summary kept the separator: %q", hist[0].Summary)
	}
}

func TestGroupPairsByBaseName(t *testing.T) {
	ms, others, err := Group(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 4 || len(others) != 1 || others[0] != "README-fictional.txt" {
		t.Fatalf("meetings = %d, others = %v", len(ms), others)
	}
	a, err := Find(ms, "2030-01-02_100000")
	if err != nil {
		t.Fatal(err)
	}
	if a.Transcript == "" || a.Board == "" || a.History == "" || a.State == "" || a.ID() != "2030-01-02_100000" {
		t.Fatalf("meeting A = %+v", a)
	}
	if _, err := Find(ms, "2099-01-01_000000"); err == nil {
		t.Fatal("unknown id must fail")
	}
}

func TestInventoryFlagsProblems(t *testing.T) {
	r, err := Inventory(fixtures, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Meeting{}
	for _, m := range r.Meetings {
		by[m.ID] = m
	}
	a := by["2030-01-02_100000"]
	if len(a.Issues) != 0 || a.Language != "en" || !a.Renamed || a.HistoryVersions != 2 || a.StateVersion != 2 || a.Provider != "unknown" || !a.BoardReplayable() {
		t.Fatalf("A = %+v", a)
	}
	if a.NumericShare <= 0 {
		t.Fatalf("A numeric share = %v", a.NumericShare)
	}
	b := by["2030-01-03_140000"]
	if b.Language != "ja" || !has(b.Issues, IssueBoardEdited) || !has(b.Issues, IssueIncomplete) || b.BoardReplayable() {
		t.Fatalf("B = %+v", b)
	}
	if c := by["2030-01-04_090000"]; !has(c.Issues, IssueEmpty) {
		t.Fatalf("C = %+v", c)
	}
	d := by["2030-01-05_090000"]
	if !has(d.Issues, IssueNoTranscript) || !has(d.Issues, IssueNoHistory) || !has(d.Issues, IssueNoState) {
		t.Fatalf("D = %+v", d)
	}
	var sb strings.Builder
	r.WriteSummary(&sb)
	out := sb.String()
	// The printable summary carries counts only, never titles or text.
	for _, secret := range []string{"Fictional", "release", "Ken", "定例"} {
		if strings.Contains(out, secret) {
			t.Fatalf("summary leaks %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "meetings: 4") || !strings.Contains(out, "board_maybe_edited") {
		t.Fatalf("summary = %s", out)
	}
}

func TestSplitIsStableAndPerMeeting(t *testing.T) {
	mk := func(id string) Meeting { return Meeting{ID: id, Language: "ja", DurationSec: 600} }
	ms := []Meeting{mk("2030-01-01_000001"), mk("2030-01-01_000002"), mk("2030-01-01_000003"), mk("2030-01-01_000004"), mk("2030-01-01_000001")}
	assignSplit(ms)
	again := append([]Meeting(nil), ms...)
	assignSplit(again)
	n := map[string]int{}
	for i := range ms {
		if ms[i].Split != again[i].Split || ms[i].Split == "" {
			t.Fatalf("split changed: %v vs %v", ms[i], again[i])
		}
		n[ms[i].Split]++
	}
	if ms[0].Split != ms[4].Split {
		t.Fatal("two versions of the same meeting must land on the same side")
	}
	if n["tune"] == 0 || n["final"] == 0 {
		t.Fatalf("split = %v", n)
	}
}

// Adding meetings must never move an existing one to the other side, or the
// final holdout would leak into tuning.
func TestSplitDoesNotChangeWhenMeetingsAreAdded(t *testing.T) {
	mk := func(id, lang string) Meeting { return Meeting{ID: id, Language: lang, DurationSec: 600} }
	before := []Meeting{mk("2030-01-02_100000", "en"), mk("2030-01-03_140000", "en")}
	assignSplit(before)
	for n := 0; n < 200; n++ {
		after := append([]Meeting(nil), before...)
		after = append(after, mk(fmt.Sprintf("2030-02-01_%06d", n), "en"))
		assignSplit(after)
		for i := range before {
			if after[i].Split != before[i].Split {
				t.Fatalf("adding meeting %d moved %s from %s to %s", n, before[i].ID, before[i].Split, after[i].Split)
			}
		}
	}
	// The same ID in different language/length groups still lands on one side.
	both := []Meeting{mk("2030-01-02_100000", "en"), {ID: "2030-01-02_100000", Language: "ja", DurationSec: 7200}}
	assignSplit(both)
	if both[0].Split != both[1].Split {
		t.Fatalf("same id split differently: %s / %s", both[0].Split, both[1].Split)
	}
}

func TestInventoryFlagsBrokenState(t *testing.T) {
	dir := t.TempDir()
	base := "2030-01-02_100000_Fictional release review"
	for _, suffix := range []string{".txt", ".md", ".history.md"} {
		data, err := os.ReadFile(filepath.Join(fixtures, base+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, base+suffix), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "."+base+".board.json"), []byte(`{"version": 2,`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Inventory(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Meetings) != 1 {
		t.Fatalf("meetings = %d", len(r.Meetings))
	}
	m := r.Meetings[0]
	if !has(m.Issues, IssueInvalidState) || has(m.Issues, IssueNoState) || has(m.Issues, IssueStateMismatch) || m.StateVersion != 0 {
		t.Fatalf("issues = %v state = %d", m.Issues, m.StateVersion)
	}
}

// Files checked out with CRLF (Windows) must not look hand-edited.
func TestBoardComparisonIgnoresCRLF(t *testing.T) {
	dir := t.TempDir()
	base := "2030-01-02_100000_Fictional release review"
	for _, suffix := range []string{".md", ".history.md"} {
		data, err := os.ReadFile(filepath.Join(fixtures, base+suffix))
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if err := os.WriteFile(filepath.Join(dir, base+suffix), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	edited, err := boardDiffersFromHistory(filepath.Join(dir, base+".md"), filepath.Join(dir, base+".history.md"))
	if err != nil || edited {
		t.Fatalf("edited = %v, err = %v", edited, err)
	}
}

func TestCheckLocalProviderRefusesClaude(t *testing.T) {
	if err := CheckLocalProvider("claude"); err == nil || !strings.Contains(err.Error(), "外部 API") {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{"omlx", "ollama"} {
		if err := CheckLocalProvider(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := ReplayTranslation(context.Background(), []Line{{Text: "x"}}, TranslateOptions{Provider: "claude", StorePath: filepath.Join(t.TempDir(), "x")}); err == nil {
		t.Fatal("ReplayTranslation must refuse claude")
	}
}

// fakeOMLX streams a fixed Japanese reply in two chunks after a short delay.
func fakeOMLX(t *testing.T, delay time.Duration) (string, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		chunk := func(s string, finish any) {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": s}, "finish_reason": finish}}})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			f.Flush()
		}
		if body["max_tokens"] == float64(1) { // preload
			chunk("は", "length")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		requests.Add(1)
		time.Sleep(delay)
		chunk("訳", nil)
		time.Sleep(delay)
		chunk("文", "stop")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1", &requests
}

func TestReplayTranslationLineStrategy(t *testing.T) {
	url, requests := fakeOMLX(t, 20*time.Millisecond)
	tr, err := ReadTranscript(filepath.Join(fixtures, "2030-01-02_100000_Fictional release review.txt"))
	if err != nil {
		t.Fatal(err)
	}
	run, err := ReplayTranslation(context.Background(), tr.Lines, TranslateOptions{
		Provider: "omlx", Model: "m", URL: url, Strategy: "line",
		Interval: 60 * time.Millisecond, StorePath: filepath.Join(t.TempDir(), "out.translation.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Versions) != 6 || requests.Load() != 6 {
		t.Fatalf("versions = %d, requests = %d", len(run.Versions), requests.Load())
	}
	for _, v := range run.Versions {
		if v.State != "final" && v.State != "complete" {
			t.Fatalf("unit %d state = %s (%s)", v.Unit, v.State, v.Error)
		}
		if v.Japanese != "訳文" || len(v.Lines) != 1 {
			t.Fatalf("unit = %+v", v)
		}
		// First text comes after the first chunk, done after the second.
		// Only the order is checked: timer jitter makes exact gaps flaky, and both
		// chunks can be read in one pass (seen on Windows), so equal times are allowed.
		if f, d := v.FirstMS(), v.DoneMS(); f < 15 || d < f {
			t.Fatalf("unit %d first=%.0fms done=%.0fms", v.Unit, f, d)
		}
	}
	st := run.Summarize()
	if st.Done != 6 || st.Superseded != 0 || st.FirstP50MS < 0 || st.DoneP95MS < st.FirstP50MS || st.ShortVersions != 6 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestReplayTranslationPairStrategyCountsRevisions(t *testing.T) {
	url, _ := fakeOMLX(t, 5*time.Millisecond)
	lines := []Line{{Index: 0, Text: "First half"}, {Index: 1, Text: "second half."}}
	run, err := ReplayTranslation(context.Background(), lines, TranslateOptions{
		Provider: "omlx", Model: "m", URL: url, Strategy: "pair",
		Interval: 100 * time.Millisecond, StorePath: filepath.Join(t.TempDir(), "out.translation.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Versions) != 2 || run.Versions[0].Unit != run.Versions[1].Unit || run.Versions[1].Version != 2 {
		t.Fatalf("versions = %+v", run.Versions)
	}
	if got := run.Versions[1].Lines; len(got) != 2 {
		t.Fatalf("version 2 lines = %v", got)
	}
}

// With no gap the second line arrives while version 1 is still queued or
// generating. Version 1 must still be recorded (as superseded) and every time
// must come from the worker's own event, not from when the sink got to it.
func TestReplayTranslationPairNoGapKeepsSupersededVersion(t *testing.T) {
	url, _ := fakeOMLX(t, 5*time.Millisecond)
	lines := []Line{{Index: 0, Text: "First half"}, {Index: 1, Text: "second half."}}
	for i := 0; i < 10; i++ {
		run, err := ReplayTranslation(context.Background(), lines, TranslateOptions{
			Provider: "omlx", Model: "m", URL: url, Strategy: "pair",
			StorePath: filepath.Join(t.TempDir(), "out.translation.jsonl"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(run.Versions) != 2 || run.Versions[0].Version != 1 || run.Versions[1].Version != 2 {
			t.Fatalf("run %d: versions = %+v", i, run.Versions)
		}
		v1, v2 := run.Versions[0], run.Versions[1]
		if !v1.Superseded || !v1.DoneAt.IsZero() {
			t.Fatalf("run %d: version 1 = %+v", i, v1)
		}
		// Equal times are allowed: both chunks can be read in one pass (seen on Windows).
		if v2.Superseded || v2.FirstAt.IsZero() || v2.DoneAt.Before(v2.FirstAt) {
			t.Fatalf("run %d: version 2 first=%v done=%v", i, v2.FirstAt, v2.DoneAt)
		}
		if st := run.Summarize(); st.Superseded != 1 || st.Done != 1 {
			t.Fatalf("run %d: stats = %+v", i, st)
		}
	}
}

func TestReplayTranslationNeedsJSONLStorePath(t *testing.T) {
	_, err := ReplayTranslation(context.Background(), []Line{{Text: "x"}}, TranslateOptions{Provider: "omlx", Model: "m", URL: "http://127.0.0.1:1/v1", StorePath: filepath.Join(t.TempDir(), "out.txt")})
	if err == nil || !strings.Contains(err.Error(), ".translation.jsonl") {
		t.Fatalf("err = %v", err)
	}
}

func TestReplayTranslationReportsStorageError(t *testing.T) {
	url, _ := fakeOMLX(t, time.Millisecond)
	dir := filepath.Join(t.TempDir(), "gone")
	_, err := ReplayTranslation(context.Background(), []Line{{Text: "Hello."}}, TranslateOptions{
		Provider: "omlx", Model: "m", URL: url, Strategy: "line",
		StorePath: filepath.Join(dir, "out.translation.jsonl"), // フォルダが無いので保存できない
	})
	if err == nil || !strings.Contains(err.Error(), "保存できません") {
		t.Fatalf("err = %v", err)
	}
}

func TestPercentile(t *testing.T) {
	xs := []float64{5, 1, 4, 2, 3}
	if pct(xs, 50) != 3 || pct(xs, 95) != 5 || pct(xs, 100) != 5 || pct(nil, 50) != -1 {
		t.Fatalf("pct wrong: %v %v %v", pct(xs, 50), pct(xs, 95), pct(xs, 100))
	}
}

func has(xs []string, s string) bool { return contains(xs, s) }

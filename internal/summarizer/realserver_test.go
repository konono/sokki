package summarizer

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRealOMLXSummary は起動済みの oMLX (OpenAI 互換) で会議ボードを 1 回作る。
// SOKKI_SUMMARY_TEST_URL (例: http://127.0.0.1:8000/v1) と SOKKI_SUMMARY_TEST_MODEL を
// 指定したときだけ動く。会議は架空。
func TestRealOMLXSummary(t *testing.T) {
	url, model := os.Getenv("SOKKI_SUMMARY_TEST_URL"), os.Getenv("SOKKI_SUMMARY_TEST_MODEL")
	if url == "" || model == "" {
		t.Skip("SOKKI_SUMMARY_TEST_URL / SOKKI_SUMMARY_TEST_MODEL not set")
	}
	p, err := NewOMLXProvider(model, url)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	select {
	case <-p.ReadyDone():
	case <-time.After(localStartupLimit):
		t.Fatal("preload timed out")
	}
	if st, err := p.Readiness(); st != "ready" {
		t.Fatalf("readiness = %q, %v", st, err)
	}
	lines := []string{
		"Let's decide the release date for the mobile app.",
		"QA found two crash bugs on Android yesterday.",
		"I don't think we can ship on Friday if those are open.",
		"Ken will fix both bugs by Wednesday.",
		"Then we ship next Monday, April 13th, not Friday.",
		"Maria owns the store submission.",
	}
	in := Input{MaxChars: 2000, Final: true}
	for i, s := range lines {
		in.NewLines = append(in.NewLines, Line{Index: i + 1, At: "10:00:0" + string(rune('0'+i)), Text: s})
	}
	start := time.Now()
	out, err := p.Summarize(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%.1fs\ntitle: %s\ntopic: %s\nsummary:\n%s", time.Since(start).Seconds(), out.Title, out.Topic, out.Summary)
	if !strings.Contains(out.Summary, "13") {
		t.Errorf("summary lost the release date (April 13th)")
	}
}

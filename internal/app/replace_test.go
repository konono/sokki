package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/ui"
	"github.com/konono/sokki/internal/vad"
)

// 置換辞書は保存行に反映され、重複抑制は置換後の表記で判定される。
func TestTranscribeLoopAppliesReplacements(t *testing.T) {
	cfg := config.Default()
	cfg.FinalStrategy = config.FinalWhole
	cfg.Replacements = []transcript.Replacement{
		{From: "クバネティス", To: "Kubernetes"},
		{From: "Kubernetis", To: "Kubernetes"},
	}
	// 2 区間目は綴りの違う同じ発話。置換後は同文になり、直後なので重複として抑制される。
	fake := &fakeTranscriber{texts: []string{"クバネティスを更新します", "Kubernetisを更新します"}}
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	writer, err := transcript.New(t.TempDir(), start)
	if err != nil {
		t.Fatal(err)
	}
	audio := make([]int16, config.SampleRate)
	events := make(chan vad.Event, 2)
	events <- vad.Event{Kind: vad.Final, Audio: audio, Start: 0, End: time.Second}
	events <- vad.Event{Kind: vad.Final, Audio: audio, Start: time.Second, End: 2 * time.Second}
	close(events)
	transcribeLoop(context.Background(), cfg, fake, writer, &view{con: ui.NewWith(os.Stderr, false)}, events, nil, "")
	if err := writer.Close(start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(writer.Path())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, "[") {
			_, body := splitLine(l)
			lines = append(lines, body)
		}
	}
	if len(lines) != 1 || lines[0] != "Kubernetesを更新します" {
		t.Fatalf("lines = %q", lines)
	}
	if strings.Contains(string(data), "クバネティス") {
		t.Fatalf("original spelling must not be saved:\n%s", data)
	}
}

// 用語集 (読みが近い語も直す) は置換辞書のあとに当たり、保存行に反映される。
func TestTranscribeLoopAppliesGlossary(t *testing.T) {
	cfg := config.Default()
	cfg.FinalStrategy = config.FinalWhole
	cfg.Replacements = []transcript.Replacement{{From: "えーと、", To: ""}}
	cfg.Terms = []glossary.Term{{Term: "Kubernetes", Readings: []string{"クバネティス"}}}
	fake := &fakeTranscriber{texts: []string{"えーと、クーバネテスを更新します"}}
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	writer, err := transcript.New(t.TempDir(), start)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan vad.Event, 1)
	events <- vad.Event{Kind: vad.Final, Audio: make([]int16, config.SampleRate), Start: 0, End: time.Second}
	close(events)
	transcribeLoop(context.Background(), cfg, fake, writer, &view{con: ui.NewWith(os.Stderr, false)}, events, nil, "")
	if err := writer.Close(start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(writer.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Kubernetesを更新します") || strings.Contains(string(data), "えーと") {
		t.Fatalf("用語集が当たっていない:\n%s", data)
	}
}

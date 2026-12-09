package app

import (
	"context"
	"errors"
	"testing"

	"github.com/konono/sokki/internal/config"
)

// offlinePCM は「発話 → 無音」を n 回繰り返した PCM を作る (1 秒発話、1.5 秒無音)。
func offlinePCM(n int) []int16 {
	var frames [][]int16
	for i := 0; i < n; i++ {
		frames = append(frames, buildFrames(10, 50, 75)...)
	}
	var pcm []int16
	for _, f := range frames {
		pcm = append(pcm, f...)
	}
	return pcm
}

func TestTranscribeOfflineUsesRecordingPath(t *testing.T) {
	cfg := config.Default()
	cfg.FinalStrategy = config.FinalWhole
	// 3 区間。2 つ目は無音由来の定型句なので、録音時と同じく保存されない。
	fake := &fakeTranscriber{texts: []string{"本日の会議を始めます。", "ご視聴ありがとうございました", "議題は来週のリリースです。"}}
	res, err := TranscribeOffline(context.Background(), cfg, fake, offlinePCM(3))
	if err != nil {
		t.Fatal(err)
	}
	if res.Segments != 3 {
		t.Fatalf("segments = %d, want 3", res.Segments)
	}
	want := []string{"本日の会議を始めます。", "議題は来週のリリースです。"}
	if len(res.Lines) != len(want) {
		t.Fatalf("lines = %q, want %q", res.Lines, want)
	}
	for i := range want {
		if res.Lines[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, res.Lines[i], want[i])
		}
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %q", res.Warnings)
	}
}

func TestTranscribeOfflineReportsInferenceFailures(t *testing.T) {
	cfg := config.Default()
	cfg.FinalStrategy = config.FinalWhole
	fake := &fakeTranscriber{err: errors.New("backend down")}
	res, err := TranscribeOffline(context.Background(), cfg, fake, offlinePCM(2))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 0 || len(res.Warnings) == 0 {
		t.Fatalf("failures must surface as warnings with no lines: %+v", res)
	}
}

func TestTranscribeOfflineCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := TranscribeOffline(ctx, config.Default(), &fakeTranscriber{}, offlinePCM(1)); err == nil {
		t.Fatal("cancelled context must return an error")
	}
}

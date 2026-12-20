package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/translation"
	"github.com/konono/sokki/internal/vad"
)

// echoOMLX answers each translation with 訳<target> so tests can tell which
// text (interim or confirmed) produced a translation.
func echoOMLX(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := "は"
		if body.MaxTokens != 1 && len(body.Messages) > 0 {
			user := body.Messages[len(body.Messages)-1].Content
			if i := strings.Index(user, "<target>\n"); i >= 0 {
				rest := user[i+len("<target>\n"):]
				if j := strings.Index(rest, "\n</target>"); j >= 0 {
					reply = "訳<" + rest[:j] + ">"
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": reply}, "finish_reason": "stop"}}})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func waitScreen(t *testing.T, v *view, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		out := screen(v)
		if strings.Contains(out, want) {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen never showed %q:\n%s", want, out)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Interim line → provisional translation on screen → confirmed line → final
// translation. Provisional text never reaches the transcript, the translation
// files or the AI-facing live state.
func TestInterimTranslationThroughPipeline(t *testing.T) {
	v := newInterimTestView(t)
	dir := t.TempDir()
	writer, err := transcript.New(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lv := newLive("s", "", writer.Path(), time.Now(), nil, v)
	w, err := translation.NewWithOptions(translation.Options{
		Provider: "omlx", Model: "m", URL: echoOMLX(t), Strategy: translation.StrategyLine,
		OnInterim: v.InterimTranslation,
	}, writer.Path(), v.Translation, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	<-w.ReadyDone()

	client := &fakeTranscriber{texts: []string{"We ship", "We ship on Friday."}}
	run := func(kind vad.Kind) {
		ev := vad.Event{Kind: kind, Audio: make([]int16, 1600), Start: time.Second, End: 2 * time.Second}
		handleEventTranslated(context.Background(), client, writer, v, lv, ev, "", "whole", w, nil)
	}
	run(vad.Interim)
	waitScreen(t, v, "JA（仮）: 訳<We ship>")
	if strings.Contains(lv.interim, "訳") {
		t.Fatalf("live state has provisional text: %q", lv.interim)
	}

	run(vad.Final)
	out := waitScreen(t, v, "JA: 訳<We ship on Friday.>")
	if strings.Contains(out, "訳<We ship>") {
		t.Fatalf("provisional text left after the final translation:\n%s", out)
	}
	st := w.Wait(w.CloseSource())
	if st.StorageError != "" {
		t.Fatal(st.StorageError)
	}
	if err := writer.Close(time.Now()); err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSuffix(writer.Path(), ".txt")
	for _, p := range []string{writer.Path(), root + ".translation.jsonl", root + ".ja.txt"} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "訳<We ship>") {
			t.Fatalf("%s has provisional text:\n%s", filepath.Base(p), data)
		}
	}
	if s := w.InterimStats(); s.Delivered != 1 {
		t.Fatalf("interim stats = %+v", s)
	}
}

// A confirmed segment that turns out to be noise drops the provisional text.
func TestInterimTranslationDroppedWhenFinalIsNoise(t *testing.T) {
	v := newInterimTestView(t)
	writer, err := transcript.New(t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Windows では開いたままのファイルを一時フォルダごと消せないので閉じる。
	t.Cleanup(func() { _ = writer.Close(time.Now()) })
	w, err := translation.NewWithOptions(translation.Options{
		Provider: "omlx", Model: "m", URL: echoOMLX(t), Strategy: translation.StrategyLine,
		OnInterim: v.InterimTranslation,
	}, writer.Path(), v.Translation, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	<-w.ReadyDone()
	client := &fakeTranscriber{texts: []string{"Okay so", ""}}
	ev := vad.Event{Kind: vad.Interim, Audio: make([]int16, 1600), Start: time.Second, End: 2 * time.Second}
	handleEventTranslated(context.Background(), client, writer, v, nil, ev, "", "whole", w, nil)
	waitScreen(t, v, "JA（仮）")
	ev.Kind = vad.Final
	handleEventTranslated(context.Background(), client, writer, v, nil, ev, "", "whole", w, nil)
	if out := screen(v); strings.Contains(out, "訳<") {
		t.Fatalf("provisional text kept after a discarded final:\n%s", out)
	}
}

package translation

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konono/sokki/internal/omlx"
)

// TestRealOpenAICompatibleServer drives the line strategy against a running
// local OpenAI-compatible server (oMLX, or Ollama's /v1) and reports the time
// from Accept to the first Japanese text and to the finished translation.
//
//	SOKKI_TRANSLATION_TEST_URL=http://127.0.0.1:8000/v1 \
//	SOKKI_TRANSLATION_TEST_MODEL=gemma-4-e2b-it-4bit go test -run RealOpenAI -v ./internal/translation
//
// SOKKI_TRANSLATION_TEST_MANAGED=1 instead starts the oMLX prepared by
// `sokki setup --omlx` (the path used when translation.base_url is omitted)
// and checks that closing the worker stops it.
func TestRealOpenAICompatibleServer(t *testing.T) {
	url, model := os.Getenv("SOKKI_TRANSLATION_TEST_URL"), os.Getenv("SOKKI_TRANSLATION_TEST_MODEL")
	opts := Options{Provider: "omlx", Model: model, URL: url, Strategy: StrategyLine}
	var server *omlx.Server
	if os.Getenv("SOKKI_TRANSLATION_TEST_MANAGED") == "1" {
		env, err := omlx.DefaultEnv()
		if err == nil {
			err = env.Check()
		}
		if err != nil {
			t.Skipf("sokki setup --omlx が必要: %v", err)
		}
		opts.Model = omlx.ModelID
		opts.Launch = func(ctx context.Context) (string, func(), error) {
			s, err := env.Start(ctx)
			if err != nil {
				return "", nil, err
			}
			server = s
			return s.BaseURL, s.Close, nil
		}
	} else if url == "" || model == "" {
		t.Skip("SOKKI_TRANSLATION_TEST_URL / SOKKI_TRANSLATION_TEST_MODEL (または SOKKI_TRANSLATION_TEST_MANAGED=1) が未設定")
	}
	// A fictional meeting (no real meeting text in tests).
	lines := []string{
		"[00:00:01] Okay, let's get started with the release planning.",
		"[00:00:05] If the migration slips past March, we will not be able to cut the budget by fifteen percent.",
		"[00:00:11] Yeah.",
		"[00:00:13] Kenji will own the database cutover, and the deadline is April 3rd.",
		"[00:00:19] Actually, sorry, I meant April 10th, not the 3rd.",
		"[00:00:24] We don't need to rewrite the API, just the authentication layer.",
	}
	var mu sync.Mutex
	accepted := map[int]time.Time{}
	first := map[int]time.Duration{}
	final := map[int]time.Duration{}
	result := map[int]string{}
	start := time.Now()
	w, err := NewWithOptions(opts, filepath.Join(t.TempDir(), "m.txt"), func(u Unit) {
		mu.Lock()
		defer mu.Unlock()
		at, ok := accepted[u.ID]
		if !ok {
			return
		}
		if u.Japanese != "" {
			if _, seen := first[u.ID]; !seen {
				first[u.ID] = time.Since(at)
			}
		}
		if u.State == "final" {
			final[u.ID] = time.Since(at)
			result[u.ID] = u.Japanese
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-w.ReadyDone()
	if s := w.Status(); s.Readiness != "ready" {
		t.Fatalf("not ready: %s", s)
	}
	t.Logf("ready after %v (server start and model load)", time.Since(start).Round(time.Millisecond))
	for i, l := range lines {
		mu.Lock()
		accepted[i+1] = time.Now()
		mu.Unlock()
		w.Accept(i, l)
		time.Sleep(700 * time.Millisecond) // lines arrive faster than real speech
	}
	s := w.Wait(w.CloseSource())
	w.Close()
	if server != nil {
		resp, err := http.Get(server.BaseURL + "/models")
		if err == nil {
			resp.Body.Close()
			t.Fatalf("oMLX started by sokki is still answering after Close")
		}
	}
	if s.Pending != 0 || len(s.Failed) != 0 || len(s.Untranslated) != 0 {
		t.Fatalf("status = %s", s)
	}
	var firsts, finals []time.Duration
	for id := 1; id <= len(lines); id++ {
		t.Logf("#%d first=%v final=%v  %s\n      → %s", id, first[id].Round(time.Millisecond), final[id].Round(time.Millisecond), speechText(lines[id-1]), result[id])
		firsts, finals = append(firsts, first[id]), append(finals, final[id])
	}
	// The correction must keep the corrected date (regression: the old prompt
	// layout made Gemma 4 E2B translate the previous context line instead).
	if !strings.Contains(result[5], "10") {
		t.Errorf("correction lost: %q", result[5])
	}
	sort.Slice(firsts, func(i, j int) bool { return firsts[i] < firsts[j] })
	sort.Slice(finals, func(i, j int) bool { return finals[i] < finals[j] })
	t.Logf("first text: median=%v max=%v / finished: median=%v max=%v",
		firsts[len(firsts)/2].Round(time.Millisecond), firsts[len(firsts)-1].Round(time.Millisecond),
		finals[len(finals)/2].Round(time.Millisecond), finals[len(finals)-1].Round(time.Millisecond))
}

// TestRealInterimTranslation feeds a growing interim line (as the ASR does
// once a second), then the confirmed line, against the same real server.
// It reports how soon a provisional Japanese text appears and checks that the
// confirmed line still gets its own final translation.
func TestRealInterimTranslation(t *testing.T) {
	url, model := os.Getenv("SOKKI_TRANSLATION_TEST_URL"), os.Getenv("SOKKI_TRANSLATION_TEST_MODEL")
	opts := Options{Provider: "omlx", Model: model, URL: url, Strategy: StrategyLine}
	if os.Getenv("SOKKI_TRANSLATION_TEST_MANAGED") == "1" {
		env, err := omlx.DefaultEnv()
		if err == nil {
			err = env.Check()
		}
		if err != nil {
			t.Skipf("sokki setup --omlx が必要: %v", err)
		}
		opts.Model = omlx.ModelID
		opts.Launch = func(ctx context.Context) (string, func(), error) {
			s, err := env.Start(ctx)
			if err != nil {
				return "", nil, err
			}
			return s.BaseURL, s.Close, nil
		}
	} else if url == "" || model == "" {
		t.Skip("SOKKI_TRANSLATION_TEST_URL / SOKKI_TRANSLATION_TEST_MODEL (または SOKKI_TRANSLATION_TEST_MANAGED=1) が未設定")
	}
	var mu sync.Mutex
	var got []InterimResult
	var shownAt []time.Duration
	var t0 time.Time
	opts.OnInterim = func(r InterimResult) {
		mu.Lock()
		got = append(got, r)
		shownAt = append(shownAt, time.Since(t0))
		mu.Unlock()
	}
	done := make(chan Unit, 8)
	w, err := NewWithOptions(opts, filepath.Join(t.TempDir(), "m.txt"), func(u Unit) {
		if u.State == "final" || u.State == "failed" {
			done <- u
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	<-w.ReadyDone()
	// A fictional speech growing once a second.
	growing := []string{
		"If the migration slips",
		"If the migration slips past March, we will not",
		"If the migration slips past March, we will not be able to cut the budget",
	}
	t0 = time.Now()
	for _, text := range growing {
		w.Interim(42, text)
		time.Sleep(time.Second)
	}
	w.EndInterim()
	w.Accept(0, "[00:00:05] If the migration slips past March, we will not be able to cut the budget by fifteen percent.")
	var u Unit
	select {
	case u = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("no final translation")
	}
	mu.Lock()
	defer mu.Unlock()
	for i, r := range got {
		t.Logf("interim v%d at %v (from first interim line): %s", r.Version, shownAt[i].Round(time.Millisecond), r.Japanese)
	}
	t.Logf("final: %s", u.Japanese)
	t.Logf("stats: %+v", w.InterimStats())
	if len(got) == 0 || u.State != "final" || !strings.Contains(u.Japanese, "15") && !strings.Contains(u.Japanese, "十五") {
		t.Fatalf("interim = %d, final = %+v", len(got), u)
	}
}

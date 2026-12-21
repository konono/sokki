package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const fixtures = "../../internal/replay/testdata/meetings" // 架空の会議だけ

// snapshot records every file name and size so a run can prove it wrote nothing.
func snapshot(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		out[p] = info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestInventoryWritesOnlyToOut(t *testing.T) {
	src := t.TempDir()
	entries, err := os.ReadDir(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(fixtures, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, e.Name()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, src)
	out := filepath.Join(t.TempDir(), "result")
	var sb strings.Builder
	if err := runInventory([]string{"-src", src, "-out", out}, &sb); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, src)
	if len(before) != len(after) {
		t.Fatalf("source changed: %d -> %d entries", len(before), len(after))
	}
	for p, n := range before {
		if after[p] != n {
			t.Fatalf("source file changed: %s", p)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "inventory.json")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sb.String(), "Fictional") {
		t.Fatalf("stdout leaks a title: %s", sb.String())
	}
}

func TestOutMustBeOutsideSource(t *testing.T) {
	src := t.TempDir()
	for _, out := range []string{src, filepath.Join(src, "sub", "out")} {
		if _, _, err := outsideSource(src, out); err == nil {
			t.Fatalf("out %s inside src must be refused", out)
		}
	}
	if _, err := os.Stat(filepath.Join(src, "sub")); !os.IsNotExist(err) {
		t.Fatal("a refused out must not create directories inside src")
	}
	// A symlink outside that points into src is still inside.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(src, link); err != nil {
		t.Skip("symlink not available:", err)
	}
	if _, _, err := outsideSource(src, filepath.Join(link, "out")); err == nil {
		t.Fatal("out through a symlink into src must be refused")
	}
	if _, _, err := outsideSource(src, filepath.Join(t.TempDir(), "out")); err != nil {
		t.Fatal(err)
	}
}

func TestTranslateRefusesClaude(t *testing.T) {
	err := runTranslate([]string{"-src", fixtures, "-out", t.TempDir(), "-meeting", "2030-01-02_100000", "-provider", "claude"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "外部 API") {
		t.Fatalf("err = %v", err)
	}
}

// fakeOMLX answers every request with a one-chunk Japanese reply.
func fakeOMLX(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": "訳"}, "finish_reason": "stop"}}})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func TestTranslateWritesLogsToOut(t *testing.T) {
	out := t.TempDir()
	var stdout bytes.Buffer
	err := runTranslate([]string{"-src", fixtures, "-out", out, "-meeting", "2030-01-02_100000",
		"-provider", "omlx", "-model", "m", "-base-url", fakeOMLX(t), "-speed", "0", "-interval", "1ms"}, &stdout)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(out, "translate-2030-01-02_100000-omlx-line-run1")
	for _, p := range []string{root + ".json", root + ".translation.jsonl", root + ".ja.txt"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing %s: %v\n%s", filepath.Base(p), err, stdout.String())
		}
		if fi.Size() == 0 {
			t.Fatalf("%s is empty", filepath.Base(p))
		}
	}
	matches, _ := filepath.Glob(filepath.Join(out, "*.translation.jsonl.*"))
	if len(matches) != 0 {
		t.Fatalf("unexpected files: %v", matches)
	}
}

// fakeBoardOMLX answers summary requests with a fixed board (and warm-up with one token).
func fakeBoardOMLX(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		content, finish := "O", "length"
		if body.MaxTokens != 1 {
			b, _ := json.Marshal(map[string]string{"title": "架空の定例", "topic": "日程", "summary": "・リリースは金曜に決定"})
			content, finish = string(b), "stop"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}, "finish_reason": finish}}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func TestBoardWritesBlindPairAndKey(t *testing.T) {
	out := t.TempDir()
	var stdout bytes.Buffer
	err := runBoard([]string{"-src", fixtures, "-out", out, "-meeting", "2030-01-02_100000",
		"-provider", "omlx", "-model", "m", "-base-url", fakeBoardOMLX(t)}, &stdout)
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{"board-*.json", "board-pair-*.md", "board-key-*.json"} {
		matches, _ := filepath.Glob(filepath.Join(out, pattern))
		if len(matches) == 0 {
			t.Fatalf("no %s:\n%s", pattern, stdout.String())
		}
		fi, _ := os.Stat(matches[0])
		if fi.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
			t.Fatalf("%s mode = %v", matches[0], fi.Mode())
		}
	}
	// stdout has counts only: no meeting title, no board text.
	for _, leak := range []string{"Fictional", "架空の定例", "金曜"} {
		if strings.Contains(stdout.String(), leak) {
			t.Fatalf("stdout leaks %q:\n%s", leak, stdout.String())
		}
	}
	if !strings.Contains(stdout.String(), "mode=history") || !strings.Contains(stdout.String(), "failed=0 unapplied=0") {
		t.Fatalf("stdout = %s", stdout.String())
	}
}

func TestBoardFlags(t *testing.T) {
	for _, args := range [][]string{
		{"-src", fixtures, "-out", t.TempDir(), "-provider", "claude", "-meeting", "2030-01-02_100000"},
		{"-src", fixtures, "-out", t.TempDir()},                                                    // neither -meeting nor -split
		{"-src", fixtures, "-out", t.TempDir(), "-meeting", "2030-01-02_100000", "-split", "tune"}, // both
		{"-src", fixtures, "-out", t.TempDir(), "-split", "all"},
	} {
		if err := runBoard(args, io.Discard); err == nil {
			t.Errorf("%v: want error", args)
		}
	}
}

// fakeBoardOMLXFailingFinal answers normally, but fails the final update.
func fakeBoardOMLXFailingFinal(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.MaxTokens != 1 && strings.Contains(body.Messages[0].Content, "最終更新") {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		content, finish := "O", "length"
		if body.MaxTokens != 1 {
			b, _ := json.Marshal(map[string]string{"title": "架空の定例", "topic": "日程", "summary": "・リリースは金曜に決定"})
			content, finish = string(b), "stop"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}, "finish_reason": finish}}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func readKeys(t *testing.T, out string) []boardKey {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(out, "board-key-*.json"))
	if len(matches) != 1 {
		t.Fatalf("keys = %v", matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var keys []boardKey
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	return keys
}

// A failed final update leaves the boards on different ranges: no pair file.
func TestBoardSkipsPairWhenFinalFails(t *testing.T) {
	out := t.TempDir()
	// A successful earlier run into the same -out must not leave its pair behind.
	if err := runBoard([]string{"-src", fixtures, "-out", out, "-meeting", "2030-01-02_100000",
		"-provider", "omlx", "-model", "m", "-base-url", fakeBoardOMLX(t)}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "board-pair-*.md")); len(m) != 1 {
		t.Fatalf("first run pairs = %v", m)
	}
	var stdout bytes.Buffer
	err := runBoard([]string{"-src", fixtures, "-out", out, "-meeting", "2030-01-02_100000",
		"-provider", "omlx", "-model", "m", "-base-url", fakeBoardOMLXFailingFinal(t)}, &stdout)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "board-pair-*.md")); len(m) != 0 {
		t.Fatalf("pair written: %v", m)
	}
	keys := readKeys(t, out)
	if keys[0].Comparable || keys[0].Reason == "" || !strings.Contains(stdout.String(), "比較不能") {
		t.Fatalf("keys = %+v\n%s", keys, stdout.String())
	}
}

// A meeting without Claude history has nothing to compare against.
func TestBoardSkipsPairWithoutHistory(t *testing.T) {
	src := t.TempDir()
	name := "2030-01-02_100000_Fictional release review.txt"
	data, err := os.ReadFile(filepath.Join(fixtures, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := runBoard([]string{"-src", src, "-out", out, "-meeting", "2030-01-02_100000",
		"-provider", "omlx", "-model", "m", "-base-url", fakeBoardOMLX(t)}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "board-pair-*.md")); len(m) != 0 {
		t.Fatalf("pair written: %v", m)
	}
	if keys := readKeys(t, out); keys[0].Comparable {
		t.Fatalf("keys = %+v", keys)
	}
}

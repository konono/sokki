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

	"github.com/konono/sokki/internal/replay"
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

// translate-blind lines up the saved (reference) translation log with a replay
// result, hides which side is which, and keeps the answer in a separate key.
func TestTranslateBlindWritesPairAndKey(t *testing.T) {
	src := t.TempDir()
	id := "2030-02-01_100000"
	txt := "# 会議文字起こし  開始: 2030-02-01 10:00:00\n[00:00:01] Hello there.\n[00:00:03] How are you?\n[00:00:05] Fine.\n# 終了: 2030-02-01 10:00:09  (3 行)\n"
	logs := `{"unit_id":1,"version":2,"source_indices":[0,1],"source":["[00:00:01] Hello there.","[00:00:03] How are you?"],"state":"final","japanese":"REF-ONE","seq":2}
{"unit_id":2,"version":1,"source_indices":[2],"source":["[00:00:05] Fine."],"state":"complete","japanese":"REF-TWO","seq":3}
`
	for name, data := range map[string]string{id + ".txt": txt, id + ".translation.jsonl": logs} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := t.TempDir()
	run := map[string]any{"meeting": id, "run": 1, "model": "m", "strategy": "line", "versions": []map[string]any{
		{"unit": 1, "version": 1, "lines": []int{0}, "source": []string{"Hello there."}, "state": "complete", "japanese": "LOCAL-A", "done_at": "2030-02-01T10:00:02Z"},
		{"unit": 2, "version": 1, "lines": []int{1}, "source": []string{"How are you?"}, "state": "complete", "japanese": "LOCAL-B", "done_at": "2030-02-01T10:00:04Z"},
		{"unit": 3, "version": 1, "lines": []int{2}, "source": []string{"Fine."}, "state": "failed"},
	}}
	runPath := filepath.Join(out, "run.json")
	if err := writeJSON(runPath, run); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := runTranslateBlind([]string{"-src", src, "-out", out, "-meeting", id, "-run", runPath}, &stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "blocks=1 skipped=1") || strings.Contains(stdout.String(), "REF-") {
		t.Fatalf("stdout = %s", stdout.String())
	}
	blind := replay.BlindID(id)
	md, err := os.ReadFile(filepath.Join(out, "translate-pair-"+blind+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "REF-ONE") || !strings.Contains(string(md), "LOCAL-A LOCAL-B") ||
		strings.Contains(string(md), "REF-TWO") || strings.Contains(string(md), "2030") {
		t.Fatalf("pair = %s", md)
	}
	raw, err := os.ReadFile(filepath.Join(out, "translate-key-"+blind+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var key translateKey
	if err := json.Unmarshal(raw, &key); err != nil {
		t.Fatal(err)
	}
	if key.Meeting != id || key.Blocks != 1 || len(key.AIsLocal) != 1 || key.Skipped.LocalMissing != 1 {
		t.Fatalf("key = %+v", key)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(out, "translate-pair-"+blind+".md")); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v", fi.Mode())
		}
	}

	// A result for another meeting is refused, and a later run with nothing
	// comparable removes the old pair.
	other := filepath.Join(out, "other.json")
	run["meeting"] = "2030-02-02_100000"
	if err := writeJSON(other, run); err != nil {
		t.Fatal(err)
	}
	if err := runTranslateBlind([]string{"-src", src, "-out", out, "-meeting", id, "-run", other}, io.Discard); err == nil {
		t.Fatal("other meeting accepted")
	}
	run["meeting"] = id
	run["versions"] = []map[string]any{}
	if err := writeJSON(runPath, run); err != nil {
		t.Fatal(err)
	}
	if err := runTranslateBlind([]string{"-src", src, "-out", out, "-meeting", id, "-run", runPath}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "translate-pair-"+blind+".md")); !os.IsNotExist(err) {
		t.Fatalf("stale pair kept: %v", err)
	}
}

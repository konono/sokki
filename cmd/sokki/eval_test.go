package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeResults は ids の発話を持つ eval 結果 JSONL を書く。
func writeResults(t *testing.T, path string, edits int, ids ...string) {
	t.Helper()
	var b strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&b, `{"id":%q,"ref_norm":%q,"ref_chars":10,"edits":{"sub":%d}}`+"\n", id, id, edits)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func captureStdout(t *testing.T, fn func() int) (string, int) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	code := fn()
	os.Stdout = orig
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return string(out), code
}

func manyIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("u%03d", i)
	}
	return ids
}

func TestEvalReportRejectsPartialFilesByDefault(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.jsonl.partial")
	b := filepath.Join(dir, "b.jsonl.partial")
	ids := manyIDs(50)
	writeResults(t, a, 5, ids...)
	writeResults(t, b, 0, ids...)

	if _, code := captureStdout(t, func() int { return runEvalReport([]string{a, b}) }); code == 0 {
		t.Fatal(".partial inputs must be rejected without --partial")
	}

	out, code := captureStdout(t, func() int { return runEvalReport([]string{"--partial", a, b}) })
	if code != 0 {
		t.Fatalf("--partial must allow .partial inputs (exit %d)", code)
	}
	if !strings.Contains(out, "部分比較") || !strings.Contains(out, "途中で止まった結果を含む") {
		t.Fatalf("partial comparison must be labelled:\n%s", out)
	}
	if !strings.Contains(out, "a vs b") {
		t.Fatalf("labels should drop .jsonl.partial:\n%s", out)
	}
}

func TestEvalReportRejectsMismatchedSets(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.jsonl")
	b := filepath.Join(dir, "b.jsonl")
	writeResults(t, a, 5, manyIDs(650)...)
	writeResults(t, b, 0, manyIDs(1)...)
	if _, code := captureStdout(t, func() int { return runEvalReport([]string{a, b}) }); code == 0 {
		t.Fatal("650 vs 1 must be rejected without --partial")
	}
}

func TestEvalReportComparesCompleteResults(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "whisper.jsonl")
	b := filepath.Join(dir, "cohere.jsonl")
	ids := manyIDs(100)
	writeResults(t, a, 3, ids...)
	writeResults(t, b, 1, ids...)
	out, code := captureStdout(t, func() int { return runEvalReport([]string{a, b}) })
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(out, "部分比較") || !strings.Contains(out, "cohere が有意に良い") {
		t.Fatalf("unexpected report:\n%s", out)
	}
}

func TestEvalReportRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := captureStdout(t, func() int { return runEvalReport([]string{path}) }); code == 0 {
		t.Fatal("empty result file must be rejected")
	}
}

func TestEvalScoreWritesComparableResults(t *testing.T) {
	dir := t.TempDir()
	tsv := "1\t111.wav\tあいう。\tx\tx\t1\tM\n2\t222.wav\tかき\tx\tx\t1\tF\n"
	if err := os.WriteFile(filepath.Join(dir, "test.tsv"), []byte(tsv), 0o644); err != nil {
		t.Fatal(err)
	}
	hyp := filepath.Join(dir, "hyp.jsonl")
	body := `{"id":"111","hyp":"あいう","audio_sec":1,"proc_sec":0.1}` + "\n" + `{"id":"222","hyp":"かく","audio_sec":1,"proc_sec":0.1}` + "\n"
	if err := os.WriteFile(hyp, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "ext.jsonl")
	if _, code := captureStdout(t, func() int {
		return runEvalScore([]string{"--fleurs", dir, "--hyp", hyp, "--out", out})
	}); code != 0 {
		t.Fatalf("score failed: %d", code)
	}
	if _, code := captureStdout(t, func() int {
		return runEvalScore([]string{"--fleurs", dir, "--hyp", hyp, "--out", out})
	}); code == 0 {
		t.Fatal("existing output must not be overwritten")
	}
	text, code := captureStdout(t, func() int { return runEvalReport([]string{out, out}) })
	if code != 0 || !strings.Contains(text, "ext") {
		t.Fatalf("scored output must be readable by report: %d\n%s", code, text)
	}
	if err := os.WriteFile(hyp, []byte(`{"id":"111","hyp":"あいう"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := captureStdout(t, func() int {
		return runEvalScore([]string{"--fleurs", dir, "--hyp", hyp, "--out", filepath.Join(dir, "x.jsonl")})
	}); code == 0 {
		t.Fatal("incomplete hypotheses must be rejected")
	}
}

// failingWriter は最初の書込だけ通し、以降は失敗する。
type failingWriter struct {
	io.WriteCloser
	n int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.n++; w.n > 1 {
		return 0, errors.New("injected write failure")
	}
	return w.WriteCloser.Write(p)
}

func TestEvalScoreWriteFailureLeavesOnlyPartial(t *testing.T) {
	dir := t.TempDir()
	tsv := "1\t111.wav\tあいう。\tx\tx\t1\tM\n2\t222.wav\tかき\tx\tx\t1\tF\n"
	if err := os.WriteFile(filepath.Join(dir, "test.tsv"), []byte(tsv), 0o644); err != nil {
		t.Fatal(err)
	}
	hyp := filepath.Join(dir, "hyp.jsonl")
	body := `{"id":"111","hyp":"あいう"}` + "\n" + `{"id":"222","hyp":"かく"}` + "\n"
	if err := os.WriteFile(hyp, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := openScorePartial
	t.Cleanup(func() { openScorePartial = orig })
	openScorePartial = func(path string) (io.WriteCloser, error) {
		f, err := orig(path)
		if err != nil {
			return nil, err
		}
		return &failingWriter{WriteCloser: f}, nil
	}
	out := filepath.Join(dir, "ext.jsonl")
	if _, code := captureStdout(t, func() int {
		return runEvalScore([]string{"--fleurs", dir, "--hyp", hyp, "--out", out})
	}); code == 0 {
		t.Fatal("write failure must fail the command")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("final output must not exist after a write failure: %v", err)
	}
	if _, err := os.Stat(out + ".partial"); err != nil {
		t.Fatalf(".partial must remain: %v", err)
	}
}

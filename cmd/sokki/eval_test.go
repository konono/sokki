package main

import (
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
	b := filepath.Join(dir, "reazon.jsonl")
	ids := manyIDs(100)
	writeResults(t, a, 3, ids...)
	writeResults(t, b, 1, ids...)
	out, code := captureStdout(t, func() int { return runEvalReport([]string{a, b}) })
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(out, "部分比較") || !strings.Contains(out, "reazon が有意に良い") {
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

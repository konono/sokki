package reazon

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindModelPicksInt8Files(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"encoder-epoch-35-avg-1.int8.onnx", "encoder-epoch-35-avg-1.onnx", "encoder-epoch-35-avg-1.fp16.onnx",
		"decoder-epoch-35-avg-1.int8.onnx", "decoder-epoch-35-avg-1.onnx",
		"joiner-epoch-35-avg-1.int8.onnx", "joiner-epoch-35-avg-1.onnx",
		"tokens.txt")
	f, err := FindModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(f.Encoder) != "encoder-epoch-35-avg-1.int8.onnx" ||
		filepath.Base(f.Decoder) != "decoder-epoch-35-avg-1.int8.onnx" ||
		filepath.Base(f.Joiner) != "joiner-epoch-35-avg-1.int8.onnx" ||
		filepath.Base(f.Tokens) != "tokens.txt" {
		t.Fatalf("unexpected files: %+v", f)
	}
}

func TestFindModelRejects(t *testing.T) {
	missing := t.TempDir()
	touch(t, missing, "encoder-a.int8.onnx", "decoder-a.int8.onnx", "tokens.txt")
	ambiguous := t.TempDir()
	touch(t, ambiguous, "encoder-a.int8.onnx", "encoder-b.int8.onnx",
		"decoder-a.int8.onnx", "joiner-a.int8.onnx", "tokens.txt")
	for name, dir := range map[string]string{
		"relative":  "models/rz",
		"not exist": filepath.Join(missing, "nope"),
		"no joiner": missing,
		"ambiguous": ambiguous,
	} {
		if _, err := FindModel(dir); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestPrintFlagsUsesDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.String("lang", "ja", "認識する言語")
	fs.String("l", "ja", "認識する言語 (--lang の短縮形)")
	fs.Bool("force", false, "作り直す -x は説明文なので変えない")
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	printFlags(fs)
	got := buf.String()
	for _, want := range []string{"\n  --lang string\n", "  -l string\n", "  --force\n", "作り直す -x は説明文なので変えない"} {
		if !strings.Contains("\n"+got, want) {
			t.Errorf("%q が無い:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n  -lang") || strings.Contains(got, "---") {
		t.Errorf("1 つのハイフンのまま、または 3 つになった:\n%s", got)
	}
	// 出力先は元に戻る。
	if fs.Output() != &buf {
		t.Errorf("出力先が戻っていない")
	}
}

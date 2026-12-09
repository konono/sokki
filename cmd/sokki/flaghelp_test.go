package main

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/konono/sokki/internal/config"
)

func TestPrintFlagsUsesDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.String("lang", "ja", "認識する言語")
	fs.String("l", "ja", "認識する言語 (--lang の短縮形)")
	fs.Bool("force", false, "作り直す -x は説明文なので変えない")
	fs.String("final-strategy", "whole", "確定文の処理 (既定: cohere は whole)")
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	printFlags(fs)
	got := buf.String()
	for _, want := range []string{
		"\n  --lang string\n", "認識する言語 (既定: \"ja\")\n", "  --force\n",
		"作り直す -x は説明文なので変えない", "確定文の処理 (既定: cohere は whole)\n",
	} {
		if !strings.Contains("\n"+got, want) {
			t.Errorf("%q が無い:\n%s", want, got)
		}
	}
	// 1 つのハイフンのオプションは出さない (短縮形 -l は隠す)。英語の (default ...) も出さない。
	for _, bad := range []string{"\n  -l", "\n  -lang", "---", "default", "(既定: \"whole\")"} {
		if strings.Contains("\n"+got, bad) {
			t.Errorf("%q が表示された:\n%s", bad, got)
		}
	}
	if fs.Output() != &buf {
		t.Errorf("出力先が変わった")
	}
}

// 録音のオプションは (隠すものを除き) sokki help options のどれか 1 つの見出しに入る。
// よく使うオプションも実在する。
func TestRecordingFlagGroupsCoverAll(t *testing.T) {
	cfg := config.Default()
	fs := newRootFlagSet(&cfg, &rootOptions{})
	seen := map[string]int{}
	for _, g := range recordingFlagGroups {
		for _, n := range g.names {
			if fs.Lookup(n) == nil {
				t.Errorf("見出し %q の %s は録音のオプションに無い", g.title, n)
			}
			seen[n]++
		}
	}
	fs.VisitAll(func(f *flag.Flag) {
		if hiddenFlags[f.Name] {
			return
		}
		if seen[f.Name] != 1 {
			t.Errorf("--%s が sokki help options の見出しに %d 回入っている (1 回にする)", f.Name, seen[f.Name])
		}
	})
	for _, n := range recordingBasicFlags {
		if fs.Lookup(n) == nil {
			t.Errorf("よく使うオプションの %s が無い", n)
		}
	}
}

func TestFlagErrorText(t *testing.T) {
	newFS := func() *flag.FlagSet {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(new(bytes.Buffer))
		fs.Int("threads", 1, "")
		fs.Bool("board", true, "")
		fs.String("out", "", "")
		return fs
	}
	for args, want := range map[string]string{
		"--nope":        "不明なオプションです: --nope",
		"-x":            "不明なオプションです: --x",
		"--threads abc": `--threads の値が不正です: "abc"`,
		"--board=maybe": `--board の値が不正です: "maybe"`,
		"--out":         "--out には値が必要です",
	} {
		err := newFS().Parse(strings.Fields(args))
		if err == nil || errors.Is(err, flag.ErrHelp) {
			t.Fatalf("%s: err = %v", args, err)
		}
		if got := flagErrorText(err); got != want {
			t.Errorf("%s: got %q want %q", args, got, want)
		}
	}
}

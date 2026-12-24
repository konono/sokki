package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// flagGroup は説明に並べるオプションのまとまり。
type flagGroup struct {
	title string
	names []string
}

// hiddenFlags は説明に出さない (互換のため受け付けるだけの) オプション。
var hiddenFlags = map[string]bool{
	"l":            true, // --lang の短縮形
	"list-devices": true, // sokki list と同じ
}

// recordingBasicFlags は `sokki --help` に出す、録音でよく使うオプション。
var recordingBasicFlags = []string{
	"config", "profile", "device", "out", "lang", "backend", "prompt", "translate", "pane-role",
}

// recordingFlagGroups は `sokki help options` に出す、録音の全オプション。
// 録音のオプションは必ずどれかに入れる (TestRecordingFlagGroupsCoverAll)。
var recordingFlagGroups = []flagGroup{
	{"基本", []string{"config", "profile", "device", "out", "lang", "version"}},
	{"音声認識", []string{
		"backend", "model", "prompt", "final-strategy", "threads",
		"cohere-model", "cohere-python", "qwen-model", "qwen-python",
		"server-url", "server-bin", "ffmpeg",
	}},
	{"表示", []string{"interim", "interim-after", "interim-interval", "board"}},
	{"AI 連携・要約・翻訳", []string{
		"pane-role", "session-id", "mux-session",
		"auto-summary", "summary-provider", "summary-model", "summary-ollama-url", "summary-update",
		"translate", "llm-provider", "llm-model", "llm-ollama-url", "llm-base-url",
		"translation-provider", "translation-model", "translation-base-url", "translation-strategy", "translation-prompt-format", "translation-model-dir", "translation-trust-remote-code", "translation-interim",
	}},
	{"発話区間の検出 (細かい調整)", []string{
		"silence", "max-segment", "split-search",
		"vad-threshold", "vad-release", "vad-min-voiced", "vad-initial-floor", "vad-voiced-onset",
	}},
}

// printFlags は fs の全オプションを表示する (flag.FlagSet.PrintDefaults の代わり)。
//
// PrintDefaults は -name と 1 つのハイフンで書くが、説明文や README は --name で
// 書いているので --name で表示する。解析は flag パッケージのままなので、
// -name と --name のどちらでも指定できる。
func printFlags(fs *flag.FlagSet) {
	var names []string
	fs.VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })
	printFlagNames(fs.Output(), fs, names)
}

// printFlagNames は fs のオプションのうち names を、この順に表示する。
func printFlagNames(out io.Writer, fs *flag.FlagSet, names []string) {
	// PrintDefaults は名前順に並べるので、1 つずつ表示して順番を保つ。
	for _, n := range names {
		f := fs.Lookup(n)
		if f == nil || hiddenFlags[n] {
			continue
		}
		one := flag.NewFlagSet("", flag.ContinueOnError)
		one.Var(f.Value, f.Name, f.Usage)
		one.Lookup(f.Name).DefValue = f.DefValue
		var buf bytes.Buffer
		one.SetOutput(&buf)
		one.PrintDefaults()
		fmt.Fprint(out, formatFlagHelp(buf.String()))
	}
}

// printFlagGroups は見出しごとにオプションを表示する。
func printFlagGroups(out io.Writer, fs *flag.FlagSet, groups []flagGroup) {
	for i, g := range groups {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "%s:\n", g.title)
		printFlagNames(out, fs, g.names)
	}
}

var defaultSuffix = regexp.MustCompile(`\(default (.*)\)\n$`)

// formatFlagHelp は PrintDefaults の出力を整える。
// フラグ行 ("  -name ...") は "  --name ..." に、"(default x)" は "(既定: x)" にする。
func formatFlagHelp(s string) string {
	lines := strings.SplitAfter(s, "\n")
	for i, line := range lines {
		if rest, ok := strings.CutPrefix(line, "  -"); ok && !strings.HasPrefix(rest, "-") {
			lines[i] = "  --" + rest
			continue
		}
		// 説明に既定の説明を書いているもの (例: backend によって変わる) は、そちらを残す。
		if strings.Contains(strings.TrimSuffix(defaultSuffix.ReplaceAllString(line, ""), "\n"), "既定") {
			lines[i] = defaultSuffix.ReplaceAllString(line, "\n")
			lines[i] = strings.TrimRight(strings.TrimSuffix(lines[i], "\n"), " ") + "\n"
			continue
		}
		lines[i] = defaultSuffix.ReplaceAllString(line, "(既定: $1)\n")
	}
	return strings.Join(lines, "")
}

// parseFlags はオプションを解析する。
//
// --help なら説明を表示して (0, true)。不正なオプションなら、flag パッケージの
// 英語の文 (-name 表記) の代わりに日本語の短いエラーと --help の案内を出して (2, true)。
// 正常なら (0, false)。
func parseFlags(fs *flag.FlagSet, args []string) (int, bool) {
	usage, out := fs.Usage, fs.Output()
	fs.Usage = func() {}
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	fs.Usage = usage
	fs.SetOutput(out)
	if err == nil {
		return 0, false
	}
	if errors.Is(err, flag.ErrHelp) {
		fs.Usage()
		return 0, true
	}
	fmt.Fprintf(os.Stderr, "エラー: %s\n使い方は %s --help で表示します。\n", flagErrorText(err), fs.Name())
	return 2, true
}

var (
	errUndefined = regexp.MustCompile(`^flag provided but not defined: -+(.+)$`)
	errNeedsArg  = regexp.MustCompile(`^flag needs an argument: -+(.+)$`)
	errBadValue  = regexp.MustCompile(`^invalid (?:boolean )?value (".*") for (?:flag )?-+([^:]+): `)
)

// flagErrorText は flag パッケージのエラーを日本語にする (オプションは --name 表記)。
func flagErrorText(err error) string {
	msg := err.Error()
	if m := errUndefined.FindStringSubmatch(msg); m != nil {
		return "不明なオプションです: --" + m[1]
	}
	if m := errNeedsArg.FindStringSubmatch(msg); m != nil {
		return "--" + m[1] + " には値が必要です"
	}
	if m := errBadValue.FindStringSubmatch(msg); m != nil {
		return "--" + m[2] + " の値が不正です: " + m[1]
	}
	return msg
}

package main

import (
	"bytes"
	"flag"
	"fmt"
	"strings"
)

// printFlags はオプションの一覧を表示する (flag.FlagSet.PrintDefaults の代わり)。
//
// PrintDefaults は -name と 1 つのハイフンで書くが、説明文や README は --name で
// 書いているので、2 文字以上の名前は --name で表示する (1 文字の -l はそのまま)。
// 解析は flag パッケージのままなので、-name と --name のどちらでも指定できる。
func printFlags(fs *flag.FlagSet) {
	out := fs.Output()
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	fs.PrintDefaults()
	fs.SetOutput(out)
	fmt.Fprint(out, doubleDashFlags(buf.String()))
}

// doubleDashFlags は PrintDefaults の各フラグ行 ("  -name ...") を "  --name ..." にする。
// 説明の行 ("    \t...") は変えない。
func doubleDashFlags(s string) string {
	lines := strings.SplitAfter(s, "\n")
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, "  -")
		if !ok || strings.HasPrefix(rest, "-") {
			continue
		}
		name := rest
		if j := strings.IndexAny(rest, " \t\n"); j >= 0 {
			name = rest[:j]
		}
		if len([]rune(name)) > 1 {
			lines[i] = "  --" + rest
		}
	}
	return strings.Join(lines, "")
}

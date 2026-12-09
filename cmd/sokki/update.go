package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/konono/sokki/internal/update"
	"github.com/konono/sokki/internal/version"
)

// runUpdate は sokki 自身を GitHub Releases の最新版に入れ替える (`sokki update`)。
func runUpdate(args []string) int {
	fs := flag.NewFlagSet("sokki update", flag.ContinueOnError)
	check := fs.Bool("check", false, "新しい版があるかを確認するだけで、入れ替えない")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `sokki update - sokki を最新版に更新する

使い方:
  sokki update [--check]

GitHub Releases (https://github.com/konono/sokki/releases) の最新版を調べ、
今の版より新しければ、この OS・CPU 向けの配布物を取得して実行ファイルを入れ替えます。
取得したファイルは、同じリリースの checksums.txt の SHA-256 と照合してから使います。
入れ替えるのは実行ファイルだけで、設定ファイルや Cohere の環境には触れません。

go install で入れた場合も、同じ場所 (~/go/bin など) の実行ファイルを入れ替えます。
書き込めない場所 (管理者権限が必要な場所など) に置いた場合は、書き込める利用者で
実行するか、GitHub Releases から取得して手で置き換えてください。

オプション:
`)
		printFlags(fs)
	}
	if code, done := parseSubcommandFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	u := update.New(version.Version, os.Stdout)
	u.CheckOnly = *check
	if _, err := u.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	return 0
}

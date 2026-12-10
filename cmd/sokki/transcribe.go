package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/konono/sokki/internal/app"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/ui"
)

// transcribeBasicFlags は `sokki transcribe --help` に出すオプション
// (残りは録音と共通なので `sokki help options` で見る)。
var transcribeBasicFlags = []string{
	"config", "profile", "out", "lang", "backend", "prompt", "translate", "summary", "force",
}

// transcribeOptions は `sokki transcribe` だけのフラグ。
type transcribeOptions struct {
	configPath, profileName string
	summary, force          bool
}

// newTranscribeFlagSet は `sokki transcribe` のフラグを登録する (説明は runTranscribe で付ける)。
func newTranscribeFlagSet(cfg *config.Config, o *transcribeOptions) *flag.FlagSet {
	fs := flag.NewFlagSet("sokki transcribe", flag.ContinueOnError)
	fs.StringVar(&o.configPath, "config", "",
		"設定ファイルのパス (既定: ~/.config/sokki/config.yaml があれば自動で読む)")
	fs.StringVar(&o.profileName, "profile", "", "設定ファイル内の profile.NAME を選択")
	registerRecognitionFlags(fs, cfg)
	fs.BoolVar(&o.summary, "summary", false, "最後に要約 (会議ボード <名前>.md) も作る (AI を呼ぶ)")
	fs.BoolVar(&o.force, "force", false, "処理済みのファイルも作り直す")
	return fs
}

// runTranscribe は動画・音声ファイルを文字起こしする (`sokki transcribe`)。
func runTranscribe(args []string) int {
	defaults := config.Default()
	cfg := defaults
	var o transcribeOptions
	fs := newTranscribeFlagSet(&cfg, &o)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `sokki transcribe - 動画・音声ファイルの文字起こし

使い方:
  sokki transcribe [options] <ファイルまたはディレクトリ>...

  録音と同じ音声認識で文字にし、保存先 (--out、既定は設定の保存先) に
  <元の名前>.txt (ファイル先頭からの時刻付き) と <元の名前>.srt (字幕) を作ります。
  ffmpeg が読めるファイルなら形式を問いません。ディレクトリを渡すと中を
  たどり、動画・音声 (mp4 mov mkv webm avi m4v mp3 m4a wav flac ogg opus aac wma) を処理します。

  処理済みのファイル (内容と設定が同じ) は飛ばすので、途中で止めても
  同じコマンドで続きから再開できます。Ctrl-C で止めると、処理中のファイルは
  そこまでを <名前>.partial.txt / .partial.srt に保存します (完了扱いにはしません)。

  字幕の時刻は、発話区間の長さを文字数で割り振った推定値です。

例:
  sokki transcribe meeting.mp4
  sokki transcribe --out ./notes --summary ~/Movies/talks/
  sokki transcribe --profile en --translate en-ja lecture.mkv

よく使うオプション:
`)
		printFlagNames(os.Stderr, fs, transcribeBasicFlags)
		fmt.Fprint(os.Stderr, "\n音声認識・翻訳・発話区間の検出などのオプションは録音と共通です。一覧: sokki help options\n(--device や --auto-summary など、一覧のうち録音だけのものは使えません)\n")
	}
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}

	cfg, file, profilePath, err := resolveConfig(fs, defaults, cfg, o.configPath, o.profileName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	con := ui.New()
	if flagSet(fs, "profile") {
		con.Info("profile      : %s (%s)", o.profileName, profilePath)
	}
	if file != nil && o.configPath != "" {
		con.Info("設定ファイル : %s", o.configPath)
	}
	for _, w := range file.Warnings() {
		con.Warn("%s", w)
	}
	if d := describeReplacements(cfg); d != "" {
		con.Info("置換辞書     : %s", d)
	}
	if d := describeTerms(cfg); d != "" {
		con.Info("用語集       : %s", d)
	}
	interactive := isTerminal(os.Stdin) && isTerminal(os.Stderr)
	if err := app.EnsureCohere(ctx, &cfg, os.Stdin, os.Stderr, interactive); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	app.ResolveFFmpeg(&cfg)
	con.Info("認識 backend : %s / 言語 %s", cfg.Backend, cfg.Language)
	rep, err := app.TranscribeFiles(ctx, cfg, app.FileOptions{
		Inputs: fs.Args(), Summary: o.summary, Force: o.force,
	}, con)
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
	}
	// Ctrl-C で止めたときは、ファイルの途中でもファイルの間でも 130 で終わる。
	if rep.Stopped || rep.Interrupted > 0 {
		return 130
	}
	if err != nil {
		return 1
	}
	return 0
}

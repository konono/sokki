// Command sokki は Loopback の会議音声をローカルで日本語文字起こしする。
//
// 音声は avfoundation (ffmpeg) から取り込み、推論はローカルの音声認識
// (既定は Cohere Transcribe 2 の Python worker、ほかに whisper.cpp / Qwen3-ASR) を
// 外部プロセスとして使う。
// 自動要約が有効な場合、確定テキストは設定した AI プロバイダーへ送る。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"flag"

	"github.com/konono/sokki/internal/app"
	"github.com/konono/sokki/internal/audio"
	"github.com/konono/sokki/internal/cohere"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/omlx"
	"github.com/konono/sokki/internal/session"
	"github.com/konono/sokki/internal/ui"
	"github.com/konono/sokki/internal/version"
)

// subcommands は `sokki <名前>` で動くサブコマンド。どれも引数に --help を受け付ける。
//
//   - list: 設定ファイル・モデルの読込より前に処理する (設定が壊れていても、
//     デバイス名を確認して直せるようにするため)
//   - mcp: AI クライアントが起動する stdio サーバー。音声デバイスは開かない
//     (録音は専用 pane の別プロセスで動く)
//   - eval: 正解付き音声で backend を採点する (設定ファイル・音声デバイスは使わない)
//   - setup: 既定の音声認識 (Cohere) の Python 環境とモデルを用意する
//   - transcribe: 動画・音声ファイルを文字起こしする (音声デバイスは使わない)
//   - update: sokki 自身を GitHub Releases の最新版に入れ替える (設定ファイルは読まない)
var subcommands = map[string]func(args []string) int{
	"version":    runVersion,
	"list":       runList,
	"profiles":   runProfiles,
	"mcp":        runMCP,
	"eval":       runEval,
	"setup":      runSetup,
	"transcribe": runTranscribe,
	"update":     runUpdate,
}

func main() {
	if len(os.Args) > 1 {
		if run, ok := subcommands[os.Args[1]]; ok {
			os.Exit(run(os.Args[2:]))
		}
		if os.Args[1] == "help" {
			os.Exit(runHelp(os.Args[2:]))
		}
	}

	defaults := config.Default()
	cfg := defaults
	var opts rootOptions
	fs := newRootFlagSet(&cfg, &opts)
	if code, done := parseFlags(fs, os.Args[1:]); done {
		os.Exit(code)
	}
	// 録音はオプションだけを受け取る。それ以外の語 (打ち間違えたサブコマンド等) で
	// 録音を始めないよう、使い方を表示して終了する。
	if fs.NArg() > 0 {
		os.Exit(unknownCommand(fs, fs.Arg(0)))
	}
	listDevices, showVersion, configPath, profileName := opts.listDevices, opts.showVersion, opts.configPath, opts.profileName
	if showVersion {
		fmt.Println("sokki", version.Version)
		return
	}

	// --list-devices も設定ファイルの読込より前に処理する
	// (`sokki list` と同じ理由。互換のため残しているフラグ)。
	if listDevices {
		os.Exit(runList([]string{"--ffmpeg", cfg.FFmpegBin}))
	}

	// 設定ファイルを読み、「明示した CLI フラグ > YAML > 既定値」で確定する。
	resolved, file, profilePath, err := resolveConfig(fs, defaults, cfg, configPath, profileName)
	if err != nil {
		// AI から起動された場合は、設定エラーも会議記録に残す
		// (記録が無いと AI が原因を取得できず待ち続ける)。
		recordStartupFailure(cfg, err)
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		os.Exit(1)
	}
	cfg = resolved
	profileSet := flagSet(fs, "profile")
	// pane role か会議 ID が指定されていれば AI 連携を有効にする。
	cfg.EnableAI = cfg.PaneRole != "" || cfg.SessionID != ""
	if cfg.EnableAI && cfg.MuxSession == "" {
		cfg.MuxSession = session.CurrentMuxSession()
	}
	if !flagSet(fs, "board") {
		cfg.ShowBoard = config.DefaultShowBoard(cfg)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	con := ui.New()
	if profileSet {
		con.Info("profile      : %s (%s)", profileName, profilePath)
	}
	if file != nil && configPath != "" {
		con.Info("設定ファイル : %s", configPath)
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
	// 自動要約は既定で無効。以前は既定で有効だったので、明示していない人には有効にする方法を示す。
	if !cfg.AutoSummary && !cfg.AutoSummarySet {
		con.Info("%s", autoSummaryOffHint)
	}
	// 既定の Cohere 環境が無ければ、端末で手動起動したときだけ確認して用意する
	// (AI から起動された場合は応答する人がいないので、案内して終了する)。
	interactive := !cfg.EnableAI && isTerminal(os.Stdin) && isTerminal(os.Stderr)
	if err := app.EnsureCohere(ctx, &cfg, os.Stdin, os.Stderr, interactive); err != nil {
		recordStartupFailure(cfg, err)
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		os.Exit(1)
	}
	app.ResolveFFmpeg(&cfg)
	if err := app.Run(ctx, cfg, con); err != nil {
		fmt.Fprintf(os.Stderr, "\nエラー: %v\n", err)
		os.Exit(1)
	}
}

// autoSummaryOffHint は自動要約を明示していないときの起動時の案内。
const autoSummaryOffHint = "自動要約は無効です (有効にするには設定ファイルに summary.enabled: true、または --auto-summary)"

// rootOptions は録音 (サブコマンドなし) だけのフラグ。
type rootOptions struct {
	listDevices, showVersion bool
	configPath, profileName  string
}

// newRootFlagSet は録音 (サブコマンドなし) のフラグを登録する。
func newRootFlagSet(cfg *config.Config, o *rootOptions) *flag.FlagSet {
	fs := flag.NewFlagSet("sokki", flag.ContinueOnError)
	fs.BoolVar(&o.showVersion, "version", false, "バージョンを表示して終了")
	fs.StringVar(&o.configPath, "config", "",
		"設定ファイルのパス (既定: ~/.config/sokki/config.yaml があれば自動で読む)")
	fs.StringVar(&o.profileName, "profile", "", "設定ファイル内の profile.NAME を選択")
	registerRecognitionFlags(fs, cfg)
	fs.StringVar(&cfg.Device, "device", cfg.Device, "入力デバイス名 (名前は sokki list で確認)")
	fs.BoolVar(&o.listDevices, "list-devices", false,
		"音声入力デバイス一覧を表示して終了 (sokki list と同じ)")
	fs.BoolVar(&cfg.ShowInterim, "interim", cfg.ShowInterim, "暫定結果を表示する")
	fs.StringVar(&cfg.PaneRole, "pane-role", "",
		"AI 連携時の panecom role 名 (指定すると MCP から操作できる)")
	fs.StringVar(&cfg.SessionID, "session-id", "", "会議 ID (省略時は開始時刻から生成)")
	fs.StringVar(&cfg.MuxSession, "mux-session", "",
		"Zellij / tmux のセッション識別子 (省略時は環境から判定)")
	fs.BoolVar(&cfg.ShowBoard, "board", cfg.ShowBoard,
		"pane 内に会議ボードを表示する (既定: 自動要約か AI 連携が有効なときだけ表示)")
	fs.BoolVar(&cfg.AutoSummary, "auto-summary", cfg.AutoSummary,
		"確定した発言から会議ボードを自動更新する (会議テキストを AI へ送る。既定: 無効)")
	fs.DurationVar(&cfg.InterimAfter, "interim-after", cfg.InterimAfter,
		"発話開始から最初の暫定表示までの時間")
	fs.DurationVar(&cfg.InterimInterval, "interim-interval", cfg.InterimInterval,
		"暫定表示を更新する間隔")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprint(out, rootUsage)
		printFlagNames(out, fs, recordingBasicFlags)
		fmt.Fprint(out, "\n録音のすべてのオプション (音声認識・表示・AI 連携・発話区間の検出): sokki help options\n")
	}
	return fs
}

const rootUsage = `sokki - 会議音声のローカル文字起こし

使い方:
  sokki [options]                        # 設定したデバイスから文字起こし (録音)
  sokki <サブコマンド> [options]

サブコマンド:
  sokki list                             # 入力デバイス名の一覧
  sokki version                          # バージョン表示
  sokki profiles [--config FILE]         # 設定ファイル内のprofile一覧
  sokki mcp                              # AI (MCP) 用の stdio サーバー
  sokki eval run|report|score            # 正解付き音声で認識精度を比較
  sokki setup                            # 音声認識 (Cohere) の環境を用意する
  sokki transcribe FILE|DIR...           # 動画・音声ファイルを文字起こし (.txt と .srt)
  sokki update [--check]                 # sokki を最新版に更新する
  sokki help [サブコマンド]              # この説明、またはサブコマンドの説明を表示
  sokki help options                     # 録音のすべてのオプション

  各サブコマンドの説明とオプションは sokki <サブコマンド> --help で表示します。

例:
  sokki                                  # 設定したデバイスから文字起こし
  sokki list                             # capture.device に書く名前を調べる
  sokki --device "BlackHole 2ch"         # 入力デバイスを変更
  sokki --config ./my.yaml               # 設定ファイルを指定
  sokki --profile en                     # 設定ファイルの profile.en を使う
  sokki transcribe --help                # transcribe の使い方

よく使うオプション (録音):
`

// printOptionsHelp は `sokki help options`。録音のすべてのオプションを見出し別に表示し、
// sokki transcribe と共通でないもの (録音だけのもの・transcribe だけのもの) を添える。
func printOptionsHelp(out io.Writer, root *flag.FlagSet) {
	cfg := config.Default()
	tr := newTranscribeFlagSet(&cfg, &transcribeOptions{})
	fmt.Fprint(out, "sokki - 録音のすべてのオプション\n\n録音 (sokki [options]) のオプションです。\n")
	fmt.Fprintf(out, "このうち %s は録音だけのもので、それ以外は sokki transcribe でも使えます。\n",
		strings.Join(flagsOnlyIn(root, tr), " "))
	fmt.Fprintf(out, "sokki transcribe だけのオプション (%s) は sokki transcribe --help で表示します。\n\n",
		strings.Join(flagsOnlyIn(tr, root), " "))
	printFlagGroups(out, root, recordingFlagGroups)
}

// flagsOnlyIn は a にあって b に無いオプションを、説明に出す順 (名前順) に --name で返す。
func flagsOnlyIn(a, b *flag.FlagSet) []string {
	var names []string
	a.VisitAll(func(f *flag.Flag) {
		if !hiddenFlags[f.Name] && b.Lookup(f.Name) == nil {
			names = append(names, "--"+f.Name)
		}
	})
	return names
}

// runHelp は `sokki help [サブコマンド]` (eval は `sokki help eval [run|report|score]` も可)。
// 指定したサブコマンドを --help 付きで実行して説明を表示する。
//
// 解釈するのはサブコマンド名だけで、それ以外の引数は受け付けない。
// 残りの引数をそのまま渡すと、flag は最初の位置引数で解析をやめるため、
// `sokki help transcribe a.mp4` が文字起こしを始めてしまう。
func runHelp(args []string) int {
	cfg := config.Default()
	root := newRootFlagSet(&cfg, &rootOptions{})
	if len(args) == 0 || (len(args) == 1 && args[0] == "help") {
		root.Usage()
		return 0
	}
	if args[0] == "options" {
		if len(args) > 1 {
			fmt.Fprintf(os.Stderr, "エラー: sokki help options に余分な引数があります: %s\n", strings.Join(args[1:], " "))
			return 2
		}
		printOptionsHelp(root.Output(), root)
		return 0
	}
	run, ok := subcommands[args[0]]
	if !ok {
		return unknownCommand(root, args[0])
	}
	name, rest := args[0], args[1:]
	helpArgs := []string{"--help"}
	if name == "eval" && len(rest) > 0 {
		if _, ok := evalCommands[rest[0]]; ok {
			name += " " + rest[0]
			helpArgs = []string{rest[0], "--help"}
			rest = rest[1:]
		}
	}
	if len(rest) > 0 {
		fmt.Fprintf(os.Stderr, "エラー: sokki help %s に余分な引数があります: %s\n\n", name, strings.Join(rest, " "))
		run(helpArgs)
		return 2
	}
	return run(helpArgs)
}

// unknownCommand は知らないサブコマンドを受け取ったときに、使い方を添えて終了コード 2 を返す
// (オプションの誤りと同じ扱い)。
func unknownCommand(fs *flag.FlagSet, name string) int {
	out := fs.Output()
	if _, ok := subcommands[name]; ok || name == "help" {
		fmt.Fprintf(out, "エラー: サブコマンド %q はオプションより前に書いてください (例: sokki %s --help)\n\n", name, name)
	} else {
		fmt.Fprintf(out, "エラー: 不明なサブコマンドです: %s\n\n", name)
	}
	fs.Usage()
	return 2
}

// runVersion は `sokki version`。
func runVersion(args []string) int {
	switch {
	case len(args) == 0:
		fmt.Println("sokki", version.Version)
		return 0
	case len(args) == 1 && isHelpArg(args[0]):
		fmt.Fprint(os.Stderr, versionUsage)
		return 0
	}
	fmt.Fprint(os.Stderr, versionUsage)
	return 1
}

const versionUsage = `sokki version - sokki のバージョンを表示する

使い方:
  sokki version
`

// parseSubcommandFlags はサブコマンドのフラグを解析する。--help なら説明を表示済みで (0, true)、
// フラグの誤りなら (2, true) を返す (flag.ExitOnError と同じ終了コード。ただしプロセスは終了しない)。
func parseSubcommandFlags(fs *flag.FlagSet, args []string) (int, bool) {
	return parseFlags(fs, args)
}

// isHelpArg は flag パッケージと同じく -h / -help / --help (と --h) を説明の要求とみなす。
func isHelpArg(a string) bool {
	switch a {
	case "-h", "-help", "--help", "--h":
		return true
	}
	return false
}

// runSetup は sokki が管理する Cohere 環境を用意する (準備済みなら何もしない)。
func runSetup(args []string) int {
	fs := flag.NewFlagSet("sokki setup", flag.ContinueOnError)
	force := fs.Bool("force", false, "準備済みでも作り直す (モデルは取得済みの分を使う)")
	withOMLX := fs.Bool("omlx", false, "翻訳用のローカル LLM (oMLX と Gemma 4 E2B) も用意する (Apple Silicon の Mac のみ)")
	withPLaMo := fs.Bool("plamo", false, "--omlx の環境に、PLaMo Translate の読み込みに必要な numba も入れる (PLaMo 本体は取得しない)")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `sokki setup - 既定の音声認識 (Cohere Transcribe 2) の環境を用意する

Python 3.12 の隔離環境 (約 1 GB) とモデル (約 4 GB) を ~/.local/share/sokki/cohere
($XDG_DATA_HOME があればその下) に用意し、モデルを読み込めることを確かめます。
uv があれば uv で Python を用意します。無ければ python3.12 を使います。

--omlx を付けると、英→日のライブ翻訳に使うローカル LLM サーバー oMLX と翻訳モデル
(Gemma 4 E2B Instruct 4bit、約 3.6 GB) も ~/.local/share/sokki/omlx に用意し、
1 文訳せることを確かめます (uv が必要。git は不要)。録音時に translation.provider: omlx を
指定すると、sokki がこの oMLX を起動して翻訳に使い、終了時に止めます。

--plamo を付けると (--omlx と一緒に)、PLaMo Translate の読み込みに必要な numba も
oMLX の環境に入れます。PLaMo のモデルは取得しません。各自で取得して translation.model_dir に
指定すると、sokki がこの oMLX に載せて起動します。

使い方:
  sokki setup [--force] [--omlx [--plamo]]

`)
		printFlags(fs)
	}
	if code, done := parseFlags(fs, args); done {
		if code != 0 {
			return 1
		}
		return 0
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 1
	}
	if *withPLaMo && !*withOMLX {
		fmt.Fprintf(os.Stderr, "エラー: --plamo は --omlx と一緒に指定してください\n")
		return 1
	}
	if *withOMLX && !omlx.Supported() {
		fmt.Fprintf(os.Stderr, "エラー: --omlx は Apple Silicon の Mac 専用です\n")
		return 1
	}
	env, err := cohere.DefaultEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !*force && env.Check() == nil {
		fmt.Printf("Cohere の環境は準備済みです: %s\n", env.Dir)
	} else if err := env.Setup(ctx, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	if !*withOMLX {
		return 0
	}
	oenv, err := omlx.DefaultEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	if !*force && oenv.Check() == nil {
		fmt.Printf("oMLX の環境は準備済みです: %s\n", oenv.Dir)
	} else if err := oenv.Setup(ctx, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	if *withPLaMo {
		if err := oenv.SetupPLaMo(ctx, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
			return 1
		}
	}
	return 0
}

// isTerminal は f が端末 (Windows はコンソール) かを返す。入力・出力のどちらにも使える。
func isTerminal(f *os.File) bool {
	return ui.IsTerminal(f.Fd())
}

// runProfiles is a read-only management command; it never loads a model or audio.
func runProfiles(args []string) int {
	fs := flag.NewFlagSet("sokki profiles", flag.ContinueOnError)
	var path string
	fs.StringVar(&path, "config", "", "一覧に使う設定ファイル")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `sokki profiles - 設定ファイル内の profile の一覧

使い方:
  sokki profiles [--config FILE]

設定ファイル (既定: ~/.config/sokki/config.yaml) のトップレベルにある profile.NAME を、
名前と設定ファイルのパスで表示します。録音時に --profile NAME で選びます。

オプション:
`)
		printFlags(fs)
	}
	if code, done := parseFlags(fs, args); done {
		if code != 0 {
			return 1
		}
		return 0
	}
	if len(fs.Args()) != 0 {
		fs.Usage()
		return 1
	}
	explicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			explicit = true
		}
	})
	if explicit && path == "" {
		fmt.Fprintln(os.Stderr, "エラー: --config のパスが空です")
		return 1
	}
	if !explicit {
		var err error
		path, err = config.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
			return 1
		}
	}
	profiles, err := config.ListProfiles(path, explicit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	if len(profiles) == 0 {
		fmt.Printf("profileがありません。%s のトップレベルに profile.NAME を作成してください。\n", path)
		return 0
	}
	for _, p := range profiles {
		fmt.Printf("%s\t%s\n", p.Name, p.Path)
	}
	return 0
}

// recordStartupFailure は Run に入る前の失敗を会議記録に残す。
//
// 設定ファイルの読込エラーなど、app.Run より前で終了する場合でも
// AI が原因を取得できるようにする。
func recordStartupFailure(cfg config.Config, cause error) {
	if cfg.PaneRole == "" && cfg.SessionID == "" {
		return // 手動実行では記録を作らない
	}
	id := cfg.SessionID
	if id == "" {
		id = session.NewID(time.Now())
	}
	mux := cfg.MuxSession
	if mux == "" {
		mux = session.CurrentMuxSession()
	}
	_ = session.Save(&session.Record{
		ID:         id,
		PID:        os.Getpid(),
		State:      session.StateFailed,
		PaneRole:   cfg.PaneRole,
		MuxSession: mux,
		StartedAt:  time.Now(),
		Error:      cause.Error(),
	})
}

// describeReplacements は使う置換辞書の件数を「内蔵 N 件 + 設定 M 件」の形で返す (無ければ空)。
func describeReplacements(cfg config.Config) string {
	return describeCounts(cfg.BuiltinReplacements, len(cfg.Replacements)-cfg.BuiltinReplacements, "件")
}

// describeTerms は使う用語集の語数を「内蔵 N 語 + 設定 M 語」の形で返す (無ければ空)。
func describeTerms(cfg config.Config) string {
	return describeCounts(cfg.BuiltinTerms, len(cfg.Terms)-cfg.BuiltinTerms, "語")
}

func describeCounts(builtin, user int, unit string) string {
	switch {
	case builtin > 0 && user > 0:
		return fmt.Sprintf("内蔵 %d %s + 設定 %d %s", builtin, unit, user, unit)
	case builtin > 0:
		return fmt.Sprintf("内蔵 %d %s", builtin, unit)
	case user > 0:
		return fmt.Sprintf("設定 %d %s", user, unit)
	}
	return ""
}

// loadConfigFile は設定ファイルを読む。
// --config が指定されていればそれを必須として読み、
// 未指定なら ~/.config/sokki/config.yaml があれば読む (無ければ既定値)。
func loadConfigFile(explicitPath string) (*config.File, error) {
	if explicitPath != "" {
		return config.Load(explicitPath, true)
	}
	path, err := config.DefaultConfigPath()
	if err != nil {
		// ホームディレクトリが解決できない場合は既定値で動く。
		return nil, nil
	}
	return config.Load(path, false)
}

// runList は `sokki list` の処理。
//
// AVFoundation のデバイス一覧を取得して表示するだけで、
// 音声のキャプチャは開始しない。設定ファイルもモデルも読まないため、
// 設定が壊れていてもデバイス名を確認できる。
func runList(args []string) int {
	def := config.Default()
	app.ResolveFFmpeg(&def) // PATH に無ければ sokki setup の ffmpeg を使う
	ffmpegBin := def.FFmpegBin

	fs := flag.NewFlagSet("sokki list", flag.ContinueOnError)
	fs.StringVar(&ffmpegBin, "ffmpeg", ffmpegBin, "ffmpeg の実行ファイル")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `sokki list - 音声入力デバイス名の一覧

使い方:
  sokki list [--ffmpeg PATH]

表示された名前を設定ファイルの capture.device にコピーして使います。
設定ファイルは読み込まないため、設定が壊れていても実行できます。

オプション:
`)
		printFlags(fs)
	}
	// ExitOnError にしない: `sokki help list extra` が説明の表示後に終了コード 2 を返せるように、
	// --help でもここから戻る。
	if code, done := parseSubcommandFlags(fs, args); done {
		return code
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	devices, err := audio.ListDevices(ctx, ffmpegBin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	fmt.Println(audio.FormatDeviceList(devices))
	return 0
}

// registerRecognitionFlags は録音と `sokki transcribe` で共通の、認識・保存・要約・翻訳・区間検出のフラグを登録する。
func registerRecognitionFlags(fs *flag.FlagSet, cfg *config.Config) {
	fs.StringVar(&cfg.Model, "model", "", "Whisper の ggml モデルのパス (--backend whisper のとき。既定: talknote の large-v3-turbo)")
	fs.StringVar(&cfg.Backend, "backend", cfg.Backend, "認識 backend: whisper / qwen / cohere")
	fs.StringVar(&cfg.FinalStrategy, "final-strategy", cfg.FinalStrategy, "確定文の処理: hybrid / whole (既定: cohere は whole、それ以外は hybrid)")
	fs.StringVar(&cfg.QwenPython, "qwen-python", "", "Qwen 用の隔離 Python 実行ファイル (絶対パス)")
	fs.StringVar(&cfg.QwenModel, "qwen-model", "", "ローカル Qwen3-ASR モデルディレクトリ (絶対パス)")
	fs.StringVar(&cfg.CoherePython, "cohere-python", "", "Cohere 用の隔離 Python 実行ファイル (絶対パス、試験的)")
	fs.StringVar(&cfg.CohereModel, "cohere-model", "", "ローカル Cohere Transcribe 2 モデルディレクトリ (絶対パス、試験的)")
	fs.StringVar(&cfg.Language, "lang", cfg.Language, "認識する言語")
	fs.StringVar(&cfg.Language, "l", cfg.Language, "認識する言語 (--lang の短縮形)")
	fs.StringVar(&cfg.OutputDir, "out", cfg.OutputDir, "文字起こしの保存先ディレクトリ")
	fs.IntVar(&cfg.Threads, "threads", cfg.Threads, "推論スレッド数")
	fs.StringVar(&cfg.ServerURL, "server-url", "", "起動済み whisper-server の URL (例 http://127.0.0.1:8080)")
	fs.StringVar(&cfg.ServerBin, "server-bin", cfg.ServerBin, "whisper-server の実行ファイル")
	fs.StringVar(&cfg.FFmpegBin, "ffmpeg", cfg.FFmpegBin, "ffmpeg の実行ファイル")
	fs.StringVar(&cfg.InitialPrompt, "prompt", "", "認識のヒントになる初期プロンプト (固有名詞など)")
	fs.StringVar(&cfg.SummaryProvider, "summary-provider", cfg.SummaryProvider,
		"自動要約に使う AI (claude / ollama / omlx。その他は summary.command で指定)")
	fs.StringVar(&cfg.SummaryModel, "summary-model", "", "自動要約のモデル (省略時は CLI の既定)")
	fs.StringVar(&cfg.OllamaURL, "summary-ollama-url", cfg.OllamaURL, "要約用の既存 Ollama server URL (loopback のみ)")
	fs.StringVar(&cfg.SummaryUpdate, "summary-update", cfg.SummaryUpdate, "会議中の要約の更新: whole (毎回全体を書き直す) / topic (今の話題だけ。遅いローカルモデル向け)")
	fs.StringVar(&cfg.TranslateMode, "translate", "", "ライブ翻訳: en-ja (既定: 無効)")
	fs.StringVar(&cfg.SummaryProvider, "llm-provider", cfg.SummaryProvider, "要約と翻訳に共通の AI (claude / ollama / omlx)")
	fs.StringVar(&cfg.SummaryModel, "llm-model", "", "要約と翻訳に共通のモデル")
	fs.StringVar(&cfg.OllamaURL, "llm-ollama-url", cfg.OllamaURL, "共通の Ollama server URL (loopback のみ)")
	fs.StringVar(&cfg.SummaryBaseURL, "llm-base-url", "", "共通の oMLX (OpenAI 互換) server URL。--llm-provider omlx 用 (loopback のみ。例: http://127.0.0.1:8000/v1)")
	fs.StringVar(&cfg.TranslateProvider, "translation-provider", "", "翻訳だけに使う AI: claude / ollama / omlx (既定: 共通の --llm-provider)")
	fs.StringVar(&cfg.TranslateModel, "translation-model", "", "翻訳だけに使うモデル (omlx は省略時 sokki setup --omlx のモデル)")
	fs.StringVar(&cfg.TranslateBaseURL, "translation-base-url", "", "翻訳 API の URL (loopback のみ。omlx は省略時 sokki が oMLX を起動)")
	fs.StringVar(&cfg.TranslateStrategy, "translation-strategy", cfg.TranslateStrategy, "確定原文のまとめ方: pair (2 行まで訳し直す) / line (1 行ずつ訳す)")
	fs.StringVar(&cfg.TranslatePromptFormat, "translation-prompt-format", "", "翻訳のプロンプト形式: chat (既定) / plamo (oMLX で PLaMo Translate を使うとき)")
	fs.StringVar(&cfg.TranslateModelDir, "translation-model-dir", "", "自分で取得したモデルのディレクトリ。sokki が起動する oMLX に載せる (--translation-provider omlx 用、絶対パスか ~/)")
	fs.BoolVar(&cfg.TranslateTrustRemoteCode, "translation-trust-remote-code", false, "--translation-model-dir のモデルに同梱された Python コードの実行を許す (PLaMo に必要)")
	fs.BoolVar(&cfg.TranslateInterim, "translation-interim", cfg.TranslateInterim, "確定前の暫定行も仮に訳して表示する (実験的。line・ローカルの AI・分割画面のとき)")
	fs.DurationVar(&cfg.SilenceHangover, "silence", cfg.SilenceHangover, "この長さの無音で発話を確定する")
	fs.DurationVar(&cfg.MaxSegment, "max-segment", cfg.MaxSegment, "1 発話区間の最大長")
	fs.DurationVar(&cfg.SplitSearch, "split-search", cfg.SplitSearch, "最大長で区切るとき、手前のこの幅で最も静かな位置を探す (0 で最大長ちょうど)")
	fs.Float64Var(&cfg.VADAbsThreshold, "vad-threshold", cfg.VADAbsThreshold, "発話判定の下限しきい値 (0-1)")
	fs.Float64Var(&cfg.VADReleaseRatio, "vad-release", cfg.VADReleaseRatio, "発話中、区間の声の大きさのこの比より小さい音を無音とみなす (0 で無効)")
	fs.DurationVar(&cfg.VADMinVoiced, "vad-min-voiced", cfg.VADMinVoiced, "区間の確定に必要な有声音 (母音など) の長さ (0 で無効)")
	fs.Float64Var(&cfg.VADInitialFloor, "vad-initial-floor", cfg.VADInitialFloor, "雑音床の初期値 (0 で --vad-threshold と同じ)")
	fs.BoolVar(&cfg.VADVoicedOnset, "vad-voiced-onset", cfg.VADVoicedOnset, "母音など周期を持つ音は雑音床によらず発話とみなす (--vad-min-voiced が必要)")
}

// resolveConfig は設定ファイル (--config / --profile) を読み、
// 「明示した CLI フラグ > YAML > 既定値」で設定を確定する。
// 録音と `sokki transcribe` で共通。
func resolveConfig(fs *flag.FlagSet, defaults, parsed config.Config, configPath, profileName string) (config.Config, *config.File, string, error) {
	profileSet, configSet := flagSet(fs, "profile"), flagSet(fs, "config")
	var file *config.File
	var err error
	if configSet && configPath == "" && profileSet {
		err = fmt.Errorf("--profile 指定時の --config のパスが空です")
	} else {
		file, err = loadConfigFile(configPath)
	}
	profilePath := configPath
	if profilePath == "" {
		profilePath, _ = config.DefaultConfigPath()
	}
	var selected *config.File
	if err == nil && profileSet {
		selected, err = file.SelectProfile(profileName, profilePath)
	}
	if err == nil {
		err = config.ValidateLLMFlags(fs)
	}
	if err != nil {
		return parsed, nil, profilePath, err
	}
	return config.ResolveSelected(defaults, parsed, fs, file, selected), file, profilePath, nil
}

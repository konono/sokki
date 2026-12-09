package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/konono/sokki/internal/app"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/eval"
)

const evalUsage = `sokki eval - 正解付き音声で認識 backend を採点する

使い方:
  sokki eval run --fleurs DIR [--split test] [backend の指定] [--out FILE.jsonl]
  sokki eval run --manifest FILE.tsv [backend の指定] [--out FILE.jsonl]
  sokki eval run --fleurs DIR --long 5 [--final-strategy hybrid|whole] [backend の指定] [--out FILE.jsonl]
  sokki eval score --fleurs DIR|--manifest FILE.tsv --hyp HYP.jsonl --out FILE.jsonl
  sokki eval report [--partial] A.jsonl [B.jsonl ...]

run は sokki 本体と同じ経路で backend を起動し、発話ごとに認識して
文字誤り率 (CER) と処理速度 (RTF) を表示します。設定ファイルは読みません。
report は run の結果を集計し、2 つ以上なら 1 つ目を基準に対応のある比較
(95% ブートストラップ区間) を表示します。発話集合が一致しない結果どうしは
--partial を付けない限り比較しません。--out は全発話を処理できたときだけ作られます
(途中で止まると <out>.partial が残ります)。

--long N は N 発話ずつ短い間・長い間を挟んでつないだ音声を作り、録音時と同じ
区間検出・確定処理 (--final-strategy)・整形・重複抑制を通して採点します。
区間の切り方や確定処理、後処理の効果を比べるときに使います。

score は sokki 外のツール (Python 製モデル等) が出した認識結果
({"id","hyp","audio_sec","proc_sec","error"} の JSONL) を run と同じ規則で採点し、
report で比較できる形式で書き出します。データセットの全発話が揃っている必要があります。

データの用意は README「認識精度の比較 (sokki eval)」を参照してください。
`

// evalCommands は `sokki eval <名前>` のサブコマンド (`sokki help eval <名前>` もこれを見る)。
var evalCommands = map[string]func(args []string) int{
	"run":    runEvalRun,
	"report": runEvalReport,
	"score":  runEvalScore,
}

func runEval(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, evalUsage)
		return 1
	}
	if run, ok := evalCommands[args[0]]; ok {
		return run(args[1:])
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(os.Stdout, evalUsage)
		return 0
	}
	fmt.Fprintf(os.Stderr, "エラー: 不明なサブコマンドです: %s\n\n%s", args[0], evalUsage)
	return 1
}

func runEvalRun(args []string) int {
	cfg := config.Default()
	var fleurs, split, manifest, out, label string
	var limit, long int
	var seed uint64
	var rawLevel bool
	var bgNoise string
	var bgLevel float64
	fs := flag.NewFlagSet("sokki eval run", flag.ContinueOnError)
	fs.StringVar(&fleurs, "fleurs", "", "FLEURS の言語ディレクトリ (<split>.tsv と <split>/ を含む)")
	fs.StringVar(&split, "split", "test", "FLEURS の split")
	fs.StringVar(&manifest, "manifest", "", "「音声パス<TAB>正解」の TSV")
	fs.StringVar(&out, "out", "", "発話ごとの結果を書く JSONL (既存ファイルは上書きしない)")
	fs.StringVar(&label, "label", "", "表示名 (既定: backend 名)")
	fs.IntVar(&limit, "limit", 0, "先頭 N 発話だけ評価する (0 で全件)")
	fs.IntVar(&long, "long", 0, "N 発話ずつ間を空けてつなぎ、録音時と同じ経路 (区間検出・確定処理・重複抑制) で評価する (0 で発話ごと)")
	fs.Uint64Var(&seed, "seed", 1, "--long の間の長さと雑音を決める乱数の種")
	fs.BoolVar(&rawLevel, "raw-level", false, "--long で発話の音量をそろえず、元の音量のままつなぐ (小さい声の取りこぼしを測る)")
	fs.StringVar(&bgNoise, "bg-noise", "", "--long の音声全体に重ねる背景雑音の音声ファイル (繰り返して使う)")
	fs.Float64Var(&bgLevel, "bg-level", -50, "--bg-noise の実効値 (dBFS)")
	fs.Float64Var(&cfg.VADAbsThreshold, "vad-threshold", cfg.VADAbsThreshold, "--long での発話判定の下限しきい値 (0-1)")
	fs.Float64Var(&cfg.VADReleaseRatio, "vad-release", cfg.VADReleaseRatio, "--long での発話中の無音判定 (区間の声の大きさに対する比、0 で無効)")
	fs.DurationVar(&cfg.VADMinVoiced, "vad-min-voiced", cfg.VADMinVoiced, "--long で確定に必要な有声音の長さ (0 で無効)")
	fs.Float64Var(&cfg.VADInitialFloor, "vad-initial-floor", cfg.VADInitialFloor, "--long での雑音床の初期値 (0 なら --vad-threshold)")
	fs.BoolVar(&cfg.VADVoicedOnset, "vad-voiced-onset", cfg.VADVoicedOnset, "--long で周期を持つ音を雑音床によらず発話とみなす")
	fs.DurationVar(&cfg.MaxSegment, "max-segment", cfg.MaxSegment, "--long での 1 発話区間の最大長")
	fs.DurationVar(&cfg.SplitSearch, "split-search", cfg.SplitSearch, "--long で最大長の手前この幅から最も静かな位置を探して区切る (0 で最大長ちょうど)")
	fs.StringVar(&cfg.FinalStrategy, "final-strategy", cfg.FinalStrategy, "--long での確定処理: hybrid / whole (既定: cohere は whole、それ以外は hybrid)")
	fs.StringVar(&cfg.Backend, "backend", cfg.Backend, "認識 backend: whisper / qwen / cohere")
	fs.StringVar(&cfg.Model, "model", "", "whisper の ggml モデル")
	fs.StringVar(&cfg.ServerBin, "server-bin", cfg.ServerBin, "whisper-server の実行ファイル")
	fs.StringVar(&cfg.QwenPython, "qwen-python", "", "Qwen 用の隔離 Python (絶対パス)")
	fs.StringVar(&cfg.QwenModel, "qwen-model", "", "Qwen3-ASR モデルディレクトリ (絶対パス)")
	fs.StringVar(&cfg.CoherePython, "cohere-python", "", "Cohere 用の隔離 Python (絶対パス)")
	fs.StringVar(&cfg.CohereModel, "cohere-model", "", "Cohere Transcribe 2 モデルディレクトリ (絶対パス)")
	fs.StringVar(&cfg.Language, "lang", cfg.Language, "認識する言語")
	fs.IntVar(&cfg.Threads, "threads", cfg.Threads, "推論スレッド数")
	fs.StringVar(&cfg.FFmpegBin, "ffmpeg", cfg.FFmpegBin, "ffmpeg の実行ファイル")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, evalUsage+"\nrun のオプション:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "エラー: 余分な引数があります: %s\n", strings.Join(fs.Args(), " "))
		return 1
	}
	applyEvalDefaults(fs, &cfg)
	if err := evalRun(fleurs, split, manifest, out, label, limit, long, seed, rawLevel, bgNoise, bgLevel, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	return 0
}

// applyEvalDefaults は録音時と同じく、--final-strategy を指定しなければ
// backend に合った既定 (cohere は whole、それ以外は hybrid) を使う。
func applyEvalDefaults(fs *flag.FlagSet, cfg *config.Config) {
	if !flagSet(fs, "final-strategy") {
		cfg.FinalStrategy = config.DefaultFinalStrategy(cfg.Backend)
	}
}

// flagSet は name のフラグがコマンドラインで指定されたかを返す。
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func evalRun(fleurs, split, manifest, out, label string, limit, long int, seed uint64, rawLevel bool, bgNoise string, bgLevel float64, cfg config.Config) error {
	if (fleurs == "") == (manifest == "") {
		return fmt.Errorf("--fleurs と --manifest のどちらか一方を指定してください")
	}
	if limit < 0 {
		return fmt.Errorf("--limit は 0 以上にしてください: %d", limit)
	}
	var items []eval.Item
	var err error
	if fleurs != "" {
		items, err = eval.LoadFLEURS(fleurs, split)
	} else {
		items, err = eval.LoadManifest(manifest)
	}
	if err != nil {
		return err
	}
	if limit > 0 && limit < len(items) {
		items = items[:limit]
	}
	// Python とモデルを指定しなければ、録音時と同じく sokki setup で用意した環境を使う。
	if env, managed, err := app.UseManagedCohere(&cfg); err != nil {
		return err
	} else if managed {
		if err := env.Check(); err != nil {
			return fmt.Errorf("%v\n対処: sokki setup を実行するか、--cohere-python と --cohere-model を指定してください", err)
		}
	}
	if err := cfg.ValidateRecognition(); err != nil {
		return err
	}
	modelPath, err := cfg.ResolveRecognitionModel()
	if err != nil {
		return err
	}
	if long < 0 {
		return fmt.Errorf("--long は 0 以上にしてください: %d", long)
	}
	var groups []eval.Group
	if (rawLevel || bgNoise != "") && long == 0 {
		return fmt.Errorf("--raw-level と --bg-noise は --long と一緒に指定してください")
	}
	if bgLevel > 0 {
		return fmt.Errorf("--bg-level は 0 dBFS 以下にしてください: %g", bgLevel)
	}
	if long > 0 {
		if groups, err = eval.BuildGroups(items, long, seed); err != nil {
			return err
		}
	}
	if label == "" {
		label = cfg.Backend
		if long > 0 {
			label = fmt.Sprintf("%s-long%d-%s", cfg.Backend, long, cfg.FinalStrategy)
			if rawLevel {
				label += "-raw"
			}
			if bgNoise != "" {
				label += fmt.Sprintf("-bg%g", bgLevel)
			}
		}
	}

	app.ResolveFFmpeg(&cfg)
	if _, err := exec.LookPath(cfg.FFmpegBin); err != nil {
		return fmt.Errorf("ffmpeg が見つかりません (%s): %w", cfg.FFmpegBin, err)
	}

	// 結果は <out>.partial に書き、全発話を処理できたときだけ <out> へ改名する。
	// 途中で止まった結果が正式な比較に紛れ込まないようにするため。
	var sink io.Writer
	var partial *os.File
	if out != "" {
		if _, err := os.Stat(out); err == nil {
			return fmt.Errorf("結果ファイルが既にあります (別名にしてください): %s", out)
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		partial, err = os.OpenFile(out+".partial", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fmt.Errorf("結果ファイルを作れません (前回の .partial が残っている場合は削除してください): %w", err)
		}
		defer partial.Close()
		sink = partial
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stderr, "%s を起動中 (モデル: %s)...\n", cfg.Backend, modelPath)
	client, err := app.StartBackend(ctx, cfg, modelPath)
	if err != nil {
		return err
	}
	defer client.Close()

	opt := eval.Options{Backend: label, FFmpegBin: cfg.FFmpegBin, Out: sink, Progress: os.Stderr, RawLevel: rawLevel}
	if bgNoise != "" {
		bg, err := eval.DecodeAudio(ctx, cfg.FFmpegBin, bgNoise)
		if err != nil {
			return fmt.Errorf("背景雑音を読めません: %w", err)
		}
		opt.Background = bg
		opt.BackgroundRMS = math.Pow(10, bgLevel/20)
		opt.BackgroundTag = eval.BackgroundTag(strings.TrimSuffix(filepath.Base(bgNoise), filepath.Ext(bgNoise)), bg, bgLevel)
	}
	want := len(items)
	var sum eval.Summary
	var runErr error
	if long > 0 {
		want = len(groups)
		sum, runErr = eval.RunLong(ctx, func(ctx context.Context, pcm []int16) (eval.LongResult, error) {
			res, err := app.TranscribeOffline(ctx, cfg, client, pcm)
			for _, w := range res.Warnings {
				fmt.Fprintf(os.Stderr, "\n警告: %s\n", w)
			}
			return eval.LongResult{Text: strings.Join(res.Lines, " "), Segments: res.Segments, Warnings: res.Warnings}, err
		}, groups, seed, opt)
	} else {
		sum, runErr = eval.Run(ctx, client, items, opt)
	}
	fmt.Print(eval.FormatSummaries([]eval.Summary{sum}))
	if out == "" {
		return runErr
	}
	if runErr == nil && sum.N == want {
		if err := partial.Close(); err != nil {
			return err
		}
		if err := os.Rename(out+".partial", out); err != nil {
			return err
		}
		fmt.Printf("発話ごとの結果: %s\n", out)
		return nil
	}
	fmt.Fprintf(os.Stderr, "途中で停止したため、結果は %s.partial に残しました (%d/%d 発話)。report の比較には使えません\n",
		out, sum.N, want)
	if runErr == nil {
		runErr = fmt.Errorf("全発話を処理できませんでした")
	}
	return runErr
}

func runEvalReport(args []string) int {
	fs := flag.NewFlagSet("sokki eval report", flag.ContinueOnError)
	iterations := fs.Int("bootstrap", 2000, "ブートストラップの反復回数")
	seed := fs.Uint64("seed", 1, "乱数の種 (同じ入力なら同じ区間になる)")
	partial := fs.Bool("partial", false, "発話集合が一致しなくても共通部分だけで比較する")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `sokki eval report - eval run / score の結果を集計・比較する

使い方:
  sokki eval report [options] A.jsonl [B.jsonl ...]

各結果の CER と RTF を表示し、2 つ以上なら 1 つ目を基準に対応のある比較
(95% ブートストラップ区間) を表示します。

オプション:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	files := fs.Args()
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "使い方: sokki eval report A.jsonl [B.jsonl ...]")
		return 1
	}
	incomplete := false
	for _, f := range files {
		if strings.HasSuffix(f, ".partial") {
			if !*partial {
				fmt.Fprintf(os.Stderr, "エラー: %s は途中で止まった結果です。比較に使う場合は --partial を指定してください\n", f)
				return 1
			}
			incomplete = true
		}
	}
	names := make([]string, len(files))
	results := make([][]eval.Result, len(files))
	sums := make([]eval.Summary, len(files))
	for i, f := range files {
		r, err := eval.ReadResults(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
			return 1
		}
		names[i] = strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f), ".partial"), ".jsonl")
		results[i] = r
		sums[i] = eval.Summarize(names[i], r)
	}
	fmt.Print(eval.FormatSummaries(sums))
	for i := 1; i < len(files); i++ {
		c, err := eval.Compare(names[0], results[0], names[i], results[i], *iterations, *seed, *partial)
		if err != nil {
			fmt.Fprintf(os.Stderr, "エラー: %s と %s を比較できません: %v\n", names[0], names[i], err)
			return 1
		}
		c.Incomplete = incomplete
		fmt.Println()
		fmt.Print(eval.FormatComparison(c))
	}
	return 0
}

func runEvalScore(args []string) int {
	var fleurs, split, manifest, hyp, out string
	fs := flag.NewFlagSet("sokki eval score", flag.ContinueOnError)
	fs.StringVar(&fleurs, "fleurs", "", "FLEURS の言語ディレクトリ")
	fs.StringVar(&split, "split", "test", "FLEURS の split")
	fs.StringVar(&manifest, "manifest", "", "「音声パス<TAB>正解」の TSV")
	fs.StringVar(&hyp, "hyp", "", "外部ツールの認識結果 JSONL")
	fs.StringVar(&out, "out", "", "採点結果を書く JSONL (既存ファイルは上書きしない)")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `sokki eval score - 外部ツールの認識結果を eval run と同じ規則で採点する

使い方:
  sokki eval score --fleurs DIR|--manifest FILE.tsv --hyp HYP.jsonl --out FILE.jsonl

HYP.jsonl は 1 行 1 発話の {"id","hyp","audio_sec","proc_sec","error"}。
データセットの全発話が揃っている必要があります。結果は sokki eval report で比較できます。

オプション:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if err := evalScore(fleurs, split, manifest, hyp, out); err != nil {
		fmt.Fprintf(os.Stderr, "エラー: %v\n", err)
		return 1
	}
	return 0
}

func evalScore(fleurs, split, manifest, hyp, out string) error {
	if (fleurs == "") == (manifest == "") {
		return fmt.Errorf("--fleurs と --manifest のどちらか一方を指定してください")
	}
	if hyp == "" || out == "" {
		return fmt.Errorf("--hyp と --out を指定してください")
	}
	var items []eval.Item
	var err error
	if fleurs != "" {
		items, err = eval.LoadFLEURS(fleurs, split)
	} else {
		items, err = eval.LoadManifest(manifest)
	}
	if err != nil {
		return err
	}
	ext, err := eval.ReadExternal(hyp)
	if err != nil {
		return err
	}
	results, err := eval.ScoreExternal(items, ext)
	if err != nil {
		return err
	}
	if err := writeScored(out, results); err != nil {
		return err
	}
	label := strings.TrimSuffix(filepath.Base(out), ".jsonl")
	fmt.Print(eval.FormatSummaries([]eval.Summary{eval.Summarize(label, results)}))
	fmt.Printf("発話ごとの結果: %s\n", out)
	return nil
}

// openScorePartial は score の書込先を開く (テストで書込失敗を注入するため変数にしている)。
var openScorePartial = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
}

// writeScored は採点結果を <out>.partial に書き、全行の書込と Close に成功したときだけ
// <out> へ昇格させる。途中で失敗した結果が正式な比較に紛れ込まないようにするため。
// 既存の <out> は上書きしない (昇格は link で行い、既にあれば失敗する)。
func writeScored(out string, results []eval.Result) error {
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("結果ファイルが既にあります (別名にしてください): %s", out)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	partial := out + ".partial"
	f, err := openScorePartial(partial)
	if err != nil {
		return fmt.Errorf("結果ファイルを作れません (前回の .partial が残っている場合は削除してください): %w", err)
	}
	enc := json.NewEncoder(f)
	for _, r := range results {
		if err := enc.Encode(r); err != nil {
			f.Close()
			return fmt.Errorf("書込に失敗したため、結果は %s に残しました: %w", partial, err)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("書込に失敗したため、結果は %s に残しました: %w", partial, err)
	}
	if err := os.Link(partial, out); err != nil {
		return fmt.Errorf("結果ファイルを作れません (既にある場合は別名にしてください): %w", err)
	}
	return os.Remove(partial)
}

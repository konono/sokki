// Command sokki-replay は開発用の棚卸し・再生ツール。配布はしない (goreleaser の対象外)。
//
// 保存済みの会議を読み取り専用で扱い、結果は原本とは別のディレクトリに書く。
// 再生に使える AI はローカル (ollama / omlx) だけで、会議の本文を外部へ送らない。
//
//	sokki-replay inventory -src DIR -out OUT
//	sokki-replay translate -src DIR -meeting ID -out OUT -provider omlx [-model M] [-base-url URL]
//	sokki-replay board -src DIR (-meeting ID | -split tune|final) -out OUT -provider omlx [-model M] [-base-url URL]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/konono/sokki/internal/omlx"
	"github.com/konono/sokki/internal/replay"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "inventory":
		err = runInventory(os.Args[2:], os.Stdout)
	case "translate":
		err = runTranslate(os.Args[2:], os.Stdout)
	case "board":
		err = runBoard(os.Args[2:], os.Stdout)
	case "translate-blind":
		err = runTranslateBlind(os.Args[2:], os.Stdout)
	case "-h", "--help", "help":
		usage(os.Stdout)
		return
	default:
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `sokki-replay - 保存済みの会議の棚卸しと再生 (開発用)

  sokki-replay inventory -src DIR -out OUT
      文字起こし・会議ボード・履歴を会議ごとに結び、問題と調整用/最終評価用の割当てを
      OUT/inventory.json に書く。画面には件数だけを出す。
  sokki-replay translate -src DIR -meeting ID -out OUT -provider omlx|ollama [options]
      会議の確定行を保存時の間隔で翻訳ワーカーへ渡し、最初の日本語と完了までの時間を測る。
  sokki-replay board -src DIR (-meeting ID | -split tune|final) -out OUT -provider omlx|ollama [options]
      Claude の履歴と同じ区間でローカルの AI に会議ボードを作り直させ、所要時間・失敗・
      未反映を数える。比較用に左右を伏せた Markdown と、別ファイルの正解を書く。
  sokki-replay translate-blind -src DIR -meeting ID -run OUT/translate-...-runN.json -out OUT
      保存済みの翻訳ログ (対照) と translate の結果を同じ英語の区間で並べ、区間ごとに
      左右を伏せた比較用 Markdown と、別ファイルの正解を書く。

原本 (-src) は読むだけで、OUT は -src の外に置く。AI はローカルのものだけを使う。
`)
}

// outsideSource は出力先が原本のディレクトリの外にあることを確かめ、作る。
func outsideSource(src, out string) (string, string, error) {
	if src == "" || out == "" {
		return "", "", errors.New("-src と -out が必要です")
	}
	s, err := filepath.Abs(src)
	if err != nil {
		return "", "", err
	}
	if s, err = filepath.EvalSymlinks(s); err != nil {
		return "", "", fmt.Errorf("-src を読めません: %w", err)
	}
	o, err := filepath.Abs(out)
	if err != nil {
		return "", "", err
	}
	// 作る前に確かめる (原本の中に空のディレクトリも作らない)。存在する祖先の
	// シンボリックリンクを解決してから比べる。
	if o, err = resolveExisting(o); err != nil {
		return "", "", err
	}
	if inside(s, o) {
		return "", "", fmt.Errorf("-out は -src の外に置いてください (原本のディレクトリに書かないため)")
	}
	if err := os.MkdirAll(o, 0o700); err != nil {
		return "", "", err
	}
	return s, o, nil
}

// resolveExisting は存在する最も深い祖先のシンボリックリンクを解決し、残りを付け直す。
func resolveExisting(p string) (string, error) {
	rest := ""
	for cur := p; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest), nil
		}
		if filepath.Dir(cur) == cur {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

func inside(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func runInventory(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
	src := fs.String("src", "", "保存済みの会議のディレクトリ (読み取りのみ)")
	out := fs.String("out", "", "結果の出力先 (-src の外)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, o, err := outsideSource(*src, *out)
	if err != nil {
		return err
	}
	r, err := replay.Inventory(s, time.Now())
	if err != nil {
		return err
	}
	path := filepath.Join(o, "inventory.json")
	if err := writeJSON(path, r); err != nil {
		return err
	}
	r.WriteSummary(stdout)
	fmt.Fprintf(stdout, "詳細 (タイトルを含むので外へ出さない): %s\n", path)
	return nil
}

func runTranslate(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("translate", flag.ContinueOnError)
	src := fs.String("src", "", "保存済みの会議のディレクトリ (読み取りのみ)")
	out := fs.String("out", "", "結果の出力先 (-src の外)")
	meeting := fs.String("meeting", "", "会議の id (inventory の id、開始日時)")
	provider := fs.String("provider", "omlx", "翻訳 AI: omlx / ollama (claude は不可)")
	model := fs.String("model", "", "モデル (omlx で -base-url なしなら sokki setup --omlx のモデル)")
	baseURL := fs.String("base-url", "", "起動済みサーバーの URL (omlx で省略すると sokki の oMLX を起動)")
	strategy := fs.String("strategy", "line", "pair / line")
	promptFormat := fs.String("prompt-format", "chat", "プロンプト形式: chat / plamo (plamo は -provider omlx と -base-url が必要)")
	speed := fs.Float64("speed", 1, "保存時刻の間隔を何倍速で再生するか (0 以下なら -interval)")
	interval := fs.Duration("interval", 2*time.Second, "-speed を使わないときの到着間隔")
	limit := fs.Int("limit", 0, "先頭から何行だけ使うか (0 は全部)")
	runs := fs.Int("runs", 1, "同じ条件で繰り返す回数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := replay.CheckLocalProvider(*provider); err != nil {
		return err
	}
	if *provider == "ollama" && *baseURL == "" {
		*baseURL = "http://127.0.0.1:11434"
	}
	switch *promptFormat {
	case "chat":
	case "plamo":
		if *provider != "omlx" || *baseURL == "" || *model == "" {
			return fmt.Errorf("-prompt-format plamo は、PLaMo Translate を載せた起動済みの oMLX を -provider omlx -base-url -model で指定したときだけ使えます")
		}
	default:
		return fmt.Errorf("-prompt-format %q は未対応です (chat / plamo)", *promptFormat)
	}
	s, o, err := outsideSource(*src, *out)
	if err != nil {
		return err
	}
	meetings, _, err := replay.Group(s)
	if err != nil {
		return err
	}
	m, err := replay.Find(meetings, *meeting)
	if err != nil {
		return err
	}
	if m.Transcript == "" {
		return fmt.Errorf("会議 %s に文字起こしがありません", m.ID())
	}
	t, err := replay.ReadTranscript(m.Transcript)
	if err != nil {
		return err
	}
	lines := t.Lines
	if *limit > 0 && *limit < len(lines) {
		lines = lines[:*limit]
	}
	if len(lines) == 0 {
		return fmt.Errorf("会議 %s に確定行がありません", m.ID())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// sokki の oMLX は 1 回だけ起動し、すべての回で使う (1 回目が初回ロード、以降が常駐後)。
	url, mdl, stopServer, err := localServer(ctx, *provider, *baseURL, *model, stdout)
	if err != nil {
		return err
	}
	defer stopServer()

	for i := 1; i <= *runs; i++ {
		store := filepath.Join(o, fmt.Sprintf("translate-%s-%s-%s-run%d.translation.jsonl", m.ID(), *provider, *strategy, i))
		run, err := replay.ReplayTranslation(ctx, lines, replay.TranslateOptions{
			Provider: *provider, Model: mdl, URL: url, Strategy: *strategy, PromptFormat: *promptFormat,
			Speed: *speed, Interval: *interval, StorePath: store,
		})
		if err != nil {
			return err
		}
		st := run.Summarize()
		result := struct {
			Meeting string                 `json:"meeting"`
			Run     int                    `json:"run"`
			Speed   float64                `json:"speed"`
			ReadyMS float64                `json:"ready_ms"`
			Stats   replay.Stats           `json:"stats"`
			Status  string                 `json:"worker_status"`
			Detail  []replay.VersionResult `json:"versions"`
			Model   string                 `json:"model"`
			Strat   string                 `json:"strategy"`
		}{m.ID(), i, *speed, run.ReadyMS, st, run.Status, run.Versions, mdl, *strategy}
		path := filepath.Join(o, fmt.Sprintf("translate-%s-%s-%s-run%d.json", m.ID(), *provider, *strategy, i))
		if err := writeJSON(path, result); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "run %d: lines=%d versions=%d done=%d superseded=%d failed=%d untranslated=%d ready=%.0fms\n",
			i, run.Lines, st.Versions, st.Done, st.Superseded, st.Failed, st.Untranslated, run.ReadyMS)
		fmt.Fprintf(stdout, "  first text ms: p50=%.0f p95=%.0f max=%.0f | done ms: p50=%.0f p95=%.0f max=%.0f | done p95 (<=30 words, n=%d)=%.0f\n",
			st.FirstP50MS, st.FirstP95MS, st.FirstMaxMS, st.DoneP50MS, st.DoneP95MS, st.DoneMaxMS, st.ShortVersions, st.DoneShortP95)
		fmt.Fprintf(stdout, "  詳細 (訳文を含むので外へ出さない): %s\n", path)
		fmt.Fprintf(stdout, "  翻訳ログ: %s (訳文一覧: %s)\n", store, strings.TrimSuffix(store, ".translation.jsonl")+".ja.txt")
	}
	return nil
}

// localServer は使うサーバーの URL とモデルを決める。omlx で URL が無ければ、
// sokki setup --omlx で用意した oMLX を起動する (戻り値の関数で止める)。
func localServer(ctx context.Context, provider, baseURL, model string, stdout io.Writer) (string, string, func(), error) {
	url, mdl := baseURL, model
	stop := func() {}
	if provider == "omlx" && url == "" {
		env, err := omlx.DefaultEnv()
		if err == nil {
			err = env.Check()
		}
		if err != nil {
			return "", "", stop, fmt.Errorf("%w\n対処: sokki setup --omlx を実行するか -base-url を指定してください", err)
		}
		begin := time.Now()
		srv, err := env.Start(ctx)
		if err != nil {
			return "", "", stop, err
		}
		stop = srv.Close
		url = srv.BaseURL
		if mdl == "" {
			mdl = omlx.ModelID
		}
		fmt.Fprintf(stdout, "oMLX 起動: %.1fs\n", time.Since(begin).Seconds())
	}
	if mdl == "" {
		stop()
		return "", "", func() {}, errors.New("-model が必要です")
	}
	return url, mdl, stop, nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

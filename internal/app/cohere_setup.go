package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/konono/sokki/internal/cohere"
	"github.com/konono/sokki/internal/config"
)

// UseManagedCohere は、cohere backend で Python とモデルをどちらも指定していなければ、
// sokki が管理する環境 (sokki setup で作るもの) を使うよう cfg を埋める。
// 埋めた場合は managed=true と、その環境を返す。
func UseManagedCohere(cfg *config.Config) (env cohere.Env, managed bool, err error) {
	if cfg.Backend != config.BackendCohere || cfg.CoherePython != "" || cfg.CohereModel != "" {
		return cohere.Env{}, false, nil
	}
	env, err = cohere.DefaultEnv()
	if err != nil {
		return cohere.Env{}, false, err
	}
	cfg.CoherePython = env.Python()
	cfg.CohereModel = env.Model()
	return env, true, nil
}

// EnsureCohere は sokki が管理する Cohere 環境を使う設定のとき、環境が準備済みかを確かめる。
//
// 無い (または古い) 場合、interactive なら確認してその場で準備し、そうでなければ
// sokki setup の実行を案内するエラーを返す。Python とモデルを明示した設定は何もしない
// (検証は ValidateRecognition が行う)。
func EnsureCohere(ctx context.Context, cfg *config.Config, in io.Reader, out io.Writer, interactive bool) error {
	env, managed, err := UseManagedCohere(cfg)
	if err != nil || !managed {
		return err
	}
	// --model など Cohere と両立しない指定は、約 5 GB の準備より前に知らせる。
	if err := cfg.ValidateRecognitionSettings(); err != nil {
		return err
	}
	checkErr := env.Check()
	if checkErr == nil {
		return nil
	}
	if !errors.Is(checkErr, cohere.ErrNotReady) {
		return checkErr
	}
	if !interactive {
		return fmt.Errorf("%v\n対処: sokki setup を実行してください (約 5 GB を %s に用意します)", checkErr, env.Dir)
	}
	fmt.Fprintf(out, "%v\n", checkErr)
	fmt.Fprintf(out, "音声認識 (Cohere Transcribe 2) の環境を %s に用意します。\n", env.Dir)
	fmt.Fprintln(out, "Python 環境 (約 1 GB) とモデル (約 4 GB) を取得するため、数分〜十数分かかります。")
	fmt.Fprint(out, "続けますか? [Y/n] ")
	line, readErr := bufio.NewReader(in).ReadString('\n')
	if readErr != nil && line == "" {
		// 入力が閉じている (応答する人がいない) 場合は同意とみなさない。
		fmt.Fprintln(out)
		return errors.New("応答が無いため準備を中止しました。sokki setup を実行してください")
	}
	if a := strings.ToLower(strings.TrimSpace(line)); a != "" && a != "y" && a != "yes" {
		return errors.New("準備を中止しました。あとで sokki setup を実行するか、--backend whisper などで別の backend を選んでください")
	}
	return env.Setup(ctx, out)
}

// ResolveFFmpeg は既定の ffmpeg が PATH に無いとき、sokki setup で用意した ffmpeg を使う。
// --ffmpeg や設定で明示したものは変えない。
func ResolveFFmpeg(cfg *config.Config) {
	if cfg.FFmpegBin != config.Default().FFmpegBin {
		return
	}
	if _, err := exec.LookPath(cfg.FFmpegBin); err == nil {
		return
	}
	env, err := cohere.DefaultEnv()
	if err != nil {
		return
	}
	if st, err := os.Stat(env.FFmpeg()); err == nil && !st.IsDir() {
		cfg.FFmpegBin = env.FFmpeg()
	}
}

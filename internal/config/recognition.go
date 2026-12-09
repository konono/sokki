package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	BackendWhisper = "whisper"
	BackendQwen    = "qwen"
	BackendCohere  = "cohere"
	FinalHybrid    = "hybrid"
	FinalWhole     = "whole"
)

// DefaultFinalStrategy は final_strategy を指定しなかったときの確定処理を返す。
//
// Cohere は区間全体を 1 回認識する whole のほうが精度・速度とも良い
// (FLEURS ja を録音時と同じ経路で測った結果: CER 3.65% vs hybrid 4.08%)。
// それ以外の backend は従来どおり hybrid。
func DefaultFinalStrategy(backend string) string {
	if backend == BackendCohere {
		return FinalWhole
	}
	return FinalHybrid
}

// ValidateRecognition はバックエンドと確定処理を、音声入力を開く前に検証する。
func (c Config) ValidateRecognition() error {
	return c.validateRecognition(true)
}

// ValidateRecognitionSettings は ValidateRecognition のうち、ファイルの有無を見ない検証だけを行う。
// 環境を用意する前に、backend と両立しない指定 (--model など) を知らせるために使う。
func (c Config) ValidateRecognitionSettings() error {
	return c.validateRecognition(false)
}

func (c Config) validateRecognition(checkFiles bool) error {
	if !slices.Contains([]string{BackendWhisper, BackendQwen, BackendCohere}, c.Backend) {
		return fmt.Errorf("認識 backend が不正です: %q (whisper / qwen / cohere)", c.Backend)
	}
	if c.FinalStrategy != FinalHybrid && c.FinalStrategy != FinalWhole {
		return fmt.Errorf("final strategy が不正です: %q (hybrid / whole)", c.FinalStrategy)
	}
	switch c.Backend {
	case BackendQwen:
		return c.validatePythonWorker(pythonWorker{
			name: "Qwen", python: c.QwenPython, model: c.QwenModel,
			pythonFlag: "--qwen-python", modelFlag: "--qwen-model",
			languages: []string{"ja"}, weightsLabel: "Qwen BF16 の model.safetensors",
		}, checkFiles)
	case BackendCohere:
		return c.validatePythonWorker(pythonWorker{
			name: "Cohere", python: c.CoherePython, model: c.CohereModel,
			pythonFlag: "--cohere-python", modelFlag: "--cohere-model",
			languages: []string{"ja", "en"}, weightsLabel: "Cohere の model.safetensors",
		}, checkFiles)
	}
	return nil
}

// pythonWorker は Python worker 型 backend (Qwen / Cohere) の検証項目。
type pythonWorker struct {
	name, python, model   string
	pythonFlag, modelFlag string
	languages             []string
	weightsLabel          string
}

// validatePythonWorker は隔離 Python とローカルモデルを使う backend の設定を検証する。
func (c Config) validatePythonWorker(w pythonWorker, checkFiles bool) error {
	if !slices.Contains(w.languages, c.Language) {
		return fmt.Errorf("%s backend は language=%s のみ対応します: %q",
			w.name, strings.Join(w.languages, " / "), c.Language)
	}
	if c.InitialPrompt != "" {
		return fmt.Errorf("%s backend では --prompt を使用できません", w.name)
	}
	if c.ServerURL != "" {
		return fmt.Errorf("%s backend では --server-url を使用できません", w.name)
	}
	if c.Model != "" {
		return fmt.Errorf("%s backend では --model ではなく %s を指定してください (whisper を使う場合は --backend whisper または transcription.backend: whisper)", w.name, w.modelFlag)
	}
	if w.python == "" || w.model == "" {
		return fmt.Errorf("%s backend には %s と %s の明示指定が必要です", w.name, w.pythonFlag, w.modelFlag)
	}
	if !filepath.IsAbs(w.python) || !filepath.IsAbs(w.model) {
		return fmt.Errorf("%s の Python とモデルは絶対パスで指定してください", w.name)
	}
	if !checkFiles {
		return nil
	}
	python, err := os.Stat(w.python)
	if err != nil || python.IsDir() || !executable(python) {
		return fmt.Errorf("%s Python を実行できません: %s", w.name, w.python)
	}
	model, err := os.Stat(w.model)
	if err != nil || !model.IsDir() {
		return fmt.Errorf("%s モデルディレクトリが見つかりません: %s", w.name, w.model)
	}
	if _, err := os.Stat(filepath.Join(w.model, "config.json")); err != nil {
		return fmt.Errorf("%s モデルの config.json が見つかりません: %s", w.name, w.model)
	}
	weights, err := os.Stat(filepath.Join(w.model, "model.safetensors"))
	if err != nil || weights.IsDir() || weights.Size() == 0 {
		return fmt.Errorf("%s が見つかりません: %s", w.weightsLabel, w.model)
	}
	return nil
}

func (c Config) ResolveRecognitionModel() (string, error) {
	if err := c.ValidateRecognition(); err != nil {
		return "", err
	}
	if c.Backend == BackendQwen {
		return c.QwenModel, nil
	}
	if c.Backend == BackendCohere {
		return c.CohereModel, nil
	}
	path, err := c.ResolveModel()
	if err != nil {
		// 既定は Cohere なので、ここに来るのは whisper を選んだときだけ。
		// 古い見本の設定をコピーして、意図せず whisper になっている場合もあるため戻し方を添える。
		return "", fmt.Errorf("%w\n\n%s", err, whisperSelectedHint)
	}
	return path, nil
}

// whisperSelectedHint は whisper のモデルが見つからないときに添える、既定 (Cohere) への戻し方。
const whisperSelectedHint = "補足: 音声認識が whisper になっています (設定ファイルの transcription.backend: whisper か --backend whisper)。\n" +
	"      Whisper を使うつもりが無ければ、その指定を消すと既定の Cohere を使います\n" +
	"      (Cohere の環境は初回起動時か sokki setup で用意します)。"

// executable は実行できるファイルかを返す。Windows のファイルには実行ビットが無い
// (Go は常に 0666 か 0444 を返す) ので、存在すれば実行できるとみなす。
func executable(fi os.FileInfo) bool {
	return runtime.GOOS == "windows" || fi.Mode()&0o111 != 0
}

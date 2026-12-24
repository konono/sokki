package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 翻訳の provider。
const (
	ProviderClaude = "claude"
	ProviderOllama = "ollama"
	// ProviderOMLX は OpenAI 互換の /v1/chat/completions を話すローカルサーバー (oMLX など)。
	ProviderOMLX = "omlx"
)

// 確定原文のまとめ方。
const (
	// TranslateStrategyPair は 1 行目をすぐ訳し、15 秒以内の 2 行目で同じ単位を 2 行まとめて訳し直す (従来の方式)。
	TranslateStrategyPair = "pair"
	// TranslateStrategyLine は確定行ごとに 1 つの訳を作る。直前の行は文脈としてだけ渡す。
	TranslateStrategyLine = "line"
)

// DefaultOMLXBaseURL は oMLX の既定の待ち受け (OpenAI 互換 API の base URL)。
const DefaultOMLXBaseURL = "http://127.0.0.1:8000/v1"

func validTranslateProvider(p string) bool {
	return p == ProviderClaude || p == ProviderOllama || p == ProviderOMLX
}

// InterimTranslationProblem は、暫定訳 (translation.interim) を有効にしたのに
// 使えない理由を返す。使えるか、有効にしていなければ "" (分割画面かどうかは呼び出し側で確かめる)。
// 使えなくても確定訳は続ける。
func (c Config) InterimTranslationProblem() string {
	if !c.TranslateInterim || c.TranslateMode == "" {
		return ""
	}
	provider, _, _ := c.TranslationLLM()
	switch {
	case c.TranslateStrategy != TranslateStrategyLine:
		return "translation.strategy: line のときだけ使えます"
	case provider != ProviderOllama && provider != ProviderOMLX:
		return "ローカルの AI (translation.provider: ollama / omlx) のときだけ使えます"
	case !c.ShowInterim:
		return "暫定表示 (--interim) が無効です"
	}
	return ""
}

// 翻訳のプロンプト形式。
const (
	// TranslatePromptChat は共通の system プロンプトで /chat/completions に送る (既定)。
	TranslatePromptChat = "chat"
	// TranslatePromptPLaMo は PLaMo Translate 用の形式で /completions に送る。
	// sokki は PLaMo を取得・同梱しない (各自のサーバーで PLaMo Community License のもとで使う)。
	TranslatePromptPLaMo = "plamo"
)

func validTranslatePromptFormat(f string) bool {
	return f == "" || f == TranslatePromptChat || f == TranslatePromptPLaMo
}

func validTranslateStrategy(s string) bool {
	return s == TranslateStrategyPair || s == TranslateStrategyLine
}

// dropInheritedTranslationLLM は 1 つの層 (設定ファイルの root・profile・CLI) を重ねた後に呼ぶ。
// その層で翻訳に使う provider が変わった (translation.provider でも、それに従う共通の
// llm.provider / summary.provider でも) のに、同じ層で translation.model / base_url を
// 指定していなければ、下の層のモデル・URL は別の provider 向けなので引き継がない。
// プロンプト形式もモデルに合わせたものなので、同じ層で指定していなければ引き継がない。
func (c *Config) dropInheritedTranslationLLM(before string, modelInLayer, urlInLayer, formatInLayer, dirInLayer bool) {
	if c.effectiveTranslateProvider() == before {
		return
	}
	if !modelInLayer {
		c.TranslateModel, c.TranslateModelSet = "", false
	}
	if !urlInLayer {
		c.TranslateBaseURL = ""
	}
	if !formatInLayer {
		c.TranslatePromptFormat = ""
	}
	// 自分で取得したモデルと、そのコードの実行許可も provider に合わせたもの。
	if !dirInLayer {
		c.TranslateModelDir, c.TranslateTrustRemoteCode = "", false
	}
}

// resetTrustOnModelDirChange は 1 つの層を重ねた後に呼ぶ。その層で model_dir が別のモデルに
// 変わったのに、同じ層で trust_remote_code を指定していなければ、下の層の許可は前のモデルの
// ものなので引き継がない (別のモデルの Python コードを明示の許可なしに実行させない)。
func (c *Config) resetTrustOnModelDirChange(beforeDir string, trustInLayer bool) {
	if c.TranslateModelDir != beforeDir && !trustInLayer {
		c.TranslateTrustRemoteCode = false
	}
}

// ExpandModelDir は translation.model_dir を絶対パスにする。「~/」はホームディレクトリ。
// 設定ファイルと CLI で基準が変わらないよう、相対パスは受け付けない。
func ExpandModelDir(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("ホームディレクトリが分かりません: %w", err)
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("絶対パスか ~/ で始まるパスを指定してください (%q)", p)
	}
	return filepath.Clean(p), nil
}

// TranslateModelID は translation.model_dir のモデルに oMLX が付ける ID (ディレクトリ名)。
func (c Config) TranslateModelID() string {
	if c.TranslateModelDir == "" {
		return ""
	}
	return filepath.Base(c.TranslateModelDir)
}

func (c Config) effectiveTranslateProvider() string {
	if c.TranslateProvider != "" {
		return c.TranslateProvider
	}
	return c.SummaryProvider
}

// TranslationLLM は翻訳に使う provider・モデル・URL を返す。
//
// translation.provider を指定していなければ要約と共通の llm 設定を使う。
// 共通設定と違う provider を指定した場合、共通設定のモデルは引き継がない
// (Claude のモデル名を Ollama に渡すような取り違えを防ぐ)。
// URL は translation.base_url が優先。無ければ ollama は共通の Ollama URL、
// omlx は共通の llm.base_url (共通設定と同じ provider のとき)。それも無ければ空
// (sokki が管理する oMLX を起動する) を返す。管理 oMLX には翻訳用の固定モデルしか
// 無いため、そのときは共通設定のモデル (要約用の Qwen4 など) を引き継がない。
func (c Config) TranslationLLM() (provider, model, url string) {
	provider = c.effectiveTranslateProvider()
	url = c.TranslateBaseURL
	if provider == ProviderOMLX && c.TranslateModelDir != "" {
		// 自分で取得したモデルを sokki が起動する oMLX に載せる。共通の llm.base_url は使わない。
		model = c.TranslateModelID()
		if c.TranslateModelSet && c.TranslateModel != "" {
			model = c.TranslateModel // 検証で model_dir の名前と一致するか確かめる
		}
		return provider, model, url
	}
	if url == "" && provider == ProviderOllama {
		url = c.OllamaURL
	}
	if url == "" && provider == ProviderOMLX && provider == c.SummaryProvider {
		url = c.SummaryBaseURL
	}
	switch {
	case c.TranslateModelSet:
		model = c.TranslateModel
	case provider == ProviderOMLX && url == "":
		// sokki が管理する oMLX の固定モデルを使う。
	case provider == c.SummaryProvider:
		model = c.SummaryModel
	}
	return provider, model, url
}

// ValidateTranslation rejects unsupported source paths before capture starts.
func (c Config) ValidateTranslation() error {
	if c.TranslateMode == "" {
		return nil
	}
	if c.TranslateMode != "en-ja" {
		return fmt.Errorf("翻訳モード %q は未対応です (en-ja のみ)", c.TranslateMode)
	}
	if c.Backend != BackendCohere && c.Backend != BackendWhisper || c.Language != "en" {
		return fmt.Errorf("en-ja 翻訳は英語 (--lang en) の確定原文が必要です (backend は cohere か whisper)")
	}
	if !validTranslateStrategy(c.TranslateStrategy) {
		return fmt.Errorf("翻訳の strategy %q は未対応です (pair / line)", c.TranslateStrategy)
	}
	provider, model, url := c.TranslationLLM()
	if !validTranslateProvider(provider) {
		if c.TranslateProvider == "" {
			return fmt.Errorf("翻訳には claude / ollama / omlx の LLM provider が必要です (translation.provider で翻訳だけ指定できます)")
		}
		return fmt.Errorf("翻訳 provider %q は未対応です (claude / ollama / omlx)", provider)
	}
	if provider == ProviderOllama && strings.TrimSpace(model) == "" {
		return fmt.Errorf("Ollama の翻訳にはモデルが必要です (translation.model か --translation-model で指定)")
	}
	if provider == ProviderOMLX && strings.TrimSpace(model) == "" && url != "" {
		return fmt.Errorf("起動済みの oMLX (translation.base_url) を使う場合はモデル ID が必要です (translation.model か --translation-model で指定。/v1/models の id)")
	}
	if !validTranslatePromptFormat(c.TranslatePromptFormat) {
		return fmt.Errorf("翻訳のプロンプト形式 %q は未対応です (chat / plamo)", c.TranslatePromptFormat)
	}
	if err := c.validateTranslateModelDir(provider, model, url); err != nil {
		return err
	}
	if c.TranslatePromptFormat == TranslatePromptPLaMo && (provider != ProviderOMLX || url == "" && c.TranslateModelDir == "") {
		return fmt.Errorf("translation.prompt_format: plamo は、translation.provider: omlx で、PLaMo Translate を translation.model_dir (sokki が起動) か translation.base_url (起動済みの oMLX) で指定したときだけ使えます (sokki は PLaMo を取得しません)")
	}
	if provider == ProviderClaude && url != "" {
		return fmt.Errorf("translation.base_url は claude では使えません (ollama / omlx のみ)")
	}
	// 共通設定を翻訳にも使う場合だけ、要約専用の summary.command とは併用できない
	// (翻訳がどの AI を使うか曖昧になるため)。translation.provider を指定すれば併用できる。
	if c.TranslateProvider == "" && len(c.SummaryCommand) != 0 {
		return fmt.Errorf("翻訳有効時は summary.command を併用できません (translation.provider で翻訳の AI を指定すれば併用できます)")
	}
	return nil
}

// validateTranslateModelDir は translation.model_dir と trust_remote_code の組み合わせを確かめる。
func (c Config) validateTranslateModelDir(provider, model, url string) error {
	if c.TranslateModelDir == "" {
		if c.TranslateTrustRemoteCode {
			return fmt.Errorf("translation.trust_remote_code は translation.model_dir と一緒に指定してください")
		}
		return nil
	}
	if _, err := ExpandModelDir(c.TranslateModelDir); err != nil {
		return fmt.Errorf("translation.model_dir: %v", err)
	}
	if provider != ProviderOMLX {
		return fmt.Errorf("translation.model_dir は translation.provider: omlx のときだけ使えます")
	}
	if url != "" {
		return fmt.Errorf("translation.model_dir と translation.base_url は同時に指定できません (model_dir は sokki が oMLX を起動、base_url は起動済みの oMLX を使う)")
	}
	if model != c.TranslateModelID() {
		return fmt.Errorf("translation.model (%q) は translation.model_dir のディレクトリ名 (%q) と一致させるか、省略してください", model, c.TranslateModelID())
	}
	if _, err := os.Stat(filepath.Join(c.TranslateModelDir, "config.json")); err != nil {
		return fmt.Errorf("translation.model_dir にモデルが見つかりません (%s に config.json がありません)\n対処: Hugging Face から取得したモデルのディレクトリを指定してください", c.TranslateModelDir)
	}
	if c.TranslatePromptFormat == TranslatePromptPLaMo && !c.TranslateTrustRemoteCode {
		return fmt.Errorf("PLaMo Translate の読み込みには、モデルに同梱された Python コードの実行が必要です\n対処: コードを確認したうえで translation.trust_remote_code: true を指定してください")
	}
	return nil
}

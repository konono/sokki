package config

import (
	"fmt"
	"strings"
	"time"
)

// DefaultSummaryFinalTimeout は最終モデル (summary.final.provider) で会議全体を
// 書き直すときの 1 回の上限の既定値。Dense 30B 級のローカルモデルが長い会議
// (1000 行超) を読み直すと 7～8 分かかったため、余裕を見て 10 分にする。
const DefaultSummaryFinalTimeout = 10 * time.Minute

// SummaryFinalSection は会議終了時だけに使う要約の設定 (summary.final)。
//
// provider を指定すると、会議中は summary / llm の AI が会議ボードを更新し (速報版)、
// 会議終了時にこの AI が会議全体を読み直して会議ボードを書き直す (完成版)。
// provider を省略して timeout だけ指定すると、会議中と同じ AI の最終要約の上限を変える。
type SummaryFinalSection struct {
	Provider *strValue  `yaml:"provider"`
	Model    *strValue  `yaml:"model"`
	BaseURL  *strValue  `yaml:"base_url"`
	Command  []strValue `yaml:"command"`
	Timeout  *strValue  `yaml:"timeout"`
}

func validSummaryFinalProvider(p string) bool {
	return p == ProviderClaude || p == ProviderOllama || p == ProviderOMLX
}

func (fs *SummaryFinalSection) validate(path string) error {
	if fs == nil {
		return nil
	}
	for _, e := range []struct {
		key string
		v   *strValue
	}{{"summary.final.provider", fs.Provider}, {"summary.final.base_url", fs.BaseURL}, {"summary.final.timeout", fs.Timeout}} {
		if err := requireNonBlank(path, e.key, e.v); err != nil {
			return err
		}
	}
	if raw, ok := fs.Provider.get(); ok && !validSummaryFinalProvider(strings.TrimSpace(raw)) {
		return fmt.Errorf("summary.final.provider の値が不正です: %q (%s)\n対処: claude / ollama / omlx のいずれかを指定してください (任意のコマンドは summary.final.command)", raw, path)
	}
	for i := range fs.Command {
		if strings.TrimSpace(fs.Command[i].Value) == "" {
			return blankValueError(path, fmt.Sprintf("summary.final.command[%d]", i))
		}
	}
	if raw, ok := fs.Timeout.get(); ok {
		d, err := time.ParseDuration(strings.TrimSpace(raw))
		if err != nil || d <= 0 {
			return fmt.Errorf("summary.final.timeout を時間として読めません: %q (%s)\n対処: 5m や 600s のように正の時間を指定してください", raw, path)
		}
	}
	return nil
}

// apply は 1 つの層の summary.final を cfg に重ねる。
// その層で provider を変えたのに model / base_url / command を指定していなければ、
// 下の層の値は別の provider 向けなので引き継がない。
func (fs *SummaryFinalSection) apply(cfg *Config) {
	if fs == nil {
		return
	}
	before := cfg.SummaryFinalProvider
	setString(fs.Provider, &cfg.SummaryFinalProvider)
	setString(fs.Model, &cfg.SummaryFinalModel)
	setString(fs.BaseURL, &cfg.SummaryFinalURL)
	if fs.Command != nil {
		cmd := make([]string, 0, len(fs.Command))
		for i := range fs.Command {
			cmd = append(cmd, strings.TrimSpace(fs.Command[i].Value))
		}
		cfg.SummaryFinalCommand = cmd
	}
	setDuration(fs.Timeout, &cfg.SummaryFinalTimeout)
	if cfg.SummaryFinalProvider != before {
		if fs.Model == nil {
			cfg.SummaryFinalModel = ""
		}
		if fs.BaseURL == nil {
			cfg.SummaryFinalURL = ""
		}
		if fs.Command == nil {
			cfg.SummaryFinalCommand = nil
		}
	}
}

// HasSummaryFinal は最終モデル (会議終了時の書き直し) を使うか。
func (c Config) HasSummaryFinal() bool {
	return c.SummaryFinalProvider != "" || len(c.SummaryFinalCommand) != 0
}

// SummaryFinalLLM は最終モデルの provider・モデル・URL を返す。
// URL は summary.final.base_url が優先。無ければ ollama は共通の Ollama URL、
// omlx は会議中と同じ provider のときだけ共通の llm.base_url を使う。
func (c Config) SummaryFinalLLM() (provider, model, url string) {
	provider, model, url = c.SummaryFinalProvider, c.SummaryFinalModel, c.SummaryFinalURL
	if url == "" && provider == ProviderOllama {
		url = c.OllamaURL
	}
	if url == "" && provider == ProviderOMLX && provider == c.SummaryProvider {
		url = c.SummaryBaseURL
	}
	return provider, model, url
}

// SummaryFinalLimit は最終要約 1 回の上限を返す (0 なら各 provider の既定)。
// 最終モデルを使う場合は書き直しの上限、使わない場合は会議中と同じ AI の最終要約の上限。
func (c Config) SummaryFinalLimit() time.Duration {
	if c.SummaryFinalTimeout > 0 {
		return c.SummaryFinalTimeout
	}
	if c.HasSummaryFinal() {
		return DefaultSummaryFinalTimeout
	}
	return 0
}

// ValidateSummaryFinal は最終モデルの組合せを録音前に検査する。
func (c Config) ValidateSummaryFinal() error {
	if c.SummaryFinalURL != "" && c.SummaryFinalProvider != ProviderOllama && c.SummaryFinalProvider != ProviderOMLX {
		return fmt.Errorf("summary.final.base_url は summary.final.provider が ollama / omlx のときだけ使えます")
	}
	if len(c.SummaryFinalCommand) != 0 && (c.SummaryFinalProvider == ProviderOllama || c.SummaryFinalProvider == ProviderOMLX) {
		return fmt.Errorf("summary.final.provider=%s と summary.final.command は同時に指定できません", c.SummaryFinalProvider)
	}
	return nil
}

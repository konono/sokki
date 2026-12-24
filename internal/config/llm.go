package config

import "fmt"

// dropInheritedLLMBaseURL は 1 つの層を重ねた後に呼ぶ。その層で共通の provider
// (llm.provider / summary.provider) が変わったのに、同じ層で llm.base_url を
// 指定していなければ、下の層の URL は別の provider 向けなので引き継がない。
func (c *Config) dropInheritedLLMBaseURL(before string, urlInLayer bool) {
	if c.SummaryProvider != before && !urlInLayer {
		c.SummaryBaseURL = ""
	}
}

// 会議中の要約の更新のしかた (summary.update / --summary-update)。
const (
	// SummaryUpdateWhole は毎回会議ボード全体を書き直す (既定)。
	SummaryUpdateWhole = "whole"
	// SummaryUpdateTopic は今の話題だけを書き直し、それより前の話題は確定させる。
	// 1 回の更新の時間がボードの長さで伸びないため、遅いローカルモデル向け。
	SummaryUpdateTopic = "topic"
)

func validSummaryUpdate(s string) bool {
	return s == SummaryUpdateWhole || s == SummaryUpdateTopic
}

// ValidateLLM は共通の LLM 設定の組合せを録音前に検査する。
// llm.base_url は oMLX (OpenAI 互換) 用。Ollama は従来どおり llm.ollama_url を使う。
func (c Config) ValidateLLM() error {
	if !validSummaryUpdate(c.SummaryUpdate) {
		return fmt.Errorf("要約の更新のしかた %q は未対応です (whole / topic)", c.SummaryUpdate)
	}
	if c.SummaryBaseURL == "" {
		return nil
	}
	switch c.SummaryProvider {
	case ProviderOMLX:
		return nil
	case ProviderOllama:
		return fmt.Errorf("llm.base_url は omlx 用です (Ollama の URL は llm.ollama_url / --llm-ollama-url で指定)")
	default:
		return fmt.Errorf("llm.base_url は llm.provider: omlx のときだけ使えます (現在: %q)", c.SummaryProvider)
	}
}

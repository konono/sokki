package config

import (
	"strings"
	"testing"
	"time"
)

func TestSummaryFinalAppliesSection(t *testing.T) {
	f := mustLoad(t, `
summary:
  enabled: true
  provider: omlx
  model: Qwen4
  final:
    provider: omlx
    model: Glimmer
    timeout: 8m
llm:
  base_url: http://127.0.0.1:8000/v1
`)
	cfg := Default()
	f.Apply(&cfg)
	if !cfg.HasSummaryFinal() {
		t.Fatal("summary.final.provider を指定したのに最終モデルが無効")
	}
	p, m, u := cfg.SummaryFinalLLM()
	if p != ProviderOMLX || m != "Glimmer" || u != "http://127.0.0.1:8000/v1" {
		t.Errorf("SummaryFinalLLM = %q %q %q (同じ omlx なら llm.base_url を引き継ぐ)", p, m, u)
	}
	if got := cfg.SummaryFinalLimit(); got != 8*time.Minute {
		t.Errorf("limit = %v", got)
	}
	if cfg.SummaryModel != "Qwen4" {
		t.Errorf("会議中のモデルが変わった: %q", cfg.SummaryModel)
	}
}

func TestSummaryFinalDefaults(t *testing.T) {
	cfg := Default()
	if cfg.HasSummaryFinal() || cfg.SummaryFinalLimit() != 0 {
		t.Fatal("既定では最終モデルを使わず、最終要約の上限も変えない")
	}
	cfg.SummaryFinalProvider = ProviderClaude
	if got := cfg.SummaryFinalLimit(); got != DefaultSummaryFinalTimeout {
		t.Errorf("最終モデルの既定の上限 = %v", got)
	}
	// 別 provider の omlx は会議中の llm.base_url を引き継がない。
	cfg = Default()
	cfg.SummaryProvider, cfg.SummaryBaseURL = ProviderClaude, ""
	cfg.SummaryFinalProvider = ProviderOllama
	if _, _, u := cfg.SummaryFinalLLM(); u != cfg.OllamaURL {
		t.Errorf("ollama の URL = %q", u)
	}
}

func TestSummaryFinalTimeoutOnly(t *testing.T) {
	f := mustLoad(t, `
summary:
  final:
    timeout: 3m
`)
	cfg := Default()
	f.Apply(&cfg)
	if cfg.HasSummaryFinal() {
		t.Fatal("timeout だけなら最終モデルは使わない")
	}
	if got := cfg.SummaryFinalLimit(); got != 3*time.Minute {
		t.Errorf("会議中と同じ AI の最終要約の上限 = %v", got)
	}
}

func TestSummaryFinalRejectsInvalid(t *testing.T) {
	for name, body := range map[string]string{
		"provider": "summary:\n  final:\n    provider: gpt\n",
		"blank":    "summary:\n  final:\n    provider: \"\"\n",
		"timeout":  "summary:\n  final:\n    timeout: soon\n",
		"zero":     "summary:\n  final:\n    timeout: 0s\n",
		"command":  "summary:\n  final:\n    command: [\"\"]\n",
	} {
		if _, err := Load(writeConfig(t, body), true); err == nil {
			t.Errorf("%s: 不正な summary.final を受け付けた", name)
		}
	}
	for name, cfg := range map[string]Config{
		"url":     {SummaryFinalProvider: ProviderClaude, SummaryFinalURL: "http://127.0.0.1:8000/v1"},
		"command": {SummaryFinalProvider: ProviderOMLX, SummaryFinalCommand: []string{"x"}},
	} {
		if err := cfg.ValidateSummaryFinal(); err == nil {
			t.Errorf("%s: 組合せの誤りを通した", name)
		}
	}
	ok := Config{SummaryFinalProvider: ProviderOMLX, SummaryFinalURL: "http://127.0.0.1:8000/v1"}
	if err := ok.ValidateSummaryFinal(); err != nil {
		t.Errorf("正しい組合せを拒否: %v", err)
	}
}

// 上の層で provider を変えたら、下の層の model / base_url は引き継がない。
func TestSummaryFinalDropsInheritedOnProviderChange(t *testing.T) {
	base := mustLoad(t, `
summary:
  final:
    provider: omlx
    model: Glimmer
    base_url: http://127.0.0.1:8000/v1
    timeout: 9m
`)
	over := mustLoad(t, `
summary:
  final:
    provider: claude
`)
	cfg := Default()
	base.Apply(&cfg)
	over.Apply(&cfg)
	if cfg.SummaryFinalModel != "" || cfg.SummaryFinalURL != "" {
		t.Errorf("別 provider 向けの値を引き継いだ: model=%q url=%q", cfg.SummaryFinalModel, cfg.SummaryFinalURL)
	}
	if cfg.SummaryFinalTimeout != 9*time.Minute {
		t.Errorf("timeout は provider に依らず引き継ぐ: %v", cfg.SummaryFinalTimeout)
	}
	if err := cfg.ValidateSummaryFinal(); err != nil && !strings.Contains(err.Error(), "base_url") {
		t.Errorf("unexpected: %v", err)
	}
}

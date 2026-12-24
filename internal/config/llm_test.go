package config

import (
	"strings"
	"testing"
)

const omlxURL = "http://127.0.0.1:8000/v1"

func TestLLMBaseURLResolution(t *testing.T) {
	type want struct{ provider, model, baseURL string }
	cases := []struct {
		name    string
		args    []string
		yaml    string
		profile string
		want    want
	}{
		{"root llm.base_url", nil, "llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\n", "",
			want{"omlx", "qwen", omlxURL}},
		{"profile keeps provider: root base_url kept", nil,
			"llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\nprofile:\n  p:\n    summary:\n      enabled: true\n", "p",
			want{"omlx", "qwen", omlxURL}},
		{"profile changes provider: root base_url dropped", nil,
			"llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\nprofile:\n  p:\n    llm:\n      provider: claude\n      model: \"\"\n", "p",
			want{"claude", "", ""}},
		{"legacy summary.provider change also drops it", nil,
			"llm:\n  provider: omlx\n  base_url: " + omlxURL + "\nprofile:\n  p:\n    summary:\n      provider: ollama\n", "p",
			want{"ollama", "", ""}},
		{"base_url given in the same layer is kept", nil,
			"llm:\n  provider: claude\nprofile:\n  p:\n    llm:\n      provider: omlx\n      model: qwen\n      base_url: http://127.0.0.1:8100/v1\n", "p",
			want{"omlx", "qwen", "http://127.0.0.1:8100/v1"}},
		{"CLI provider change drops yaml base_url", []string{"--llm-provider", "ollama", "--llm-model", "q"},
			"llm:\n  provider: omlx\n  base_url: " + omlxURL + "\n", "",
			want{"ollama", "q", ""}},
		{"CLI base_url over yaml", []string{"--llm-base-url", "http://127.0.0.1:8100/v1"},
			"llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\n", "",
			want{"omlx", "qwen", "http://127.0.0.1:8100/v1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := resolveTranslation(t, tc.args, tc.yaml, tc.profile)
			got := want{cfg.SummaryProvider, cfg.SummaryModel, cfg.SummaryBaseURL}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Translation that follows the common llm.provider: omlx uses llm.base_url, and
// never sends the common model (Qwen4 for the summary) to sokki's managed oMLX.
func TestTranslationFollowsCommonOMLX(t *testing.T) {
	type want struct{ provider, model, url string }
	cases := []struct {
		name string
		yaml string
		want want
	}{
		{"common omlx with base_url: same server and model", "llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\n",
			want{"omlx", "qwen", omlxURL}},
		{"common omlx without base_url: managed oMLX, fixed model", "llm:\n  provider: omlx\n  model: qwen\n",
			want{"omlx", "", ""}},
		{"translation.model on common omlx", "llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\ntranslation:\n  model: gemma\n",
			want{"omlx", "gemma", omlxURL}},
		{"translation.base_url wins", "llm:\n  provider: omlx\n  model: qwen\n  base_url: " + omlxURL + "\ntranslation:\n  base_url: http://127.0.0.1:8100/v1\n",
			want{"omlx", "qwen", "http://127.0.0.1:8100/v1"}},
		{"dedicated omlx with claude summary: no common URL", "llm:\n  provider: claude\ntranslation:\n  provider: omlx\n",
			want{"omlx", "", ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := resolveTranslation(t, nil, tc.yaml, "")
			p, m, u := cfg.TranslationLLM()
			if got := (want{p, m, u}); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestValidateLLM(t *testing.T) {
	cases := []struct {
		provider, url, want string
	}{
		{"claude", "", ""},
		{"omlx", omlxURL, ""},
		{"omlx", "", ""},
		{"ollama", omlxURL, "llm.ollama_url"},
		{"claude", omlxURL, "omlx"},
	}
	for _, tc := range cases {
		c := Default()
		c.SummaryProvider, c.SummaryBaseURL = tc.provider, tc.url
		err := c.ValidateLLM()
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s/%q: err = %v", tc.provider, tc.url, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s/%q: err = %v, want %q", tc.provider, tc.url, err, tc.want)
		}
	}
}

func TestLLMBaseURLYAMLValidation(t *testing.T) {
	if _, err := Load(writeConfig(t, "llm:\n  base_url: \"\"\n"), true); err == nil {
		t.Fatal("blank llm.base_url must be rejected")
	}
}

func TestValidateLLMSummaryUpdate(t *testing.T) {
	for _, v := range []string{SummaryUpdateWhole, SummaryUpdateTopic} {
		c := Default()
		c.SummaryUpdate = v
		if err := c.ValidateLLM(); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	c := Default()
	c.SummaryUpdate = "partial"
	if err := c.ValidateLLM(); err == nil || !strings.Contains(err.Error(), "whole / topic") {
		t.Errorf("err = %v", err)
	}
}

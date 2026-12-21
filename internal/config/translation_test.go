package config

import (
	"flag"
	"strings"
	"testing"
)

// translationFlagSet registers the LLM and translation flags with the same
// names as cmd/sokki.
func translationFlagSet(defaults Config) (*flag.FlagSet, *Config) {
	cfg := defaults
	fs := flag.NewFlagSet("sokki", flag.ContinueOnError)
	fs.StringVar(&cfg.SummaryProvider, "llm-provider", cfg.SummaryProvider, "")
	fs.StringVar(&cfg.SummaryModel, "llm-model", "", "")
	fs.StringVar(&cfg.OllamaURL, "llm-ollama-url", cfg.OllamaURL, "")
	fs.StringVar(&cfg.SummaryBaseURL, "llm-base-url", "", "")
	fs.StringVar(&cfg.TranslateMode, "translate", "", "")
	fs.StringVar(&cfg.TranslateProvider, "translation-provider", "", "")
	fs.StringVar(&cfg.TranslateModel, "translation-model", "", "")
	fs.StringVar(&cfg.TranslateBaseURL, "translation-base-url", "", "")
	fs.StringVar(&cfg.TranslateStrategy, "translation-strategy", cfg.TranslateStrategy, "")
	fs.StringVar(&cfg.TranslatePromptFormat, "translation-prompt-format", "", "")
	fs.BoolVar(&cfg.TranslateInterim, "translation-interim", cfg.TranslateInterim, "")
	return fs, &cfg
}

func resolveTranslation(t *testing.T, args []string, yaml, profile string) Config {
	t.Helper()
	defaults := Default()
	fs, parsed := translationFlagSet(defaults)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	var file, selected *File
	if yaml != "" {
		file = mustLoad(t, yaml)
	}
	if profile != "" {
		var err error
		if selected, err = file.SelectProfile(profile, "config.yaml"); err != nil {
			t.Fatal(err)
		}
	}
	return ResolveSelected(defaults, *parsed, fs, file, selected)
}

func TestTranslationLLMResolution(t *testing.T) {
	type want struct{ provider, model, url, strategy string }
	cases := []struct {
		name    string
		args    []string
		yaml    string
		profile string
		want    want
	}{
		{"old settings only: common llm and pair", nil, "llm:\n  provider: ollama\n  model: gemma4:e4b\n", "",
			want{"ollama", "gemma4:e4b", "http://127.0.0.1:11434", "pair"}},
		{"default: claude with its default model", nil, "", "",
			want{"claude", "", "", "pair"}},
		{"translation only local, summary stays claude",
			nil, "llm:\n  provider: claude\n  model: opus\ntranslation:\n  provider: omlx\n  model: gemma-4-e2b-it-4bit\n  base_url: http://127.0.0.1:8000/v1\n  strategy: line\n", "",
			want{"omlx", "gemma-4-e2b-it-4bit", "http://127.0.0.1:8000/v1", "line"}},
		{"different provider does not take the common model",
			nil, "llm:\n  provider: claude\n  model: opus\ntranslation:\n  provider: omlx\n", "",
			want{"omlx", "", "", "pair"}},
		{"same provider inherits the common model",
			nil, "llm:\n  provider: ollama\n  model: qwen3:8b\ntranslation:\n  provider: ollama\n", "",
			want{"ollama", "qwen3:8b", "http://127.0.0.1:11434", "pair"}},
		{"profile changes provider: root model and url are dropped",
			nil, "translation:\n  provider: ollama\n  model: gemma4:e4b\n  base_url: http://127.0.0.1:11500\nprofile:\n  fast:\n    translation:\n      provider: omlx\n", "fast",
			want{"omlx", "", "", "pair"}},
		{"profile keeps provider: root model kept",
			nil, "translation:\n  provider: omlx\n  model: m1\nprofile:\n  fast:\n    translation:\n      strategy: line\n", "fast",
			want{"omlx", "m1", "", "line"}},
		{"CLI provider change drops yaml model",
			[]string{"--translation-provider", "omlx"}, "translation:\n  provider: ollama\n  model: gemma4:e4b\n", "",
			want{"omlx", "", "", "pair"}},
		{"CLI provider with model",
			[]string{"--translation-provider", "omlx", "--translation-model", "x"}, "translation:\n  provider: ollama\n  model: gemma4:e4b\n", "",
			want{"omlx", "x", "", "pair"}},
		{"CLI empty provider follows common llm again",
			[]string{"--translation-provider", ""}, "llm:\n  provider: ollama\n  model: q\ntranslation:\n  provider: omlx\n  model: g\n", "",
			want{"ollama", "q", "http://127.0.0.1:11434", "pair"}},
		{"CLI strategy over yaml",
			[]string{"--translation-strategy", "pair"}, "translation:\n  strategy: line\n", "",
			want{"claude", "", "", "pair"}},
		// review P1: changing the COMMON provider in a layer also changes the
		// translation provider, so lower-layer translation.model / base_url go.
		{"profile llm.provider change drops root translation.model (review repro)",
			nil, "llm:\n  provider: claude\ntranslation:\n  model: opus\nprofile:\n  p:\n    llm:\n      provider: ollama\n", "p",
			want{"ollama", "", "http://127.0.0.1:11434", "pair"}},
		{"profile legacy summary.provider change also drops it",
			nil, "llm:\n  provider: claude\ntranslation:\n  model: opus\nprofile:\n  p:\n    summary:\n      provider: ollama\n", "p",
			want{"ollama", "", "http://127.0.0.1:11434", "pair"}},
		// The common llm.model itself is not reset by a provider change (existing
		// rule: write llm.model: "" to reset it); here the profile resets it.
		{"profile llm.provider change drops root translation.base_url",
			nil, "llm:\n  provider: ollama\n  model: q\ntranslation:\n  model: g\n  base_url: http://127.0.0.1:11500\nprofile:\n  p:\n    llm:\n      provider: claude\n      model: \"\"\n", "p",
			want{"claude", "", "", "pair"}},
		{"model given in the same layer is kept",
			nil, "llm:\n  provider: claude\ntranslation:\n  model: opus\nprofile:\n  p:\n    llm:\n      provider: ollama\n    translation:\n      model: gemma4:e4b\n", "p",
			want{"ollama", "gemma4:e4b", "http://127.0.0.1:11434", "pair"}},
		{"same common provider in profile keeps root translation.model",
			nil, "llm:\n  provider: claude\ntranslation:\n  model: opus\nprofile:\n  p:\n    llm:\n      provider: claude\n", "p",
			want{"claude", "opus", "", "pair"}},
		{"dedicated translation.provider ignores a common provider change",
			nil, "llm:\n  provider: claude\ntranslation:\n  provider: omlx\n  model: g\nprofile:\n  p:\n    llm:\n      provider: ollama\n", "p",
			want{"omlx", "g", "", "pair"}},
		{"CLI --llm-provider change drops profile translation.model and url",
			[]string{"--llm-provider", "ollama", "--llm-model", "q"},
			"translation:\n  model: opus\nprofile:\n  p:\n    translation:\n      base_url: http://127.0.0.1:11500\n", "p",
			want{"ollama", "q", "http://127.0.0.1:11434", "pair"}},
		{"CLI --llm-provider with --translation-model keeps the CLI model",
			[]string{"--llm-provider", "ollama", "--translation-model", "x"}, "translation:\n  model: opus\n", "",
			want{"ollama", "x", "http://127.0.0.1:11434", "pair"}},
		{"CLI common provider is compared before translation provider",
			[]string{"--llm-provider", "ollama", "--llm-model", "q", "--translation-provider", "ollama"}, "", "",
			want{"ollama", "q", "http://127.0.0.1:11434", "pair"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := resolveTranslation(t, tc.args, tc.yaml, tc.profile)
			p, m, u := cfg.TranslationLLM()
			got := want{p, m, u, cfg.TranslateStrategy}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTranslationYAMLValidation(t *testing.T) {
	for _, body := range []string{
		"translation:\n  provider: openai\n",
		"translation:\n  strategy: word\n",
		"translation:\n  provider: \"\"\n",
		"translation:\n  base_url: \"\"\n",
		"translation:\n  provider:\n",
		"translation:\n  interim: maybe\n",
		"translation:\n  interim:\n",
		"translation:\n  prompt_format: gemma\n",
		"translation:\n  prompt_format: \"\"\n",
	} {
		if _, err := Load(writeConfig(t, body), true); err == nil {
			t.Errorf("%q: want error", body)
		}
	}
	// translation.model: "" is allowed (Claude's default model).
	f := mustLoad(t, "translation:\n  provider: claude\n  model: \"\"\n")
	cfg := Default()
	cfg.SummaryProvider, cfg.SummaryModel = "claude", "opus"
	f.Apply(&cfg)
	if _, m, _ := cfg.TranslationLLM(); m != "" {
		t.Fatalf("model = %q, want explicit empty", m)
	}
}

func TestTranslationInterimResolution(t *testing.T) {
	const yaml = "translation:\n  interim: true\nprofile:\n  quiet:\n    translation:\n      interim: false\n"
	cases := []struct {
		name    string
		args    []string
		yaml    string
		profile string
		want    bool
	}{
		{"default off", nil, "", "", false},
		{"yaml on", nil, yaml, "", true},
		{"profile off over root", nil, yaml, "quiet", false},
		{"cli on over profile", []string{"--translation-interim"}, yaml, "quiet", true},
		{"explicit cli false over yaml", []string{"--translation-interim=false"}, yaml, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTranslation(t, tc.args, tc.yaml, tc.profile).TranslateInterim; got != tc.want {
				t.Fatalf("interim = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInterimTranslationProblem(t *testing.T) {
	ok := func() Config {
		c := Default()
		c.Language, c.TranslateMode, c.TranslateInterim = "en", "en-ja", true
		c.TranslateProvider, c.TranslateStrategy = ProviderOMLX, TranslateStrategyLine
		return c
	}
	cases := []struct {
		name string
		mod  func(*Config)
		want string // "" = usable
	}{
		{"omlx line", func(c *Config) {}, ""},
		{"ollama line", func(c *Config) { c.TranslateProvider = ProviderOllama }, ""},
		{"not requested", func(c *Config) { c.TranslateInterim, c.TranslateStrategy = false, TranslateStrategyPair }, ""},
		{"translation off", func(c *Config) { c.TranslateMode = "" }, ""},
		{"pair", func(c *Config) { c.TranslateStrategy = TranslateStrategyPair }, "line"},
		{"claude", func(c *Config) { c.TranslateProvider = ProviderClaude }, "ローカル"},
		{"common claude", func(c *Config) { c.TranslateProvider, c.SummaryProvider = "", ProviderClaude }, "ローカル"},
		{"interim display off", func(c *Config) { c.ShowInterim = false }, "--interim"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := ok()
			tc.mod(&c)
			got := c.InterimTranslationProblem()
			if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("problem = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateTranslationProviders(t *testing.T) {
	base := func() Config {
		c := Default()
		c.Language, c.TranslateMode = "en", "en-ja"
		return c
	}
	cases := []struct {
		name string
		mod  func(*Config)
		want string // "" = ok
	}{
		{"claude default", func(c *Config) {}, ""},
		{"managed omlx without model", func(c *Config) { c.TranslateProvider = ProviderOMLX }, ""},
		{"running omlx needs model", func(c *Config) { c.TranslateProvider, c.TranslateBaseURL = ProviderOMLX, DefaultOMLXBaseURL }, "モデル ID"},
		{"running omlx with model", func(c *Config) {
			c.TranslateProvider, c.TranslateBaseURL, c.TranslateModel, c.TranslateModelSet = ProviderOMLX, DefaultOMLXBaseURL, "g", true
		}, ""},
		{"ollama needs model", func(c *Config) { c.TranslateProvider = ProviderOllama }, "モデルが必要"},
		{"claude rejects base_url", func(c *Config) { c.TranslateBaseURL = DefaultOMLXBaseURL }, "base_url"},
		{"bad strategy", func(c *Config) { c.TranslateStrategy = "word" }, "strategy"},
		{"common provider with summary.command", func(c *Config) { c.SummaryCommand = []string{"x"} }, "summary.command"},
		{"dedicated provider allows summary.command", func(c *Config) {
			c.SummaryCommand = []string{"x"}
			c.TranslateProvider = ProviderOMLX
		}, ""},
		{"unknown common provider", func(c *Config) { c.SummaryProvider = "gemini" }, "translation.provider"},
		{"plamo on running omlx", func(c *Config) {
			c.TranslateProvider, c.TranslateBaseURL, c.TranslateModel, c.TranslateModelSet = ProviderOMLX, DefaultOMLXBaseURL, "plamo", true
			c.TranslatePromptFormat = TranslatePromptPLaMo
		}, ""},
		{"plamo needs base_url (sokki never fetches PLaMo)", func(c *Config) {
			c.TranslateProvider, c.TranslatePromptFormat = ProviderOMLX, TranslatePromptPLaMo
		}, "prompt_format: plamo"},
		{"plamo only with omlx", func(c *Config) {
			c.TranslateProvider, c.TranslateModel, c.TranslateModelSet = ProviderOllama, "m", true
			c.TranslatePromptFormat = TranslatePromptPLaMo
		}, "prompt_format: plamo"},
		{"unknown prompt format", func(c *Config) { c.TranslatePromptFormat = "gemma" }, "プロンプト形式"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base()
			tc.mod(&c)
			err := c.ValidateTranslation()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// The review repro must also be rejected before capture: Ollama without a
// translation model, instead of silently sending the Claude model name.
func TestCommonProviderChangeDoesNotLeakModelIntoValidation(t *testing.T) {
	cfg := resolveTranslation(t, nil, "transcription:\n  language: en\nllm:\n  provider: claude\ntranslation:\n  mode: en-ja\n  model: opus\nprofile:\n  p:\n    llm:\n      provider: ollama\n", "p")
	if err := cfg.ValidateTranslation(); err == nil || !strings.Contains(err.Error(), "モデルが必要") {
		t.Fatalf("err = %v", err)
	}
}

// The prompt format belongs to the model: a layer that switches the provider
// without naming a format must not inherit PLaMo's format, and the CLI can set it.
func TestTranslationPromptFormatResolution(t *testing.T) {
	yaml := "transcription:\n  language: en\ntranslation:\n  mode: en-ja\n  provider: omlx\n  model: plamo\n  base_url: http://127.0.0.1:18731/v1\n  prompt_format: plamo\nprofile:\n  o:\n    translation:\n      provider: ollama\n      model: m\n"
	if cfg := resolveTranslation(t, nil, yaml, ""); cfg.TranslatePromptFormat != TranslatePromptPLaMo {
		t.Fatalf("format = %q", cfg.TranslatePromptFormat)
	} else if err := cfg.ValidateTranslation(); err != nil {
		t.Fatal(err)
	}
	if cfg := resolveTranslation(t, nil, yaml, "o"); cfg.TranslatePromptFormat != "" {
		t.Fatalf("profile switching provider inherited format %q", cfg.TranslatePromptFormat)
	}
	cfg := resolveTranslation(t, []string{"--translation-prompt-format", "chat"}, yaml, "")
	if cfg.TranslatePromptFormat != TranslatePromptChat {
		t.Fatalf("cli format = %q", cfg.TranslatePromptFormat)
	}
}

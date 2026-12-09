package main

import (
	"flag"
	"io"
	"testing"

	"github.com/konono/sokki/internal/config"
)

// eval --long も録音時と同じく、--final-strategy を省略すると backend に合った既定を使う。
func TestEvalFinalStrategyDefaultsByBackend(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--backend", "cohere"}, config.FinalWhole},
		{[]string{"--backend", "whisper"}, config.FinalHybrid},
		{[]string{"--backend", "qwen"}, config.FinalHybrid},
		{[]string{"--backend", "cohere", "--final-strategy", "hybrid"}, config.FinalHybrid},
		{[]string{"--backend", "whisper", "--final-strategy", "whole"}, config.FinalWhole},
	}
	for _, c := range cases {
		cfg := config.Default()
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&cfg.Backend, "backend", cfg.Backend, "")
		fs.StringVar(&cfg.FinalStrategy, "final-strategy", cfg.FinalStrategy, "")
		if err := fs.Parse(c.args); err != nil {
			t.Fatal(err)
		}
		applyEvalDefaults(fs, &cfg)
		if cfg.FinalStrategy != c.want {
			t.Errorf("%v: FinalStrategy = %q, want %q", c.args, cfg.FinalStrategy, c.want)
		}
	}
}

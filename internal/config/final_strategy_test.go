package config

import (
	"flag"
	"testing"
)

func resolveStrategy(t *testing.T, args []string, yaml, profile string) Config {
	t.Helper()
	defaults := Default()
	cfg := defaults
	fs := flag.NewFlagSet("sokki", flag.ContinueOnError)
	fs.StringVar(&cfg.Backend, "backend", cfg.Backend, "")
	fs.StringVar(&cfg.FinalStrategy, "final-strategy", cfg.FinalStrategy, "")
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	var file, selected *File
	if yaml != "" {
		file = mustLoad(t, yaml)
		if profile != "" {
			selected = file.Profile[profile]
		}
	}
	return ResolveSelected(defaults, cfg, fs, file, selected)
}

func TestFinalStrategyDefaultsByBackend(t *testing.T) {
	cases := []struct {
		name, yaml, profile, want string
		args                      []string
	}{
		{name: "default is cohere", want: FinalWhole},
		{name: "whisper flag", args: []string{"--backend", "whisper"}, want: FinalHybrid},
		{name: "whisper yaml", yaml: "transcription:\n  backend: whisper\n", want: FinalHybrid},
		{name: "cohere flag", args: []string{"--backend", "cohere"}, want: FinalWhole},
		{name: "cohere yaml", yaml: "transcription:\n  backend: cohere\n", want: FinalWhole},
		{name: "cohere profile", yaml: "profile:\n  c:\n    transcription:\n      backend: cohere\n", profile: "c", want: FinalWhole},
		{name: "cohere explicit hybrid flag", args: []string{"--backend", "cohere", "--final-strategy", "hybrid"}, want: FinalHybrid},
		{name: "cohere explicit hybrid yaml", yaml: "transcription:\n  backend: cohere\n  final_strategy: hybrid\n", want: FinalHybrid},
		{name: "root strategy kept for cohere profile", yaml: "transcription:\n  final_strategy: hybrid\nprofile:\n  c:\n    transcription:\n      backend: cohere\n", profile: "c", want: FinalHybrid},
		{name: "whisper explicit whole", args: []string{"--final-strategy", "whole"}, want: FinalWhole},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveStrategy(t, tc.args, tc.yaml, tc.profile).FinalStrategy; got != tc.want {
				t.Fatalf("final strategy = %q, want %q", got, tc.want)
			}
		})
	}
}

package config

import (
	"flag"
	"fmt"
	"strings"
)

// yamlBackedFlags は YAML でも指定できるフラグ名。
// ここに挙げたフラグは「明示指定されたときだけ」 YAML より優先する。
var yamlBackedFlags = map[string]func(dst, src *Config){
	"device":         func(dst, src *Config) { dst.Device = src.Device },
	"model":          func(dst, src *Config) { dst.Model = src.Model },
	"backend":        func(dst, src *Config) { dst.Backend = src.Backend },
	"final-strategy": func(dst, src *Config) { dst.FinalStrategy = src.FinalStrategy },
	"qwen-python":    func(dst, src *Config) { dst.QwenPython = src.QwenPython },
	"qwen-model":     func(dst, src *Config) { dst.QwenModel = src.QwenModel },
	"cohere-python":  func(dst, src *Config) { dst.CoherePython = src.CoherePython },
	"cohere-model":   func(dst, src *Config) { dst.CohereModel = src.CohereModel },
	"lang":           func(dst, src *Config) { dst.Language = src.Language },
	"l":              func(dst, src *Config) { dst.Language = src.Language },
	"out":            func(dst, src *Config) { dst.OutputDir = src.OutputDir },

	// 自動要約も設定ファイルで指定できるので、
	// 明示したフラグのときだけ上書きする。
	// 無条件に写すと YAML の値が既定値で潰れる。
	"auto-summary":         func(dst, src *Config) { dst.AutoSummary = src.AutoSummary },
	"summary-provider":     func(dst, src *Config) { dst.SummaryProvider = src.SummaryProvider },
	"summary-model":        func(dst, src *Config) { dst.SummaryModel = src.SummaryModel },
	"summary-ollama-url":   func(dst, src *Config) { dst.OllamaURL = src.OllamaURL },
	"summary-update":       func(dst, src *Config) { dst.SummaryUpdate = src.SummaryUpdate },
	"translate":            func(dst, src *Config) { dst.TranslateMode = src.TranslateMode },
	"llm-provider":         func(dst, src *Config) { dst.SummaryProvider = src.SummaryProvider },
	"llm-model":            func(dst, src *Config) { dst.SummaryModel = src.SummaryModel },
	"llm-ollama-url":       func(dst, src *Config) { dst.OllamaURL = src.OllamaURL },
	"llm-base-url":         func(dst, src *Config) { dst.SummaryBaseURL = src.SummaryBaseURL },
	"translation-provider": func(dst, src *Config) { dst.TranslateProvider = src.TranslateProvider },
	"translation-model": func(dst, src *Config) {
		dst.TranslateModel, dst.TranslateModelSet = src.TranslateModel, true
	},
	"translation-base-url":      func(dst, src *Config) { dst.TranslateBaseURL = src.TranslateBaseURL },
	"translation-strategy":      func(dst, src *Config) { dst.TranslateStrategy = src.TranslateStrategy },
	"translation-prompt-format": func(dst, src *Config) { dst.TranslatePromptFormat = src.TranslatePromptFormat },
	"translation-interim":       func(dst, src *Config) { dst.TranslateInterim = src.TranslateInterim },
	"translation-model-dir": func(dst, src *Config) {
		raw := strings.TrimSpace(src.TranslateModelDir)
		dst.TranslateModelDir = raw // 相対パスなどは検証 (ValidateTranslation) で知らせる
		if p, err := ExpandModelDir(raw); err == nil {
			dst.TranslateModelDir = p
		}
	},
	"translation-trust-remote-code": func(dst, src *Config) { dst.TranslateTrustRemoteCode = src.TranslateTrustRemoteCode },
}

// Resolve は「明示した CLI フラグ > YAML > 既定値」の優先順位で設定を決める。
//
// base   : 既定値 (Default())
// parsed : フラグ解析後の値 (未指定のフラグには既定値が入っている)
// fs     : 解析済みの FlagSet (どのフラグが明示されたかの判定に使う)
// file   : 読み込んだ設定ファイル (nil 可)
func Resolve(base, parsed Config, fs *flag.FlagSet, file *File) Config {
	return resolve(base, parsed, fs, file, nil)
}

// ResolveSelected applies the common root, one named profile, then explicit CLI.
// Selection must be validated with SelectProfile before calling this function.
func ResolveSelected(base, parsed Config, fs *flag.FlagSet, file, selected *File) Config {
	return resolve(base, parsed, fs, file, selected)
}

func resolve(base, parsed Config, fs *flag.FlagSet, file, selected *File) Config {
	// 1. 既定値から始める。
	out := base

	// 2. YAML を重ねる。
	file.Apply(&out)
	selected.Apply(&out)

	// 3. 明示された CLI フラグで上書きする。
	explicit := explicitFlags(fs)
	translateBefore := out.effectiveTranslateProvider()
	summaryBefore := out.SummaryProvider
	dirBefore := out.TranslateModelDir
	for name, apply := range yamlBackedFlags {
		if explicit[name] {
			apply(&out, &parsed)
		}
	}
	// CLI も 1 つの層として扱う: 翻訳の provider が変わったのに --translation-model /
	// --translation-base-url が無ければ、設定ファイルのモデル・URL は引き継がない。
	out.resetTrustOnModelDirChange(dirBefore, explicit["translation-trust-remote-code"])
	out.dropInheritedLLMBaseURL(summaryBefore, explicit["llm-base-url"])
	out.dropInheritedTranslationLLM(translateBefore, explicit["translation-model"], explicit["translation-base-url"], explicit["translation-prompt-format"], explicit["translation-model-dir"])

	// 内蔵辞書を加える (設定ファイルに書いた置換が優先)。
	addBuiltinDictionary(&out)

	// final_strategy をどこでも指定していなければ、backend に合った既定を使う。
	if !explicit["final-strategy"] && !file.setsFinalStrategy() && !selected.setsFinalStrategy() {
		out.FinalStrategy = DefaultFinalStrategy(out.Backend)
	}

	out.AutoSummarySet = explicit["auto-summary"] || file.setsAutoSummary() || selected.setsAutoSummary()

	// YAML に無い (CLI 専用の) 設定は、解析後の値をそのまま使う。
	out.ShowInterim = parsed.ShowInterim
	out.Threads = parsed.Threads
	out.ServerURL = parsed.ServerURL
	out.ServerBin = parsed.ServerBin
	out.FFmpegBin = parsed.FFmpegBin
	out.InitialPrompt = parsed.InitialPrompt
	out.PaneRole = parsed.PaneRole
	out.SessionID = parsed.SessionID
	out.MuxSession = parsed.MuxSession
	out.ShowBoard = parsed.ShowBoard
	out.EnableAI = parsed.EnableAI
	out.SilenceHangover = parsed.SilenceHangover
	out.InterimAfter = parsed.InterimAfter
	out.InterimInterval = parsed.InterimInterval
	out.MaxSegment = parsed.MaxSegment
	out.SplitSearch = parsed.SplitSearch
	out.VADAbsThreshold = parsed.VADAbsThreshold
	out.VADReleaseRatio = parsed.VADReleaseRatio
	out.VADMinVoiced = parsed.VADMinVoiced
	out.VADInitialFloor = parsed.VADInitialFloor
	out.VADVoicedOnset = parsed.VADVoicedOnset

	return out
}

// explicitFlags はコマンドラインで実際に指定されたフラグ名を返す。
func explicitFlags(fs *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	if fs == nil {
		return set
	}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// ValidateLLMFlags rejects ambiguous old/new CLI spellings before capture.
func ValidateLLMFlags(fs *flag.FlagSet) error {
	explicit := explicitFlags(fs)
	for _, pair := range [][2]string{{"llm-provider", "summary-provider"}, {"llm-model", "summary-model"}, {"llm-ollama-url", "summary-ollama-url"}} {
		if explicit[pair[0]] && explicit[pair[1]] {
			return fmt.Errorf("--%s と --%s は同時指定できません", pair[0], pair[1])
		}
	}
	return nil
}

// setsAutoSummary は設定ファイル (またはその profile) が summary.enabled を指定したか。
func (f *File) setsAutoSummary() bool {
	if f == nil || f.Summary == nil {
		return false
	}
	_, ok := f.Summary.Enabled.get()
	return ok
}

// setsFinalStrategy は設定ファイル (またはその profile) が final_strategy を指定したか。
func (f *File) setsFinalStrategy() bool {
	return f != nil && f.Transcription != nil && f.Transcription.FinalStrategy != nil
}

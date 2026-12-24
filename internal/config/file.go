package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultConfigRelPath は自動読込する設定ファイルの位置 (設定ディレクトリ基準)。
const DefaultConfigRelPath = "sokki/config.yaml"

// CaptureTypeDevice は macOS の音声入力デバイスから取り込む方式。
// 将来 Core Audio tap (`app`) を追加する拡張点として type を持たせている。
const CaptureTypeDevice = "device"

// supportedCaptureTypes は現在受け付ける capture.type。
var supportedCaptureTypes = []string{CaptureTypeDevice}

// File は設定ファイルの構造。
//
// 「指定されたか」と「空文字を指定したか」を区別するため、
// 各フィールドはポインタにしている。
type File struct {
	// warnings は読み込みで見つかった、止めるほどではない問題 (辞書ファイルの知らないキーなど)。
	warnings []string

	Profile       map[string]*File      `yaml:"profile"`
	Capture       *CaptureSection       `yaml:"capture"`
	Transcription *TranscriptionSection `yaml:"transcription"`
	Output        *OutputSection        `yaml:"output"`
	Summary       *SummarySection       `yaml:"summary"`
	LLM           *LLMSection           `yaml:"llm"`
	Translation   *TranslationSection   `yaml:"translation"`
}

// CaptureSection は入力の設定。
type CaptureSection struct {
	Type   *strValue `yaml:"type"`
	Device *strValue `yaml:"device"`
}

// TranscriptionSection は認識の設定。
type TranscriptionSection struct {
	Language      *strValue `yaml:"language"`
	Model         *strValue `yaml:"model"`
	Backend       *strValue `yaml:"backend"`
	FinalStrategy *strValue `yaml:"final_strategy"`
	QwenPython    *strValue `yaml:"qwen_python"`
	QwenModel     *strValue `yaml:"qwen_model"`
	CoherePython  *strValue `yaml:"cohere_python"`
	CohereModel   *strValue `yaml:"cohere_model"`
	// Replacements は置換辞書。profile で指定すると継承した辞書を丸ごと置き換え、
	// `replacements: []` で無効にできる。
	Replacements []replacementEntry `yaml:"replacements"`
	// Dictionaries は辞書ファイルのパス (書いた順に読む。dictionary.go 参照)。
	// profile で指定すると継承した一覧を丸ごと置き換え、`dictionaries: []` で無効にできる。
	Dictionaries []strValue `yaml:"dictionaries"`
	// BuiltinDictionary は内蔵辞書 (dictionaries/tech-ja.yaml と terms-ja.yaml) を使うか (既定: true)。
	BuiltinDictionary *boolValue `yaml:"builtin_dictionary"`

	// 読み込み・検証済みの置換 (parse で設定する)。
	inlineEntries []sourcedReplacement
	dictEntries   []sourcedReplacement
	dictTerms     []sourcedTerm
	dictKeep      []string
	dictWarnings  []string
}

// replacementEntry は置換辞書の 1 件。to は空文字 (= 削除) を許す。
type replacementEntry struct {
	From *strValue `yaml:"from"`
	To   *strValue `yaml:"to"`
}

// SummarySection は自動要約の設定。
type SummarySection struct {
	Enabled     *boolValue `yaml:"enabled"`
	Provider    *strValue  `yaml:"provider"`
	Model       *strValue  `yaml:"model"`
	OllamaURL   *strValue  `yaml:"ollama_url"`
	Command     []strValue `yaml:"command"`
	MinNewLines *intValue  `yaml:"min_new_lines"`
	MinInterval *strValue  `yaml:"min_interval"`
	MaxInterval *strValue  `yaml:"max_interval"`
	MaxChars    *intValue  `yaml:"max_chars"`
	// Update は会議中の更新のしかた: whole (毎回全体を書き直す) / topic (今の話題だけ)。
	Update *strValue `yaml:"update"`
	// Final は会議終了時だけに使う要約 (速報版と完成版を分けるとき)。
	Final *SummaryFinalSection `yaml:"final"`
}

// TranslationSection configures optional live English-to-Japanese translation.
type TranslationSection struct {
	Mode *strValue `yaml:"mode"`
	// 翻訳だけに使う AI。省略時は llm の共通設定を使う。
	Provider *strValue `yaml:"provider"`
	// 翻訳だけに使うモデル。provider を変えた層で省略すると、下の層のモデルは引き継がない。
	Model *strValue `yaml:"model"`
	// 翻訳 API の URL (ollama: http://127.0.0.1:11434、omlx: http://127.0.0.1:8000/v1)。
	BaseURL *strValue `yaml:"base_url"`
	// 確定原文のまとめ方: pair / line。
	Strategy *strValue `yaml:"strategy"`
	// プロンプト形式: chat (既定) / plamo (oMLX で PLaMo Translate を使うとき)。
	PromptFormat *strValue `yaml:"prompt_format"`
	// sokki が起動する oMLX に載せる、自分で取得したモデルのディレクトリ (絶対パスか ~/)。
	ModelDir *strValue `yaml:"model_dir"`
	// model_dir のモデルに同梱された Python コードの実行を許すか (PLaMo に必要。既定: false)。
	TrustRemoteCode *boolValue `yaml:"trust_remote_code"`
	// 確定前の暫定行も仮に訳して表示するか (実験的機能。既定: false)。
	Interim *boolValue `yaml:"interim"`
}

// LLMSection selects a single provider and model for enabled AI features.
type LLMSection struct {
	Provider  *strValue `yaml:"provider"`
	Model     *strValue `yaml:"model"`
	OllamaURL *strValue `yaml:"ollama_url"`
	// 起動済みの oMLX (OpenAI 互換) の URL。provider: omlx のときだけ使う。
	BaseURL *strValue `yaml:"base_url"`
}

// OutputSection は保存の設定。
type OutputSection struct {
	Directory *strValue `yaml:"directory"`
}

// DefaultConfigPath は自動読込する設定ファイルのパスを返す。
//
// 自動読込の標準パスは ~/.config/sokki/config.yaml の 1 つだけ。
// 暗黙の探索先は増やさない (他の場所の設定は --config で明示する)。
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", DefaultConfigRelPath), nil
}

// Load は設定ファイルを厳格に読み込む。
//
// explicit が true (--config で明示指定) の場合、ファイルが無ければエラー。
// false (自動読込) の場合、ファイルが無ければ nil, nil を返す。
func Load(path string, explicit bool) (*File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && !explicit {
			return nil, nil // 設定ファイル無し = 既定値で動く
		}
		if os.IsNotExist(err) {
			return nil, fmt.Errorf(
				"設定ファイルが見つかりません: %s\n対処: パスを確認するか、--config を外して既定値で実行してください",
				path)
		}
		return nil, fmt.Errorf("設定ファイルを開けません (%s): %w", path, err)
	}
	return parse(path, raw)
}

// parse は設定 (YAML 1 文書) を厳格に解釈して検証する。path はエラー表示用。
func parse(path string, raw []byte) (*File, error) {
	// 値なし (例: `device:`) は UnmarshalYAML が呼ばれず「未指定」と
	// 区別できないため、生のノードを見て先に弾く。
	if err := rejectExplicitNulls(path, raw); err != nil {
		return nil, err
	}

	var file File
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // 未知のキーをエラーにする
	if err := dec.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return &File{}, nil // 空ファイルは「指定なし」として扱う
		}
		return nil, fmt.Errorf("設定ファイルの内容が不正です (%s):\n%s\n%s",
			path, indentLines(err.Error()), configHint())
	}

	// 設定は単一の YAML 文書とする。
	// 2 文書目以降を黙って無視すると、利用者が書いた設定が効かない。
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case errors.Is(err, io.EOF):
		// 文書は 1 つだけ。正常。
	case err == nil:
		return nil, fmt.Errorf(
			"設定ファイルに複数の YAML 文書があります (%s, line %d)\n"+
				"対処: 文書の区切り (---) を削除し、設定を 1 つの文書にまとめてください\n"+
				"      (2 文書目以降は読み込まれないため、エラーとして止めています)",
			path, extra.Line)
	default:
		return nil, fmt.Errorf("設定ファイルの内容が不正です (%s):\n%s\n%s",
			path, indentLines(err.Error()), configHint())
	}

	if err := file.validate(path); err != nil {
		return nil, err
	}
	if err := file.loadReplacements(path, path); err != nil {
		return nil, err
	}
	if file.Transcription != nil {
		file.addWarnings(file.Transcription.dictWarnings)
	}
	for name, selected := range file.Profile {
		if !validProfileName(name) {
			return nil, invalidProfileName(name)
		}
		if selected == nil {
			return nil, fmt.Errorf("profile.%s が空です (%s): 値を指定してください", name, path)
		}
		if selected.Profile != nil {
			return nil, fmt.Errorf("profile.%s.profile は指定できません (%s): profile の入れ子は不可です", name, path)
		}
		where := path + " [profile." + name + "]"
		if err := selected.validate(where); err != nil {
			return nil, err
		}
		if err := selected.loadReplacements(where, path); err != nil {
			return nil, err
		}
		if err := checkEffective(file.Transcription, selected.Transcription); err != nil {
			return nil, err
		}
		if selected.Transcription != nil {
			file.addWarnings(selected.Transcription.dictWarnings)
		}
	}
	return &file, nil
}

// validate は値レベルの検証を行う。
func (f *File) validate(path string) error {
	// 指定された以上、空欄は設定誤り。黙って既定値へ戻さず停止する。
	// (model だけは空文字を「既定の探索順を使う」意味として許可する)
	if c := f.Capture; c != nil {
		if err := requireNonBlank(path, "capture.device", c.Device); err != nil {
			return err
		}
		if err := requireNonBlank(path, "capture.type", c.Type); err != nil {
			return err
		}
	}
	if tr := f.Transcription; tr != nil {
		if err := requireNonBlank(path, "transcription.language", tr.Language); err != nil {
			return err
		}
		for _, entry := range []struct {
			key   string
			value *strValue
		}{
			{"backend", tr.Backend}, {"final_strategy", tr.FinalStrategy},
			{"qwen_python", tr.QwenPython}, {"qwen_model", tr.QwenModel},
			{"cohere_python", tr.CoherePython}, {"cohere_model", tr.CohereModel},
		} {
			if err := requireNonBlank(path, "transcription."+entry.key, entry.value); err != nil {
				return err
			}
		}
	}
	if o := f.Output; o != nil {
		if err := requireNonBlank(path, "output.directory", o.Directory); err != nil {
			return err
		}
	}
	if sm := f.Summary; sm != nil {
		if err := requireNonBlank(path, "summary.provider", sm.Provider); err != nil {
			return err
		}
		if err := requireNonBlank(path, "summary.update", sm.Update); err != nil {
			return err
		}
		if raw, ok := sm.Update.get(); ok && !validSummaryUpdate(strings.TrimSpace(raw)) {
			return fmt.Errorf("summary.update の値が不正です: %q (%s)\n対処: whole / topic のいずれかを指定してください", raw, path)
		}
		for i := range sm.Command {
			if strings.TrimSpace(sm.Command[i].Value) == "" {
				return blankValueError(path, fmt.Sprintf("summary.command[%d]", i))
			}
		}
		for _, d := range []struct {
			key string
			v   *strValue
		}{
			{"summary.min_interval", sm.MinInterval},
			{"summary.max_interval", sm.MaxInterval},
		} {
			if err := requireNonBlank(path, d.key, d.v); err != nil {
				return err
			}
			if raw, ok := d.v.get(); ok {
				if _, err := time.ParseDuration(strings.TrimSpace(raw)); err != nil {
					return fmt.Errorf(
						"%s を時間として読めません: %q (%s)\n対処: 30s や 2m のように指定してください",
						d.key, raw, path)
				}
			}
		}
		if err := sm.Final.validate(path); err != nil {
			return err
		}
	}
	// translation.mode: "" explicitly disables an inherited translation.
	if tr := f.Translation; tr != nil {
		for _, entry := range []struct {
			key string
			v   *strValue
		}{{"translation.provider", tr.Provider}, {"translation.base_url", tr.BaseURL}, {"translation.strategy", tr.Strategy}, {"translation.prompt_format", tr.PromptFormat}, {"translation.model_dir", tr.ModelDir}} {
			if err := requireNonBlank(path, entry.key, entry.v); err != nil {
				return err
			}
		}
		if raw, ok := tr.Provider.get(); ok && !validTranslateProvider(strings.TrimSpace(raw)) {
			return fmt.Errorf("translation.provider の値が不正です: %q (%s)\n対処: claude / ollama / omlx のいずれかを指定してください", raw, path)
		}
		if raw, ok := tr.Strategy.get(); ok && !validTranslateStrategy(strings.TrimSpace(raw)) {
			return fmt.Errorf("translation.strategy の値が不正です: %q (%s)\n対処: pair / line のいずれかを指定してください", raw, path)
		}
		if raw, ok := tr.PromptFormat.get(); ok && !validTranslatePromptFormat(strings.TrimSpace(raw)) {
			return fmt.Errorf("translation.prompt_format の値が不正です: %q (%s)\n対処: chat / plamo のいずれかを指定してください", raw, path)
		}
		if raw, ok := tr.ModelDir.get(); ok {
			if _, err := ExpandModelDir(strings.TrimSpace(raw)); err != nil {
				return fmt.Errorf("translation.model_dir: %v (%s)", err, path)
			}
		}
	}
	if llm := f.LLM; llm != nil {
		if err := requireNonBlank(path, "llm.provider", llm.Provider); err != nil {
			return err
		}
		if err := requireNonBlank(path, "llm.ollama_url", llm.OllamaURL); err != nil {
			return err
		}
		if err := requireNonBlank(path, "llm.base_url", llm.BaseURL); err != nil {
			return err
		}
	}
	return f.validateCaptureType(path)
}

// requireNonBlank は「指定されたのに空」をエラーにする。
func requireNonBlank(path, key string, v *strValue) error {
	raw, ok := v.get()
	if !ok {
		return nil // 未指定は既定値でよい
	}
	if strings.TrimSpace(raw) != "" {
		return nil
	}
	return blankValueError(path, key)
}

// blankValueError は「指定されたのに空」の共通エラー。
func blankValueError(path, key string) error {
	return fmt.Errorf(
		"%s が空です (%s)\n"+
			"対処: 値を指定するか、この行ごと削除して既定値を使ってください\n"+
			"      (空欄のまま既定値へ戻すと、意図しないデバイスで録音する恐れがあるため停止しています)",
		key, path)
}

// validateCaptureType は capture.type の値を検証する。
func (f *File) validateCaptureType(path string) error {
	if f.Capture == nil || f.Capture.Type == nil {
		return nil
	}
	t := strings.TrimSpace(f.Capture.Type.Value)
	for _, ok := range supportedCaptureTypes {
		if t == ok {
			return nil
		}
	}
	if t == "app" {
		return fmt.Errorf(
			"capture.type: \"app\" は未対応です (%s)\n"+
				"対処: 現在は %q のみ対応しています。会議アプリの音声は Loopback または\n"+
				"      BlackHole 2ch の仮想デバイスを経由させ、その名前を capture.device に指定してください",
			path, CaptureTypeDevice)
	}
	return fmt.Errorf(
		"capture.type の値が不正です: %q (%s)\n対処: 対応している値は %s です",
		t, path, strings.Join(quoteAll(supportedCaptureTypes), " / "))
}

// Apply は設定ファイルの値を cfg に反映する (既定値の上書き)。
func (f *File) Apply(cfg *Config) {
	if f == nil {
		return
	}
	// この層を重ねる前に翻訳が使っていた provider (層の最後に変化を判定する)。
	translateBefore := cfg.effectiveTranslateProvider()
	summaryBefore := cfg.SummaryProvider
	if c := f.Capture; c != nil {
		setString(c.Device, &cfg.Device)
	}
	if t := f.Transcription; t != nil {
		setString(t.Language, &cfg.Language)
		setString(t.Backend, &cfg.Backend)
		setString(t.FinalStrategy, &cfg.FinalStrategy)
		setString(t.QwenPython, &cfg.QwenPython)
		setString(t.QwenModel, &cfg.QwenModel)
		setString(t.CoherePython, &cfg.CoherePython)
		setString(t.CohereModel, &cfg.CohereModel)
		// 置換辞書はキーごとに上書きし、「辞書ファイル + 直接書いた置換」を使う (parse で検証済み)。
		if t.Dictionaries != nil {
			cfg.dictReplacements = t.dictEntries
			cfg.Terms = plainTerms(t.dictTerms)
			cfg.Keep = t.dictKeep
		}
		if t.Replacements != nil {
			cfg.inlineReplacements = t.inlineEntries
		}
		if v, ok := t.BuiltinDictionary.get(); ok {
			cfg.BuiltinDictionary = v
		}
		if t.Dictionaries != nil || t.Replacements != nil {
			merged := append(append([]sourcedReplacement{}, cfg.dictReplacements...), cfg.inlineReplacements...)
			cfg.Replacements = plainReplacements(merged)
		}
		// model: "" は継承した値を消し、既定の探索順を使う。
		setString(t.Model, &cfg.Model)
	}
	if o := f.Output; o != nil {
		setString(o.Directory, &cfg.OutputDir)
	}
	if sm := f.Summary; sm != nil {
		if v, ok := sm.Enabled.get(); ok {
			cfg.AutoSummary = v
		}
		setString(sm.Provider, &cfg.SummaryProvider)
		setString(sm.Model, &cfg.SummaryModel)
		setString(sm.OllamaURL, &cfg.OllamaURL)
		if sm.Command != nil {
			cmd := make([]string, 0, len(sm.Command))
			for i := range sm.Command {
				cmd = append(cmd, strings.TrimSpace(sm.Command[i].Value))
			}
			cfg.SummaryCommand = cmd
		}
		if v, ok := sm.MinNewLines.get(); ok {
			cfg.SummaryMinLines = v
		}
		if v, ok := sm.MaxChars.get(); ok {
			cfg.SummaryMaxChars = v
		}
		if v, ok := sm.Update.get(); ok {
			cfg.SummaryUpdate = strings.TrimSpace(v)
		}
		setDuration(sm.MinInterval, &cfg.SummaryMinWait)
		setDuration(sm.MaxInterval, &cfg.SummaryMaxWait)
		sm.Final.apply(cfg)
	}
	if tr := f.Translation; tr != nil {
		dirBefore := cfg.TranslateModelDir
		setString(tr.Mode, &cfg.TranslateMode)
		setString(tr.Provider, &cfg.TranslateProvider)
		if v, ok := tr.Model.get(); ok {
			cfg.TranslateModel, cfg.TranslateModelSet = strings.TrimSpace(v), true
		}
		setString(tr.BaseURL, &cfg.TranslateBaseURL)
		setString(tr.Strategy, &cfg.TranslateStrategy)
		setString(tr.PromptFormat, &cfg.TranslatePromptFormat)
		if v, ok := tr.ModelDir.get(); ok {
			cfg.TranslateModelDir, _ = ExpandModelDir(strings.TrimSpace(v))
		}
		if v, ok := tr.TrustRemoteCode.get(); ok {
			cfg.TranslateTrustRemoteCode = v
		}
		cfg.resetTrustOnModelDirChange(dirBefore, tr.TrustRemoteCode != nil)
		if v, ok := tr.Interim.get(); ok {
			cfg.TranslateInterim = v
		}
	}
	// Canonical llm fields override only their corresponding legacy aliases.
	// An explicit empty model resets summary.model for Claude.
	if llm := f.LLM; llm != nil {
		setString(llm.Provider, &cfg.SummaryProvider)
		setString(llm.Model, &cfg.SummaryModel)
		setString(llm.OllamaURL, &cfg.OllamaURL)
		setString(llm.BaseURL, &cfg.SummaryBaseURL)
	}
	cfg.dropInheritedLLMBaseURL(summaryBefore, f.LLM != nil && f.LLM.BaseURL != nil)
	tr := f.Translation
	cfg.dropInheritedTranslationLLM(translateBefore, tr != nil && tr.Model != nil, tr != nil && tr.BaseURL != nil, tr != nil && tr.PromptFormat != nil, tr != nil && tr.ModelDir != nil)
}

// setDuration は時間の文字列を反映する (検証は validate 済み)。
func setDuration(src *strValue, dst *time.Duration) {
	raw, ok := src.get()
	if !ok {
		return
	}
	if d, err := time.ParseDuration(strings.TrimSpace(raw)); err == nil {
		*dst = d
	}
}

// setString は指定された値を反映する。
// 通常の空欄は validate で弾く。model/translation.mode の ""
// は明示的なresetとしてそのまま反映する。
func setString(src *strValue, dst *string) {
	if v, ok := src.get(); ok {
		*dst = strings.TrimSpace(v)
	}
}

func quoteAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

func indentLines(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}

func configHint() string {
	return "対処: sokki.example.yaml を参考に、キー名・字下げ・値の型を確認してください\n" +
		"      (未知のキー・重複キー・型の誤りはすべてエラーになります)"
}

// nonNullKeys は「書いた以上、値が必要」なキー。
// transcription.model だけは空 (既定の探索順) を許可するため含めない。
var nonNullKeys = map[string][]string{
	"capture": {"device", "type"},
	"transcription": {"language", "backend", "final_strategy", "qwen_python", "qwen_model", "replacements", "dictionaries", "builtin_dictionary",
		"cohere_python", "cohere_model"},
	"translation": {"mode", "provider", "model", "base_url", "strategy", "prompt_format", "interim"},
	"output":      {"directory"},
	"summary": {"enabled", "provider", "ollama_url", "min_new_lines",
		"min_interval", "max_interval", "max_chars", "update"},
}

// rejectExplicitNulls は `device:` のように値を書かなかったキーを弾く。
//
// yaml.v3 は null 値のとき UnmarshalYAML を呼ばないため、
// 型側では「未指定」と区別できない。生のノードで判定する。
func rejectExplicitNulls(path string, raw []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil // 構文エラーは後段の厳格デコードで報告する
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	if err := rejectSectionNulls(path, root, ""); err != nil {
		return err
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "profile" {
			continue
		}
		profiles := resolveAlias(root.Content[i+1])
		if profiles == nil || profiles.Tag == "!!null" {
			return blankValueError(path, "profile")
		}
		if profiles.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(profiles.Content); j += 2 {
			nameNode := profiles.Content[j]
			if nameNode.Kind != yaml.ScalarNode || nameNode.Tag != "!!str" {
				return fmt.Errorf("profile名は文字列で指定してください (%s, line %d)", path, nameNode.Line)
			}
			name := nameNode.Value
			body := resolveAlias(profiles.Content[j+1])
			if body == nil || body.Tag == "!!null" {
				return blankValueError(path, "profile."+name)
			}
			if body.Kind != yaml.MappingNode {
				continue
			}
			for k := 0; k+1 < len(body.Content); k += 2 {
				if body.Content[k].Value == "profile" {
					return fmt.Errorf("profile.%s.profile は指定できません (%s): profile の入れ子は不可です", name, path)
				}
			}
			if err := rejectSectionNulls(path, body, "profile."+name+"."); err != nil {
				return err
			}
			if err := rejectNestedNulls(path, body, "profile."+name, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectNestedNulls(path string, n *yaml.Node, key string, depth int) error {
	if depth > 100 {
		return fmt.Errorf("YAML alias が深すぎます (%s)", path)
	}
	n = resolveAlias(n)
	if n == nil || n.Tag == "!!null" {
		return fmt.Errorf("%s に null は指定できません (%s): 空文字によるreset以外はキーを削除してください", key, path)
	}
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := rejectNestedNulls(path, n.Content[i+1], key+"."+n.Content[i].Value, depth+1); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, child := range n.Content {
			if err := rejectNestedNulls(path, child, fmt.Sprintf("%s[%d]", key, i), depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectSectionNulls(path string, root *yaml.Node, prefix string) error {
	for i := 0; i+1 < len(root.Content); i += 2 {
		section := root.Content[i].Value
		keys, ok := nonNullKeys[section]
		if !ok {
			continue
		}
		body := resolveAlias(root.Content[i+1])
		if body == nil || body.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(body.Content); j += 2 {
			key, value := body.Content[j].Value, resolveAlias(body.Content[j+1])
			if (value == nil || value.Tag == "!!null") && contains(keys, key) {
				return blankValueError(path, prefix+section+"."+key)
			}
		}
	}
	return nil
}

// resolveAlias は YAML の別名 (*anchor) を参照先まで辿る。
//
// 別名を辿らないと `model: &empty null` + `device: *empty` のような
// 書き方で null チェックをすり抜ける。
func resolveAlias(n *yaml.Node) *yaml.Node {
	for i := 0; n != nil && n.Kind == yaml.AliasNode; i++ {
		if n.Alias == nil || i > 100 { // 循環参照の保険
			return nil
		}
		n = n.Alias
	}
	return n
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

// Warnings は読み込みで見つかった、止めるほどではない問題を返す (表示用)。nil でもよい。
func (f *File) Warnings() []string {
	if f == nil {
		return nil
	}
	return f.warnings
}

// addWarnings は同じ文を重ねずに警告を加える (同じ辞書ファイルを root と profile で読む場合など)。
func (f *File) addWarnings(ws []string) {
	for _, w := range ws {
		if !contains(f.warnings, w) {
			f.warnings = append(f.warnings, w)
		}
	}
}

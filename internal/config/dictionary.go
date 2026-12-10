package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/konono/sokki/dictionaries"
	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/transcript"
	"gopkg.in/yaml.v3"
)

// 置換辞書は 2 か所から集める。
//
//   - transcription.dictionaries: 辞書ファイル (replacements: の一覧だけを書いた YAML) のパス。
//     複数書け、書いた順に読む。一般的な語の辞書は共有し、顧客名などは手元の別ファイルに
//     分ける、といった使い方を想定している。
//   - transcription.replacements: 設定ファイルに直接書いた置換。
//
// 実際に使う辞書は「辞書ファイル (書いた順) + 直接書いた置換」。from が重複していれば、
// どちらを使うか分からないのでエラーにする (両方の出どころを示す)。
//
// 辞書ファイルには terms: (用語集: 正しい表記と読みの一覧) も書ける。用語集は置換のあとに当て、
// 読みが近い認識結果も直す (internal/glossary)。term の重複もエラーにする。
//
// これとは別に、内蔵辞書 (dictionaries.TechJA と、用語集 dictionaries.TermsJA) を既定で使う (transcription.builtin_dictionary:
// false で無効)。内蔵辞書と同じ from を辞書ファイルや replacements に書いた場合は、
// 書いた方を使う (内蔵辞書の語を直す・止める手段。to に from と同じ語を書けば止められる)。
// 用語集も同じで、内蔵の用語集と同じ term を書けば、書いた方の読みを使う。
// profile はキーごとに上書きする (profile の dictionaries は root の dictionaries を、
// profile の replacements は root の replacements を丸ごと置き換える)。

// sourcedReplacement は置換辞書の 1 件と、その出どころ (エラー表示用)。
type sourcedReplacement struct {
	transcript.Replacement
	source string
}

// sourcedTerm は用語集の 1 語と、その出どころ (エラー表示用)。
type sourcedTerm struct {
	glossary.Term
	source string
}

// dictionaryFile は辞書ファイルの構造。
type dictionaryFile struct {
	Replacements []replacementEntry `yaml:"replacements"`
	Terms        []termEntry        `yaml:"terms"`
	Keep         []strValue         `yaml:"keep"`
}

// 辞書ファイルで知っているキー。最上位と terms の各語は、知らないキーを警告して読み飛ばす
// (新しい版の sokki 向けに書いた辞書を古い版でも読めるように)。replacements の各件は厳格。
var (
	dictionaryTopKeys = []string{"replacements", "terms", "keep"}
	termKeys          = []string{"term", "readings"}
	replacementKeys   = []string{"from", "to"}
)

// termEntry は用語集の 1 語。
type termEntry struct {
	Term     *strValue  `yaml:"term"`
	Readings []strValue `yaml:"readings"`
}

// dictionaryContent は辞書ファイル 1 つの中身 (検証済み)。
type dictionaryContent struct {
	replacements []sourcedReplacement
	terms        []sourcedTerm
	keep         []string
	warnings     []string // 読み飛ばした知らないキー
}

// checkDictionaryKeys は知らないキーを調べる。最上位と terms の各語は警告、replacements の各件はエラー。
func checkDictionaryKeys(doc *yaml.Node, path string) ([]string, error) {
	var warnings []string
	unknown := func(m *yaml.Node, known []string, prefix string, fail bool) error {
		m = resolveAlias(m)
		if m == nil || m.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(m.Content); i += 2 {
			k := m.Content[i]
			if contains(known, k.Value) {
				continue
			}
			if fail {
				return fmt.Errorf("辞書ファイルの %s%s は使えないキーです (%s, line %d)\n対処: replacements の各件には from と to だけを書きます",
					prefix, k.Value, path, k.Line)
			}
			warnings = append(warnings, fmt.Sprintf("辞書ファイルの %s%s は知らないキーなので読み飛ばしました (%s, line %d)\n"+
				"      新しい版の sokki 向けの書き方なら sokki update で更新してください。書き間違いなら直してください",
				prefix, k.Value, path, k.Line))
		}
		return nil
	}
	top := resolveAlias(doc)
	if top != nil && top.Kind == yaml.DocumentNode && len(top.Content) > 0 {
		top = resolveAlias(top.Content[0])
	}
	if err := unknown(top, dictionaryTopKeys, "", false); err != nil || top == nil || top.Kind != yaml.MappingNode {
		return warnings, err
	}
	for i := 0; i+1 < len(top.Content); i += 2 {
		list := resolveAlias(top.Content[i+1])
		if list == nil || list.Kind != yaml.SequenceNode {
			continue
		}
		for j, e := range list.Content {
			var err error
			switch top.Content[i].Value {
			case "terms":
				err = unknown(e, termKeys, fmt.Sprintf("terms[%d].", j), false)
			case "replacements":
				err = unknown(e, replacementKeys, fmt.Sprintf("replacements[%d].", j), true)
			}
			if err != nil {
				return warnings, err
			}
		}
	}
	return warnings, nil
}

// parseTerms は terms の一覧を検証して取り出す。
func parseTerms(entries []termEntry, where string) ([]sourcedTerm, error) {
	out := make([]sourcedTerm, 0, len(entries))
	for i, e := range entries {
		k := fmt.Sprintf("terms[%d]", i)
		term, ok := e.Term.get()
		if !ok || strings.TrimSpace(term) == "" {
			return nil, fmt.Errorf("%s.term を指定してください (%s)", k, where)
		}
		if len(e.Readings) == 0 {
			return nil, fmt.Errorf("%s.readings を指定してください (%s): 読みを 1 つ以上書きます (例: readings: [\"クバネティス\"])", k, where)
		}
		readings := make([]string, len(e.Readings))
		for j, r := range e.Readings {
			if strings.TrimSpace(r.Value) == "" {
				return nil, fmt.Errorf("%s.readings[%d] が空です (%s)", k, j, where)
			}
			readings[j] = r.Value
		}
		out = append(out, sourcedTerm{glossary.Term{Term: term, Readings: readings}, fmt.Sprintf("%s の %s", where, k)})
	}
	return out, nil
}

// checkDuplicateTerms は term の重複を、両方の出どころを付けたエラーにする。
func checkDuplicateTerms(entries []sourcedTerm) error {
	seen := make(map[string]string, len(entries))
	for _, e := range entries {
		if prev, ok := seen[e.Term.Term]; ok {
			return fmt.Errorf("用語集の term %q が重複しています: %s と %s\n対処: どちらか一方を削除するか、readings を 1 つにまとめてください",
				e.Term.Term, prev, e.source)
		}
		seen[e.Term.Term] = e.source
	}
	return nil
}

func plainTerms(entries []sourcedTerm) []glossary.Term {
	out := make([]glossary.Term, len(entries))
	for i, e := range entries {
		out[i] = e.Term
	}
	return out
}

// parseEntries は replacements の一覧を検証して取り出す。
// key は "transcription.replacements" などの表示名、where はファイルの表示名。
func parseEntries(entries []replacementEntry, key, where string) ([]sourcedReplacement, error) {
	out := make([]sourcedReplacement, 0, len(entries))
	for i, e := range entries {
		k := fmt.Sprintf("%s[%d]", key, i)
		from, ok := e.From.get()
		if !ok || strings.TrimSpace(from) == "" {
			return nil, fmt.Errorf("%s.from を指定してください (%s)", k, where)
		}
		to, ok := e.To.get()
		if !ok {
			return nil, fmt.Errorf("%s.to を指定してください (%s): 削除したい場合は to: \"\" と書きます", k, where)
		}
		out = append(out, sourcedReplacement{
			Replacement: transcript.Replacement{From: from, To: to},
			source:      fmt.Sprintf("%s の %s", where, k),
		})
	}
	return out, nil
}

// checkDuplicates は from の重複を、両方の出どころを付けたエラーにする。
func checkDuplicates(entries []sourcedReplacement) error {
	seen := make(map[string]string, len(entries))
	for _, e := range entries {
		if prev, ok := seen[e.From]; ok {
			return fmt.Errorf("置換辞書の from %q が重複しています: %s と %s\n対処: どちらか一方を削除してください",
				e.From, prev, e.source)
		}
		seen[e.From] = e.source
	}
	return nil
}

func plainReplacements(entries []sourcedReplacement) []transcript.Replacement {
	out := make([]transcript.Replacement, len(entries))
	for i, e := range entries {
		out[i] = e.Replacement
	}
	return out
}

// resolveDictionaryPath は辞書ファイルのパスを絶対パスにする。
// 「~/」はホームディレクトリ、相対パスは設定ファイルのあるディレクトリが基準。
func resolveDictionaryPath(p, configPath string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~`+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("ホームディレクトリが分かりません: %w", err)
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(configPath), p)
	}
	return filepath.Clean(p), nil
}

// loadDictionaryFile は辞書ファイルを厳格に読み込む。
func loadDictionaryFile(path string) (dictionaryContent, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return dictionaryContent{}, fmt.Errorf("辞書ファイルが見つかりません: %s\n対処: transcription.dictionaries のパスを確認してください (相対パスは設定ファイルのあるディレクトリが基準)", path)
		}
		return dictionaryContent{}, fmt.Errorf("辞書ファイルを開けません (%s): %w", path, err)
	}
	return parseDictionary(raw, path)
}

// parseDictionary は辞書ファイルの内容を解釈する。path はエラー表示用。
// 知らないキー (最上位と terms の各語) は警告として返し、ほかの誤りはエラーにする。
func parseDictionary(raw []byte, path string) (dictionaryContent, error) {
	var none dictionaryContent
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return none, fmt.Errorf("辞書ファイルが空です (%s)\n対処: replacements: か terms: の一覧を書いてください", path)
		}
		return none, invalidDictionary(path, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return none, fmt.Errorf("辞書ファイルに複数の YAML 文書があります (%s)\n対処: 文書の区切り (---) を削除し、1 つの文書にまとめてください", path)
	}
	warnings, err := checkDictionaryKeys(&doc, path)
	if err != nil {
		return none, err
	}
	var file dictionaryFile
	if err := doc.Decode(&file); err != nil {
		return none, invalidDictionary(path, err)
	}
	if file.Replacements == nil && file.Terms == nil && file.Keep == nil {
		return none, fmt.Errorf("辞書ファイルに replacements: も terms: も keep: もありません (%s)", path)
	}
	repl, err := parseEntries(file.Replacements, "replacements", path)
	if err != nil {
		return none, err
	}
	terms, err := parseTerms(file.Terms, path)
	if err != nil {
		return none, err
	}
	if err := checkDuplicateTerms(terms); err != nil {
		return none, err
	}
	keep := make([]string, len(file.Keep))
	for i, k := range file.Keep {
		if strings.TrimSpace(k.Value) == "" {
			return none, fmt.Errorf("keep[%d] が空です (%s)", i, path)
		}
		keep[i] = k.Value
	}
	return dictionaryContent{replacements: repl, terms: terms, keep: keep, warnings: warnings}, nil
}

func invalidDictionary(path string, err error) error {
	return fmt.Errorf("辞書ファイルの内容が不正です (%s):\n%s\n対処: 辞書ファイルには replacements:・terms:・keep: の一覧を書きます", path, indentLines(err.Error()))
}

// loadReplacements は transcription の置換辞書 (辞書ファイルと直接書いた置換) を読み込み、
// 検証済みの値を t に持たせる。where はエラー表示用、configPath は相対パスの基準。
func (t *TranscriptionSection) loadReplacements(where, configPath string) error {
	if t.Replacements != nil {
		entries, err := parseEntries(t.Replacements, "transcription.replacements", where)
		if err != nil {
			return err
		}
		t.inlineEntries = entries
	}
	if t.Dictionaries != nil {
		t.dictEntries = []sourcedReplacement{}
		t.dictTerms = []sourcedTerm{}
		t.dictKeep = []string{}
		t.dictWarnings = nil
		seenPath := map[string]int{}
		for i, d := range t.Dictionaries {
			key := fmt.Sprintf("transcription.dictionaries[%d]", i)
			if strings.TrimSpace(d.Value) == "" {
				return blankValueError(where, key)
			}
			p, err := resolveDictionaryPath(d.Value, configPath)
			if err != nil {
				return fmt.Errorf("%s: %w (%s)", key, err, where)
			}
			if j, ok := seenPath[p]; ok {
				return fmt.Errorf("transcription.dictionaries[%d] と [%d] は同じファイルです: %s (%s)", j, i, p, where)
			}
			seenPath[p] = i
			content, err := loadDictionaryFile(p)
			if err != nil {
				return err
			}
			t.dictEntries = append(t.dictEntries, content.replacements...)
			t.dictTerms = append(t.dictTerms, content.terms...)
			t.dictKeep = append(t.dictKeep, content.keep...)
			t.dictWarnings = append(t.dictWarnings, content.warnings...)
		}
	}
	return nil
}

// loadReplacements は root の置換辞書を読み込み、重複を検証する。
func (f *File) loadReplacements(where, configPath string) error {
	if f.Transcription == nil {
		return nil
	}
	if err := f.Transcription.loadReplacements(where, configPath); err != nil {
		return err
	}
	return checkEffective(f.Transcription, nil)
}

// checkEffective は root と profile (nil 可) を重ねたときの from・term の重複を検証する。
func checkEffective(root, selected *TranscriptionSection) error {
	if err := checkDuplicates(effectiveReplacements(root, selected)); err != nil {
		return err
	}
	return checkDuplicateTerms(effectiveTerms(root, selected))
}

// effectiveTerms は root と profile (nil 可) を重ねたときの用語集 (辞書ファイルの terms) を返す。
func effectiveTerms(root, selected *TranscriptionSection) []sourcedTerm {
	var terms []sourcedTerm
	for _, t := range []*TranscriptionSection{root, selected} {
		if t != nil && t.Dictionaries != nil {
			terms = t.dictTerms
		}
	}
	return terms
}

// effectiveReplacements は root と profile (nil 可) を重ねたときの置換辞書を返す。
func effectiveReplacements(root, selected *TranscriptionSection) []sourcedReplacement {
	var dicts, inline []sourcedReplacement
	for _, t := range []*TranscriptionSection{root, selected} {
		if t == nil {
			continue
		}
		if t.Dictionaries != nil {
			dicts = t.dictEntries
		}
		if t.Replacements != nil {
			inline = t.inlineEntries
		}
	}
	return append(append([]sourcedReplacement{}, dicts...), inline...)
}

// builtinEntries は内蔵辞書、builtinTerms と builtinGuard は内蔵の用語集。
// 同梱の辞書が壊れていればテストで分かる (TestBuiltinDictionary)。
var (
	builtinEntries, builtinTerms = mustParseBuiltinDictionary()
	builtinGuard                 = strings.Fields(string(dictionaries.GuardJA))
)

func mustParseBuiltinDictionary() ([]transcript.Replacement, []glossary.Term) {
	tech, err := parseDictionary(dictionaries.TechJA, "(内蔵) "+dictionaries.TechJAName)
	if err == nil {
		err = checkDuplicates(tech.replacements)
	}
	if err != nil {
		panic(err)
	}
	terms, err := parseDictionary(dictionaries.TermsJA, "(内蔵) "+dictionaries.TermsJAName)
	if err == nil && len(tech.warnings)+len(terms.warnings) > 0 {
		err = errors.New(strings.Join(append(tech.warnings, terms.warnings...), "\n"))
	}
	if err != nil {
		panic(err)
	}
	return plainReplacements(tech.replacements), plainTerms(terms.terms)
}

// addBuiltinDictionary は cfg.BuiltinDictionary なら内蔵辞書を cfg.Replacements に、
// 内蔵の用語集を cfg.Terms に加える。辞書ファイルや replacements に同じ from・term があれば、
// そちらを使う (内蔵辞書の語は使わない)。
func addBuiltinDictionary(cfg *Config) {
	cfg.BuiltinReplacements = 0
	cfg.BuiltinTerms = 0
	if !cfg.BuiltinDictionary {
		return
	}
	user := make(map[string]bool, len(cfg.Replacements))
	for _, r := range cfg.Replacements {
		user[r.From] = true
	}
	merged := make([]transcript.Replacement, 0, len(builtinEntries)+len(cfg.Replacements))
	for _, r := range builtinEntries {
		if !user[r.From] {
			merged = append(merged, r)
		}
	}
	cfg.BuiltinReplacements = len(merged)
	cfg.Replacements = append(merged, cfg.Replacements...)

	// 用語集は同じ読みなら先に書いた語を使うので、設定の用語を先に置く。
	userTerms := make(map[string]bool, len(cfg.Terms))
	for _, t := range cfg.Terms {
		userTerms[t.Term] = true
	}
	terms := append(make([]glossary.Term, 0, len(cfg.Terms)+len(builtinTerms)), cfg.Terms...)
	for _, t := range builtinTerms {
		if !userTerms[t.Term] {
			terms = append(terms, t)
			cfg.BuiltinTerms++
		}
	}
	cfg.Terms = terms
}

// NewReplacer は cfg の置換辞書と用語集を当てる Replacer を作る (どちらも空なら nil)。
// 読みが近いだけでは置き換えない実在の語には内蔵の一覧を、どの方法でも置き換えない語には
// 辞書ファイルの keep を使う。
func (c Config) NewReplacer() (*transcript.Replacer, error) {
	return transcript.NewReplacerWithGlossary(c.Replacements, glossary.New(c.Terms, builtinGuard, c.Keep))
}

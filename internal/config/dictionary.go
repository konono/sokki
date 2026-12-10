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
// これとは別に、内蔵辞書 (dictionaries.TechJA) を既定で使う (transcription.builtin_dictionary:
// false で無効)。内蔵辞書と同じ from を辞書ファイルや replacements に書いた場合は、
// 書いた方を使う (内蔵辞書の語を直す・止める手段。to に from と同じ語を書けば止められる)。
// profile はキーごとに上書きする (profile の dictionaries は root の dictionaries を、
// profile の replacements は root の replacements を丸ごと置き換える)。

// sourcedReplacement は置換辞書の 1 件と、その出どころ (エラー表示用)。
type sourcedReplacement struct {
	transcript.Replacement
	source string
}

// dictionaryFile は辞書ファイルの構造。
type dictionaryFile struct {
	Replacements []replacementEntry `yaml:"replacements"`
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
func loadDictionaryFile(path string) ([]sourcedReplacement, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("辞書ファイルが見つかりません: %s\n対処: transcription.dictionaries のパスを確認してください (相対パスは設定ファイルのあるディレクトリが基準)", path)
		}
		return nil, fmt.Errorf("辞書ファイルを開けません (%s): %w", path, err)
	}
	return parseDictionary(raw, path)
}

// parseDictionary は辞書ファイルの内容を厳格に解釈する。name はエラー表示用。
func parseDictionary(raw []byte, path string) ([]sourcedReplacement, error) {
	var file dictionaryFile
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("辞書ファイルが空です (%s)\n対処: replacements: の一覧を書いてください", path)
		}
		return nil, fmt.Errorf("辞書ファイルの内容が不正です (%s):\n%s\n対処: 辞書ファイルには replacements: の一覧だけを書きます", path, indentLines(err.Error()))
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("辞書ファイルに複数の YAML 文書があります (%s)\n対処: 文書の区切り (---) を削除し、1 つの文書にまとめてください", path)
	}
	if file.Replacements == nil {
		return nil, fmt.Errorf("辞書ファイルに replacements: がありません (%s)", path)
	}
	return parseEntries(file.Replacements, "replacements", path)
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
			entries, err := loadDictionaryFile(p)
			if err != nil {
				return err
			}
			t.dictEntries = append(t.dictEntries, entries...)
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
	return checkDuplicates(effectiveReplacements(f.Transcription, nil))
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

// builtinEntries は内蔵辞書。同梱の辞書が壊れていればテストで分かる (TestBuiltinDictionary)。
var builtinEntries = mustParseBuiltinDictionary()

func mustParseBuiltinDictionary() []transcript.Replacement {
	entries, err := parseDictionary(dictionaries.TechJA, "(内蔵) "+dictionaries.TechJAName)
	if err == nil {
		err = checkDuplicates(entries)
	}
	if err != nil {
		panic(err)
	}
	return plainReplacements(entries)
}

// addBuiltinDictionary は cfg.BuiltinDictionary なら内蔵辞書を cfg.Replacements に加える。
// 辞書ファイルや replacements に同じ from があれば、そちらを使う (内蔵辞書の語は使わない)。
func addBuiltinDictionary(cfg *Config) {
	cfg.BuiltinReplacements = 0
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
}

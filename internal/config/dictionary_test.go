package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/transcript"
	"gopkg.in/yaml.v3"
)

// writeFiles は dir に名前 → 内容のファイルを作る。
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func dict(pairs ...string) string {
	var b strings.Builder
	b.WriteString("replacements:\n")
	for i := 0; i < len(pairs); i += 2 {
		b.WriteString("  - from: \"" + pairs[i] + "\"\n    to: \"" + pairs[i+1] + "\"\n")
	}
	return b.String()
}

func froms(rs []transcript.Replacement) string {
	var s []string
	for _, r := range rs {
		s = append(s, r.From+">"+r.To)
	}
	return strings.Join(s, ",")
}

// 辞書ファイルは複数書け、書いた順に読み、直接書いた replacements を後ろに付ける。
// 相対パスは設定ファイルのあるディレクトリ、~/ はホームディレクトリが基準。
func TestDictionariesLoadInOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"dict/tech.yaml": dict("オープンシフト", "OpenShift", "クバネティス", "Kubernetes"),
		"config.yaml": `
transcription:
  dictionaries:
    - dict/tech.yaml
    - ~/private/customer.yaml
  replacements:
    - from: "えーと、"
      to: ""
`,
	})
	writeFiles(t, home, map[string]string{"private/customer.yaml": dict("エーシー商事", "AC商事")})

	f, err := Load(filepath.Join(dir, "config.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	f.Apply(&cfg)
	want := "オープンシフト>OpenShift,クバネティス>Kubernetes,エーシー商事>AC商事,えーと、>"
	if got := froms(cfg.Replacements); got != want {
		t.Fatalf("replacements = %s\nwant %s", got, want)
	}
	rep, err := transcript.NewReplacer(cfg.Replacements)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Apply("えーと、オープンシフトとエーシー商事"); got != "OpenShiftとAC商事" {
		t.Fatalf("Apply = %q", got)
	}
}

// 絶対パスもそのまま使える。
func TestDictionariesAbsolutePath(t *testing.T) {
	other := t.TempDir()
	writeFiles(t, other, map[string]string{"d.yaml": dict("a", "b")})
	f := mustLoad(t, "transcription:\n  dictionaries:\n    - \""+filepath.ToSlash(filepath.Join(other, "d.yaml"))+"\"\n")
	cfg := Default()
	f.Apply(&cfg)
	if got := froms(cfg.Replacements); got != "a>b" {
		t.Fatalf("replacements = %s", got)
	}
}

// from の重複は、どのファイルの何件目かを両方示してエラーにする。
func TestDictionariesDuplicateNamesBothSources(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"辞書ファイル同士": {
			files: map[string]string{
				"a.yaml":      dict("x", "1"),
				"b.yaml":      dict("y", "2", "x", "3"),
				"config.yaml": "transcription:\n  dictionaries: [a.yaml, b.yaml]\n",
			},
			want: []string{`"x"`, "a.yaml の replacements[0]", "b.yaml の replacements[1]"},
		},
		"辞書ファイルと直接書いた置換": {
			files: map[string]string{
				"a.yaml":      dict("x", "1"),
				"config.yaml": "transcription:\n  dictionaries: [a.yaml]\n  replacements:\n    - from: \"x\"\n      to: \"2\"\n",
			},
			want: []string{"a.yaml の replacements[0]", "config.yaml の transcription.replacements[0]"},
		},
		"1 つの辞書ファイルの中": {
			files: map[string]string{
				"a.yaml":      dict("x", "1", "x", "2"),
				"config.yaml": "transcription:\n  dictionaries: [a.yaml]\n",
			},
			want: []string{"replacements[0]", "replacements[1]"},
		},
		"profile の辞書と root の置換": {
			files: map[string]string{
				"a.yaml": dict("x", "1"),
				"config.yaml": "transcription:\n  replacements:\n    - from: \"x\"\n      to: \"2\"\n" +
					"profile:\n  work:\n    transcription:\n      dictionaries: [a.yaml]\n",
			},
			want: []string{"a.yaml の replacements[0]", "transcription.replacements[0]"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, tc.files)
			_, err := Load(filepath.Join(dir, "config.yaml"), true)
			if err == nil {
				t.Fatal("重複なのにエラーにならない")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("エラーに %q が無い: %v", w, err)
				}
			}
		})
	}
}

func TestDictionariesRejects(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"ファイルが無い":        {map[string]string{"config.yaml": "transcription:\n  dictionaries: [nope.yaml]\n"}, "辞書ファイルが見つかりません"},
		"空のパス":           {map[string]string{"config.yaml": "transcription:\n  dictionaries: [\" \"]\n"}, "transcription.dictionaries[0]"},
		"同じファイル 2 回":     {map[string]string{"a.yaml": dict("x", "1"), "config.yaml": "transcription:\n  dictionaries: [a.yaml, ./a.yaml]\n"}, "同じファイル"},
		"値なし":            {map[string]string{"config.yaml": "transcription:\n  dictionaries:\n"}, "dictionaries"},
		"配列でない":          {map[string]string{"config.yaml": "transcription:\n  dictionaries: a.yaml\n"}, "config.yaml"},
		"空の辞書ファイル":       {map[string]string{"a.yaml": "", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "辞書ファイルが空です"},
		"中身が無い":          {map[string]string{"a.yaml": "{}\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "replacements: も terms: も keep: もありません"},
		"term が無い":       {map[string]string{"a.yaml": "terms:\n  - readings: [\"ア\"]\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "terms[0].term を指定してください"},
		"readings が無い":   {map[string]string{"a.yaml": "terms:\n  - term: \"X\"\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "terms[0].readings を指定してください"},
		"読みが空":           {map[string]string{"a.yaml": "terms:\n  - term: \"X\"\n    readings: [\"エックス\", \" \"]\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "terms[0].readings[1] が空です"},
		"読みが文字列でない":      {map[string]string{"a.yaml": "terms:\n  - term: \"X\"\n    readings: \"エックス\"\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "辞書ファイルの内容が不正です"},
		"置換に未知のキー":       {map[string]string{"a.yaml": "replacements:\n  - from: \"x\"\n    too: \"y\"\n    to: \"z\"\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "replacements[0].too は使えないキーです"},
		"keep が空":        {map[string]string{"a.yaml": "keep: [\"\"]\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "keep[0] が空です"},
		"辞書に to が無い":     {map[string]string{"a.yaml": "replacements:\n  - from: \"x\"\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, `to: ""`},
		"辞書に複数文書":        {map[string]string{"a.yaml": dict("x", "1") + "---\n" + dict("y", "2"), "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "複数の YAML 文書"},
		"profile の辞書が無い": {map[string]string{"config.yaml": "profile:\n  work:\n    transcription:\n      dictionaries: [nope.yaml]\n"}, "辞書ファイルが見つかりません"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, tc.files)
			_, err := Load(filepath.Join(dir, "config.yaml"), true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// profile はキーごとに上書きする: dictionaries は root の dictionaries を、
// replacements は root の replacements を置き換える。組み込み profile は root を引き継ぐ。
func TestProfileDictionariesOverridePerKey(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"tech.yaml":     dict("t", "T"),
		"customer.yaml": dict("c", "C"),
		"config.yaml": `
transcription:
  dictionaries: [tech.yaml]
  replacements:
    - from: "r"
      to: "R"
profile:
  work:
    transcription:
      dictionaries: [tech.yaml, customer.yaml]
  nodict:
    transcription:
      dictionaries: []
  inline:
    transcription:
      replacements:
        - from: "p"
          to: "P"
`,
	})
	path := filepath.Join(dir, "config.yaml")
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"":       "t>T,r>R",
		"work":   "t>T,c>C,r>R",
		"nodict": "r>R",
		"inline": "t>T,p>P",
		"en":     "t>T,r>R", // 組み込み profile
	} {
		cfg := Default()
		if name == "" {
			f.Apply(&cfg)
		} else if err := f.ApplySelected(&cfg, name, path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := froms(cfg.Replacements); got != want {
			t.Errorf("profile %q: replacements = %s, want %s", name, got, want)
		}
	}
}

// リポジトリに同梱する辞書は、そのまま dictionaries に書いて読み込める。
func TestShippedDictionariesLoad(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "dictionaries", "*.yaml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("同梱辞書が見つからない: %v %v", paths, err)
	}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		f := mustLoad(t, "transcription:\n  dictionaries:\n    - \""+filepath.ToSlash(abs)+"\"\n")
		cfg := Default()
		f.Apply(&cfg)
		if len(cfg.Replacements)+len(cfg.Terms) == 0 {
			t.Fatalf("%s: 置換も用語も 0 件", p)
		}
		if _, err := transcript.NewReplacer(cfg.Replacements); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

func findRepl(rs []transcript.Replacement, from string) (string, int) {
	to, n := "", 0
	for _, r := range rs {
		if r.From == from {
			to, n = r.To, n+1
		}
	}
	return to, n
}

// 内蔵辞書は壊れておらず、設定ファイルが無くても既定で使われる。
func TestBuiltinDictionaryByDefault(t *testing.T) {
	if len(builtinEntries) < 20 {
		t.Fatalf("内蔵辞書が少なすぎる: %d", len(builtinEntries))
	}
	cfg := resolveWith(t, nil, "")
	if to, n := findRepl(cfg.Replacements, "名文化"); n != 1 || to != "明文化" {
		t.Fatalf("内蔵辞書が使われていない: %q %d", to, n)
	}
	if cfg.BuiltinReplacements != len(builtinEntries) || len(cfg.Replacements) != len(builtinEntries) {
		t.Fatalf("件数: builtin=%d all=%d want %d", cfg.BuiltinReplacements, len(cfg.Replacements), len(builtinEntries))
	}
	// 設定ファイルに辞書を書いても、内蔵辞書は残る。
	cfg = resolveWith(t, nil, "transcription:\n  replacements:\n    - from: \"ソッキ\"\n      to: \"sokki\"\n")
	if _, n := findRepl(cfg.Replacements, "名文化"); n != 1 {
		t.Fatal("replacements を書くと内蔵辞書が消えた")
	}
	if cfg.BuiltinReplacements != len(builtinEntries) || len(cfg.Replacements) != len(builtinEntries)+1 {
		t.Fatalf("件数: builtin=%d all=%d", cfg.BuiltinReplacements, len(cfg.Replacements))
	}
}

// 内蔵辞書と同じ from を書いたら、エラーにせず書いた方を使う
// (to に from と同じ語を書けば、その語の置換を止められる)。
func TestUserEntriesOverrideBuiltin(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"private.yaml": dict("性的解析", "性的解析"),
		"config.yaml": `
transcription:
  dictionaries: [private.yaml]
  replacements:
    - from: "名文化"
      to: "明文化 (直した)"
`,
	})
	f, err := Load(filepath.Join(dir, "config.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	fs, parsed := newTestFlagSet(Default())
	cfg := Resolve(Default(), *parsed, fs, f)
	for from, want := range map[string]string{"名文化": "明文化 (直した)", "性的解析": "性的解析", "伴奏型": "伴走型"} {
		if to, n := findRepl(cfg.Replacements, from); n != 1 || to != want {
			t.Errorf("%s: to=%q 件数=%d, want %q 1 件", from, to, n, want)
		}
	}
	if cfg.BuiltinReplacements != len(builtinEntries)-2 {
		t.Errorf("BuiltinReplacements = %d, want %d", cfg.BuiltinReplacements, len(builtinEntries)-2)
	}
	rep, err := transcript.NewReplacer(cfg.Replacements)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Apply("名文化と性的解析"); got != "明文化 (直した)と性的解析" {
		t.Fatalf("Apply = %q", got)
	}
}

// builtin_dictionary: false で内蔵辞書を使わない。profile ごとに切り替えられる。
func TestBuiltinDictionarySwitch(t *testing.T) {
	path := writeConfig(t, `
transcription:
  builtin_dictionary: false
  replacements:
    - from: "ソッキ"
      to: "sokki"
profile:
  on:
    transcription:
      builtin_dictionary: true
`)
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	fs, parsed := newTestFlagSet(Default())
	cfg := ResolveSelected(Default(), *parsed, fs, f, nil)
	if len(cfg.Replacements) != 1 || cfg.BuiltinReplacements != 0 {
		t.Fatalf("無効なのに内蔵辞書が入った: %d 件 (内蔵 %d)", len(cfg.Replacements), cfg.BuiltinReplacements)
	}
	sel, err := f.SelectProfile("on", path)
	if err != nil {
		t.Fatal(err)
	}
	cfg = ResolveSelected(Default(), *parsed, fs, f, sel)
	if cfg.BuiltinReplacements != len(builtinEntries) || len(cfg.Replacements) != len(builtinEntries)+1 {
		t.Fatalf("profile で有効にしても入らない: %d 件 (内蔵 %d)", len(cfg.Replacements), cfg.BuiltinReplacements)
	}
	if _, err := Load(writeConfig(t, "transcription:\n  builtin_dictionary: \"no\"\n"), true); err == nil {
		t.Fatal("真偽値以外を受け付けた")
	}
}

func terms(pairs ...string) string {
	var b strings.Builder
	b.WriteString("terms:\n")
	for i := 0; i < len(pairs); i += 2 {
		b.WriteString("  - term: \"" + pairs[i] + "\"\n    readings: [\"" + pairs[i+1] + "\"]\n")
	}
	return b.String()
}

func termNames(ts []glossary.Term) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.Term)
	}
	return strings.Join(s, ",")
}

// 辞書ファイルには replacements と terms を一緒に書ける。profile の dictionaries は terms も置き換える。
func TestDictionaryTerms(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"both.yaml":  dict("ソッキ", "sokki") + terms("Zellij", "ゼリッジ"),
		"terms.yaml": terms("panecom", "ペインコム"),
		"config.yaml": `
transcription:
  dictionaries: [both.yaml, terms.yaml]
profile:
  other:
    transcription:
      dictionaries: [terms.yaml]
`,
	})
	path := filepath.Join(dir, "config.yaml")
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	f.Apply(&cfg)
	if got := froms(cfg.Replacements); got != "ソッキ>sokki" {
		t.Errorf("replacements = %s", got)
	}
	if got := termNames(cfg.Terms); got != "Zellij,panecom" {
		t.Errorf("terms = %s", got)
	}
	cfg = Default()
	if err := f.ApplySelected(&cfg, "other", path); err != nil {
		t.Fatal(err)
	}
	if got := termNames(cfg.Terms); got != "panecom" || len(cfg.Replacements) != 0 {
		t.Errorf("profile: terms = %s, replacements = %d", got, len(cfg.Replacements))
	}
}

// term の重複は、どのファイルの何件目かを両方示してエラーにする。
func TestDictionaryTermsDuplicate(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"1 つのファイルの中": {"a.yaml": terms("X", "エックス", "X", "エクス"), "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"},
		"ファイル同士":     {"a.yaml": terms("X", "エックス"), "b.yaml": terms("Y", "ワイ", "X", "エクス"), "config.yaml": "transcription:\n  dictionaries: [a.yaml, b.yaml]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, files)
			_, err := Load(filepath.Join(dir, "config.yaml"), true)
			if err == nil || !strings.Contains(err.Error(), `用語集の term "X" が重複しています`) || !strings.Contains(err.Error(), "terms[1]") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// 内蔵の用語集は既定で使われ、設定と同じ term なら設定の方を先に使う。
// builtin_dictionary: false なら使わない。
func TestBuiltinTerms(t *testing.T) {
	if len(builtinTerms) < 300 || len(builtinGuard) < 1000 {
		t.Fatalf("内蔵の用語集が少なすぎる: %d 語 / 置き換えない語 %d", len(builtinTerms), len(builtinGuard))
	}
	cfg := resolveWith(t, nil, "")
	if cfg.BuiltinTerms != len(builtinTerms) || len(cfg.Terms) != len(builtinTerms) {
		t.Fatalf("件数: builtin=%d all=%d", cfg.BuiltinTerms, len(cfg.Terms))
	}
	rep, err := cfg.NewReplacer()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"クバネティスクラスターを作る": "Kubernetesクラスターを作る",
		"クーベネテスの話":       "Kubernetesの話",
		"メタルLBを入れる":      "MetalLBを入れる",
		"テラタームで接続":       "テラタームで接続", // 実在の語は置き換えない
		"スケジュールを決める":     "スケジュールを決める",
	} {
		if got := rep.Apply(in); got != want {
			t.Errorf("Apply(%q) = %q, want %q", in, got, want)
		}
	}

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"private.yaml": terms("MetalLB", "メタルビー", "MyLB", "メタルエルビー"),
		"config.yaml":  "transcription:\n  dictionaries: [private.yaml]\n",
	})
	f, err := Load(filepath.Join(dir, "config.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	fs, parsed := newTestFlagSet(Default())
	cfg = Resolve(Default(), *parsed, fs, f)
	if cfg.BuiltinTerms != len(builtinTerms)-1 || len(cfg.Terms) != len(builtinTerms)+1 {
		t.Fatalf("件数: builtin=%d all=%d", cfg.BuiltinTerms, len(cfg.Terms))
	}
	rep, _ = cfg.NewReplacer()
	if got := rep.Apply("メタルエルビー"); got != "MyLB" {
		t.Fatalf("設定の用語が先に使われない: %q", got)
	}

	cfg = resolveWith(t, nil, "transcription:\n  builtin_dictionary: false\n")
	if len(cfg.Terms) != 0 || cfg.BuiltinTerms != 0 {
		t.Fatalf("無効なのに内蔵の用語集が入った: %d", len(cfg.Terms))
	}
	if rep, _ := cfg.NewReplacer(); rep != nil {
		t.Fatal("辞書も用語も無いのに Replacer がある")
	}
}

// 最上位と terms の各語の知らないキーは、止めずに警告して読み飛ばす (新しい版向けの辞書を古い版でも読める)。
func TestDictionaryUnknownKeysWarn(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.yaml": "version: 2\nterms:\n  - term: \"Zellij\"\n    readings: [\"ゼリッジ\"]\n    tags: [tool]\n",
		"config.yaml": `
transcription:
  dictionaries: [a.yaml]
profile:
  work:
    transcription:
      dictionaries: [a.yaml]
`,
	})
	f, err := Load(filepath.Join(dir, "config.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	ws := f.Warnings()
	if len(ws) != 2 || !strings.Contains(ws[0], "version は知らないキー") || !strings.Contains(ws[1], "terms[0].tags は知らないキー") ||
		!strings.Contains(ws[0], "line 1") || !strings.Contains(ws[0], "sokki update") {
		t.Fatalf("warnings = %q", ws)
	}
	cfg := Default()
	f.Apply(&cfg)
	if got := termNames(cfg.Terms); got != "Zellij" {
		t.Fatalf("terms = %s", got)
	}
	if (*File)(nil).Warnings() != nil {
		t.Fatal("nil の File で警告がある")
	}
}

// keep に書いた語は、内蔵の用語集の読みと完全に一致しても置き換えない。
func TestDictionaryKeep(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"private.yaml": "keep: [\"パイソン\", \"メタルエルビー\"]\n",
		"config.yaml":  "transcription:\n  dictionaries: [private.yaml]\n",
	})
	f, err := Load(filepath.Join(dir, "config.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	fs, parsed := newTestFlagSet(Default())
	cfg := Resolve(Default(), *parsed, fs, f)
	if strings.Join(cfg.Keep, ",") != "パイソン,メタルエルビー" {
		t.Fatalf("keep = %q", cfg.Keep)
	}
	rep, _ := cfg.NewReplacer()
	for in, want := range map[string]string{
		"パイソンで書く":     "パイソンで書く",
		"メタルエルビーを入れる": "メタルエルビーを入れる",
		"クバネティスクラスター": "Kubernetesクラスター",
	} {
		if got := rep.Apply(in); got != want {
			t.Errorf("Apply(%q) = %q, want %q", in, got, want)
		}
	}
}

// 内蔵の辞書を当てた結果を、dictionaries/testdata/cases-ja.yaml の全件で確かめる。
func TestBuiltinDictionaryCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "dictionaries", "testdata", "cases-ja.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Fix []struct {
			In   string `yaml:"in"`
			Want string `yaml:"want"`
		} `yaml:"fix"`
		Keep []string `yaml:"keep"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Fix) == 0 || len(cases.Keep) == 0 {
		t.Fatal("確認用の例が無い")
	}
	rep, err := resolveWith(t, nil, "").NewReplacer()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Fix {
		if got := rep.Apply(c.In); got != c.Want {
			t.Errorf("%q → %q, want %q", c.In, got, c.Want)
		}
	}
	for _, in := range cases.Keep {
		if got := rep.Apply(in); got != in {
			t.Errorf("%q → %q, 変えないはず", in, got)
		}
	}
}

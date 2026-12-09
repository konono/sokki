package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/sokki/internal/transcript"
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
		"ファイルが無い":          {map[string]string{"config.yaml": "transcription:\n  dictionaries: [nope.yaml]\n"}, "辞書ファイルが見つかりません"},
		"空のパス":             {map[string]string{"config.yaml": "transcription:\n  dictionaries: [\" \"]\n"}, "transcription.dictionaries[0]"},
		"同じファイル 2 回":       {map[string]string{"a.yaml": dict("x", "1"), "config.yaml": "transcription:\n  dictionaries: [a.yaml, ./a.yaml]\n"}, "同じファイル"},
		"値なし":              {map[string]string{"config.yaml": "transcription:\n  dictionaries:\n"}, "dictionaries"},
		"配列でない":            {map[string]string{"config.yaml": "transcription:\n  dictionaries: a.yaml\n"}, "config.yaml"},
		"空の辞書ファイル":         {map[string]string{"a.yaml": "", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "辞書ファイルが空です"},
		"replacements が無い": {map[string]string{"a.yaml": "{}\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "replacements: がありません"},
		"辞書に未知のキー":         {map[string]string{"a.yaml": "dictionaries: [b.yaml]\nreplacements: []\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "辞書ファイルの内容が不正です"},
		"辞書に to が無い":       {map[string]string{"a.yaml": "replacements:\n  - from: \"x\"\n", "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, `to: ""`},
		"辞書に複数文書":          {map[string]string{"a.yaml": dict("x", "1") + "---\n" + dict("y", "2"), "config.yaml": "transcription:\n  dictionaries: [a.yaml]\n"}, "複数の YAML 文書"},
		"profile の辞書が無い":   {map[string]string{"config.yaml": "profile:\n  work:\n    transcription:\n      dictionaries: [nope.yaml]\n"}, "辞書ファイルが見つかりません"},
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
		if len(cfg.Replacements) == 0 {
			t.Fatalf("%s: 置換が 0 件", p)
		}
		if _, err := transcript.NewReplacer(cfg.Replacements); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

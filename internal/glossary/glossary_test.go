package glossary

import (
	"slices"
	"testing"
)

var testTerms = []Term{
	{"Kubernetes", []string{"クバネティス", "クーバネティス", "クベルネテス"}},
	{"MetalLB", []string{"メタルエルビー"}},
	{"Ansible", []string{"アンシブル"}},
	{"Terraform", []string{"テラフォーム"}},
	{"Red Hat", []string{"レッドハット"}},
	{"llm-d", []string{"エルエルエムディー"}},
	{"NVIDIA", []string{"エヌビディア"}},
	{"KVキャッシュ", []string{"ケーブイキャッシュ"}},
	{"OCP", []string{"オーシーピー"}},
	{"Copilot", []string{"コパイロット"}},
	{"Pending", []string{"ペンディング"}},
	{"vLLM", []string{"ぶいえるえるえむ"}},
	{"AI", []string{"エーアイ"}},
}

var testGuard = []string{"パイロット", "テラターム"}

func TestCorrect(t *testing.T) {
	g := New(testTerms, testGuard, nil)
	cases := []struct{ in, want string }{
		// 読みが完全に一致
		{"クバネティスを使います", "Kubernetesを使います"},
		// 読みが少しずれている (長音・近い音)
		{"クーバネテスの話", "Kubernetesの話"},
		{"アンチブルで設定", "Ansibleで設定"},
		// 英字はアルファベットの読みにして比べる
		{"メタルLBを入れる", "MetalLBを入れる"},
		// 先頭が用語の読みと一致すれば、そこだけ直す
		{"クバネティスクラスターを作る", "Kubernetesクラスターを作る"},
		{"レッドハットブースに来て", "Red Hatブースに来て"},
		// 英数字だけのかたまりは、記号・大小文字だけが違う用語なら直す
		{"LLMDを試す", "llm-dを試す"},
		// 英字とカタカナの混在 (表記をアルファベット読みにしたもの)
		{"KVキャッシュが効く", "KVキャッシュが効く"},
		{"ケーブイキャッシュが効く", "KVキャッシュが効く"},
		// ひらがなの読み
		{"ぶいえるえるえむで動かす", "vLLMで動かす"},
		// 全角英数字・半角カナも扱う
		{"ｸﾊﾞﾈﾃｨｽとＭｅｔａｌLB", "KubernetesとMetalLB"},
		// 正しい表記・関係ない語はそのまま
		{"Kubernetesとアンサンブル", "Kubernetesとアンサンブル"},
		{"（会議）　次のテーマ", "（会議）　次のテーマ"},
		{"", ""},
	}
	for _, c := range cases {
		if got := g.Correct(c.in); got != c.want {
			t.Errorf("Correct(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 誤って置き換えたくない例。
func TestCorrectLeavesRealWords(t *testing.T) {
	g := New(testTerms, testGuard, nil)
	for _, in := range []string{
		"テラタームで接続",        // 実在の語 (guard)。読みが近くても Terraform にしない
		"パイロットを募集",        // 同上 (Copilot にしない)
		"エンディングの曲",        // 先頭の拍の違いは重い (Pending にしない)
		"OCRで読む",          // 略語は完全一致のみ (OCP にしない)
		"エーアイエスの件",        // 2 拍以下・略語の読みは先頭一致に使わない
		"NVIDIAの発表",       // 表記どおり
		"Ansible Towerの件", // 英単語を含むかたまりは完全一致のみ
	} {
		if got := g.Correct(in); got != in {
			t.Errorf("Correct(%q) = %q, 変えないはず", in, got)
		}
	}
}

func TestCorrectWithChanges(t *testing.T) {
	g := New(testTerms, nil, nil)
	got, ch := g.CorrectWithChanges("クーバネティスとアンシブル")
	if got != "KubernetesとAnsible" {
		t.Fatalf("got %q", got)
	}
	want := []Change{{"クーバネティス", "Kubernetes", "exact"}, {"アンシブル", "Ansible", "exact"}}
	if !slices.Equal(ch, want) {
		t.Fatalf("changes = %v", ch)
	}
	_, ch = g.CorrectWithChanges("クバネテスとアンチブル")
	if len(ch) != 2 || ch[0].How[:5] != "fuzzy" {
		t.Fatalf("changes = %v", ch)
	}
}

// 同じ読みが複数の用語にあれば先に書いた方を使う。
func TestFirstTermWins(t *testing.T) {
	g := New([]Term{{"Mine", []string{"アンシブル"}}, {"Ansible", []string{"アンシブル"}}}, nil, nil)
	if got := g.Correct("アンシブル"); got != "Mine" {
		t.Fatalf("got %q", got)
	}
}

func TestNilGlossary(t *testing.T) {
	var g *Glossary
	if got := g.Correct("クバネティス"); got != "クバネティス" {
		t.Fatal(got)
	}
	if New(nil, testGuard, nil) != nil {
		t.Fatal("用語が無いのに nil でない")
	}
}

func TestDist(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{
		{"クバネティス", "クバネティス", 0},
		{"クーバネティス", "クバネティス", 0.3}, // 長音の有無
		{"アンチブル", "アンシブル", 0.4},    // シ/チ (同じ母音で近い子音)
		{"ペンディング", "エンディング", 1.5},  // 先頭の拍の違いは 1.5 倍
	} {
		got := dist(morae(c.a), morae(c.b), 9)
		if diff := got - c.want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("dist(%s,%s) = %.2f, want %.2f", c.a, c.b, got, c.want)
		}
	}
	if got := dist(morae("アンサンブル"), morae("アンシブル"), 1.0); got <= 1.0 {
		t.Errorf("アンサンブル と アンシブル が近すぎる: %.2f", got)
	}
}

func BenchmarkCorrect(b *testing.B) {
	g := New(testTerms, testGuard, nil)
	for b.Loop() {
		g.Correct("今日はクーバネティスクラスターにメタルLBを入れて、アンチブルで設定する話をします。")
	}
}

// keep に書いた語は、読みと完全に一致しても、先頭部分の一致でも置き換えない。
func TestKeep(t *testing.T) {
	g := New(testTerms, nil, []string{"アンシブル", "ぶいえるえるえむ"})
	for in, want := range map[string]string{
		"アンシブル":    "アンシブル",
		"アンシブルタワー": "アンシブルタワー",
		"ぶいえるえるえむ": "ぶいえるえるえむ",
		"アンチブル":    "Ansible", // keep と違う語は今までどおり直す
		"クバネティスの件": "Kubernetesの件",
	} {
		if got := g.Correct(in); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}

// 読みに英字を書いてもよい (アルファベットの読みにして比べる)。
func TestReadingWithLetters(t *testing.T) {
	g := New([]Term{
		{"Hyper-V", []string{"ハイパーV"}},
		{"OpenShift AI", []string{"オープンシートAI"}},
		{"RoCEv2", []string{"ロケV2"}},
	}, nil, nil)
	for in, want := range map[string]string{
		"ハイパーVで動かす":     "Hyper-Vで動かす",
		"ハイパーブイで動かす":    "Hyper-Vで動かす",
		"オープンシートAIを入れる": "OpenShift AIを入れる",
		"ロケV2の設定":       "RoCEv2の設定",
	} {
		if got := g.Correct(in); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}

// かたまりの途中の一致は 5 拍以上の読みだけ。用語そのものの一部に短い読みは当てない。
func TestInnerMatch(t *testing.T) {
	g := New([]Term{
		{"Red Hat", []string{"レッドハット"}},
		{"Claude", []string{"クロード"}},
		{"テレメトリー", []string{"テレメトリ"}},
		{"DeepSeek", []string{"ディープシーク"}},
	}, nil, nil)
	for in, want := range map[string]string{
		"ウィズレッドハットの話":  "ウィズRed Hatの話",
		"ディープシークV4が出た": "DeepSeekV4が出た",
		"クロードに聞く":      "Claudeに聞く",
		"ワークロードを移す":    "ワークロードを移す", // 4 拍の読みは途中では使わない
		"テレメトリーデータ":    "テレメトリーデータ",
		"テレメトリを集める":    "テレメトリーを集める",
		"レッドハットーズの":    "レッドハットーズの", // 長音の途中で切れる一致は使わない
	} {
		if got := g.Correct(in); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}

// 英字だけのかたまりは、数字・記号を含むときだけ大文字・小文字の違いを直す。普通の英単語は変えない。
func TestASCIICase(t *testing.T) {
	g := New([]Term{
		{"NFSv4", []string{"エヌエフエスブイフォー"}},
		{"FS.com", []string{"エフエスドットコム"}},
		{"Teams", []string{"チームズ"}},
		{"llm-d", []string{"エルエルエムディー"}},
	}, nil, nil)
	for in, want := range map[string]string{
		"NFSV4の設定":  "NFSv4の設定",
		"fs.comで買う": "FS.comで買う",
		"LLMDを試す":   "llm-dを試す",
		"teamsで話す":  "teamsで話す",
		"Teamsで話す":  "Teamsで話す",
	} {
		if got := g.Correct(in); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}

// カタカナの用語は、用語そのものに読みが近い認識結果も直す。
func TestKatakanaTermFuzzy(t *testing.T) {
	g := New([]Term{{"リファインメント", []string{"リファイメント"}}}, nil, nil)
	if got := g.Correct("リサインメントの設定"); got != "リファインメントの設定" {
		t.Fatalf("got %q", got)
	}
}

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/eval"
)

// cohereE2EMaxCER は日本語の実音声で許す文字誤り率の上限。
// sokki で評価した値は 1 発話ずつで 2.3%、録音時と同じ経路で 2.9% なので、
// 動作の破綻 (区間の欠落・認識の失敗) だけを検出できるよう余裕を持たせる。
const cohereE2EMaxCER = 0.10

// TestCohereJapaneseEndToEnd は sokki setup で用意した既定の Cohere 環境に、
// 日本語の実音声を録音時と同じ経路 (区間検出 → 確定処理 → 整形・重複抑制) で流す。
//
// 音声と正解は、取得したモデルに同梱の tests/samples.json (FLEURS 日本語 2 発話、
// 10 秒と 24.7 秒) を使う。24.7 秒の発話は最大長 (20 秒) で区切る経路も通る。
// モデルの読込と推論に時間とメモリを使うので、SOKKI_E2E_COHERE=1 のときだけ実行する。
func TestCohereJapaneseEndToEnd(t *testing.T) {
	if os.Getenv("SOKKI_E2E_COHERE") != "1" {
		t.Skip("SOKKI_E2E_COHERE=1 のときだけ実行します (先に sokki setup が必要)")
	}
	cfg := config.Default()
	env, managed, err := UseManagedCohere(&cfg)
	if err != nil || !managed {
		t.Fatalf("既定の Cohere 環境を使えません: managed=%v err=%v", managed, err)
	}
	if err := env.Check(); err != nil {
		t.Fatalf("先に sokki setup を実行してください: %v", err)
	}
	ResolveFFmpeg(&cfg)
	items := japaneseSamples(t, env.Model())

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	client, err := StartBackend(ctx, cfg, cfg.CohereModel)
	if err != nil {
		t.Fatalf("Cohere を起動できません: %v", err)
	}
	defer client.Close()

	groups, err := eval.BuildGroups(items, len(items), 1)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	var hyp string
	sum, err := eval.RunLong(ctx, func(ctx context.Context, pcm []int16) (eval.LongResult, error) {
		res, err := TranscribeOffline(ctx, cfg, client, pcm)
		hyp = strings.Join(res.Lines, " ")
		t.Logf("区間 %d、警告 %v", res.Segments, res.Warnings)
		return eval.LongResult{Text: hyp, Segments: res.Segments, Warnings: res.Warnings}, err
	}, groups, 1, eval.Options{Backend: "cohere-e2e", FFmpegBin: cfg.FFmpegBin, Out: &out})
	if err != nil {
		t.Fatalf("認識に失敗しました: %v", err)
	}
	t.Logf("正解: %s", groups[0].Reference())
	t.Logf("認識: %s", hyp)
	t.Logf("CER %.2f%% (音声 %.1f 秒、処理 %.1f 秒)", 100*sum.CER(), sum.AudioSec, sum.ProcSec)
	if sum.N != 1 || sum.Failed != 0 || sum.Warned != 0 {
		t.Fatalf("認識できなかった区間があります: %+v", sum)
	}
	if sum.CER() > cohereE2EMaxCER {
		t.Fatalf("CER %.2f%% が上限 %.0f%% を超えました", 100*sum.CER(), 100*cohereE2EMaxCER)
	}
}

// japaneseSamples はモデル同梱の tests/samples.json から日本語の発話を読む
// (音声の SHA-256 も照合する)。
func japaneseSamples(t *testing.T, model string) []eval.Item {
	t.Helper()
	dir := filepath.Join(model, "tests")
	data, err := os.ReadFile(filepath.Join(dir, "samples.json"))
	if err != nil {
		t.Fatalf("モデル同梱のテスト音声がありません: %v", err)
	}
	var doc struct {
		Samples []struct {
			ID        string `json:"sample_id"`
			Language  string `json:"language"`
			Audio     string `json:"audio"`
			SHA256    string `json:"audio_sha256"`
			Reference string `json:"reference"`
		} `json:"samples"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("samples.json を読めません: %v", err)
	}
	var items []eval.Item
	for _, s := range doc.Samples {
		if s.Language != "ja" {
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(s.Audio))
		audio, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(audio); hex.EncodeToString(sum[:]) != s.SHA256 {
			t.Fatalf("テスト音声の SHA-256 が一致しません: %s", s.Audio)
		}
		items = append(items, eval.Item{ID: s.ID, AudioPath: path, Reference: s.Reference})
	}
	if len(items) == 0 {
		t.Fatal("日本語のテスト音声がありません")
	}
	return items
}

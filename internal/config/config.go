// Package config は実行時設定とその既定値を提供する。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/transcript"
)

const (
	// SampleRate 以下は whisper の入力仕様に合わせた固定値。
	SampleRate  = 16000
	FrameMillis = 20
	// FrameSamples は VAD が扱う 1 フレームのサンプル数 (20ms = 320)。
	FrameSamples = SampleRate * FrameMillis / 1000

	// DefaultAutoSummary は CLI と MCP に共通の自動要約の既定値。
	// 有効にすると会議テキストを外部の AI へ送り、結果も利用者の環境 (CLI の導入・認証) に
	// 左右されるため、既定は無効にし、設定ファイルの summary.enabled か --auto-summary で有効にする。
	DefaultAutoSummary = false
)

// DefaultShowBoard は --board を指定しないときに会議ボードを表示するか。
// 自動要約か AI 連携 (AI が publish_summary でボードを書く) があるときだけ表示する
// (どちらも無いとボードは空のまま)。
func DefaultShowBoard(c Config) bool { return c.AutoSummary || c.EnableAI }

// DefaultDevice は会議音声を取り込む仮想デバイスの既定名。
// macOS: Loopback の "Conference Output"。
// Windows: VB-CABLE の "CABLE Output (VB-Audio Virtual Cable)" に部分一致する "CABLE Output"。
var DefaultDevice = defaultDevice(runtime.GOOS)

func defaultDevice(goos string) string {
	if goos == "windows" {
		return "CABLE Output"
	}
	return "Conference Output"
}

// Config は 1 回の実行を決める設定一式。
type Config struct {
	Device    string
	Model     string
	Language  string
	OutputDir string

	// 発話区間検出
	SilenceHangover time.Duration
	MinSpeech       time.Duration
	MaxSegment      time.Duration
	SplitSearch     time.Duration // MaxSegment の手前この幅で最も静かな位置を探して区切る (0 でちょうど)
	Preroll         time.Duration
	VADFloorRatio   float64
	VADAbsThreshold float64
	VADReleaseRatio float64       // 発話中の無音判定を区間の声の大きさ比で行う (0 で無効)
	VADMinVoiced    time.Duration // 確定に必要な有声音の長さ (0 で無効)
	VADInitialFloor float64       // 雑音床の初期値 (0 なら VADAbsThreshold)
	VADVoicedOnset  bool          // 周期を持つ音は雑音床によらず発話とみなす

	// 暫定表示
	ShowInterim     bool
	InterimAfter    time.Duration
	InterimInterval time.Duration

	// 推論バックエンド
	Backend       string // whisper (既定) / qwen / cohere
	FinalStrategy string // hybrid / whole (未指定なら DefaultFinalStrategy)
	QwenPython    string // Qwen 専用の隔離 Python 実行ファイル
	QwenModel     string // ローカルの Qwen3-ASR モデルディレクトリ
	CoherePython  string // Cohere 専用の隔離 Python 実行ファイル
	CohereModel   string // ローカルの Cohere Transcribe 2 モデルディレクトリ
	// Replacements は認識結果に当てる置換辞書
	// (内蔵辞書 + transcription.dictionaries の辞書ファイル + transcription.replacements)。
	// 内蔵辞書は Resolve で加える (File.Apply だけでは加わらない)。
	Replacements []transcript.Replacement
	// BuiltinDictionary は内蔵辞書を使うか (transcription.builtin_dictionary、既定: true)。
	BuiltinDictionary bool
	// BuiltinReplacements は Replacements のうち内蔵辞書から入った件数 (表示用)。
	BuiltinReplacements int
	// Terms は用語集 (辞書ファイルの terms + 内蔵の用語集)。読みが近い認識結果も直す。
	// 内蔵の用語集は Resolve で加える。
	Terms []glossary.Term
	// BuiltinTerms は Terms のうち内蔵の用語集から入った語数 (表示用)。
	BuiltinTerms int
	// Keep は用語集でどの方法でも置き換えない語 (辞書ファイルの keep)。
	Keep []string
	// 設定ファイルの層を重ねるときに、キーごとに上書きするための内訳。
	dictReplacements   []sourcedReplacement
	inlineReplacements []sourcedReplacement
	ServerURL          string // 指定時は起動済み whisper-server を利用する
	ServerBin          string
	FFmpegBin          string
	Threads            int
	InitialPrompt      string

	// AI 連携 (MCP)
	// EnableAI が true のとき、セッション記録と IPC を用意する。
	EnableAI  bool
	SessionID string
	PaneRole  string
	// MuxSession は Zellij / tmux のセッション識別子 (起動側から渡す)。
	MuxSession string
	// ShowBoard は pane 内を「上: 発言ログ / 下: 会議ボード」に分けるか。
	ShowBoard bool

	// 自動要約 (AI が確定発言から会議ボードを作る)
	AutoSummary bool
	// AutoSummarySet は自動要約の有効・無効を、CLI フラグ・設定ファイル・profile の
	// どれかで明示したか (明示していなければ既定値。起動時の案内に使う)。
	AutoSummarySet  bool
	SummaryProvider string
	SummaryCommand  []string
	SummaryModel    string
	OllamaURL       string
	// SummaryBaseURL は共通設定 (llm.base_url) の OpenAI 互換サーバーの URL。omlx 用。
	SummaryBaseURL  string
	SummaryMinLines int
	SummaryMinWait  time.Duration
	SummaryMaxWait  time.Duration
	SummaryMaxChars int
	// SummaryUpdate は会議中の更新のしかた (summary.update)。whole は毎回会議ボード全体を
	// 書き直す (既定)、topic は今の話題だけを書き直す。
	SummaryUpdate string
	// 会議終了時だけに使う要約 (summary.final)。SummaryFinalProvider か
	// SummaryFinalCommand があれば、会議終了時に会議全体を読み直して書き直す。
	SummaryFinalProvider string
	SummaryFinalModel    string
	// SummaryFinalURL は ollama / omlx の URL (summary.final.base_url)。
	SummaryFinalURL     string
	SummaryFinalCommand []string
	// SummaryFinalTimeout は最終要約 1 回の上限 (0 なら既定)。
	SummaryFinalTimeout time.Duration

	// Optional English-to-Japanese live translation. Empty means disabled.
	TranslateMode string
	// 翻訳だけに使う AI (translation.provider)。空なら要約と共通の SummaryProvider を使う。
	TranslateProvider string
	// 翻訳だけに使うモデル (translation.model)。TranslateModelSet が false なら未指定。
	// 明示した "" は「provider の既定モデル」を意味する (Claude 向け)。
	TranslateModel    string
	TranslateModelSet bool
	// 翻訳 API の URL (translation.base_url)。空なら provider ごとの既定。
	TranslateBaseURL string
	// 確定原文のまとめ方 (translation.strategy): pair (既定、2 行まで同じ単位で訳し直す) / line (1 行ずつ訳す)。
	TranslateStrategy string
	// 翻訳のプロンプト形式 (translation.prompt_format): chat (既定) / plamo。
	// plamo は oMLX で PLaMo Translate を使うとき (起動済みの oMLX か translation.model_dir)。
	TranslatePromptFormat string
	// sokki が起動する oMLX に載せる、自分で取得したモデルのディレクトリ (translation.model_dir)。
	// 空なら sokki setup --omlx の翻訳モデル (Gemma) を使う。
	TranslateModelDir string
	// TranslateModelDir のモデルに同梱された Python コードの実行を許すか
	// (translation.trust_remote_code)。PLaMo の読み込みに必要。
	TranslateTrustRemoteCode bool
	// 確定前の暫定行も仮に訳して表示するか (translation.interim、実験的機能。既定は無効)。
	// en-ja・line・ローカルの AI (ollama / omlx)・暫定表示あり・分割画面のときだけ働く。
	TranslateInterim bool

	// 診断
	Verbose bool
}

// Default は既定値を返す。
func Default() Config {
	threads := runtime.NumCPU() / 2
	if threads < 4 {
		threads = 4
	}
	return Config{
		Device:    DefaultDevice,
		Language:  "ja",
		OutputDir: "transcripts",
		// 内蔵の置換辞書 (製品名など) は既定で使う。
		BuiltinDictionary: true,
		// 約 0.5 秒の無音で発話の終わりとみなし、確定する。
		SilenceHangover: 500 * time.Millisecond,
		MinSpeech:       400 * time.Millisecond,
		// 長い発話は 20 秒で区切って確定する。区切る位置は手前 5 秒のうち最も静かな
		// 位置にし、語の途中で切らない (12 秒ちょうどより CER が約 0.6 pt 良い)。
		MaxSegment:    20 * time.Second,
		SplitSearch:   5 * time.Second,
		Preroll:       300 * time.Millisecond,
		VADFloorRatio: 3.0,
		// 下限しきい値は小さい声 (約 -60 dBFS) も拾えるよう低くし、雑音は次の仕組みで
		// 抑える: 雑音床は 0.004 から始めて静かな入力では速く下げる、発話中は区間の
		// 声より 20 dB 小さい音を無音とする、母音 (有声音) を 100ms 含まない区間は捨てる、
		// 雑音床に届かない小さい声も母音なら拾う。
		VADAbsThreshold: 0.0002,
		VADReleaseRatio: 0.1,
		VADMinVoiced:    100 * time.Millisecond,
		VADInitialFloor: 0.004,
		VADVoicedOnset:  true,
		ShowInterim:     true,
		// 発話開始から約 1 秒で最初の暫定表示、以後約 1 秒ごとに
		// 発話開始からの音声を再認識して暫定行全体を差し替える。
		InterimAfter:    1000 * time.Millisecond,
		InterimInterval: 1000 * time.Millisecond,
		ShowBoard:       false, // 録音では --board か DefaultShowBoard で決める
		AutoSummary:     DefaultAutoSummary,
		SummaryProvider: "claude",
		OllamaURL:       "http://127.0.0.1:11434",
		// 2 行方式は従来どおりの既定。line は translation.strategy で明示して選ぶ。
		TranslateStrategy: TranslateStrategyPair,
		SummaryMinLines:   8,
		SummaryMinWait:    90 * time.Second,
		SummaryMaxWait:    180 * time.Second,
		SummaryMaxChars:   2000,
		SummaryUpdate:     SummaryUpdateWhole,
		ServerBin:         "whisper-server",
		// 既定の音声認識は Cohere Transcribe 2 (sokki setup で用意する)。
		// 確定処理は Cohere に合った whole (DefaultFinalStrategy)。
		Backend:       BackendCohere,
		FinalStrategy: DefaultFinalStrategy(BackendCohere),
		FFmpegBin:     "ffmpeg",
		Threads:       threads,
	}
}

// ModelCandidates は --model 未指定時に探索する ggml モデルの既定パス。
//
// PLAN.md の方針どおり Superwhisper がダウンロード済みのモデルを第一候補とし、
// 無ければ talknote 配下にフォールバックする。
// Superwhisper のモデルは `models/` ではなくアプリサポート直下に置かれる
// (`models/` 配下は argmaxinc の CoreML 形式で別物)。
func ModelCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{
		filepath.Join(home, "Library/Application Support/superwhisper/ggml-large-v3-turbo.bin"),
		filepath.Join(home, ".local/share/talknote/models/ggml-large-v3-turbo.bin"),
	}
}

// ResolveModel は利用するモデルファイルを決定する。
// 明示指定が無ければ既定候補を順に探し、どれも無ければ対処を含むエラーを返す。
func (c Config) ResolveModel() (string, error) {
	if c.Model != "" {
		if _, err := os.Stat(c.Model); err != nil {
			return "", fmt.Errorf(
				"モデルが見つかりません: %s\n対処: --model に ggml 形式 (.bin) のモデルパスを指定してください",
				c.Model)
		}
		return c.Model, nil
	}
	candidates := ModelCandidates()
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	var b strings.Builder
	b.WriteString("ggml 形式の Whisper モデルが見つかりません。探索した場所:\n")
	for _, p := range candidates {
		fmt.Fprintf(&b, "  - %s\n", p)
	}
	b.WriteString("対処: 次のいずれかでモデルを指定してください\n")
	b.WriteString("      - 設定ファイル: transcription.model: \"/path/to/ggml-model.bin\"\n")
	b.WriteString("      - コマンド:     --model /path/to/ggml-model.bin\n")
	b.WriteString("      - 上記の既定の場所のいずれかにファイルを置く\n")
	b.WriteString("      モデルを持っていない場合は無料で入手できます\n")
	b.WriteString("      (docs/backends.md「モデルを持っていない場合」を参照)")
	return "", fmt.Errorf("%s", b.String())
}

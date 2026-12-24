package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/omlx"
	"github.com/konono/sokki/internal/summarizer"
)

// manifestName は保存先に置く、処理済みファイルの記録。
const manifestName = ".sokki-transcribe.json"

// mediaExts は ディレクトリを渡したときに拾う拡張子。
// ファイルを直接渡した場合は拡張子を問わない (ffmpeg が読めれば処理する)。
var mediaExts = map[string]bool{
	".mp4": true, ".mov": true, ".mkv": true, ".webm": true, ".avi": true, ".m4v": true,
	".mp3": true, ".m4a": true, ".wav": true, ".flac": true, ".ogg": true, ".opus": true,
	".aac": true, ".wma": true,
}

// collectInputs は引数のファイル・ディレクトリから処理するファイルを集める。
// ディレクトリは中を再帰的にたどり、対応する拡張子のファイルをパス順に並べる。
// 同じファイルを重ねて指定しても 1 回だけ処理する。
func collectInputs(args []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(p string) error {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			out = append(out, abs)
		}
		return nil
	}
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil {
			return nil, fmt.Errorf("入力を開けません: %w", err)
		}
		if !info.IsDir() {
			if err := add(arg); err != nil {
				return nil, err
			}
			continue
		}
		var found []string
		err = filepath.WalkDir(arg, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p != arg && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir // 隠しディレクトリは見ない
				}
				return nil
			}
			if !strings.HasPrefix(d.Name(), ".") && mediaExts[strings.ToLower(filepath.Ext(p))] {
				found = append(found, p)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("ディレクトリを読めません (%s): %w", arg, err)
		}
		sort.Strings(found)
		for _, p := range found {
			if err := add(p); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// job の状態。
const (
	jobDone       = "done"       // 全成果物を公開済み (これだけを飛ばす)
	jobPartial    = "partial"    // Ctrl-C で中断した
	jobFailed     = "failed"     // 認識・保存・要約などに失敗した
	jobPublishing = "publishing" // 成果物を入れ替え中 (途中で止まったら次回戻す)
)

// jobEntry は 1 ファイル分の記録。入力の絶対パスで引く。
type jobEntry struct {
	Source      string        `json:"source"`
	Size        int64         `json:"size"`
	ModTime     time.Time     `json:"mtime"`
	SHA256      string        `json:"sha256"`
	Name        string        `json:"name"` // 成果物のベース名 (拡張子なし)
	Status      string        `json:"status"`
	Fingerprint string        `json:"fingerprint,omitempty"`
	Summary     bool          `json:"summary,omitempty"`
	SummaryFP   string        `json:"summary_fingerprint,omitempty"`
	Outputs     []string      `json:"outputs,omitempty"`  // 公開済みの成果物 (ファイル名)
	Partials    []string      `json:"partials,omitempty"` // 完了しなかった実行で残した作業用ファイル
	At          time.Time     `json:"at"`
	Error       string        `json:"error,omitempty"`
	Publish     []publishItem `json:"publish,omitempty"`
	Prev        *jobEntry     `json:"prev,omitempty"`
}

// publishItem は公開中の 1 成果物。Backup が空なら旧版は無い (今回初めて作る)。
type publishItem struct {
	Final  string `json:"final"`
	Backup string `json:"backup,omitempty"`
}

type manifest struct {
	Version int                  `json:"version"`
	Jobs    map[string]*jobEntry `json:"jobs"`
}

// manifestStore は保存先ディレクトリの記録を読み書きする。
type manifestStore struct {
	dir string
	m   manifest
}

func loadManifest(dir string) (*manifestStore, error) {
	s := &manifestStore{dir: dir, m: manifest{Version: 1, Jobs: map[string]*jobEntry{}}}
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("処理済みの記録を読めません: %w", err)
	}
	if err := json.Unmarshal(b, &s.m); err != nil {
		return nil, fmt.Errorf("処理済みの記録が壊れています (%s): %w\n対処: 内容を確認するか、削除して全て処理し直してください", filepath.Join(dir, manifestName), err)
	}
	if s.m.Jobs == nil {
		s.m.Jobs = map[string]*jobEntry{}
	}
	return s, nil
}

// put はエントリを置き換えて保存する (e が nil なら削除)。
// 保存に失敗したら、メモリ上の記録も元に戻す。
func (s *manifestStore) put(key string, e *jobEntry) error {
	old, had := s.m.Jobs[key]
	if e == nil {
		delete(s.m.Jobs, key)
	} else {
		s.m.Jobs[key] = e
	}
	if err := s.save(); err != nil {
		if had {
			s.m.Jobs[key] = old
		} else {
			delete(s.m.Jobs, key)
		}
		return err
	}
	return nil
}

func (s *manifestStore) get(key string) *jobEntry { return s.m.Jobs[key] }

// save は記録を一時ファイルに書いてから置き換える (途中で止まっても壊れない)。
func (s *manifestStore) save() error {
	b, err := json.MarshalIndent(s.m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, manifestName), append(b, '\n'))
}

// writeFileAtomic と renameFile はテストで失敗を注入するために差し替える。
var (
	writeFileAtomic = writeFileAtomicOS
	renameFile      = os.Rename
)

func writeFileAtomicOS(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sokki-transcribe-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// fileHash は内容の sha256 を返す。ctx が取り消されたら途中でやめる
// (長い動画の読み込み中でも Ctrl-C ですぐ止まるように)。
func fileHash(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// recognitionFingerprint は文字起こしの結果に効く設定 (解決後) のハッシュ。
// これが変わったファイルは、処理済みでも作り直す。
//
// モデルはパスに加えて更新時刻と大きさも含める (同じ場所で入れ替えたときのため)。
// 認識を動かす環境 (Python・whisper-server の実行ファイルと接続先) も含める。
func recognitionFingerprint(cfg config.Config, modelPath string) string {
	v := struct {
		Backend, Model, ModelStamp, Language, FinalStrategy, Prompt string
		Runtime, ServerURL, ServerBin                               string
		Replacements                                                any
		Terms, Keep                                                 any
		SilenceHangover, MinSpeech, MaxSegment                      time.Duration
		SplitSearch, Preroll, VADMinVoiced                          time.Duration
		VADFloorRatio, VADAbsThreshold                              float64
		VADReleaseRatio, VADInitialFloor                            float64
		VADVoicedOnset                                              bool
		Translate, TranslateProvider, TranslateModel                string
		TranslateURL                                                string
		// 既定の pair では空 (追加前に処理したファイルの指紋を変えない)。
		TranslateStrategy string `json:",omitempty"`
		// 既定の chat では空 (追加前に処理したファイルの指紋を変えない)。
		TranslatePromptFormat string `json:",omitempty"`
	}{
		Backend: cfg.Backend, Model: modelPath, ModelStamp: pathStamp(modelPath), Language: cfg.Language,
		FinalStrategy: cfg.FinalStrategy, Prompt: cfg.InitialPrompt, Replacements: cfg.Replacements, Terms: cfg.Terms, Keep: cfg.Keep,
		SilenceHangover: cfg.SilenceHangover, MinSpeech: cfg.MinSpeech, MaxSegment: cfg.MaxSegment,
		SplitSearch: cfg.SplitSearch, Preroll: cfg.Preroll, VADMinVoiced: cfg.VADMinVoiced,
		VADFloorRatio: cfg.VADFloorRatio, VADAbsThreshold: cfg.VADAbsThreshold,
		VADReleaseRatio: cfg.VADReleaseRatio, VADInitialFloor: cfg.VADInitialFloor,
		VADVoicedOnset: cfg.VADVoicedOnset,
	}
	switch cfg.Backend {
	case config.BackendWhisper:
		v.ServerURL, v.ServerBin = cfg.ServerURL, cfg.ServerBin
		if cfg.ServerURL == "" {
			v.Runtime = pathStamp(cfg.ServerBin)
		}
	case config.BackendQwen:
		v.Runtime = cfg.QwenPython + " " + pathStamp(cfg.QwenPython)
	case config.BackendCohere:
		v.Runtime = cfg.CoherePython + " " + pathStamp(cfg.CoherePython)
	}
	if cfg.TranslateMode != "" {
		provider, model, url := cfg.TranslationLLM()
		v.Translate, v.TranslateProvider, v.TranslateModel = cfg.TranslateMode, provider, model
		if provider == config.ProviderOllama {
			v.TranslateURL = url
		}
		if provider == config.ProviderOMLX {
			v.TranslateURL = url // 空なら sokki が起動する oMLX (モデルは固定版)
			if model == "" {
				v.TranslateModel = omlx.ModelID + "@" + omlx.ModelRevision
			}
			if cfg.TranslateModelDir != "" {
				// 自分で取得したモデル。差し替えも検出できるよう、パスと更新時刻を含める。
				v.TranslateModel = model + "@" + cfg.TranslateModelDir + " " + pathStamp(filepath.Join(cfg.TranslateModelDir, "config.json"))
			}
		}
		if cfg.TranslateStrategy != config.TranslateStrategyPair {
			v.TranslateStrategy = cfg.TranslateStrategy
		}
		if f := cfg.TranslatePromptFormat; f != "" && f != config.TranslatePromptChat {
			v.TranslatePromptFormat = f
		}
	}
	return hashJSON(v)
}

// summaryPromptRevision は要約プロンプトの文面のハッシュ (テストで差し替える)。
var summaryPromptRevision = summarizer.PromptRevision

// summaryRewriteRevision は会議全体からの書き直し (summary.final) の文面のハッシュ (テストで差し替える)。
var summaryRewriteRevision = summarizer.RewritePromptRevision

// summaryFingerprint は要約の結果に効く設定のハッシュ。
// プロンプトの文面も含め、文面を変えた版では完了済みの要約を作り直す。
func summaryFingerprint(cfg config.Config) string {
	// Final は最終モデル (summary.final) を使うときだけ入れる。使わない設定の
	// 指紋は従来と同じに保ち、既存の処理済みファイルを作り直さない。
	type finalFP struct {
		Provider, Model, URL string
		Command              []string
		Timeout              time.Duration
		Prompt               string
	}
	v := struct {
		Provider, Model, URL string
		Command              []string
		MaxChars             int
		Prompt               string
		Final                *finalFP `json:",omitempty"`
		// Update は今の話題だけ更新する方式のときだけ入れる (既定の whole では指紋を変えない)。
		Update string `json:",omitempty"`
	}{Provider: cfg.SummaryProvider, Model: cfg.SummaryModel, Command: cfg.SummaryCommand, MaxChars: cfg.SummaryMaxChars,
		Prompt: summaryPromptRevision()}
	if cfg.SummaryUpdate == config.SummaryUpdateTopic {
		v.Update = config.SummaryUpdateTopic + ":" + summarizer.TopicPromptRevision()
	}
	switch cfg.SummaryProvider {
	case config.ProviderOllama:
		v.URL = cfg.OllamaURL
	case config.ProviderOMLX:
		v.URL = cfg.SummaryBaseURL
	}
	if cfg.HasSummaryFinal() {
		provider, model, url := cfg.SummaryFinalLLM()
		v.Final = &finalFP{Provider: provider, Model: model, URL: url, Command: cfg.SummaryFinalCommand, Timeout: cfg.SummaryFinalLimit(),
			Prompt: summaryRewriteRevision()}
	}
	return hashJSON(v)
}

// pathStamp はファイル・ディレクトリの更新時刻と大きさ (無ければ空)。
// ディレクトリ (Cohere・Qwen のモデル等) は中の全ファイルを見る。中の重みを同じ名前で
// 書き換えても、ディレクトリ自身の更新時刻は変わらないため。
func pathStamp(path string) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		return fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
	}
	h := sha256.New()
	stampDir(h, path, "", map[string]bool{}, 0)
	return "dir:" + hex.EncodeToString(h.Sum(nil))
}

// stampDir は dir の中の全ファイルの (相対パス・更新時刻・大きさ) を h に加える。
// シンボリックリンクはルートも中もリンク先をたどる (モデルをリンクで指定したり、
// 取得キャッシュがリンクで並んでいたりするため)。同じ実体を 2 度は見ない。
func stampDir(h io.Writer, dir, rel string, seen map[string]bool, depth int) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || seen[real] || depth > 16 {
		return
	}
	seen[real] = true
	entries, err := os.ReadDir(real)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(real, e.Name())
		r := path.Join(rel, e.Name())
		fi, err := os.Stat(p) // リンク先
		if err != nil {
			continue
		}
		if fi.IsDir() {
			stampDir(h, p, r, seen, depth+1)
			continue
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", r, fi.ModTime().UnixNano(), fi.Size())
	}
}

func hashJSON(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// outputBase は入力ファイル名から成果物のベース名を作る。
func outputBase(source string) string {
	base := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	if base == "" || strings.HasPrefix(base, ".") {
		base = "_" + strings.TrimPrefix(base, ".")
	}
	return base
}

// outputNames は name のジョブが作りうる全ての成果物と作業用ファイルの名前。
// 今回の指定に関わらず全部を見る (後で要約・翻訳を付けて作り直すこともあるため)。
func outputNames(name string) []string {
	var out []string
	for _, base := range []string{name, name + ".partial"} {
		out = append(out,
			base+".txt", base+".srt", base+".ja.txt", base+".translation.jsonl",
			base+".md", base+".history.md", "."+base+".board.json")
	}
	return out
}

// nameFree は name の成果物と作業用ファイルが、owned (記録上このジョブのもの) 以外の
// 既存ファイルと重ならないかを返す。作業用ファイルは処理の最初に消すため、
// 記録に無いもの (利用者が置いた a.partial.txt 等) があれば使えない名前とする。
//
// 作業用ファイルは処理の最初に <name>.partial.* を全て消すので、決まった種類に限らず
// その名前で始まるファイル全部を見る (消す範囲と予約する範囲を同じにする)。
func nameFree(dir, name string, owned []string) bool {
	for _, f := range outputNames(name) {
		if !containsStr(owned, f) && exists(filepath.Join(dir, f)) {
			return false
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if isPartialOf(e.Name(), name+".partial") && !containsStr(owned, e.Name()) {
			return false
		}
	}
	return true
}

// isPartialOf は file が partialBase の作業用ファイル (<base>.* または .<base>.*) かを返す。
func isPartialOf(file, partialBase string) bool {
	return strings.HasPrefix(file, partialBase+".") || strings.HasPrefix(file, "."+partialBase+".")
}

// allocateName は他のジョブや既存のファイルと重ならない成果物名を決める。
// 名前が重なれば -2, -3 … を付ける (既存のファイルは上書きしない)。
// 作業用ファイル (<name>.partial.*) が既にある名前も避ける (処理の最初に消すため)。
// owned はこのジョブが記録上持っているファイルで、重なっても構わない。
func allocateName(dir, base string, taken map[string]bool, owned []string) string {
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		if taken[name] {
			continue
		}
		if nameFree(dir, name, owned) {
			return name
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

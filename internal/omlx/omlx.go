// Package omlx は sokki が管理するローカル LLM サーバー oMLX (github.com/jundot/omlx) の
// 環境 (隔離 Python・翻訳モデル) の準備と、録音中のサーバーの起動・停止を扱う。
//
// oMLX は OpenAI 互換の /v1/chat/completions を提供する Apple Silicon 専用のサーバー。
// 設定・ログ (--base-path) とモデル (--model-dir) はすべて Env.Dir の下に置き、
// 利用者の ~/.omlx には触れない。
package omlx

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/konono/sokki/internal/proc"
)

// requirements は oMLX をコミット固定で入れるための Python 依存。
//
//go:embed requirements.txt
var requirements []byte

// overrides は oMLX の Git 依存を、同じコミットのソースアーカイブに置き換える (uv --override)。
// Git の履歴を取らないので取得量が大きく減り、git も要らない。
//
//go:embed overrides.txt
var overrides []byte

// mlxLMVersion は mlx-lm をアーカイブから入れるときの版。mlx-lm は版を Git の情報
// (setuptools-scm) から決めるため、Git から入れた場合と同じ値を与える。
const mlxLMVersion = "0.32.3.dev8+g0d4d3d04f"

const (
	// Version は requirements.txt で固定している oMLX の版 (表示用)。
	Version = "0.8.7"

	// ModelRepo / ModelRevision は翻訳用モデル (Gemma 4 E2B Instruct, MLX 4bit) の取得元と版。
	ModelRepo     = "mlx-community/gemma-4-e2b-it-4bit"
	ModelRevision = "238767527555cb75a05732a84dff5d6ba0dd6809"
	// ModelID は oMLX がこのモデルに付ける ID (--model-dir 直下のディレクトリ名)。
	ModelID = "gemma-4-e2b-it-4bit"

	markerName = "setup.json"
)

// ErrNotReady は sokki が管理する oMLX 環境がまだ無い (または古い) ことを表す。
var ErrNotReady = errors.New("oMLX の環境がまだ準備されていません")

// Supported は oMLX が動く環境 (macOS の Apple Silicon) かを返す。
func Supported() bool { return runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" }

func unsupportedError() error {
	return fmt.Errorf("oMLX は Apple Silicon の macOS 専用です (この環境: %s/%s)", runtime.GOOS, runtime.GOARCH)
}

// Env は sokki が管理する oMLX 環境の置き場所。
type Env struct {
	Dir string // 例: ~/.local/share/sokki/omlx
}

// DefaultEnv は既定の置き場所 ($XDG_DATA_HOME/sokki/omlx、未設定なら ~/.local/share/sokki/omlx) を返す。
func DefaultEnv() (Env, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Env{}, fmt.Errorf("ホームディレクトリが分かりません: %w", err)
		}
		base = filepath.Join(home, ".local", "share")
	}
	return Env{Dir: filepath.Join(base, "sokki", "omlx")}, nil
}

func (e Env) venv() string { return filepath.Join(e.Dir, "venv") }

// Python は隔離 Python の絶対パス。
func (e Env) Python() string { return filepath.Join(e.venv(), "bin", "python") }

// Bin は oMLX の実行ファイルの絶対パス。
func (e Env) Bin() string { return filepath.Join(e.venv(), "bin", "omlx") }

// Models は oMLX に渡すモデルディレクトリ (--model-dir)。
func (e Env) Models() string { return filepath.Join(e.Dir, "models") }

// Model は翻訳用モデルのディレクトリ。
func (e Env) Model() string { return filepath.Join(e.Models(), ModelID) }

// Home は oMLX の設定・ログ・キャッシュの置き場所 (--base-path)。
func (e Env) Home() string { return filepath.Join(e.Dir, "home") }

type marker struct {
	Requirements  string    `json:"requirements_sha256"`
	ModelRevision string    `json:"model_revision"`
	Created       time.Time `json:"created"`
}

func requirementsHash() string {
	sum := sha256.Sum256(bytes.ReplaceAll(requirements, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// Check は環境が今の sokki の依存・モデルの版で準備済みかを確かめる。
func (e Env) Check() error {
	if !Supported() {
		return unsupportedError()
	}
	data, err := os.ReadFile(filepath.Join(e.Dir, markerName))
	if err != nil {
		return ErrNotReady
	}
	var m marker
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("%w (準備の記録が壊れています)", ErrNotReady)
	}
	if m.Requirements != requirementsHash() || m.ModelRevision != ModelRevision {
		return fmt.Errorf("%w (sokki の更新で oMLX またはモデルの版が変わりました)", ErrNotReady)
	}
	for _, p := range []string{e.Bin(), filepath.Join(e.Model(), "config.json"), filepath.Join(e.Model(), "model.safetensors")} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("%w (%s がありません)", ErrNotReady, p)
		}
	}
	return nil
}

// Setup は隔離 Python に oMLX を入れ、翻訳用モデルを取得し、実際に 1 文訳せることを確かめる。
// 途中で止まった場合は次回やり直す (モデルの取得は続きから)。
func (e Env) Setup(ctx context.Context, out io.Writer) error {
	if !Supported() {
		return unsupportedError()
	}
	if err := os.MkdirAll(e.Dir, 0o755); err != nil {
		return err
	}
	// 記録は最後に書くので、記録が有効なら環境は完全。依存を入れ直すときは venv を作り直す。
	_ = os.Remove(filepath.Join(e.Dir, markerName))
	// venv を作り直す以上サーバーは止まっている前提なので、旧版の共有キャッシュもここで消す。
	if e.removeLegacyCache() {
		fmt.Fprintf(out, "旧版の oMLX キャッシュを削除しました: %s\n", e.legacyCache())
	}
	if err := os.RemoveAll(e.venv()); err != nil {
		return err
	}
	req := filepath.Join(e.Dir, "requirements.txt")
	if err := os.WriteFile(req, requirements, 0o644); err != nil {
		return err
	}

	fmt.Fprintf(out, "[1/3] oMLX %s を入れています: %s\n", Version, e.venv())
	if err := e.createVenv(ctx, out, req); err != nil {
		return err
	}

	fmt.Fprintf(out, "[2/3] 翻訳モデルを取得しています (約 3.6 GB): %s\n", e.Model())
	if err := run(ctx, out, filepath.Join(e.venv(), "bin", "hf"), "download", ModelRepo,
		"--revision", ModelRevision, "--local-dir", e.Model()); err != nil {
		return fmt.Errorf("翻訳モデルを取得できません: %w", err)
	}

	fmt.Fprintln(out, "[3/3] oMLX を起動して、1 文訳せるか確認しています...")
	s, err := e.Start(ctx)
	if err != nil {
		return err
	}
	got, err := s.probe(ctx)
	s.Close()
	if err != nil {
		return fmt.Errorf("準備した oMLX で翻訳できません: %w", err)
	}
	fmt.Fprintf(out, "      確認: \"Thank you for joining today.\" → %q\n", got)

	m, _ := json.Marshal(marker{Requirements: requirementsHash(), ModelRevision: ModelRevision, Created: time.Now()})
	tmp := filepath.Join(e.Dir, markerName+".tmp")
	if err := os.WriteFile(tmp, m, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(e.Dir, markerName)); err != nil {
		return err
	}
	fmt.Fprintln(out, "oMLX の準備ができました。翻訳に使うには translation.provider: omlx を指定します。")
	return nil
}

func (e Env) createVenv(ctx context.Context, out io.Writer, req string) error {
	uv, err := lookUV()
	if err != nil {
		return err
	}
	ovr := filepath.Join(e.Dir, "overrides.txt")
	if err := os.WriteFile(ovr, overrides, 0o644); err != nil {
		return err
	}
	if err := run(ctx, out, uv, "venv", "--python", "3.12", e.venv()); err != nil {
		return fmt.Errorf("Python 環境を作れません: %w", err)
	}
	if err := run(ctx, out, uv, "pip", "install", "--python", e.Python(), "-r", req, "--override", ovr); err != nil {
		return fmt.Errorf("oMLX を入れられません: %w", err)
	}
	return nil
}

func run(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.Env = append(os.Environ(),
		"HF_HUB_DISABLE_TELEMETRY=1",
		"PIP_DISABLE_PIP_VERSION_CHECK=1",
		"PYTHONUTF8=1",
		"SETUPTOOLS_SCM_PRETEND_VERSION_FOR_MLX_LM="+mlxLMVersion,
	)
	return cmd.Run()
}

// Server は sokki が起動した oMLX サーバー。
type Server struct {
	// BaseURL は OpenAI 互換 API の base URL (例: http://127.0.0.1:53012/v1)。
	BaseURL string
	// cacheDir はこのサーバーだけが使う prefix キャッシュの置き場所 (Close で消す)。
	cacheDir string
	// runDir は自分で取得したモデル用に、このサーバーだけが使う設定とモデルの置き場所 (Close で消す)。
	runDir string
	cmd    *exec.Cmd
	stop   context.CancelFunc
	errMu  sync.Mutex
	errBuf strings.Builder
	once   sync.Once
}

// startTimeout は oMLX の起動 (Python と MLX の読み込み) を待つ上限。モデルは最初の要求で読む。
const startTimeout = 90 * time.Second

// Start は空いている loopback のポートで oMLX を起動し、API が応答するまで待つ。
// 準備済みか (Check) は呼び出し側で確かめる。
func (e Env) Start(ctx context.Context) (*Server, error) {
	return e.start(ctx, e.Home(), e.Models())
}

func (e Env) start(ctx context.Context, home, models string) (*Server, error) {
	if !Supported() {
		return nil, unsupportedError()
	}
	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("空きポートを確保できません: %w", err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, err
	}
	// サーバーの寿命は呼び出し側の ctx から切り離し、Close で止める (終了時の翻訳を待てるように)。
	cleanStale(sessionCaches(home))
	cacheDir := filepath.Join(sessionCaches(home), fmt.Sprintf("%d-%d", os.Getpid(), port))
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, err
	}
	procCtx, stop := context.WithCancel(context.Background())
	cmd := proc.Command(procCtx, e.Bin(), "serve",
		"--base-path", home,
		"--model-dir", models,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--log-level", "warning",
		"--paged-ssd-cache-dir", cacheDir,
		"--paged-ssd-cache-max-size", CacheMaxSize)
	cmd.Env = append(os.Environ(), "HF_HUB_DISABLE_TELEMETRY=1", "HF_HUB_OFFLINE=1", "PYTHONUTF8=1")
	s := &Server{BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", port), cacheDir: cacheDir, cmd: cmd, stop: stop}
	cmd.Stdout = io.Discard
	cmd.Stderr = (*serverLog)(s)
	if err := cmd.Start(); err != nil {
		stop()
		_ = os.RemoveAll(cacheDir)
		return nil, fmt.Errorf("oMLX を起動できません: %w\n対処: sokki setup --omlx を実行してください", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	if err := s.waitReady(ctx, exited); err != nil {
		s.Close()
		return nil, fmt.Errorf("oMLX が起動しませんでした: %w\n%s", err, s.stderrTail())
	}
	return s, nil
}

type serverLog Server

func (l *serverLog) Write(p []byte) (int, error) {
	l.errMu.Lock()
	defer l.errMu.Unlock()
	l.errBuf.Write(p)
	if l.errBuf.Len() > 64<<10 {
		tail := l.errBuf.String()[l.errBuf.Len()-8<<10:]
		l.errBuf.Reset()
		l.errBuf.WriteString(tail)
	}
	return len(p), nil
}

func (s *Server) stderrTail() string {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	t := strings.TrimSpace(s.errBuf.String())
	if len(t) > 2000 {
		t = t[len(t)-2000:]
	}
	return t
}

func httpClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (s *Server) waitReady(ctx context.Context, exited <-chan struct{}) error {
	deadline := time.Now().Add(startTimeout)
	c := httpClient()
	c.Timeout = 2 * time.Second
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL+"/models", nil)
		if resp, err := c.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-exited:
			return errors.New("oMLX が終了しました")
		case <-time.After(300 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%v 待っても応答しません", startTimeout)
		}
	}
}

// probe は翻訳用モデルで短い英文を訳す (setup の動作確認)。
func (s *Server) probe(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"model": ModelID, "stream": false, "temperature": 0, "max_tokens": 64,
		"reasoning_effort": "none", "chat_template_kwargs": map[string]any{"enable_thinking": false},
		"messages": []map[string]string{
			{"role": "system", "content": "Translate the English into Japanese. Return only the Japanese translation."},
			{"role": "user", "content": "Thank you for joining today."},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &r); err != nil || len(r.Choices) == 0 {
		return "", fmt.Errorf("応答を読めません: %s", strings.TrimSpace(string(data)))
	}
	got := strings.TrimSpace(r.Choices[0].Message.Content)
	if got == "" {
		return "", errors.New("訳文が空です")
	}
	return got, nil
}

// Close はサーバーを process group ごと止める。何度呼んでもよい。
func (s *Server) Close() {
	s.once.Do(func() {
		proc.Terminate(s.cmd)
		s.stop()
		// 会議の内容から作った KV キャッシュを残さない (サーバーは止まっている)。
		if s.cacheDir != "" {
			_ = os.RemoveAll(s.cacheDir)
		}
		if s.runDir != "" {
			_ = os.RemoveAll(s.runDir)
		}
	})
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// CacheMaxSize は 1 つのサーバーの prefix キャッシュ (SSD) の上限。
// oMLX の既定 ("auto") はディスクの空きの半分まで使うため、必ず指定する。
// 同じ会議の中で繰り返す system プロンプトや、伸びていく要約の入力の再計算を省く。
const CacheMaxSize = "4GB"

// sessionCaches はサーバーごとのキャッシュ置き場の親。名前は "<sokki の pid>-<port>"。
func sessionCaches(home string) string { return filepath.Join(home, "session-cache") }

func (e Env) sessionCaches() string { return sessionCaches(e.Home()) }

// legacyCache は oMLX の既定のキャッシュ置き場。キャッシュをサーバーごとに置く前の
// 版の sokki が、上限なし (ディスクの空きの半分まで) で使っていた。
func (e Env) legacyCache() string { return filepath.Join(e.Home(), "cache") }

// removeLegacyCache は旧版のキャッシュを消し、あったかを返す。旧版の sokki が
// 同じ oMLX を動かしている間は使われているので、起動時には消さず Setup だけで消す。
func (e Env) removeLegacyCache() bool {
	if _, err := os.Stat(e.legacyCache()); err != nil {
		return false
	}
	return os.RemoveAll(e.legacyCache()) == nil
}

// cleanCaches は前の実行が残したサーバーごとのキャッシュを消す: 起動した sokki が
// もう動いていない置き場 (異常終了などで残ったもの)。動いている sokki (自分を含む) の
// 置き場には触れない。pid が再利用されていれば、その置き場は次の機会まで残る。
func (e Env) cleanCaches() { cleanStale(e.sessionCaches()) }

// cleanStale は dir の下の "<pid>-..." のうち、その pid の sokki がもう動いていないものを消す。
func cleanStale(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		pidPart, _, _ := strings.Cut(ent.Name(), "-")
		// 自分 (並べて起動したサーバーはそれぞれの Close で消す) や、動いている別の sokki のもの。
		if pid, err := strconv.Atoi(pidPart); err == nil && (pid == os.Getpid() || processAlive(pid)) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, ent.Name()))
	}
}

// processAlive は pid のプロセスが存在するかを返す (oMLX は macOS 専用)。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

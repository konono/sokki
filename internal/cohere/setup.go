package cohere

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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// requirements は Cohere worker 用の Python 依存 (バージョン固定)。
//
//go:embed requirements.txt
var requirements []byte

const (
	// ModelRepo / ModelRevision は sokki で評価したモデルの取得元と版。
	ModelRepo     = "CohereLabs/cohere-transcribe-2.0"
	ModelRevision = "48365bd792a8542f8a833ee468c261106a9dc80d"

	markerName = "setup.json"
)

// ErrNotReady は sokki が管理する Cohere 環境がまだ無い (または古い) ことを表す。
var ErrNotReady = errors.New("Cohere の環境がまだ準備されていません")

// Env は sokki が管理する Cohere 環境 (隔離 Python とモデル) の置き場所。
type Env struct {
	Dir string // 例: ~/.local/share/sokki/cohere
}

// DefaultEnv は既定の置き場所を返す。
// macOS: $XDG_DATA_HOME/sokki/cohere (未設定なら ~/.local/share/sokki/cohere)。
// Windows: %LOCALAPPDATA%\sokki\cohere。
func DefaultEnv() (Env, error) {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return Env{}, errors.New("LOCALAPPDATA が設定されていません")
		}
		return Env{Dir: filepath.Join(base, "sokki", "cohere")}, nil
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Env{}, fmt.Errorf("ホームディレクトリが分かりません: %w", err)
		}
		base = filepath.Join(home, ".local", "share")
	}
	return Env{Dir: filepath.Join(base, "sokki", "cohere")}, nil
}

func (e Env) venv() string { return filepath.Join(e.Dir, "venv") }

// venvBin は仮想環境内の実行ファイルのパス (Windows は Scripts\<name>.exe)。
func (e Env) venvBin(name string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(e.venv(), "Scripts", name+".exe")
	}
	return filepath.Join(e.venv(), "bin", name)
}

// Python は隔離 Python の絶対パス。
func (e Env) Python() string { return e.venvBin("python") }

// FFmpeg は sokki setup が用意した ffmpeg の絶対パス (imageio-ffmpeg の静的ビルドへのリンク)。
func (e Env) FFmpeg() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(e.Dir, "bin", "ffmpeg.exe")
	}
	return filepath.Join(e.Dir, "bin", "ffmpeg")
}

// Model はモデルディレクトリの絶対パス。
func (e Env) Model() string { return filepath.Join(e.Dir, "model") }

type marker struct {
	Requirements  string    `json:"requirements_sha256"`
	ModelRevision string    `json:"model_revision"`
	Created       time.Time `json:"created"`
}

// requirementsHash は依存の版の指紋。Windows の git が改行を CRLF にして取り出した
// ソースからビルドしても同じ値になるよう、改行の違いは無視する。
func requirementsHash() string {
	sum := sha256.Sum256(bytes.ReplaceAll(requirements, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// Check は環境が今の sokki の依存・モデルの版で準備済みかを確かめる。
// 準備が無い・途中で止まった・版が古い場合は ErrNotReady を包んだエラーを返す。
func (e Env) Check() error {
	data, err := os.ReadFile(filepath.Join(e.Dir, markerName))
	if err != nil {
		return ErrNotReady
	}
	var m marker
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("%w (準備の記録が壊れています)", ErrNotReady)
	}
	if m.Requirements != requirementsHash() || m.ModelRevision != ModelRevision {
		return fmt.Errorf("%w (sokki の更新で依存またはモデルの版が変わりました)", ErrNotReady)
	}
	for _, p := range []string{e.Python(), e.FFmpeg(), filepath.Join(e.Model(), "config.json"), filepath.Join(e.Model(), "model.safetensors")} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("%w (%s がありません)", ErrNotReady, p)
		}
	}
	return nil
}

// Setup は隔離 Python を作って依存を入れ、モデルを取得し、実際に読み込めることを確かめる。
//
// Python 3.12 は uv があれば uv で用意し (未導入でも uv が取得する)、無ければ
// python3.12 を探す。途中で止まった場合は次回やり直す (モデルの取得は続きから)。
func (e Env) Setup(ctx context.Context, out io.Writer) error {
	if err := os.MkdirAll(e.Dir, 0o755); err != nil {
		return err
	}
	// 依存の版が変わった・途中で止まった環境は作り直す (記録は最後に書くので、記録が
	// 有効なら環境は完全)。モデルは版を固定しているので残し、取得は続きから行う。
	_ = os.Remove(filepath.Join(e.Dir, markerName))
	if err := os.RemoveAll(e.venv()); err != nil {
		return err
	}

	req := filepath.Join(e.Dir, "requirements.txt")
	if err := os.WriteFile(req, requirements, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "[1/3] Python 環境を作成しています: %s\n", e.venv())
	if err := e.createVenv(ctx, out, req); err != nil {
		return err
	}

	if err := e.linkFFmpeg(ctx); err != nil {
		return err
	}

	fmt.Fprintf(out, "[2/3] モデルを取得しています (約 4 GB): %s\n", e.Model())
	if err := run(ctx, out, e.venvBin("hf"), "download", ModelRepo,
		"--revision", ModelRevision, "--local-dir", e.Model(), "--exclude", "assets/*"); err != nil {
		return fmt.Errorf("モデルを取得できません: %w", err)
	}

	fmt.Fprintln(out, "[3/3] モデルを読み込んで確認しています...")
	c, err := Start(ctx, Options{Python: e.Python(), ModelPath: e.Model(), Language: "ja"})
	if err != nil {
		return fmt.Errorf("準備した環境でモデルを読み込めません: %w", err)
	}
	c.Close()

	m, _ := json.Marshal(marker{Requirements: requirementsHash(), ModelRevision: ModelRevision, Created: time.Now()})
	tmp := filepath.Join(e.Dir, markerName+".tmp")
	if err := os.WriteFile(tmp, m, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(e.Dir, markerName)); err != nil {
		return err
	}
	fmt.Fprintln(out, "Cohere の準備ができました。")
	return nil
}

// linkFFmpeg は imageio-ffmpeg が同梱する ffmpeg を Dir/bin/ffmpeg から使えるようにする。
// PATH に ffmpeg が無い環境でも、録音 (avfoundation) とファイルの読込に使える。
func (e Env) linkFFmpeg(ctx context.Context) error {
	var buf strings.Builder
	cmd := exec.CommandContext(ctx, e.Python(), "-c", "import imageio_ffmpeg; print(imageio_ffmpeg.get_ffmpeg_exe())")
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8") // 日本語のユーザー名を含むパス
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg の場所を取得できません: %w", err)
	}
	src := strings.TrimSpace(buf.String())
	if src == "" {
		return errors.New("ffmpeg の場所を取得できません")
	}
	dst := e.FFmpeg()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)
	if runtime.GOOS == "windows" {
		// Windows ではシンボリックリンクに権限が要るので、実体をコピーする。
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o755)
	}
	return os.Symlink(src, dst)
}

func (e Env) createVenv(ctx context.Context, out io.Writer, req string) error {
	if uv, err := exec.LookPath("uv"); err == nil {
		if err := run(ctx, out, uv, "venv", "--python", "3.12", e.venv()); err != nil {
			return fmt.Errorf("Python 環境を作れません: %w", err)
		}
		if err := run(ctx, out, uv, "pip", "install", "--python", e.Python(), "-r", req); err != nil {
			return fmt.Errorf("依存を入れられません: %w", err)
		}
		return nil
	}
	python := findPython312()
	if python == "" {
		return errors.New("Python 3.12 が見つかりません。\n" + installUVHint())
	}
	if err := run(ctx, out, python, "-m", "venv", e.venv()); err != nil {
		return fmt.Errorf("Python 環境を作れません: %w", err)
	}
	if err := run(ctx, out, e.Python(), "-m", "pip", "install", "-r", req); err != nil {
		return fmt.Errorf("依存を入れられません: %w", err)
	}
	return nil
}

// installUVHint は uv も Python 3.12 も無いときの対処。
func installUVHint() string {
	if runtime.GOOS == "windows" {
		return "対処: winget install --id=astral-sh.uv -e (Python も自動で用意します) を実行し、ターミナルを開き直してからもう一度起動してください"
	}
	return "対処: brew install uv (推奨。Python も自動で用意します) または brew install python@3.12 を実行してから、もう一度起動してください"
}

// findPython312 は uv が無いときに使う Python 3.12 を探す (Windows は uv を前提にする)。
func findPython312() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	if p, err := exec.LookPath("python3.12"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/python3.12", "/usr/local/bin/python3.12"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func run(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.Env = append(os.Environ(),
		"HF_HUB_DISABLE_TELEMETRY=1",
		"PIP_DISABLE_PIP_VERSION_CHECK=1",
		"PYTHONUTF8=1",
	)
	return cmd.Run()
}

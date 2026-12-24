package omlx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// Model is a model the user obtained themselves (translation.model_dir) that
// sokki serves on its own oMLX. sokki never downloads or bundles it.
type Model struct {
	// Dir is the model directory (absolute path, with config.json).
	Dir string
	// TrustRemoteCode lets oMLX run the Python code shipped with the model.
	// PLaMo Translate needs it.
	TrustRemoteCode bool
}

// ID is the id oMLX gives the model (the directory name).
func (m Model) ID() string { return filepath.Base(m.Dir) }

// numbaVersion is the numba that PLaMo Translate's model code imports. It is
// installed into the managed venv only on request (sokki setup --omlx --plamo).
const numbaVersion = "0.63.1"

// userModels is the parent of the per-server directories for user models.
// Each server gets its own --model-dir (one symlink) and --base-path (settings,
// logs, cache), named "<sokki pid>-<random>" and removed on Close, so servers
// started side by side never swap each other's model or trust_remote_code, and
// trust_remote_code never applies to the managed Gemma (Env.Home).
func (e Env) userModels() string { return filepath.Join(e.Dir, "user-models") }

// CheckModel checks that the managed oMLX is ready and the user model exists.
// needNumba is for PLaMo Translate, whose model code imports numba.
func (e Env) CheckModel(m Model, needNumba bool) error {
	if err := e.Check(); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "config.json")); err != nil {
		return fmt.Errorf("モデルが見つかりません (%s に config.json がありません)", m.Dir)
	}
	if needNumba && !e.hasNumba() {
		return fmt.Errorf("%w (PLaMo Translate に必要な numba が oMLX の環境にありません)\n対処: sokki setup --omlx --plamo を実行してください", ErrNotReady)
	}
	return nil
}

func (e Env) hasNumba() bool {
	matches, _ := filepath.Glob(filepath.Join(e.venv(), "lib", "python*", "site-packages", "numba", "__init__.py"))
	return len(matches) > 0
}

// SetupPLaMo adds numba to the managed venv for PLaMo Translate. It does not
// download PLaMo: the user obtains the model under its own license.
func (e Env) SetupPLaMo(ctx context.Context, out io.Writer) error {
	if err := e.Check(); err != nil {
		return err
	}
	if e.hasNumba() {
		fmt.Fprintf(out, "PLaMo Translate 用の numba は準備済みです: %s\n", e.venv())
		return nil
	}
	uv, err := lookUV()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "PLaMo Translate 用に numba %s を入れています: %s\n", numbaVersion, e.venv())
	if err := run(ctx, out, uv, "pip", "install", "--python", e.Python(), "numba=="+numbaVersion); err != nil {
		return fmt.Errorf("numba を入れられません: %w", err)
	}
	fmt.Fprintln(out, "numba を入れました。PLaMo のモデルは各自で取得し、translation.model_dir に指定してください。")
	return nil
}

// StartModel starts oMLX on a free loopback port serving only the user model.
func (e Env) StartModel(ctx context.Context, m Model) (*Server, error) {
	run, err := e.prepareRun(m)
	if err != nil {
		return nil, err
	}
	s, err := e.start(ctx, filepath.Join(run, "home"), filepath.Join(run, "models"))
	if err != nil {
		_ = os.RemoveAll(run)
		return nil, err
	}
	s.runDir = run
	return s, nil
}

// prepareRun makes this server's own directory: a symlink to the model under
// models/, and trust_remote_code for it in home/model_settings.json.
func (e Env) prepareRun(m Model) (string, error) {
	if !filepath.IsAbs(m.Dir) {
		return "", fmt.Errorf("モデルのディレクトリは絶対パスで指定してください: %s", m.Dir)
	}
	if err := os.MkdirAll(e.userModels(), 0o755); err != nil {
		return "", err
	}
	// Directories left by a sokki that is no longer running (crash, kill -9).
	cleanStale(e.userModels())
	run, err := os.MkdirTemp(e.userModels(), fmt.Sprintf("%d-", os.Getpid()))
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		_ = os.RemoveAll(run)
		return "", err
	}
	for _, d := range []string{"home", "models"} {
		if err := os.MkdirAll(filepath.Join(run, d), 0o755); err != nil {
			return fail(err)
		}
	}
	if err := os.Symlink(m.Dir, filepath.Join(run, "models", m.ID())); err != nil {
		return fail(fmt.Errorf("モデルのリンクを作れません: %w", err))
	}
	if err := writeModelSettings(filepath.Join(run, "home", "model_settings.json"), m.ID(), m.TrustRemoteCode); err != nil {
		return fail(err)
	}
	return run, nil
}

// settingsVersion is oMLX's model_settings.json format (omlx/model_settings.py).
const settingsVersion = 4

// writeModelSettings writes oMLX's model_settings.json for the one model. oMLX
// fills omitted fields with its defaults.
func writeModelSettings(path, id string, trust bool) error {
	doc := map[string]any{"version": settingsVersion,
		"models": map[string]any{id: map[string]any{"trust_remote_code": trust}}}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func lookUV() (string, error) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		return "", errors.New("uv が見つかりません。\n対処: brew install uv を実行してから、もう一度実行してください")
	}
	return uv, nil
}

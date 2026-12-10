package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/glossary"
	"github.com/konono/sokki/internal/mcp"
	"github.com/konono/sokki/internal/panecom"
	"github.com/konono/sokki/internal/session"
	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/version"
	"testing"
)

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error
	buildOut  []byte
)

// buildSokki は被テスト用のバイナリを作る。
//
// パッケージ全体で 1 回だけビルドする。テストごとにビルドすると
// `go test -race ./...` で他パッケージと資源を奪い合い、
// テスト全体がタイムアウトする。
func buildSokki(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sokki-bin")
		if err != nil {
			buildErr = err
			return
		}
		bin := filepath.Join(dir, "sokki")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		buildOut, buildErr = exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
		if buildErr == nil {
			builtBin = bin
		}
	})
	if buildErr != nil {
		t.Fatalf("ビルド失敗: %v\n%s", buildErr, buildOut)
	}
	return builtBin
}

// runSokki は環境変数 HOME を差し替えて sokki を実行する。
// 音声キャプチャは開始しない経路だけを対象にする。
func runSokki(t *testing.T, bin, home string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), homeEnv(home)...)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("実行失敗: %v\n%s", err, out)
	}
	return string(out), code
}

// 壊れた設定ファイルを置いたホームを用意する。
func homeWithBrokenConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "sokki")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "capture:\n  bogus: 1\n  device: \"\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

// fakeFFmpeg はデバイス一覧だけを返す。実機の ffmpeg や音声デバイスに依存しない。
func fakeFFmpeg(t *testing.T) string {
	t.Helper()
	// テストのバイナリ自身を ffmpeg の代役にする (TestMain が SOKKI_FAKE_FFMPEG を見て
	// デバイス一覧を出す)。sh スクリプトと違い Windows でも動く。
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOKKI_FAKE_FFMPEG", "1")
	return self
}

// runFakeFFmpeg は ffmpeg -list_devices と同じ形の一覧を stderr に出して失敗する
// (本物も入力が無いので非 0 で終わる)。
func runFakeFFmpeg() {
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, `[dshow @ 0000] "Conference Output" (audio)`)
		fmt.Fprintln(os.Stderr, `[dshow @ 0000] "BlackHole 2ch" (audio)`)
	} else {
		fmt.Fprintln(os.Stderr, "AVFoundation audio devices:")
		fmt.Fprintln(os.Stderr, "[0] Conference Output")
		fmt.Fprintln(os.Stderr, "[1] BlackHole 2ch")
	}
	os.Exit(1)
}

func TestVersionBeforeConfigAndCapture(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	for _, args := range [][]string{
		{"version"},
		{"--version"},
		{"--config", filepath.Join(home, "missing.yaml"), "--version"},
	} {
		out, code := runSokki(t, bin, home, args...)
		if code != 0 || out != "sokki "+version.Version+"\n" {
			t.Errorf("args=%q exit=%d output=%q", args, code, out)
		}
	}
}

func TestListShowsDeviceNames(t *testing.T) {
	bin := buildSokki(t)
	out, code := runSokki(t, bin, t.TempDir(), "list", "--ffmpeg", fakeFFmpeg(t))
	if code != 0 {
		t.Fatalf("exit=%d\n%s", code, out)
	}
	for _, want := range []string{"capture.device", "capture:", "device:", "sokki --device"} {
		if !strings.Contains(out, want) {
			t.Errorf("出力に %q が無い:\n%s", want, out)
		}
	}
}

// 設定ファイルが壊れていても list は動くこと (名前を調べて直せるように)。
func TestListWorksWithBrokenConfig(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)

	out, code := runSokki(t, bin, home, "list", "--ffmpeg", fakeFFmpeg(t))
	if code != 0 {
		t.Fatalf("壊れた設定で list が失敗した: exit=%d\n%s", code, out)
	}
	if !strings.Contains(out, "capture.device") {
		t.Errorf("デバイス一覧が出ていない:\n%s", out)
	}
	// 設定ファイルのエラーに巻き込まれていないこと。
	if strings.Contains(out, "設定ファイルの内容が不正です") {
		t.Errorf("list が設定ファイルを読んでしまっている:\n%s", out)
	}
}

// --config で壊れた設定を明示しても list は影響を受けないこと。
func TestListIgnoresExplicitConfigFlag(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	broken := filepath.Join(home, ".config", "sokki", "config.yaml")

	out, code := runSokki(t, bin, home, "list", "--config", broken)
	// --config は list のフラグではないため、未知フラグとして終了してもよいが、
	// 設定ファイルの解析エラーで落ちてはいけない。
	if strings.Contains(out, "設定ファイルの内容が不正です") {
		t.Errorf("list が設定ファイルを解析した (exit=%d):\n%s", code, out)
	}
}

// 同じ壊れた設定でも、通常実行はきちんとエラーで止まること (対比)。
func TestNormalRunFailsOnBrokenConfig(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)

	out, code := runSokki(t, bin, home, "--device", "ZZZ_NO_SUCH_DEVICE")
	if code == 0 {
		t.Fatalf("壊れた設定で正常終了した:\n%s", out)
	}
	if !strings.Contains(out, "設定ファイルの内容が不正です") {
		t.Errorf("設定エラーが報告されていない:\n%s", out)
	}
}

// --list-devices は互換のため残し、list と同じ出力になること。
func TestListDevicesFlagStillWorks(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	ffmpeg := fakeFFmpeg(t)

	flagOut, flagCode := runSokki(t, bin, home, "--list-devices", "--ffmpeg", ffmpeg)
	subOut, subCode := runSokki(t, bin, home, "list", "--ffmpeg", ffmpeg)
	if flagCode != 0 || subCode != 0 {
		t.Fatalf("exit: --list-devices=%d list=%d", flagCode, subCode)
	}
	// 2 回の列挙の間にデバイスが抜き差しされると名前の集合は変わりうるので、
	// 同じ経路を通っていることを示す安定部分で比較する。
	for _, want := range []string{
		"音声入力デバイス一覧 (capture.device に指定できる名前):",
		"設定ファイル (~/.config/sokki/config.yaml) に書く場合:",
		"capture:",
		"sokki --device",
	} {
		if !strings.Contains(flagOut, want) {
			t.Errorf("--list-devices の出力に %q が無い:\n%s", want, flagOut)
		}
		if !strings.Contains(subOut, want) {
			t.Errorf("list の出力に %q が無い:\n%s", want, subOut)
		}
	}
}

// --list-devices も壊れた設定に影響されないこと。
func TestListDevicesFlagWorksWithBrokenConfig(t *testing.T) {
	bin := buildSokki(t)
	out, code := runSokki(t, bin, homeWithBrokenConfig(t), "--list-devices", "--ffmpeg", fakeFFmpeg(t))
	if code != 0 {
		t.Fatalf("壊れた設定で --list-devices が失敗した: exit=%d\n%s", code, out)
	}
	if strings.Contains(out, "設定ファイルの内容が不正です") {
		t.Errorf("--list-devices が設定ファイルを読んでしまっている:\n%s", out)
	}
}

// list は設定ファイルもモデルも読まないので、モデルが無くても動くこと。
func TestListDoesNotRequireModel(t *testing.T) {
	bin := buildSokki(t)
	// モデルの既定探索先が存在しないホームで実行する。
	out, code := runSokki(t, bin, t.TempDir(), "list", "--ffmpeg", fakeFFmpeg(t))
	if code != 0 {
		t.Fatalf("モデル無しで list が失敗した: exit=%d\n%s", code, out)
	}
	if strings.Contains(out, "モデルが見つかりません") {
		t.Errorf("list がモデルを要求している:\n%s", out)
	}
}

// ヘルプに list の案内があること。
func TestUsageMentionsListSubcommand(t *testing.T) {
	bin := buildSokki(t)
	out, _ := runSokki(t, bin, t.TempDir(), "--help")
	if !strings.Contains(out, "sokki list") {
		t.Errorf("ヘルプに `sokki list` の案内が無い:\n%s", out)
	}
}

// TestMain は共有ビルド成果物を後片付けする。
func TestMain(m *testing.M) {
	if os.Getenv("SOKKI_FAKE_FFMPEG") == "1" {
		runFakeFFmpeg()
	}
	code := m.Run()
	if builtBin != "" {
		_ = os.RemoveAll(filepath.Dir(builtBin))
	}
	os.Exit(code)
}

// --- sokki mcp (AI 連携) ---

// runSokkiStdin は標準入力を与えて sokki を実行する。
func runSokkiStdin(t *testing.T, bin, home, stdin string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), homeEnv(home)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("実行失敗: %v\n%s", err, out)
	}
	return string(out), code
}

// `sokki mcp` が MCP の初期化とツール一覧に応答すること。
// 音声デバイスは開かない。
func TestMCPRespondsToInitializeAndToolsList(t *testing.T) {
	bin := buildSokki(t)
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"

	out, code := runSokkiStdin(t, bin, t.TempDir(), in, "mcp")
	if code != 0 {
		t.Fatalf("exit=%d\n%s", code, out)
	}
	for _, want := range []string{
		`"serverInfo"`, `"sokki"`,
		"start_or_attach", "get_status", "read_transcript",
		"read_context", "publish_summary", "stop_session",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("応答に %q が無い:\n%s", want, out)
		}
	}
}

// 多重化セッションの外では、start_or_attach が音声デバイスを開かずに失敗すること。
func TestMCPStartRefusesWithoutPanecom(t *testing.T) {
	bin := buildSokki(t)
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"start_or_attach","arguments":{}}}` + "\n"

	cmd := exec.Command(bin, "mcp")
	// Zellij / tmux の外を再現する。
	env := []string{}
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "ZELLIJ") || strings.HasPrefix(e, "TMUX") {
			continue
		}
		env = append(env, e)
	}
	cmd.Env = append(append(env, homeEnv(t.TempDir())...), "SOKKI_DISABLE_PARENT_MUX=1")
	cmd.Stdin = strings.NewReader(in)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatalf("実行失敗: %v\n%s", err, out)
		}
	}
	text := string(out)
	if !strings.Contains(text, "isError") || !strings.Contains(text, "true") {
		t.Errorf("エラーとして返っていない:\n%s", text)
	}
	if !strings.Contains(text, "panecom") {
		t.Errorf("panecom が理由として示されていない:\n%s", text)
	}
	// 音声デバイスを開いていないことを明示すること。
	if !strings.Contains(text, "音声デバイス") {
		t.Errorf("デバイスを開いていない旨が無い:\n%s", text)
	}
}

// 接続 (標準入力) が閉じても、エラー終了しないこと。
// 録音プロセスは別 pane で動くため、この終了では止まらない。
func TestMCPExitsCleanlyOnEOF(t *testing.T) {
	bin := buildSokki(t)
	out, code := runSokkiStdin(t, bin, t.TempDir(), "", "mcp")
	if code != 0 {
		t.Fatalf("EOF で異常終了した: exit=%d\n%s", code, out)
	}
}

// ヘルプに mcp サブコマンドの案内があること。
func TestUsageMentionsMCPSubcommand(t *testing.T) {
	bin := buildSokki(t)
	out, _ := runSokki(t, bin, t.TempDir(), "--help")
	if !strings.Contains(out, "sokki mcp") {
		t.Errorf("ヘルプに `sokki mcp` の案内が無い:\n%s", out)
	}
}

// `sokki mcp --help` が使い方を示すこと。
func TestMCPHelp(t *testing.T) {
	bin := buildSokki(t)
	out, _ := runSokki(t, bin, t.TempDir(), "mcp", "--help")
	for _, want := range []string{"stdio", "音声デバイスは開きません", "録音は"} {
		if !strings.Contains(out, want) {
			t.Errorf("ヘルプに %q が無い:\n%s", want, out)
		}
	}
}

// --- 起動前の失敗がセッション記録に残ること (REVIEW.md [P1]) ---

// stateDirFor は HOME 配下のセッション記録ディレクトリを返す。
func stateDirFor(home string) string {
	return filepath.Join(home, ".local", "state", "sokki", "sessions")
}

// readSessionRecord は会議 ID の記録を読む (JSON をそのまま map で)。
func readSessionRecord(t *testing.T, home, id string) map[string]any {
	t.Helper()
	path := filepath.Join(stateDirFor(home), id+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		entries, _ := os.ReadDir(stateDirFor(home))
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("セッション記録が無い (%s)。存在するのは %v", path, names)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("記録を解釈できない: %v\n%s", err, data)
	}
	return m
}

// モデル不在で終了した場合も、原因付きの failed 記録が残ること。
// 音声デバイスは開かない (モデル解決の段階で失敗する)。
func TestFailedBeforeCaptureIsRecorded(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	const id = "review-missing-model"

	out, code := runSokki(t, bin, home,
		"--pane-role", "sokki",
		"--session-id", id,
		"--backend", "whisper",
		"--model", filepath.Join(t.TempDir(), "does-not-exist.bin"))
	if code == 0 {
		t.Fatalf("モデル不在で成功した:\n%s", out)
	}

	rec := readSessionRecord(t, home, id)
	if rec["state"] != "failed" {
		t.Errorf("状態 = %v, want failed\n%+v", rec["state"], rec)
	}
	msg, _ := rec["error"].(string)
	if !strings.Contains(msg, "モデルが見つかりません") {
		t.Errorf("原因が残っていない: %q", msg)
	}
	if rec["pane_role"] != "sokki" {
		t.Errorf("pane role が残っていない: %+v", rec)
	}
}

// デバイス不在で終了した場合も failed として残ること。
func TestFailedDeviceIsRecorded(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	const id = "review-missing-device"

	// モデルは存在するダミーを渡し、デバイス解決で失敗させる。
	model := filepath.Join(t.TempDir(), "dummy.bin")
	if err := os.WriteFile(model, []byte("ggml"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runSokki(t, bin, home,
		"--pane-role", "sokki",
		"--session-id", id,
		"--backend", "whisper",
		"--model", model,
		"--ffmpeg", fakeFFmpeg(t),
		"--device", "ZZZ_NO_SUCH_DEVICE_FOR_TEST")
	if code == 0 {
		t.Fatalf("デバイス不在で成功した:\n%s", out)
	}

	rec := readSessionRecord(t, home, id)
	if rec["state"] != "failed" {
		t.Errorf("状態 = %v, want failed\n%+v", rec["state"], rec)
	}
	msg, _ := rec["error"].(string)
	if !strings.Contains(msg, "見つかりません") {
		t.Errorf("原因が残っていない: %q", msg)
	}
}

// 外部 URL 指定のような起動前エラーも failed として残ること。
func TestFailedServerURLIsRecorded(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	const id = "review-bad-url"

	_, code := runSokki(t, bin, home,
		"--pane-role", "sokki",
		"--session-id", id,
		"--server-url", "https://api.openai.com")
	if code == 0 {
		t.Fatal("外部 URL が許可された")
	}
	rec := readSessionRecord(t, home, id)
	if rec["state"] != "failed" {
		t.Errorf("状態 = %v, want failed", rec["state"])
	}
}

// AI 連携を使わない手動実行では、セッション記録を作らないこと。
func TestManualRunDoesNotCreateSessionRecord(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()

	runSokki(t, bin, home, "--device", "ZZZ_NO_SUCH_DEVICE_FOR_TEST")

	if entries, err := os.ReadDir(stateDirFor(home)); err == nil && len(entries) > 0 {
		t.Errorf("手動実行で記録が作られた: %d 件", len(entries))
	}
}

// 設定ファイルのエラーも failed 記録に残ること (Run より前の失敗)。
func TestFailedConfigIsRecorded(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	const id = "review-bad-config"

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("capture:\n  devicce: \"X\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runSokki(t, bin, home,
		"--pane-role", "sokki", "--session-id", id, "--config", bad)
	if code == 0 {
		t.Fatalf("不正な設定で成功した:\n%s", out)
	}

	rec := readSessionRecord(t, home, id)
	if rec["state"] != "failed" {
		t.Errorf("状態 = %v, want failed\n%+v", rec["state"], rec)
	}
	msg, _ := rec["error"].(string)
	if !strings.Contains(msg, "設定ファイル") {
		t.Errorf("原因が残っていない: %q", msg)
	}
}

// 設定エラーでも、手動実行なら記録を作らないこと。
func TestManualConfigErrorDoesNotRecord(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("nope: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runSokki(t, bin, home, "--config", bad)
	if entries, err := os.ReadDir(stateDirFor(home)); err == nil && len(entries) > 0 {
		t.Errorf("手動実行で記録が作られた: %d 件", len(entries))
	}
}

// 起動前に失敗した場合、記録に mux セッションも残ること
// (AI が所属を確認できるように)。
func TestFailedRecordKeepsMuxSession(t *testing.T) {
	skipWithoutMux(t)
	bin := buildSokki(t)
	home := t.TempDir()
	const id = "review-mux-on-failure"

	cmd := exec.Command(bin, "--pane-role", "sokki", "--session-id", id,
		"--model", filepath.Join(t.TempDir(), "none.bin"))
	cmd.Env = append(append(os.Environ(), homeEnv(home)...), "ZELLIJ_SESSION_NAME=itest-mux", "TMUX=")
	_ = cmd.Run()

	rec := readSessionRecord(t, home, id)
	if rec["mux_session"] != "zellij:itest-mux" {
		t.Errorf("mux セッションが残っていない: %+v", rec["mux_session"])
	}
}

// --- 実 CLI の起動失敗が launcher の応答まで届くこと (REVIEW.md [P1]) ---

// mockPanecomRunning は send されたコマンドを実際に実行する模擬 panecom。
// 実 pane は開かず、sh でバックグラウンド実行する。
func mockPanecomRunning(t *testing.T, home string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "panecom")
	script := `#!/bin/sh
d="$(dirname "$0")"
case "$1" in
  whoami)  echo developer ;;
  resolve) echo terminal_9 ;;
  open)    exit 0 ;;
  send)    echo "$3" > "$d/cmd.txt"; ( HOME="` + home + `" sh -c "$3" > "$d/out.txt" 2>&1 & ) ; exit 0 ;;
esac`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := panecom.Bin
	panecom.Bin = path
	t.Cleanup(func() { panecom.Bin = old })
	return dir
}

// 実 sokki がモデル不在で終了した場合、start_or_attach が原因を返すこと。
// 音声デバイスは開かない (モデル解決で失敗する)。
func TestLauncherSurfacesRealCLIFailure(t *testing.T) {
	skipWithoutMux(t)
	bin := buildSokki(t)
	home := t.TempDir()

	// launcher 側 (テストプロセス) も同じ HOME を見るようにする。
	setHome(t, home)
	t.Setenv("ZELLIJ_SESSION_NAME", "itest-mux")
	t.Setenv("ZELLIJ_PANE_ID", "9")
	t.Setenv("TMUX", "")
	mockPanecomRunning(t, home)

	l := mcp.NewPaneLauncher(bin, t.TempDir())
	l.WaitFor = 20 * time.Second
	// モデル不在で必ず失敗させる。
	l.SokkiBin = bin
	srv := mcp.New(&modelLessLauncher{PaneLauncher: l, model: filepath.Join(t.TempDir(), "none.bin")})

	raw, _ := json.Marshal(map[string]any{})
	_, err := srv.RunToolForTest("start_or_attach", raw)
	if err == nil {
		t.Fatal("実 CLI が失敗したのに成功を返した")
	}
	if !strings.Contains(err.Error(), "モデルが見つかりません") {
		t.Errorf("実 CLI の原因が届いていない: %v", err)
	}
}

// modelLessLauncher は起動コマンドに --model を足して必ず失敗させる。
type modelLessLauncher struct {
	*mcp.PaneLauncher
	model string
}

func (m *modelLessLauncher) Launch(ctx context.Context, opt mcp.LaunchOptions) (*session.Record, error) {
	m.PaneLauncher.ExtraArgs = []string{"--backend", "whisper", "--model", m.model}
	return m.PaneLauncher.Launch(ctx, opt)
}

// 入出力を /dev/null に向けた起動 (端末なし) では、Cohere の環境が無くても
// 確認なしに準備 (約 5 GB の取得) を始めず、sokki setup を案内して終了する。
// /dev/null は文字デバイスだが端末ではない。
func TestFirstRunWithoutTerminalDoesNotSetUp(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	devnullW, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devnullW.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--auto-summary=false")
	cmd.Env = append(append(os.Environ(), homeEnv(home)...), "XDG_DATA_HOME=")
	cmd.Stdin = devnull
	cmd.Stderr = devnullW
	if err := cmd.Run(); err == nil {
		t.Fatal("環境が無いのに成功した")
	} else if ctx.Err() != nil {
		t.Fatal("終了しなかった (準備を始めた可能性)")
	}
	for _, dir := range []string{filepath.Join(home, ".local", "share"), filepath.Join(home, "AppData", "Local")} {
		if _, err := os.Stat(filepath.Join(dir, "sokki", "cohere", "venv")); err == nil {
			t.Fatal("確認なしに Python 環境を作り始めた")
		}
	}

	// stderr を受け取れば、案内の内容も確かめられる。
	cmd = exec.CommandContext(ctx, bin, "--auto-summary=false")
	cmd.Env = append(append(os.Environ(), homeEnv(home)...), "XDG_DATA_HOME=")
	cmd.Stdin = devnull
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "sokki setup") {
		t.Fatalf("sokki setup を案内していない:\n%s", out)
	}
}

// 自動要約は既定で無効。明示していなければ、有効にする方法を起動時に 1 行示す
// (CLI フラグ・設定ファイルで明示したときは出さない)。
func TestAutoSummaryOffHint(t *testing.T) {
	bin := buildSokki(t)
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	for name, tc := range map[string]struct {
		args     []string
		config   string
		wantHint bool
	}{
		"何も指定しない":   {nil, "", true},
		"組み込みen":    {[]string{"--profile", "en"}, "", true},
		"フラグで無効":    {[]string{"--auto-summary=false"}, "", false},
		"フラグで有効":    {[]string{"--auto-summary"}, "", false},
		"設定ファイルで無効": {nil, "summary:\n  enabled: false\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if tc.config != "" {
				dir := filepath.Join(home, ".config", "sokki")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(tc.config), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			// 端末が無く Cohere の環境も無いので、案内の後に準備できずに終了する (録音は始めない)。
			cmd := exec.CommandContext(ctx, bin, tc.args...)
			cmd.Env = append(append(os.Environ(), homeEnv(home)...), "XDG_DATA_HOME=")
			cmd.Stdin = devnull
			out, _ := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatal("終了しなかった")
			}
			if got := strings.Contains(string(out), autoSummaryOffHint); got != tc.wantHint {
				t.Errorf("案内の有無 = %v, want %v:\n%s", got, tc.wantHint, out)
			}
		})
	}
}

// 既定が Cohere になっても、旧来の Whisper の --model 指定には、環境の準備より先に
// Whisper の指定方法を案内する。
func TestWhisperModelFlagExplainsBackendBeforeSetup(t *testing.T) {
	bin := buildSokki(t)
	home := t.TempDir()
	model := filepath.Join(t.TempDir(), "ggml-model.bin")
	if err := os.WriteFile(model, []byte("ggml"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--model", model, "--auto-summary=false")
	cmd.Env = append(append(os.Environ(), homeEnv(home)...), "XDG_DATA_HOME=")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("Cohere に --model を渡して成功した:\n%s", out)
	}
	if !strings.Contains(string(out), "--backend whisper") || strings.Contains(string(out), "sokki setup") {
		t.Fatalf("先に Whisper の指定方法を案内するはず:\n%s", out)
	}
}

// /dev/null は文字デバイスだが端末ではない。
func TestIsTerminalRejectsDevNull(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("/dev/null を端末とみなした")
	}
}

// homeEnv は子プロセスのホーム (macOS: HOME、Windows: USERPROFILE / LOCALAPPDATA) を
// home に向ける環境変数。XDG_DATA_HOME は空にして既定の場所を使わせる。
func homeEnv(home string) []string {
	return []string{"HOME=" + home, "USERPROFILE=" + home,
		"LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"), "XDG_DATA_HOME="}
}

// setHome はテストプロセス自身のホームを home に向ける。
func setHome(t *testing.T, home string) {
	t.Helper()
	for _, kv := range homeEnv(home) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
}

// skipWithoutMux は Zellij / tmux と panecom (シェルスクリプトの代役) を前提にするテストを
// Windows で飛ばす (MCP 連携は Windows では対象外)。
func skipWithoutMux(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Zellij / tmux と panecom を使う MCP 連携は Windows では対象外")
	}
}

// どのサブコマンドも --help で説明を表示して正常終了する (設定ファイルが壊れていても)。
func TestEverySubcommandHasHelp(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	cases := map[string][]string{
		"sokki":             {"--help"},
		"sokki list":        {"list", "--help"},
		"sokki version":     {"version", "--help"},
		"sokki profiles":    {"profiles", "--help"},
		"sokki mcp":         {"mcp", "--help"},
		"sokki eval":        {"eval", "--help"},
		"sokki eval run":    {"eval", "run", "--help"},
		"sokki eval report": {"eval", "report", "--help"},
		"sokki eval score":  {"eval", "score", "--help"},
		"sokki setup":       {"setup", "--help"},
		"sokki transcribe":  {"transcribe", "--help"},
		"sokki update":      {"update", "--help"},
	}
	for want, args := range cases {
		out, code := runSokki(t, bin, home, args...)
		if code != 0 || !strings.Contains(out, want) || !strings.Contains(out, "使い方") {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
		// オプションは --name で表示する (1 つのハイフンは出さない)。
		if m := regexp.MustCompile(`(?m)^  -[A-Za-z][-A-Za-z]*`).FindString(out); m != "" {
			t.Errorf("args=%q で 1 つのハイフンのオプション %q が表示された", args, m)
		}
	}
	// 全てのサブコマンドが一覧に載っている。
	out, _ := runSokki(t, bin, home, "--help")
	for name := range subcommands {
		if !strings.Contains(out, "\n  sokki "+name+" ") {
			t.Errorf("ヘルプの一覧に %s が無い:\n%s", name, out)
		}
	}
}

// `sokki --help` はよく使うオプションだけを出し、すべては `sokki help options` で見せる。
func TestRootHelpShowsCommonOptionsOnly(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	short, code := runSokki(t, bin, home, "--help")
	if code != 0 || !strings.Contains(short, "sokki help options") || !strings.Contains(short, "--device") {
		t.Fatalf("exit=%d output:\n%s", code, short)
	}
	for _, hidden := range []string{"--vad-threshold", "--interim-after", "--llm-model", "--list-devices"} {
		if strings.Contains(short, hidden) {
			t.Errorf("sokki --help に細かいオプション %s が出ている", hidden)
		}
	}
	all, code := runSokki(t, bin, home, "help", "options")
	if code != 0 {
		t.Fatalf("help options exit=%d\n%s", code, all)
	}
	for _, want := range []string{"発話区間の検出", "--vad-threshold", "--interim-after", "--llm-model", "--device"} {
		if !strings.Contains(all, want) {
			t.Errorf("sokki help options に %s が無い:\n%s", want, all)
		}
	}
	// 対象範囲: 録音だけのもの・transcribe だけのものを正しく示す。
	for _, want := range []string{"録音だけのもの", "--auto-summary", "--pane-role", "(--force --summary) は sokki transcribe --help"} {
		if !strings.Contains(all, want) {
			t.Errorf("sokki help options に %q が無い:\n%s", want, all)
		}
	}
	if regexp.MustCompile(`録音だけのものは?[^\n]*--(lang|backend|translate|config)\b`).MatchString(all) {
		t.Errorf("transcribe でも使えるオプションを録音だけと書いている:\n%s", all)
	}
	if m := regexp.MustCompile(`(?m)^  -[A-Za-z]`).FindString(all); m != "" || strings.Contains(all, "default") {
		t.Errorf("1 つのハイフンまたは英語の既定値表示が出ている:\n%s", all)
	}
	if _, code := runSokki(t, bin, home, "help", "options", "extra"); code != 2 {
		t.Errorf("help options extra の終了コード = %d (want 2)", code)
	}
	tr, _ := runSokki(t, bin, home, "transcribe", "--help")
	if !strings.Contains(tr, "sokki help options") || strings.Contains(tr, "--vad-threshold") {
		t.Errorf("transcribe --help:\n%s", tr)
	}
}

// 不正なオプションは日本語の短いエラー (--name 表記) と --help の案内で終了コード 2。録音は始めない。
func TestBadOptionErrorInJapanese(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	for args, want := range map[string]string{
		"--nope":                  "エラー: 不明なオプションです: --nope",
		"--threads abc":           `エラー: --threads の値が不正です: "abc"`,
		"transcribe --out":        "エラー: --out には値が必要です",
		"transcribe --nope a.mp4": "使い方は sokki transcribe --help で表示します。",
	} {
		out, code := runSokki(t, bin, home, strings.Fields(args)...)
		if code != 2 || !strings.Contains(out, want) || strings.Contains(out, "flag provided") {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
	}
}

// `sokki help [サブコマンド]` は全体またはサブコマンドの説明を表示する。
func TestHelpSubcommand(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t)
	for args, want := range map[string]string{
		"help":            "サブコマンド:",
		"help help":       "サブコマンド:",
		"help transcribe": "sokki transcribe -",
		"help version":    "sokki version -",
		"help eval score": "sokki eval score -",
	} {
		out, code := runSokki(t, bin, home, strings.Fields(args)...)
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
	}
}

// 存在しないサブコマンドでは録音を始めず、使い方を表示して終了コード 2 で終わる。
func TestUnknownSubcommandShowsHelp(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t) // 録音に進めば設定エラーになるので区別できる
	for args, want := range map[string]string{
		"transcibe a.mp4":             "不明なサブコマンドです: transcibe",
		"help nope":                   "不明なサブコマンドです: nope",
		"--device X transcribe a.mp4": "オプションより前に書いてください",
	} {
		out, code := runSokki(t, bin, home, strings.Fields(args)...)
		if code != 2 || !strings.Contains(out, want) || !strings.Contains(out, "サブコマンド:") {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
	}
}

// version に余計な引数を付けたら、使い方を表示して失敗する。
func TestVersionRejectsExtraArgs(t *testing.T) {
	bin := buildSokki(t)
	out, code := runSokki(t, bin, t.TempDir(), "version", "extra")
	if code != 1 || !strings.Contains(out, "使い方") {
		t.Errorf("exit=%d output:\n%s", code, out)
	}
}

// `sokki help <サブコマンド>` の後ろの引数は実行に渡さない
// (help transcribe <ファイル> で文字起こしを始めない)。
func TestHelpRejectsExtraArgs(t *testing.T) {
	bin := buildSokki(t)
	home := homeWithBrokenConfig(t) // 処理に進めば設定エラーになる
	media := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(media, []byte("RIFF"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"help", "transcribe", media},
		{"help", "transcribe", "--out", t.TempDir(), media},
		{"help", "eval", "score", "--hyp", media},
		{"help", "eval", media},
		{"help", "version", "extra"},
		{"help", "list", "extra"},
		{"help", "mcp", "extra"},
		{"help", "setup", "extra"},
		{"help", "profiles", "extra"},
		{"help", "eval", "run", "extra"},
		{"help", "update", "extra"},
	} {
		out, code := runSokki(t, bin, home, args...)
		if code != 2 || !strings.Contains(out, "余分な引数があります") || !strings.Contains(out, "使い方") {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
		// 処理を始めると出る行 (ヘルプの文面には無い)。
		if strings.Contains(out, "認識 backend :") || strings.Contains(out, "保存先       :") || strings.Contains(out, "入力を開けません") {
			t.Errorf("args=%q で処理に進んだ:\n%s", args, out)
		}
	}
	// 処理に進んでいれば作られる保存先の記録が無い。
	if _, err := os.Stat(filepath.Join(home, "transcripts")); err == nil {
		t.Errorf("help で保存先が作られた")
	}
}

// list と mcp のフラグの誤りは、これまでどおり終了コード 2。
func TestListAndMCPBadFlagExitCode(t *testing.T) {
	bin := buildSokki(t)
	for _, args := range [][]string{{"list", "--no-such-flag"}, {"mcp", "--no-such-flag"}} {
		out, code := runSokki(t, bin, t.TempDir(), args...)
		if code != 2 || !strings.Contains(out, "使い方") {
			t.Errorf("args=%q exit=%d output:\n%s", args, code, out)
		}
	}
}

// update に余計な引数を付けたら、取得を始めずに使い方を表示して終了コード 2。
func TestUpdateRejectsExtraArgs(t *testing.T) {
	bin := buildSokki(t)
	out, code := runSokki(t, bin, t.TempDir(), "update", "now")
	if code != 2 || !strings.Contains(out, "sokki update -") || strings.Contains(out, "確認しています") {
		t.Errorf("exit=%d output:\n%s", code, out)
	}
}

func TestDescribeReplacements(t *testing.T) {
	r := func(n int) []transcript.Replacement { return make([]transcript.Replacement, n) }
	for _, c := range []struct {
		cfg  config.Config
		want string
	}{
		{config.Config{Replacements: r(105), BuiltinReplacements: 105}, "内蔵 105 件"},
		{config.Config{Replacements: r(136), BuiltinReplacements: 105}, "内蔵 105 件 + 設定 31 件"},
		{config.Config{Replacements: r(3)}, "設定 3 件"},
		{config.Config{}, ""},
	} {
		if got := describeReplacements(c.cfg); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	terms := func(n int) []glossary.Term { return make([]glossary.Term, n) }
	for _, c := range []struct {
		cfg  config.Config
		want string
	}{
		{config.Config{Terms: terms(445), BuiltinTerms: 445}, "内蔵 445 語"},
		{config.Config{Terms: terms(450), BuiltinTerms: 445}, "内蔵 445 語 + 設定 5 語"},
		{config.Config{Terms: terms(2)}, "設定 2 語"},
		{config.Config{}, ""},
	} {
		if got := describeTerms(c.cfg); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

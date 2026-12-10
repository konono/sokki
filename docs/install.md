# sokki — インストールと準備

[← README に戻る](../README.md)

## 最初の準備の順序

1. sokki を入れる。配布版（GitHub Releases）か `go install` なら「[配布版・go install・開発ビルド](#配布版go-install開発ビルド)」、
   ソースからビルドするなら「[共通依存とビルド](#setup-common)」の手順で入れる。
2. [音声ルーティング](audio.md#audio-setup)を設定し、`sokki list`（開発ビルドなら `./bin/sokki list`）で入力を確認する。
3. 既定の Cohere は初回起動時（または `sokki setup`）に用意される。WhisperまたはQwenを使う場合は、その手順で**実行環境とモデルの両方**を準備する。
4. 要約または翻訳を使うならClaudeまたはOllamaの手順を済ませる。両方不要なら無効にする。
5. [会議前チェック](#preflight)を通してから本番の会議で使う。

Qwenによる日本語認識、Ollama要約、英語から日本語へのライブ翻訳、
共通LLM設定と1ファイル内のprofileに対応しています。

ソースからビルドする場合、このページのコマンドはリポジトリ直下で実行します。`./bin/sokki` は `make build` で作る
通常のバイナリです。個別環境向けの `sokki-qwen` ランチャーは新規導入に必須ではありません。

## 構成ごとに要るもの

全録音構成で **macOS または Windows・ffmpeg・入力デバイス・マイク権限** が必要です（ffmpeg は `sokki setup` が用意します）。
会議アプリの音を取る場合は、macOS ではLoopbackまたはBlackHole、Windows ではVB-CABLEを設定します。
手動CLIでの録音・自動要約にはMCP、panecom、Zellij/tmuxは不要です。
Cohere・Qwen選択時はwhisper.cpp不要、Ollama要約にはQwen用Python不要です。

**Qwen3-ASR（音声→文字）と、OllamaのQwen系LLM（文字→要約）は別モデルです。**
モデルファイルや実行環境を流用することはできません。
ローカル要約は選択可能ですが、現時点ではClaudeを既定にしています。
要約・翻訳は同じ `--llm-provider` / `--llm-model` を使います。それぞれの有効・無効は独立です。
翻訳は英語Whisper→日本語表示に対応し、英語原文も保持します。

## 配布版・go install・開発ビルド

Go 1.26以上があれば、macOS でも Windows でも実行ファイルだけを入れられます。
`go install` の対象は既存の `cmd/sokki` で、リポジトリroot用のラッパーは不要です。

```sh
go install github.com/konono/sokki/cmd/sokki@latest
sokki --version
```

実行ファイルは `GOBIN`、未設定なら `GOPATH/bin`（macOS は `~/go/bin`、Windows は `%USERPROFILE%\go\bin`）に入ります。その場所をPATHへ加えてください。
この方法ではREADME・docs・Qwenの `requirements-qwen.txt`・設定見本は入りません。
必要なら**同じ版**の[GitHub Releases](https://github.com/konono/sokki/releases)から
macOS（Darwin `arm64` / `amd64`、tar.gz）または Windows（`amd64`、zip）のアーカイブを取得してください。
アーカイブには `sokki`（Windows は `sokki.exe`）が直下に入り、展開後は `./sokki --version` で確認します。
`checksums.txt` で取得ファイルのSHA-256を照合できます。

新しい版が出たら `sokki update` で更新できます（`go install` 版・Release 版のどちらでも）。
GitHub Releases の最新版を調べ、今の版より新しければ、この OS・CPU 向けの配布物を `checksums.txt` で照合してから
実行ファイルを入れ替えます。設定ファイルと Cohere の環境には触れません。
`sokki update --check` は新しい版があるかを確認するだけです。
書き込めない場所（管理者権限が必要な場所など）に置いた実行ファイルは入れ替えられないので、
書き込める利用者で実行するか、Releases から取得して手で置き換えてください。

開発チェックアウトからは `make build` で `./bin/sokki` を作ります。
以下の本文にある `./bin/sokki` はこの開発ビルドの表記です。
`go install` 版を使う場合は `sokki`、Release展開先では `./sokki` に読み替えてください。
どの導入方法でも、既定の Cohere の環境と録音用 ffmpeg は初回起動時（または `sokki setup`）に用意されます。
Whisperのserver/モデル、選択したQwenのPython/モデル、ClaudeまたはOllama、MCPで使うpanecom等は自動導入しません。

<a id="setup-common"></a>

## 共通依存とビルド

この節は **macOS でソースからビルドする場合**の手順です。`go install` や Release のアーカイブを使う場合は
[事前に用意するもの](../README.md#prerequisites)だけで足ります。Windows は[Windows で使う](../README.md#quickstart-windows)を参照してください。
Qwen経路は **Apple Silicon（`uname -m` が `arm64`）** 向けです。
依存の導入には以下で[Homebrew](https://brew.sh/)を使います。
Homebrew未導入なら先に公式手順で導入し、案内されるPATH設定を済ませてください。

| 必要なもの | いつ必要か | 事前確認 |
|---|---|---|
| Xcode Command Line Tools（Git・make等） | ソース取得・ビルド、Qwen依存のGit取得 | `xcode-select -p` / `git --version` / `make --version` |
| Go 1.26以上 | sokkiのビルド時 | `go version` |
| ffmpeg（AVFoundation対応） | 全録音構成の実行時。PATH に無ければ `sokki setup` が用意したものを使う | `ffmpeg -hide_banner -devices` に `avfoundation` がある |
| 入力デバイスとマイク権限 | 全録音構成の実行時 | `./bin/sokki list` に使いたいデバイスがある |
| 保存先の空き容量・書込権限 | テキスト・議事録の保存 | `output.directory` / `--out` を確認 |

未導入のものを会議前にまとめて準備します。

```sh
xcode-select --install          # Command Line Toolsが未導入の場合。インストール完了を待つ
brew install go                # ffmpeg は sokki setup が用意する。Homebrew の ffmpeg があればそちらを優先

# 新機能を含むsokkiのチェックアウトへ移動してから実行
make build                     # bin/sokki を作る。Go依存はgo.mod/go.sumに従って取得
./bin/sokki --help              # 使い方とサブコマンドの一覧
./bin/sokki list
```

各サブコマンドの使い方は `sokki <サブコマンド> --help`（または `sokki help <サブコマンド>`）で表示します。
存在しないサブコマンドを指定した場合は、録音を始めずに使い方を表示して終了します。

システム設定 → プライバシーとセキュリティ → マイクで、実行元のターミナルアプリを許可します。
MCPから使う場合も、実際に録音paneを開くターミナルで許可が必要です。
モデルの取得・パッケージ導入にはネット接続と空き容量が必要です。
既定の Cohere の環境と ffmpeg は、初回起動時に確認のうえ（または `sokki setup` で）用意します。
それ以外の依存ツール・モデル（whisper.cpp、Qwen、Claude、Ollama など）は自動インストールしません。

<a id="preflight"></a>

## 会議前チェック

現時点では全依存を一括検査する `doctor` コマンドはありません。
**選んだ構成の行だけ、会議に使うターミナルから**確認してください。
インストール時と実行時のPATHが違うと、導入済みでも見つからないことがあります。

| 対象 | 会議前に確認すること | 完了の目安 |
|---|---|---|
| 共通 | `./bin/sokki --help`、`./bin/sokki list` | バイナリが起動し、使う入力デバイスの名前が一覧に出る（ffmpeg が無ければ `sokki setup` の案内が出る） |
| 音声経路 | 会議アプリ→仮想デバイス、手元でのモニタ再生、マイク権限 | 自分にも会議音が聞こえる。`list`だけでは音声が流れることまでは確認できない |
| Whisper | `command -v whisper-server`、`whisper-server --help`、指定 `.bin` が取得済み | 実行ファイルとモデルの両方あり |
| Qwen | [Qwenの準備](backends.md#setup-qwen)の `pip check`、import、worker無音起動 | `ready`を返して正常終了 |
| Claude要約 | `claude --version`、[Claudeの準備](ai.md#setup-claude)のJSON生成確認 | 認証・利用枠を含めてリクエスト成功 |
| Ollama要約 | `/api/version`、`ollama list`、[Ollamaの準備](ai.md#setup-ollama)のロード確認 | サーバー・モデル名・ロード成功を確認 |
| MCP | 同じpaneで `panecom whoami`、`./bin/sokki mcp --check-panecom` | 起動先セッション・paneが解決できる |
| 設定 | 自動読込YAMLの `backend` / `model` / `summary` / 保存先 | 今回使わないモデル名やコマンドが残っていない |

初回導入時は短い音声で録音→Ctrl-C→ `.txt` 保存まで一度確認してください。
自動要約は既定で無効なので、そのまま要約なしで確認できます（要約も確かめる場合は `--auto-summary` を付けます）。
`sokki list` はモデルや要約設定を検査しないので、一覧が出るだけでは準備完了ではありません。

### 更新・切替時に揃えるもの

| 変更 | 一緒に確認する項目 |
|---|---|
| 新しい機能を使う | ソース更新後に `make build`。PATH上の古い `sokki` ではなく今回の `./bin/sokki` を使う |
| Whisper → Qwen | `backend`、`qwen_python`、`qwen_model`、`language: ja` を設定し、Whisper用 `model` を空にする。翻訳は選択profileの `translation.mode: ""` でrootからの継承も含めて無効化する（profileなしならrootに設定）。CLI切替では `--translate ""` を指定する |
| Qwen → Whisper | `backend: whisper`、GGML `model`、`final_strategy`。Qwen用パスは使われない |
| Claude → Ollama | 共通設定の `llm.provider: ollama`・取得済みモデルの `llm.model`・`llm.ollama_url` を設定し、`summary.command` を外す |
| Ollama → Claude | 共通設定の `llm.provider: claude` **と `llm.model: ""` の両方**を戻す |
| QwenのPython環境を更新 | 専用venv内でrequirementsを更新し、`pip check`とworker確認を再実行 |
| MCPから起動する | AI/MCPと録音paneの双方でPATH・YAML・絶対パスを確認 |

# sokki — 会議音声のローカル文字起こし

仮想オーディオデバイス（macOS は Loopback / BlackHole、Windows は VB-CABLE）に流れる会議音声を、
手元の PC（macOS / Windows）上で文字起こしします。既定の音声認識は **Cohere Transcribe 2** です。whisper.cpp と Qwen3-ASR も選択できます。結果はターミナルに逐次表示し、会議ごとにテキストファイルへ保存します。

- 音声認識はすべて手元の PC 上で動きます。既定の Cohere はローカルの Python worker、whisper は `127.0.0.1` の whisper-server を使います
- **既定で有効な自動要約では、確定した会議テキストが設定した AI プロバイダーへ送られます**
- 入力は設定したデバイスのみです（既定のマイクには切り替えません）。自分の声がそのデバイスに流れていれば、自分の声も文字起こしの対象になります
- **音声ファイルは保存しません**（テキストのみ）
- 入力デバイス・モデル・言語・保存先は **YAML 設定ファイル**で変更できます
- 録画・録音済みの**動画や音声ファイル**も、同じ音声認識で文字起こしできます（`.txt` と字幕 `.srt`。→「[動画・音声ファイルを文字起こしする](#transcribe-files)」）

**Loopback を持っていない場合**は、無料の **BlackHole 2ch** が使えます
（→「[BlackHole 2ch を使う（無料）](#blackhole-2ch-を使う無料)」）。

<a id="quickstart"></a>

## すぐに使う

Apple Silicon の Mac を推奨します（既定の音声認識が GPU (MPS) で動きます）。Windows は[こちら](#quickstart-windows)。

<a id="prerequisites"></a>

### 事前に用意するもの・自動で用意されるもの

既定の構成（Cohere で文字起こし + Claude で自動要約）の場合です。

| | macOS | Windows |
|---|---|---|
| **自分で用意する** | Go 1.26 以上と uv（`brew install go uv`）<br>Loopback か BlackHole 2ch（会議の音を取る仮想デバイス） | Go 1.26 以上と uv（`winget`）<br>VB-CABLE（会議の音を取る仮想デバイス） |
| **初回に許可する** | ターミナルアプリのマイク利用（初回に macOS が確認） | 設定の「デスクトップ アプリがマイクにアクセスできるようにする」 |
| **sokki が自動で用意する**（初回起動時に確認、または `sokki setup`） | Python 3.12 の隔離環境・依存・モデル（約 5 GB）と ffmpeg を `~/.local/share/sokki/cohere` に | 同じものを `%LOCALAPPDATA%\sokki\cohere` に |
| **任意**（無くても文字起こしは動く） | Claude Code CLI（`claude`）。無ければ自動要約だけ無効 | 同左 |
| **要らない** | Homebrew の ffmpeg、Python、Hugging Face のアカウント、設定ファイル、whisper.cpp | ffmpeg、Python、Git、Hugging Face のアカウント、設定ファイル |

- uv が無い macOS では `python3.12`（`brew install python@3.12`）でも用意できます。Windows は uv が必須です。
- [GitHub Releases](https://github.com/konono/sokki/releases) のアーカイブを使う場合は Go も要りません。
- 用意に必要なネット接続と空き容量（約 5 GB）は初回だけです。会議中の文字起こしはオフラインで動きます（自動要約は Claude との通信が必要）。
- whisper.cpp・Qwen・Ollama・MCP を使う場合だけ、それぞれの準備が追加で必要です（[できることと、選ぶ構成](#できることと選ぶ構成)）。
- 入る場所の一覧と片付け方は「[入る場所と片付け方](#install-locations)」にあります。

```sh
brew install go uv                               # uv は音声認識用の Python を用意するのに使う
go install github.com/konono/sokki/cmd/sokki@latest
export PATH="$PATH:$(go env GOPATH)/bin"         # go install の置き場所 (~/go/bin) を PATH に加える
sokki                                            # 初回は音声認識の環境を用意するか確認されます
```

日本語の会議はそのまま `sokki`（または `sokki --profile ja`）、英語の会議を日本語に訳しながら記録するなら
`sokki --profile en` です。どちらも組み込みの profile で、設定ファイルは要りません。

`export PATH=...` の行は、次回以降のターミナルでも有効になるよう `~/.zshrc` にも追記してください。

1. **会議アプリの音を仮想オーディオデバイスに流す設定**が必要です（[Loopback](#audio-setup) または [BlackHole 2ch](#blackhole-2ch-を使う無料)）。
   入力デバイスの既定名は `Conference Output` です。BlackHole なら `sokki --device "BlackHole 2ch"`（`sokki list` で名前を確認）。
2. 初回の起動で、音声認識 (Cohere Transcribe 2) の Python 環境とモデル、ffmpeg を
   `~/.local/share/sokki/cohere` に用意します（約 5 GB、回線により数分〜十数分）。`sokki setup` で先に用意することもできます。
   uv が無い場合は `python3.12`（`brew install python@3.12`）を使います。
3. 初回はmacOSがマイク（入力デバイス）の利用許可を求めます。ターミナルアプリを許可してください。
4. 自動要約には Claude Code CLI（`claude`）を使います。未導入なら要約だけ無効になり、文字起こしは続けます
   （[Claude](#setup-claude)。要約しないなら `--auto-summary=false`）。

保存先は既定でカレントディレクトリの `transcripts/` です。設定ファイルで変えられます（[設定ファイル](#設定ファイル)）。

<a id="quickstart-windows"></a>

### Windows で使う

Windows 10 / 11（x64）で、PowerShell または Windows Terminal から使います。

```powershell
winget install --id=GoLang.Go -e
winget install --id=astral-sh.uv -e               # 音声認識用の Python を用意するのに使う
# ここでターミナルを開き直す (PATH を反映するため)
go install github.com/konono/sokki/cmd/sokki@latest
$env:Path += ";$(go env GOPATH)\bin"              # go install の置き場所 (%USERPROFILE%\go\bin) を PATH に加える
sokki                                            # 初回は音声認識の環境を用意するか確認されます
```

`$env:Path += ...` はそのターミナルだけに効きます。次回以降も `sokki` で起動できるよう、
「システムの環境変数の編集」→「環境変数」でユーザーの `Path` に `%USERPROFILE%\go\bin` を追加してください
（`where.exe sokki` で見つかれば追加済みです）。

1. **会議アプリの音を仮想オーディオデバイスに流す設定**が必要です。無料の [VB-CABLE](https://vb-audio.com/Cable/) を入れ、
   会議アプリの「スピーカー」を `CABLE Input` にします（日本語版の Windows では `スピーカー (VB-Audio Virtual Cable)` と表示されます。自分でも聞く場合は、Windows の「サウンド」→「録音」→ `CABLE Output` の
   プロパティ →「聴く」で、普段のスピーカーを選びます）。入力デバイスの既定名は `CABLE Output` です。
   別のデバイスを使う場合は `sokki list` で名前を確認し、`sokki --device "<名前>"` で指定します。
2. 初回の起動で、音声認識の Python 環境とモデル、ffmpeg を `%LOCALAPPDATA%\sokki\cohere` に用意します（約 5 GB）。
   Windows では CPU で認識するため（`sokki setup` が入れる PyTorch は CPU 版です）、Apple Silicon の Mac より時間がかかります
   （CI の 4 コア環境で、37 秒の音声に約 3.5 分）。メモリが 16 GB 未満の PC では省メモリの形式 (bfloat16) を使います。
3. マイクへのアクセスが許可されている必要があります（設定 → プライバシーとセキュリティ → マイク →「デスクトップ アプリがマイクにアクセスできるようにする」）。
4. 自動要約は Mac と同じく Claude Code CLI（`claude`）を使います。

AI からの録音操作（`sokki mcp`）は Zellij / tmux を前提にしているため、Windows では使えません。

## できることと、選ぶ構成

**音声認識を1つ、要約・翻訳で共通に使うLLMを1つ選び、必要なものだけ用意してください。**
既定は **Cohere + Claude要約** です。要約なしなら `--auto-summary=false` を明示します。翻訳は `--translate en-ja` で有効にします。

| やりたいこと | 選択・設定 | 追加で必要なもの | 準備手順 |
|---|---|---|---|
| 会議を文字起こしして `.txt` 保存 | `--backend cohere`（既定） | 初回起動時（または `sokki setup`）に自動で用意（約 5 GB） | [Cohere](#setup-cohere) |
| whisper.cppで文字起こし | `--backend whisper` | whisper.cpp の `whisper-server` + GGML音声認識モデル | [Whisper](#setup-whisper) |
| Qwenで日本語を文字起こし | `--backend qwen --final-strategy whole` | Apple Silicon、Python 3.12隔離環境、MLX系依存、Qwen3-ASR BF16モデル | [Qwen](#setup-qwen) |
| 文字起こしだけ使う | `--auto-summary=false --translate ""` | LLM用ツール不要 | 上の音声認識をどちらか準備 |
| Claudeで会議ボード・議事録を自動更新 | `--llm-provider claude`（既定） | Claude Code CLI、利用可能な認証・契約、ネット接続 | [Claude](#setup-claude) |
| ローカルLLMで自動要約を試す | `--llm-provider ollama --llm-model MODEL` | 起動済みOllama、取得済みローカルLLM | [Ollama](#setup-ollama) |
| 英語会議を日本語にライブ翻訳 | `--profile en`（= `--lang en --translate en-ja`） | 共通設定で選ぶClaudeまたはOllama（音声認識は既定の Cohere。whisper も可） | [翻訳](#setup-translation) |
| 録画・録音済みのファイルを文字起こし | `sokki transcribe FILE\|DIR...` | ffmpeg（`sokki setup` が用意）。要約は `--summary` 指定時だけ | [ファイル](#transcribe-files) |
| AIに録音開始・停止や議事録参照を頼む | `sokki mcp` | MCP対応クライアント、panecom、Zellijまたはtmux | [MCP](#setup-mcp) |

全録音構成で **macOS または Windows・ffmpeg・入力デバイス・マイク権限** が必要です（ffmpeg は `sokki setup` が用意します）。
会議アプリの音を取る場合は、macOS ではLoopbackまたはBlackHole、Windows ではVB-CABLEを設定します。
手動CLIでの録音・自動要約にはMCP、panecom、Zellij/tmuxは不要です。
Cohere・Qwen選択時はwhisper.cpp不要、Ollama要約にはQwen用Python不要です。

**Qwen3-ASR（音声→文字）と、OllamaのQwen系LLM（文字→要約）は別モデルです。**
モデルファイルや実行環境を流用することはできません。
ローカル要約は選択可能ですが、現時点ではClaudeを既定にしています。
要約・翻訳は同じ `--llm-provider` / `--llm-model` を使います。それぞれの有効・無効は独立です。
翻訳は英語Whisper→日本語表示に対応し、英語原文も保持します。

### 最初の準備の順序

1. [共通依存・ビルド](#setup-common)を準備する。
2. [音声ルーティング](#audio-setup)を設定し、`./bin/sokki list` で入力を確認する。
3. 既定の Cohere は初回起動時（または `sokki setup`）に用意される。WhisperまたはQwenを使う場合は、その手順で**実行環境とモデルの両方**を準備する。
4. 要約または翻訳を使うならClaudeまたはOllamaの手順を済ませる。両方不要なら無効にする。
5. [会議前チェック](#preflight)を通してから本番の会議で使う。

Qwenによる日本語認識、Ollama要約、英語から日本語へのライブ翻訳、
共通LLM設定と1ファイル内のprofileに対応しています。

以下のコマンドはそのリポジトリ直下で実行します。`./bin/sokki` は `make build` で作る
通常のバイナリです。個別環境向けの `sokki-qwen` ランチャーは新規導入に必須ではありません。

### 配布版・go install・開発ビルド

Go 1.26以上があれば、macOS でも Windows でも実行ファイルだけを入れられます。
`go install` の対象は既存の `cmd/sokki` で、リポジトリroot用のラッパーは不要です。

```sh
go install github.com/konono/sokki/cmd/sokki@latest
sokki --version
```

実行ファイルは `GOBIN`、未設定なら `GOPATH/bin`（macOS は `~/go/bin`、Windows は `%USERPROFILE%\go\bin`）に入ります。その場所をPATHへ加えてください。
この方法ではREADME・Qwenの `requirements-qwen.txt`・設定見本は入りません。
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

<a id="audio-setup"></a>

## ⚠️ 実行前に必ず設定してください（会議音声が聞こえなくなるのを防ぐ）

**Loopback を使う場合**、既定では **「Mute when capturing」**（キャプチャ中は消音）が
有効です。このままキャプチャすると、
**会議音声が自分のスピーカー／ヘッドホンから聞こえなくなります**。

（BlackHole を使う場合は代わりに **Multi-Output Device** の設定が必要です。
→「[BlackHole 2ch を使う（無料）](#blackhole-2ch-を使う無料)」）

> 実機確認中に実際にこの事象が発生しました（キャプチャ開始直後に会議音声が消え、
> 停止すると戻る）。本ツールは入力を開くだけで出力デバイスの設定は一切変更しませんが、
> Loopback 側の挙動により再生が止まります。

### Loopback の設定手順

1. **Loopback** を開く
2. 左の一覧から会議音声を流している仮想デバイス（既定は `Conference Output`）を選ぶ
3. **Sources** にある会議アプリ（Teams / Zoom 等）のタイルを選ぶ
4. タイル右上の **⚙ (Options)** → **「Mute when capturing」のチェックを外す**
5. 会議アプリ側の出力が自分に聞こえることを確認してから本ツールを起動する

**別解**: 仮想デバイスの **Monitors** に自分のスピーカー／ヘッドホン
（例: `Jabra Elite 10`）を追加しておくと、キャプチャ中もモニタ経由で聞こえます。
ただし Loopback の公式ドキュメントによると Monitor 経由は**再生遅延が加わる**ため、
まず手順 1〜5 の「Mute when capturing をオフ」を推奨します。

> 会議アプリを複数使う場合（Teams と Zoom など）は、**Source ごとに個別に**
> オフにする必要があります。

会議中に初めて使う場合は、**会議が始まる前に上記を設定して一度動作確認**してください。

<a id="setup-common"></a>

## 共通依存とビルド

この節は **macOS でソースからビルドする場合**の手順です。`go install` や Release のアーカイブを使う場合は
[事前に用意するもの](#prerequisites)だけで足ります。Windows は[Windows で使う](#quickstart-windows)を参照してください。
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

<a id="setup-whisper"></a>

## Whisperで文字起こしする準備

**必要なものは `whisper-server` とGGMLモデルの2つです。**
Python版 `openai-whisper` や、CLIだけを置いても代用できません。
Homebrewの現在のformula名は `whisper.cpp`（旧名 `whisper-cpp`）です。
モデルはパッケージに含まれません。[Homebrew公式情報](https://formulae.brew.sh/formula/whisper.cpp)

```sh
brew install whisper.cpp
command -v whisper-server
whisper-server --help

# 固定revisionのモデルを取得し、完全性を確認してから正式ファイル名へ配置
(
  set -e
  mkdir -p "$HOME/models"
  cd "$HOME/models"
  curl -fL --retry 3 \
    -o ggml-large-v3-turbo.bin.download \
    https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-large-v3-turbo.bin
  printf '%s\n' '1fc70f774d38eb169993ac391eea357ef47c88757ef72ee5943879b7e8e2bc69  ggml-large-v3-turbo.bin.download' | shasum -a 256 -c -
  mv ggml-large-v3-turbo.bin.download ggml-large-v3-turbo.bin
)
```

`ggml-large-v3-turbo.bin.download: OK` と出て正常終了してから、次の起動へ進みます。
失敗した `.download` はモデルとして使わず、原因を解消して取得をやり直してください。
サイズ・SHAは[配布元のモデル情報](https://huggingface.co/ggerganov/whisper.cpp/blob/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-large-v3-turbo.bin)に対応します。
large-v3-turboのモデルは約1.6GBです。既存のGGMLモデルがある場合は再取得不要です。
対応する別モデルは[モデル一覧](#モデルを持っていない場合)を参照してください。

```sh
# 文字起こしのみ。要約ツールは不要
./bin/sokki --backend whisper --final-strategy hybrid \
  --model "$HOME/models/ggml-large-v3-turbo.bin" --auto-summary=false --translate ""
```

入力が既定の `Conference Output` と違う場合は `--device "BlackHole 2ch"` などを加えます。
通常はsokkiが `whisper-server` を起動・終了するため、手でサーバーを常駐させる必要はありません。

モデル未指定時は次の順で探索します。

1. `~/Library/Application Support/superwhisper/ggml-large-v3-turbo.bin`
2. `~/.local/share/talknote/models/ggml-large-v3-turbo.bin`

Superwhisperの `models/` 配下にあるCoreML形式は対象外です。
上記以外に置いた `.bin` は `transcription.model` または `--model` で指定します。

## 使い方

### 名前付きprofileを選ぶ

`--profile NAME` で用途ごとの設定を選びます。sokki には次の 2 つが組み込まれていて、設定ファイルが無くても使えます。

| profile | 内容 |
|---|---|
| `ja` | Cohere で日本語を文字起こし（既定と同じ。共通rootで backend や翻訳を変えていても Cohere の日本語に戻す） |
| `en` | Cohere で英語を文字起こしし、日本語に翻訳（`--lang en --translate en-ja`） |

自分用の profile は `~/.config/sokki/config.yaml` のトップレベルに単数形の `profile:` マップとして書きます。
組み込みと同じ名前（`ja` / `en`）を書くと、組み込みの代わりにそちらを使います。
共通rootの設定に、選んだprofileで**明示したfieldだけ**を重ねます。profile未指定ならrootだけを使います。

```sh
mkdir -p "$HOME/.config/sokki"
cp examples/config-profiles.yaml "$HOME/.config/sokki/config.yaml"
$EDITOR "$HOME/.config/sokki/config.yaml"  # device・保存先を確認
./bin/sokki profiles                 # 同じ設定ファイルの名前とパスを一覧。録音しない
./bin/sokki --profile japanese
./bin/sokki --profile english
./bin/sokki --profile transcription-only
./bin/sokki --config ./other.yaml --profile english
./bin/sokki profiles --config ./other.yaml
```

見本は[config-profiles.yaml](examples/config-profiles.yaml)に、japanese
（日本語＋Claude要約）、english（英語＋Claude要約・日本語翻訳）、
transcription-only（英語の原文だけ）をまとめています。音声認識はどれも既定の Cohere で、
環境は初回起動時か `sokki setup` で用意します。実機の入力デバイスと保存先を確認してから使ってください。
Whisper を使う場合だけ `transcription.backend: whisper` と GGML モデルを書き、whisper-server とモデルを別途用意します。
要約に使う Claude 等も別途導入します。

`--profile` は通常の録音起動に付けます。`sokki profiles [--config FILE]` は一覧専用で、
モデル・音声デバイス・ネットワークを開きません。組み込みの profile は出どころが `(組み込み)` と表示されます。
明示指定したファイルの欠落・読取不能・不正内容はエラーになります。
profile名は英数字で始まる英数字・`-`・`_` のみです。空名やパス指定は使えません。
指定したprofileがファイルにも組み込みにも無い場合は起動前にエラーになります。
`--config FILE --profile NAME` はそのFILE内のprofileを選びます。
優先順位は**明示CLI > 選択profileの明示field > 共通root > 既定値**です。
同じ階層に`llm`と旧`summary.provider/model/ollama_url`があれば対応する`llm`が優先し、
階層をまたぐ場合はprofileの指定がrootより優先します。節全体は置換しません。
例えばprofileの `summary.enabled: false` は `--auto-summary=true` で明示上書きできます。
`model: ""` は継承したモデルをreset、`summary.command: []` は継承したコマンドを解除、
`translation.mode: ""` は翻訳を無効化します。profile内の `null` は指定できません。
未知・重複キー、不正な型・名前、profileの入れ子は読み込み時にエラーです。
起動時には選んだprofile名とパスを表示します。

| 引数 | 使い方 |
|---|---|
| `--profile NAME` | profileを設定済みならこれだけで録音を始める |
| `--device` / `--out` / `--lang` など | 選んだprofileの値を、その実行だけ一時上書きする |
| `--pane-role` / `--session-id` / `--mux-session` | AI連携時の管理用。通常の手動録音では指定しない |

MCPの `start_or_attach` でも `{"profile":"english"}` を渡せます。
`auto_summary` を省略した場合、profile指定時はroot/profile適用後の
`summary.enabled`、profileなしでは従来どおり有効が既定です。
明示した `auto_summary` が最優先です。`summary_provider` を省略すれば
共通rootとprofileのLLM設定を使います。`output_dir` を省略した場合は
root/profile適用後の `output.directory`、明示した場合は `output_dir` が優先です。
profileが無い・名前やYAMLが不正な場合はpaneを作る前にエラーを返します。
すでに同じセッションで録音中なら既存会議へ接続し、指定したprofileを
稼働中の会議に適用したとは扱いません。
新しいbinaryへ更新した後も、起動済みMCP serverは旧tool schemaのままです。
AI側でprofile引数を使うにはMCP接続を再起動・再接続してください。
録音processは別なのでMCP接続の更新では止まりません。手動CLIは新binaryからすぐ使えます。

初回は、上のWhisperまたは下のQwenの**モデルパス付き起動例**を使います。
入力・モデル・要約の設定を[設定ファイル](#設定ファイル)に保存した後は、次で起動できます。

```sh
./bin/sokki list   # 入力デバイス名を確認
make run           # 保存した設定で起動。または ./bin/sokki
```

設定なしでは `Conference Output`、Whisperの既定モデル探索、Claude要約が選ばれます。
`$HOME/models` に取得しただけのモデルは既定探索対象ではないため、起動例の `--model` またはYAML指定が必要です。

AI から使う場合は「[AI と連携する（MCP）](#ai-と連携するmcp)」を参照してください。

終了は `Ctrl-C` です。終了時にファイルを閉じ、保存先を表示します。

```
入力デバイス : [6] Conference Output
モデル       : /Users/<name>/Library/Application Support/superwhisper/ggml-large-v3-turbo.bin
言語         : ja
保存先       : transcripts/2026-10-16_095529.txt
録音を開始しました。Ctrl-C で終了します。
----------------------------------------
[00:00:03] 本日の会議を始めます
… [00:00:07] 議題は来週の                 ← 話している途中（約 1 秒ごとに書き直される）
```

発話中は暫定行が 1 行のまま書き換わっていきます。

```
… [00:00:07] 議題は                        約 1 秒後
… [00:00:07] 議題は来週の                  約 2 秒後
… [00:00:07] 議題は来週のリリース 経済      約 3 秒後（まだ誤りを含む）
… [00:00:07] 議題は来週のリリース計画について 約 4 秒後
[00:00:00] 議題は来週のリリース計画についてです。   ← 連続音声を最長 20 秒で区切って保存
```

- **確定結果**（時刻付きの通常行）だけがファイルに保存されます
- **暫定結果**（`…` で始まる灰色の行）は表示のみで、保存されません
- 暫定文は**後続の音声を受けて書き直されます**。確定時には同じ発話区間を
  hybrid（whisper / qwen の既定）では全体と短い区間の両方で認識するため、暫定文と内容が異なる場合があります

### 保存先

`transcripts/YYYY-MM-DD_HHMMSS.txt` に会議 1 回分を保存します。

自動要約が有効な場合、要約AIが会議全体のタイトルも付けます。録音終了後
（最終要約・翻訳の書き出し後）に、そのタイトルをファイル名へ加えます
（例: `2026-10-16_095529_リリース計画.txt`）。会議ボード（`.md` など）や翻訳（`.ja.txt`）も
同じ名前にそろえます。同名のファイルがあれば上書きせず `-2` などを付けます。
自動要約が無効な場合や、タイトルが付かなかった場合は日付だけの名前のままです。

```
# 会議文字起こし  開始: 2026-10-16 09:55:29
[00:00:03] 本日の会議を始めます
[00:00:07] 議題は来週のリリース計画についてです
# 終了: 2026-10-16 10:42:11  (124 行)
```

各行の時刻は **会議開始からの経過時間** です。1 行ごとに `flush` するため、
異常終了しても直前までの内容が残ります。

<a id="transcribe-files"></a>

### 動画・音声ファイルを文字起こしする

録画した会議や講演の動画、録音した音声ファイルを、録音時と同じ音声認識
（区間検出 → 認識 → 整形・重複除去。置換辞書や profile も同じ）で文字にします。

```bash
sokki transcribe meeting.mp4                      # 1 ファイル
sokki transcribe --out ./notes ~/Movies/talks/    # ディレクトリをまとめて (中を再帰的にたどる)
sokki transcribe --summary meeting.mp4            # 最後に要約 (会議ボード) も作る
sokki transcribe --profile en lecture.mkv         # 英語 (en profile なら日本語訳も)
```

- **入力**: ffmpeg が読めるファイルなら形式を問いません（映像は無視し、最初の音声トラックを使います）。
  ディレクトリを渡すと、`mp4 mov mkv webm avi m4v mp3 m4a wav flac ogg opus aac wma` を名前順に処理します
- **出力**: 保存先（`--out`、既定は設定の保存先 `transcripts/`）に、元のファイル名で作ります
  - `<名前>.txt` … 時刻は **ファイル先頭からの経過時間**
  - `<名前>.srt` … 字幕。認識は発話区間ごとなので、区間の中の字幕の切れ目は区間の長さを
    **文字数で割り振った推定値**です。字幕は区間の中に収め、短すぎる字幕は隣とまとめます
    （区間そのものが 0.3 秒未満のときだけ、0.3 秒表示するため区間の終わりを少し超えます）。
    1 行が長い字幕（全角でおよそ 21 文字を超えるもの）は、読点などの区切りやすい位置で 2 行に分けます
    （字幕 1 枚は 2 行まで。短い字幕をまとめたときは、2 行に収めるため 1 行が長くなることがあります）
  - 翻訳する設定なら `<名前>.ja.txt`、`--summary` なら `<名前>.md`（会議ボード）も
  - 名前が重なる（`a.mp4` と `a.wav`、sokki が作っていない `a.md` などが既にある等）と `-2` などを付けます。
    sokki が作っていないファイル（作業用の `<名前>.partial.*` と同じ名前のものを含む）は上書きも削除もしません
- **要約は `--summary` を付けたときだけ**作ります（録音と違い既定では作りません）
- 処理中は進捗（割合・処理した位置・残り時間の目安）を表示します。認識は実時間を待たないので、
  長いファイルも録音より速く終わります（速さは backend と PC によります）

**処理済みは飛ばします。** 保存先の `.sokki-transcribe.json` に、内容（SHA-256。毎回ファイル全体を読んで確かめます）と
結果に効く設定（backend・モデルの場所と中身の更新（モデルのディレクトリ内の全ファイルの更新時刻と大きさ）・認識の実行環境と whisper-server の接続先・言語・確定処理・
初期プロンプト・置換辞書・区間検出・翻訳の設定）を記録し、どれも同じで成果物が揃っているファイルは処理しません。
内容や設定を変えたファイルは作り直します。sokki 自体を更新しただけでは作り直さないので、
その場合や記録に含まれない理由で作り直したいときは `--force` を付けてください（全て作り直します）。

**途中で止めても続きから再開できます。** Ctrl-C を押すと、処理中のファイルはそこまでを
`<名前>.partial.txt` / `.partial.srt` に保存し、残りのファイルは処理せずに終了します
（終了コード 130。完了扱いにはしません）。
同じコマンドをもう一度実行すると、終わっていないファイルから処理します。
認識・保存・要約・翻訳のどれかに失敗したファイルも完了扱いにせず、次の実行で処理し直します。
作り直しの途中で止めたり失敗したりした場合、以前の完了版はそのまま残ります。

<a id="setup-qwen"></a>

## Qwen3-ASRで文字起こしする準備

Apple SiliconとPython 3.12の隔離環境を使います。**OllamaでQwenを取得しても、この音声認識には使えません。**
以下は別々に実行しても同じパスを使う例です。依存とモデルの取得を会議前に完了させます。

```sh
brew install python@3.12 git
python3.12 -m venv "$HOME/.venvs/sokki-qwen"
"$HOME/.venvs/sokki-qwen/bin/python" -m pip install -r requirements-qwen.txt
"$HOME/.venvs/sokki-qwen/bin/hf" download mlx-community/Qwen3-ASR-1.7B-bf16 \
  --revision e1f6c266914abc5a46e8756e02580f834a6cf8a7 \
  --local-dir "$HOME/models/Qwen3-ASR-1.7B-bf16"
```

[`requirements-qwen.txt`](requirements-qwen.txt)が `mlx-audio` の固定commit、`mlx` / `mlx-metal`、
NumPy、Hugging Face Hubを導入します。`hf` はこの環境に入るモデル取得用CLIです。
音声認識モデルの重みは約4.1GBで、Python環境・キャッシュ・実行時メモリも別途必要です。
モデルはディレクトリ全体を保持してください（`config.json`、`model.safetensors`、tokenizer等）。
任意の量子化版や別モデルへの互換性は保証していません。
[Python導入](https://formulae.brew.sh/formula/python@3.12) / [hf download](https://huggingface.co/docs/huggingface_hub/guides/cli)

### 録音を始めずに準備を確認する

```sh
"$HOME/.venvs/sokki-qwen/bin/python" -m pip check
"$HOME/.venvs/sokki-qwen/bin/python" -c 'import mlx.core, numpy; from mlx_audio.stt import load; print("imports OK")'

# 実製品と同じworkerでモデルをロードし、合成無音を認識して終了する（マイクは開かない）
HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 HF_DATASETS_OFFLINE=1 \
  "$HOME/.venvs/sokki-qwen/bin/python" internal/qwen/worker.py \
  "$HOME/models/Qwen3-ASR-1.7B-bf16" < /dev/null
```

最後のコマンドで `{"kind": "ready"}` が出て正常終了すれば、モデルロードと無音推論まで確認できています。
単に `pip install` が成功しただけより深い確認です。実行にはメモリと時間を使います。

```sh
./bin/sokki --backend qwen --final-strategy whole --lang ja --model "" \
  --qwen-python "$HOME/.venvs/sokki-qwen/bin/python" \
  --qwen-model "$HOME/models/Qwen3-ASR-1.7B-bf16" --auto-summary=false --translate ""
```

要約を使う場合は `--auto-summary=false` を `--auto-summary=true` に変え、[Claude](#setup-claude)または
[Ollama](#setup-ollama)の準備・設定を追加します。

- 現行Qwen経路は **`--lang ja` のみ**。`auto` / `en`、`--prompt`、`--server-url` は使えません。
- `--model ""` は既存YAMLのWhisperモデル指定を空にします。Qwen専用YAMLでも `transcription.model: ""` にします。
- Pythonとモデルは**絶対パス**を指定します。YAML内では `$HOME` や `~` を展開せず、`/Users/あなた/...` と書いてください。
- `--final-strategy hybrid` も選択可能です。`whole` は区間全体1回、`hybrid` は全体と分割・必要時retryを合流します。
- Whisperへ戻すときは `--backend whisper --final-strategy hybrid --model /absolute/path/to/ggml-model.bin` を指定します。
- 音声認識モデルのロードは録音開始前に行います。**要約LLMの背景ロードとは別**です。

<a id="setup-cohere"></a>

## Cohere Transcribe 2で文字起こしする準備（既定）

[Cohere Transcribe 2](https://huggingface.co/CohereLabs/cohere-transcribe-2.0)（2B、Apache-2.0）を
ローカルのPython workerで動かします。FLEURS日本語test（650発話）では
CER 2.32%で、Whisper large-v3-turbo（4.74%）より有意に低い結果でした
（[認識精度の比較](#asr-eval)）。ただし実会議音声での優位はまだ確かめていません。

**通常は何もしなくてかまいません。** 初回の起動時に確認のうえ、次のものを
`~/.local/share/sokki/cohere`（`$XDG_DATA_HOME` があれば `$XDG_DATA_HOME/sokki/cohere`、Windows は `%LOCALAPPDATA%\sokki\cohere`）に用意します。
先に用意しておく場合や、AI（MCP）から起動する場合は `sokki setup` を実行します。

```sh
sokki setup            # 準備済みなら何もしない。--force で作り直す
```

| 用意するもの | 内容 |
|---|---|
| Python 3.12 の隔離環境（約 1 GB） | uv があれば uv で作る（Python が無ければ uv が取得）。無ければ `python3.12` を使う |
| 依存 | [`internal/cohere/requirements.txt`](internal/cohere/requirements.txt) の固定版。transformers は Cohere Transcribe 2 対応が正式版に入るまで、**未リリースのmainの固定commit**（ソースアーカイブ。Git 不要） |
| モデル（約 4 GB） | `CohereLabs/cohere-transcribe-2.0` の固定revision |
| ffmpeg | 依存の imageio-ffmpeg が同梱する静的ビルド（macOS は AVFoundation、Windows は DirectShow に対応）。PATH に ffmpeg があればそちらを優先 |

- 最後にモデルを実際に読み込んで確認し、成功したときだけ準備完了として記録します。途中で止まっても次回やり直します（モデルの取得は続きから）。
- sokki の更新で依存かモデルの版が変わった場合は、起動時に作り直しを確認します。
- PyTorch は Apple Silicon の MPS（GPU）で動きます。Windows では CPU で動きます（`sokki setup` が入れる Windows 版 PyTorch は CPU 版のため、NVIDIA GPU があっても使いません）。
  CPU では認識に時間がかかり、メモリが 16 GB 未満なら省メモリの形式 (bfloat16) を使います。会議中はモデルの重み（約 4 GB）のメモリを使い続けます。
- 対応言語は **`--lang ja` / `en`**。`--prompt`、`--server-url` は使えません。
- 逐次（ストリーミング）出力はありませんが、sokkiはVADで区切った区間ごとに認識するので、そのまま使えます。
- `--final-strategy` を省略すると `whole`（区間全体を1回認識）になります。録音時と同じ経路での評価（下記「録音時と同じ経路で比べる」）で、
  `whole` は `hybrid` より CER が低く（3.59% 対 4.03%、有意差あり。長い発話を 12 秒ちょうどで区切っていたときの測定）、推論時間も約半分だったためです。`--final-strategy hybrid` も指定できます。

<a id="install-locations"></a>

### 入る場所と片付け方

sokki 自身が書き込むのは下の表の場所だけです。管理者権限は使わず、PATH・レジストリ・サービス・ドライバーも変更しません。
Go・uv・仮想オーディオデバイス（Loopback / BlackHole / VB-CABLE）・Claude Code はご自身で入れたもので、sokki は入れも消しもしません。

| 中身 | macOS | Windows |
|---|---|---|
| sokki 本体 (`go install`) | `~/go/bin/sokki` | `%USERPROFILE%\go\bin\sokki.exe` |
| Cohere の環境（Python 環境・依存・ffmpeg・モデル、約 5 GB） | `~/.local/share/sokki/cohere` | `%LOCALAPPDATA%\sokki\cohere` |
| uv が取得した Python 3.12（Cohere の環境が参照する） | `~/.local/share/uv/python` | `%APPDATA%\uv\python` |
| uv のダウンロードキャッシュ（約 1 GB） | `~/.cache/uv` | `%LOCALAPPDATA%\uv\cache` |
| 設定ファイル（自分で作った場合だけ） | `~/.config/sokki/config.yaml` | `%USERPROFILE%\.config\sokki\config.yaml` |
| 文字起こし・議事録 | 既定はカレントディレクトリの `transcripts/` | 同左 (`transcripts\`) |
| セッションの記録（AI/MCP から起動したときだけ） | `~/.local/state/sokki/sessions` | `%USERPROFILE%\.local\state\sokki\sessions` |

- uv の Python とキャッシュは uv の置き場所にあり、ほかの uv のプロジェクトと共有されます。**uv の Python を消すと Cohere の環境が動かなくなります**（`sokki setup --force` で作り直せます）。キャッシュは消しても動作に影響しません。
- sokki を片付けるときは、Cohere の環境のフォルダーと sokki 本体を消します。uv も使わないなら `uv cache clean` と `uv python uninstall 3.12` を実行してから uv を削除します。
  文字起こし・設定ファイル・セッションの記録は自動では消えないので、要らなければ手で消してください。

自分で用意した Python とモデルを使う場合は、両方を**絶対パス**で指定します
（YAMLでは `transcription.cohere_python` / `cohere_model`）。指定した場合、sokki は環境を用意しません。

```sh
sokki --cohere-python /absolute/path/to/python --cohere-model /absolute/path/to/cohere-transcribe-2.0
```

<a id="setup-claude"></a>

## Claudeで自動要約する準備（既定）

**ClaudeのWeb/デスクトップアプリだけでなく、`claude` コマンドが必要です。**
sokkiを起動するユーザー・ターミナルから利用できる状態にします。
[Claude Code公式の導入・認証手順](https://code.claude.com/docs/en/quickstart)

```sh
brew install --cask claude-code
claude --version
claude                        # 初回の認証を済ませ、終了しておく
```

Claude Codeを利用できる契約・API認証などとネット接続が必要です。
インストールだけでは認証は完了しません。会議前に、sokkiが使う実行オプションでも確認します。
**次の確認は小さな生成リクエストを送り、利用枠・課金の対象になり得ます。** 会議内容は送りません。

```sh
printf '%s\n' 'JSONで {"topic":"接続確認","summary":"接続できました"} を返してください。' | \
  claude -p --output-format json --tools "" --strict-mcp-config --no-session-persistence
```

認証・利用上限・ネットワークエラーがなくJSONが返ることを確認します。
音声認識の起動例に `--auto-summary --summary-provider claude --summary-model ""` を追加すると使えます。
この構成では確定した文字起こしがClaudeへ送られます。認証失敗等では要約が失敗し、文字起こしは続きます。

<a id="setup-ollama"></a>

## Ollamaでローカル要約する準備（任意）

**Ollama本体・起動済みサーバー・取得済みモデルの3つを用意します。**
[公式ダウンロード](https://ollama.com/download/mac)からmacOSアプリを導入して起動します。
CLIで導入した場合は別ターミナルで `ollama serve` を起動しておきます。
アプリ等ですでに起動している場合は、サーバーを重複起動しません。
[公式CLI手順](https://docs.ollama.com/cli)

```sh
ollama --version
curl --fail --max-time 5 http://127.0.0.1:11434/api/version
ollama pull qwen3.5:9b         # 会議前に取得を完了。モデルだけで約6.6GB
ollama list                   # qwen3.5:9b が一覧にあること
```

製品の動作確認はOllama 0.33.3 / `qwen3.5:9b` で行いました。
比較した小型候補は `qwen3.5:9b`、`qwen3:8b`、`gemma4:e4b` です。
JSON schemaと `think:false` に対応するローカルモデルが必要で、全Ollamaモデルへの互換性は保証しません。
モデル容量とは別に実行時メモリを使い、音声認識モデルと同時に常駐します。
比較環境はM4 Max / 128GBであり、他のMacでの速度・メモリ余裕を保証するものではありません。
要約品質には課題が残るため、Claudeからの切替は明示した場合だけです。

会議前に、ダウンロード済みモデルをロードできるか確認できます（生成はしません）。

```sh
curl --fail --max-time 120 http://127.0.0.1:11434/api/chat \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen3.5:9b","messages":[],"stream":false,"think":false,"keep_alive":"5m","options":{"temperature":0,"seed":42,"num_ctx":16384,"num_predict":4096}}'
```

HTTP成功だけでなく、応答が `done: true`、`done_reason: "load"`、指定モデルであり、
`error` がないことを確認します。これはロード確認で、要約の内容品質の合格判定ではありません。

以下は上のQwen音声認識の準備も済ませた場合の起動例です。
Whisperを使う場合は[Whisperの起動例](#setup-whisper)の `--auto-summary=false` を外し、
同じ `--auto-summary` と要約用フラグを加えます。

```sh
./bin/sokki --backend qwen --final-strategy whole --lang ja --model "" \
  --qwen-python "$HOME/.venvs/sokki-qwen/bin/python" \
  --qwen-model "$HOME/models/Qwen3-ASR-1.7B-bf16" \
  --auto-summary --summary-provider ollama --summary-model qwen3.5:9b \
  --summary-ollama-url http://127.0.0.1:11434
```

- URLは **数値のloopback IP + HTTP + ポート**。`localhost`、HTTPS、認証付きURL、パス付きURLは現行実装で使えません。
- `summary.command` を設定している場合は削除してください。Ollamaとの併用はできません。
- sokkiはOllamaサーバーの起動や `pull` を行いません。**モデルの背景ロード**のみ行い、録音を待たせません。
- 準備失敗でも録音は続きます。初回要約までの準備完了を確かめたい場合は、会議前のロード確認を済ませます。
- 終了時に共有サーバーやモデルを強制停止しません。保持更新を止め、TTLでの解放に任せます。

要約の時刻・失敗時の挙動・出力ファイルは[自動要約](#自動要約)を参照してください。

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
| Qwen | 上の `pip check`、import、worker無音起動 | `ready`を返して正常終了 |
| Claude要約 | `claude --version`、上のJSON生成確認 | 認証・利用枠を含めてリクエスト成功 |
| Ollama要約 | `/api/version`、`ollama list`、上のロード確認 | サーバー・モデル名・ロード成功を確認 |
| MCP | 同じpaneで `panecom whoami`、`./bin/sokki mcp --check-panecom` | 起動先セッション・paneが解決できる |
| 設定 | 自動読込YAMLの `backend` / `model` / `summary` / 保存先 | 今回使わないモデル名やコマンドが残っていない |

初回導入時は短い音声で録音→Ctrl-C→ `.txt` 保存まで一度確認してください。
要約なしで確認する場合は `--auto-summary=false` を付けます。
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

## 設定ファイル


毎回フラグを指定しなくて済むよう、YAML で設定できます。

```sh
mkdir -p ~/.config/sokki
cp sokki.example.yaml ~/.config/sokki/config.yaml
./bin/sokki list                           # 正確なデバイス名を確認
$EDITOR ~/.config/sokki/config.yaml        # capture.device を書き換える
```

profile未指定なら `~/.config/sokki/config.yaml` の共通rootを**自動で読み込みます**
（無ければ従来どおり既定値で動作）。自動で読む場所はこの1つだけです。
他の場所に置いた設定は `--config` で、同じファイル内の名前付きprofileは
`--profile` で明示してください。両方同時にも指定できます。

別の場所に置いた設定を使う場合:

```sh
./bin/sokki --config /path/to/config.yaml
```

### 設定できる項目

```yaml
capture:
  type: device                 # 現在は "device" のみ
  device: "Conference Output"  # `sokki list` で確認した名前
transcription:
  # backend: cohere            # cohere (既定) / whisper / qwen
  # final_strategy: hybrid      # hybrid / whole。省略時は cohere が whole、それ以外は hybrid
  language: ja                 # ja / en / auto
  model: ""                    # 空なら既定の探索順
  # Qwen 利用時のみ絶対パスで指定
  # qwen_python: "/Users/you/.venvs/sokki-qwen/bin/python"
  # qwen_model: "/Users/you/models/Qwen3-ASR-1.7B-bf16"
  # Cohere を自分で用意した環境で使う場合のみ絶対パスで指定 (省略時は sokki setup の環境)
  # cohere_python: "/Users/you/.venvs/sokki-cohere/bin/python"
  # cohere_model: "/Users/you/models/cohere-transcribe-2.0"
  # 置換辞書 (下記「固有名詞を直す（置換辞書）」)
  # replacements:
  #   - from: "クバネティス"
  #     to: "Kubernetes"
output:
  directory: transcripts
```

全項目の説明は同梱の [`sokki.example.yaml`](sokki.example.yaml) を参照してください。

<a id="replacements"></a>

### 固有名詞を直す（置換辞書）

社名・製品名・人名など、毎回同じように誤認識される語は `transcription.replacements` で直せます。
認識した文に機械的に当てるので、どの backend でも使えます。特に Cohere / Qwen は `--prompt`
（固有名詞のヒント）が使えないため、表記を直す手段はこれだけです。

```yaml
transcription:
  replacements:
    - from: "クバネティス"
      to: "Kubernetes"
    - from: "オープンシフト"
      to: "OpenShift"
    - from: "えーと、"     # to: "" で削除
      to: ""
```

- 画面表示・保存・要約・翻訳のすべてに、置換後の文が使われます（音声は対象外）。
- 書いた文字列と完全に一致した部分だけを置き換えます。大文字・小文字、全角・半角は区別します。
- 同じ位置に複数の `from` が当てはまる場合は長い方を優先します。置換後の文字列をさらに置換することはありません。
- `from` の重複や空はエラーになります。profile で `replacements` を書くと、元の辞書を丸ごと置き換えます
  （`replacements: []` で無効化）。

### 優先順位

**明示した CLI フラグ > 設定ファイル > 既定値**

```sh
# 設定ファイルに device: "BlackHole 2ch" と書いてあっても、
# この実行では Loopback 側を使う
./bin/sokki --device "Conference Output"
```

指定しなかった項目だけが設定ファイルの値を使います（項目ごとに独立して判定します）。

### 設定ファイルのエラー

誤りは**黙って無視せず停止**します。ファイル名・行番号・原因を表示します。

- 未知のキー（打ち間違い）
- 重複したキー
- 値の型の誤り（`device: 123` のような数値・真偽値。名前として使うなら `"123"` と引用符で囲む）
- 未対応の `capture.type`
- **空欄**（`device: ""` や `device:`）— 既定デバイスへ黙って戻さず停止します
- 複数の YAML 文書（`---` 区切り）— 2 文書目以降が無視されるのを防ぐため

> モデル名など一部の任意項目は `""` を許可します。`transcription.model: ""` はWhisperでは既定探索、QwenではWhisper用指定なしの意味です。Ollama選択時の `summary.model` は必須です。

```
エラー: 設定ファイルの内容が不正です (/Users/you/.config/sokki/config.yaml):
  yaml: unmarshal errors:
    line 3: field devicce not found in type config.CaptureSection
対処: sokki.example.yaml を参考に、キー名・字下げ・値の型を確認してください
```

## BlackHole 2ch を使う（無料）

Loopback を持っていない場合、無料の [BlackHole](https://github.com/ExistentialAudio/BlackHole) が使えます。
会議音声を BlackHole と自分のヘッドホンの**両方**へ流すために、
macOS の **Multi-Output Device** を作成します。

### 1. BlackHole 2ch をインストール

```sh
brew install blackhole-2ch
```

インストール後、`./bin/sokki list` に `BlackHole 2ch` が出れば成功です
（出ない場合は再起動が必要なことがあります）。

### 2. Multi-Output Device を作る

これを作らないと、会議音声が BlackHole にだけ流れて**自分に聞こえなくなります**。

1. **Audio MIDI 設定**（`/Applications/Utilities/Audio MIDI Setup.app`）を開く
2. 左下の **＋** → **「複数出力装置を作成」**
3. 右の一覧で **自分のヘッドホン／スピーカー** と **BlackHole 2ch** の両方にチェック
4. **自分のヘッドホン／スピーカーを「主装置」** にする
5. BlackHole 2ch の **「ドリフト補正」にチェック**を入れる
6. 分かりやすい名前（例: `会議 + 録音`）に変更する

> 手順の詳細は
> [BlackHole 公式の Multi-Output Device 手順](https://github.com/ExistentialAudio/BlackHole/wiki/Getting-Started%3A-Creating-a-Multi-Output-Device)
> を参照してください。

### 3. 会議アプリの出力先を変える

会議アプリ（Teams / Zoom 等）の**スピーカー設定**を、作成した
Multi-Output Device（例: `会議 + 録音`）に変更します。

> `sokki` は音声の出力先を自動で変更しません。この設定はご自身で行ってください。

### 4. sokki の入力を BlackHole にする

```yaml
capture:
  device: "BlackHole 2ch"
```

または `./bin/sokki --device "BlackHole 2ch"`

### 音が聞こえない場合の確認

| 症状 | 確認すること |
|---|---|
| 自分に会議音声が聞こえない | Multi-Output Device に**ヘッドホンも**含まれているか。会議アプリの出力先が Multi-Output Device になっているか |
| 文字起こしが始まらない（無音のまま）| 会議アプリの出力先が Multi-Output Device か。`capture.device` が `BlackHole 2ch` か |
| 音が途切れる・ずれる | Multi-Output Device で BlackHole 2ch の**ドリフト補正**が有効か。主装置が自分のヘッドホンか |
| `BlackHole 2ch` が一覧に出ない | インストール後に Mac を再起動。`sokki list` で名前を再確認 |

## モデルを持っていない場合

Superwhisper などを使っておらず手元に ggml モデルが無い場合、無料で入手できます。
**自動ダウンロードは行いません**（どこから何を取得するかを明示するためです）。

モデルは [Hugging Face の whisper.cpp 公式リポジトリ](https://huggingface.co/ggerganov/whisper.cpp)
から入手できます。

| モデル | ファイル名 | サイズの目安 | 用途 |
|---|---|---|---|
| large-v3-turbo | `ggml-large-v3-turbo.bin` | 約 1.6 GB | **推奨**。精度と速度のバランスが良い |
| medium | `ggml-medium.bin` | 約 1.5 GB | large が重い場合 |
| small | `ggml-small.bin` | 約 0.5 GB | 省メモリ。日本語の精度は落ちる |
| base | `ggml-base.bin` | 約 0.15 GB | 動作確認用 |

取得して任意の場所に置いたら、設定ファイルで絶対パスを指定します。

```yaml
transcription:
  model: "/Users/you/models/ggml-large-v3-turbo.bin"
```

または `./bin/sokki --model /Users/you/models/ggml-large-v3-turbo.bin`

> [Whisperの既定探索先](#setup-whisper)に置けば、モデルパスの指定なしでも読み込まれます。

## 日本語と英語が混ざる会議

この節はWhisper経路向けです。現行Qwen経路は `ja` のみ対応します。

`language` に `auto` を指定すると、**区間ごとに**言語を自動判定します。

```yaml
transcription:
  language: auto
```

または `./bin/sokki --lang auto`

```
[00:00:01] 本日の会議を始めます
[00:00:04] Let's review the release plan.
```

### 制限（重要）

言語判定は **VAD が区切った確定区間ごと**に行われます。
**同一区間の中で言語が頻繁に切り替わる場合の正しい出力は保証しません。**

間を置かずに「日本語 → 英語」と話すと 1 つの区間にまとまり、
**先に判定された言語だけが出力され、もう一方が欠落することがあります**
（合成音声での実測で確認済み）。これは whisper が 1 回の推論単位につき
1 言語を選ぶ仕様によるもので、本ツール側では回避していません。

**暫定表示との組み合わせ**: 暫定行は発話開始から約 1 秒の短い音声を認識するため、
`auto` では言語の判定が安定せず、**暫定文が実際と違う言語で出ることがあります**。
確定時に区間全体をもう一度認識するので、最終的な保存内容はそれより安定します。
表示途中の文は誤り得るものとしてお読みください。

安定させたい場合:

- 言語を切り替えるときに**一拍置く**（無音が入れば別区間になります）
- 使う言語が決まっているなら `ja` / `en` を**明示する**（`auto` より安定します）
- 暫定の誤りが気になるなら `--interim-interval` を長くするか `--interim=false`

## 入力デバイスを変える

```sh
./bin/sokki list                           # 一覧を表示
./bin/sokki --device "Jabra Elite 10"      # その実行だけ変える
```

`sokki list` は設定ファイルに貼れる形で名前を表示します。

```
音声入力デバイス一覧 (capture.device に指定できる名前):

  "Conference Output"
  "BlackHole 2ch"
  "MacBook Proのマイク"

設定ファイル (~/.config/sokki/config.yaml) に書く場合:

  capture:
    device: "Conference Output"

その実行だけ指定する場合:

  sokki --device "Conference Output"
```

**設定ファイルが壊れていても `sokki list` は動きます**（設定もモデルも読まないため）。
デバイス名を確認してから設定を直せます。

恒久的に変えるなら設定ファイルに書きます。

```yaml
capture:
  device: "社内会議キャプチャ"    # 名前を変えた Loopback デバイスでも可
```

既定は `Conference Output` です。指定したデバイスが見つからない場合は
**システム既定のマイクに切り替えず、エラーで停止**し、検出したデバイス一覧を表示します
（自分の声の混入を防ぐため）。

## モデル・言語を変える

この節のモデルファイル・言語・prompt指定はWhisper経路向けです。

```sh
./bin/sokki --model ~/models/ggml-large-v3.bin
./bin/sokki --lang en
./bin/sokki -l ja                               # --lang の短縮形
./bin/sokki --lang auto                           # 日英混在の会議
./bin/sokki --prompt "KDDI, Red Hat, OpenShift"   # 固有名詞のヒント
```

設定ファイルなら:

```yaml
transcription:
  language: auto
  model: "/Users/you/models/ggml-large-v3-turbo.bin"
```

`--prompt` はWhisper経路だけの認識ヒントです。表記改善は保証せず、別の箇所が変化することもあります。

## 主なオプション

| オプション | 既定値 | 説明 |
|---|---|---|
| `--config` | `~/.config/sokki/config.yaml` | 設定ファイルのパス |
| `--profile` | 無効 | 読み込む設定ファイルのトップレベル `profile.NAME` を必須選択。`--config FILE` と併用可 |
| `--device` | `Conference Output` | 入力デバイス名 |
| `--model` | 自動探索 | ggml モデルのパス |
| `--backend` | `cohere` | `cohere` / `whisper` / `qwen` |
| `--final-strategy` | `cohere` は `whole`、それ以外は `hybrid` | `hybrid` (全体+分割/C7) / `whole` (全体1回) |
| `--qwen-python` | — | Qwen 用の隔離 Python 実行ファイルの絶対パス |
| `--qwen-model` | — | ローカル Qwen3-ASR BF16 モデルディレクトリの絶対パス |
| `--cohere-python` | `sokki setup` の環境 | Cohere 用の隔離 Python 実行ファイルの絶対パス（`--cohere-model` と一緒に指定） |
| `--cohere-model` | `sokki setup` の環境 | ローカル Cohere Transcribe 2 モデルディレクトリの絶対パス |
| `--lang`, `-l` | `ja` | 認識する言語（`ja` / `en` / `auto`）|
| `--translate` | 無効 | ライブ翻訳を明示選択 (`en-ja` のみ) |
| `--llm-provider` | `claude` | 要約と翻訳で共有する AI (`claude` / `ollama`) |
| `--llm-model` | 空 | 共通モデル。Ollama では必須 |
| `--llm-ollama-url` | `http://127.0.0.1:11434` | 共通の既存 Ollama server (数値loopbackのみ) |
| `--out` | `transcripts` | 保存先ディレクトリ |
| `--interim` | `true` | 暫定結果を表示する |
| `--silence` | `500ms` | この長さの無音で発話を確定 |
| `--interim-after` | `1s` | 発話開始から最初の暫定表示までの時間 |
| `--interim-interval` | `1s` | 暫定表示を更新する間隔 |
| `--max-segment` | `20s` | 1 区間の最大長（話し続けてもここまでに区切る）|
| `--split-search` | `5s` | 最大長の手前この幅のうち、最も音の小さい位置で区切る（0 で最大長ちょうど）|
| `--vad-threshold` | `0.0002` | 発話判定の下限しきい値（約 -74 dBFS）|
| `--vad-release` | `0.1` | 発話中、その区間の声よりこの比で小さい音（0.1 = 20 dB 下）を無音とみなす（0 で無効）|
| `--vad-min-voiced` | `100ms` | 区間の確定に必要な有声音（母音など周期を持つ音）の長さ（0 で無効）|
| `--vad-initial-floor` | `0.004` | 雑音床の初期値（0 で `--vad-threshold` と同じ）|
| `--vad-voiced-onset` | `true` | 雑音に埋もれた小さい声も、母音なら発話とみなす |
| `--threads` | CPU 数の半分 | 推論スレッド数 |
| `--server-url` | — | 起動済み `whisper-server` を使う |
| `--list-devices` | — | デバイス一覧を表示して終了（`sokki list` と同じ）|
| `--pane-role` | — | AI 連携時の panecom role 名（指定すると会議ボードを表示）|
| `--session-id` | — | 会議 ID（省略時は開始時刻から生成）|
| `--mux-session` | — | Zellij / tmux のセッション識別子（省略時は環境から判定）|
| `--board` | `true` | pane 内に会議ボードを表示する |

### 区間検出（VAD）の仕組み

20ms ごとの音量と周期性（母音らしさ）で、発話の始まりと終わりを判定します。

- **始まり**：雑音床（無音中の音量から推定）の 3 倍を超える音が 100ms 続くと発話とみなします。
  母音のように周期を持つ音は、雑音床をわずかに超えるだけでも発話とみなします（雑音に埋もれた小さい声を拾うため）。
- **終わり**：その区間の声より 20 dB 小さい音（`--vad-release`）が `--silence` の長さ続くと確定します。
  大きい声の話者でも、文の間の背景雑音で区切れます。
- **捨てる区間**：母音を 100ms（`--vad-min-voiced`）含まない区間（息・物音・キーボード）と、
  音量の起伏がない周期音（電源ハム・ファンの唸り）は認識に回しません。
  捨てた区間の音量は雑音床として学び、空調が途中で入った場合なども数秒で追従します。
- 雑音床は高め（`--vad-initial-floor`）から始め、静かな入力なら 1 秒ほどで下がります。

### 調整の目安

- **細かい発話が拾われない** → `--vad-min-voiced 60ms`（短い相づちを捨てにくくする）
- **エアコン等の雑音を拾う** → `--vad-threshold` を上げる（例 `0.004`。小さい声は拾いにくくなる）
- **1 行が長すぎる** → `--max-segment 12s`（確定行が出るまでの遅れも短くなる）
- **語尾が切れる** → `--silence 1s`
- **表示をもっと速くしたい** → `--interim-after 500ms --interim-interval 500ms`
  （詳しくは「[リアルタイム表示の挙動](#リアルタイム表示の挙動)」）

入力プロセスが生きたまま音声サンプルを 10 秒間返さなくなった場合、
`sokki` は途中の発言を確定してから取り込みを再接続します。
画面に再接続の警告を出し、その間の音声は記録できません。

## リアルタイム表示の挙動

話している間、**同じ 1 行が書き換わっていき**、発話が終わると確定行になります。

```
… [00:00:03] こんにち                    ← 発話開始から約 1 秒
… [00:00:03] こんにちは、日本の皆さん      ← 同じ行が更新される
[00:00:03] こんにちは、日本の皆さん        ← 発話区間を確定・保存
```

暫定行と確定行の時刻は発話区間の開始時刻です。
暫定文は文字を足していくのではなく、**発話開始からの音声を毎回認識し直して
全体を差し替えます**。そのため途中で**訂正されたり短くなったりすることがあります**。

| タイミング | 動作 |
|---|---|
| 発話開始から約 **1 秒** | 最初の暫定行を表示 |
| 以後約 **1 秒**ごと | 発話開始からの音声を**まるごと再認識**し、暫定行を書き直す |
| 無音 約 **0.5 秒** | 発話区間を確定・保存 |
| 発話が **15〜20 秒**続く | 手前 5 秒のうち最も音の小さい位置で区切って確定・保存 |

- 暫定行は**常に 1 行**で、端末幅に収まるよう直近の発話側を残して表示します
- 暫定行は**ファイルに保存しません**。hybrid（whisper / qwen の既定）では確定時に音声全体と、音の小さい境目で約 5 秒ずつに分けた区間も認識します。wholeでは区間全体だけを認識します。両方の結果を照合して省かれた発話を補います。分割した音声は重複しません
- 出力をリダイレクトした場合（非 TTY）は、暫定行を出さず確定行だけを出します
- 推論が表示間隔に追いつかないときは、**古い暫定を捨てて最新を優先**します。
  確定結果の保存を優先します。処理が長時間滞って保存できなかった区間があれば、
  終了時に件数を警告します

### 確定済みの行は書き直しません

一度確定してファイルに書いた行は、後から認識し直して修正することはしません。
最大長で区切られた行も同様です。
翻訳を有効にした場合も、この**英語原文**は変更せず、別の翻訳表示だけを更新します。

<a id="setup-translation"></a>

### 英語会議を日本語へライブ翻訳する (明示選択)

英語を認識し（既定の Cohere、または Whisper）、保存された確定原文だけを、共通設定で選んだ Claude または既存のローカル Ollama に渡します。Claude CLI の認証、または Ollama server とモデルは事前に利用者が用意してください。sokki は daemon 起動やモデル取得をしません。Qwen ASR はこの英語翻訳モードでは使えません。

[Claude](#setup-claude)の準備後、組み込みの `en` profile で始められます:

```sh
sokki --profile en      # = sokki --lang en --translate en-ja (音声認識は Cohere)
```

Whisper で認識する場合:

```sh
./bin/sokki --backend whisper --lang en \
  --model "$HOME/models/ggml-large-v3-turbo.bin" \
  --translate en-ja --llm-provider claude --llm-model ""
```

モデルのパスは準備した実ファイルに合わせます。入力デバイスは既存YAMLまたは `--device` で指定します。
[Ollama](#setup-ollama)で使う場合は、起動済みサーバーへ翻訳用モデルを事前に取得します:

```sh
ollama pull gemma4:e4b
ollama list
./bin/sokki --backend whisper --lang en \
  --model "$HOME/models/ggml-large-v3-turbo.bin" \
  --translate en-ja --llm-provider ollama --llm-model gemma4:e4b \
  --llm-ollama-url http://127.0.0.1:11434
```

両例とも既存設定に従って自動要約も動き、同じLLMを使います。翻訳だけなら `--auto-summary=false` を追加します。

設定ファイルなら `transcription.language: en` と、`translation.mode: en-ja`、`llm.provider: ollama`、`llm.model: gemma4:e4b` を指定します。優先順位は明示CLI > 選択profile > 共通root > 既定値です。既定の翻訳は無効で、無効時には翻訳用 Ollama へ一切アクセスしません。戻す場合は `--translate ""`、または選択profileの `translation.mode: ""` でrootからの継承も含めて無効化します（profileなしならrootに設定）。要約と翻訳のprovider/modelは共通です。Ollama指定時は有効な要約も同じモデルを使います。翻訳だけを止めても共通設定は残ります。既存の `--summary-provider/model/ollama-url` と `summary.provider/model/ollama_url` は共通設定の別名として維持します。CLIの新旧同時指定は同じ項目ごとにエラーです。同じ階層では `llm.*` が対応する `summary.*` より優先し、`llm.model: ""` は旧モデル値を明示的に消します。`summary.command` は翻訳有効時には使えません。

原文は従来どおり `<会議>.txt` と IPC に保存されます。翻訳on時は日本語を主表示し、`EN:` に確定原文を併記します。別の `<会議>.ja.txt` に現在の訳と状態、`<会議>.translation.jsonl` にunit/versionの更新履歴を残します。確定原文1行で訳を開始し、次の確定行が最初の行の受領から15秒以内なら2行をまとめて訳し直します。2行目がなければ15秒または終了時にそのunitを閉じます。15秒は原文をまとめる期限で、訳が完成する期限ではありません。先行2原文は文脈だけに使い、訳す対象には含めません。

TTYは英語原文と日本語訳を同じ表示位置で更新し、訳の待機中は「翻訳中…」と表示します。各翻訳unitの番号・状態ヘッダーは表示しません。非TTYはunit/version/state付きの追記で改訂を示します。読み込み中・失敗・終了期限超過でも英語原文と未訳理由を残し、録音と原文保存は続きます。モデル準備は録音開始後の背景処理です。通常の翻訳通信は最大60秒、録音終了後の翻訳処理・保存待ちは原文EOFから最大30秒、その後の最終表示・端末復元待ちは最大2秒です。Claude は安全なCLIプリセットでツール・MCP・セッション履歴を使わず、readinessは実行ファイルの存在のみで認証成功を保証しません。Ollama の `keep_alive:5m` は会議中の常時メモリ保持を保証せず、長い無音の後に再ロードする場合があります。終了時に共有 Ollama モデルを強制unloadしません。

英語原文の確定を待ってから翻訳するため、音声認識の待ち時間もあります。画面の「確定」は表示単位を閉じた意味で、正確な翻訳の保証ではありません。合成英文の製品試験では両providerで否定・条件・金額訂正を保持しましたが、実会議全般の精度は未評価です。Ollamaでは不自然な数値表現があり、要約には原文にない補完も観測しています。Claudeは利用枠・課金の対象になり、次の行での訳し直しも追加呼び出しになります。

### 速さと正確さの調整

```sh
./bin/sokki --interim-after 500ms --interim-interval 500ms   # もっと速く出す
./bin/sokki --silence 1s                                     # 語尾の切れを防ぐ
./bin/sokki --interim=false                                  # 暫定表示を止める
```

- **表示が遅い / 反応が鈍い** → `--interim-after` と `--interim-interval` を短く
- **暫定の誤りが気になる** → `--interim-interval` を長く、または `--interim=false`
- **文が途中で切れる** → `--silence` を長く（例 `800ms`）
- **確定が遅い** → `--silence` を短く（例 `300ms`）

（`--vad-threshold` や `--max-segment` など他の調整は
「[調整の目安](#調整の目安)」を参照）

> 間隔を短くするほど CPU / GPU の負荷は上がります。暫定の更新ごとに
> 発話開始からの音声をすべて認識し直すためです。

## AI と連携する（MCP）

会議中に AI へ「今何を話している？」「決まったことと宿題は？」と聞くと、
AI が文字起こしを読んで答え、**会議ボード**を更新します。
会議ボードは pane の下側に表示され、同時に Markdown に保存されます。
発言ログも会議ボードも、会議中にその場でスクロールして読み返せます。

```
 ▶ 発言ログ 120–135 / 412 行 追従中 ──── Tab 切替 j/k 行 PgUp/PgDn 頁 g/G 先頭末尾
 [00:12:10] 来週のリリースについて…
 … [00:12:18] 担当は山田さんで、                    ← 暫定行はログの末尾で更新
   会議ボード（自動更新） 版 7 1–9 / 34 行 追従中 ──────────────────────────────
 今の話題: 来週のリリース
 要約:
 ・テストを金曜までに終える [00:11:42]
 ・手順の確認は山田さん [00:12:10]
```

画面はおよそ **上 6 : 下 4**（発言ログ : 会議ボード）で、どちらも
スクロールして読み返せます。会議ボードの「今の話題」は固定行にも表示され、
長い要約の末尾を見ている間も確認できます。

| キー | 動き |
|---|---|
| `Tab` | 操作する領域を切り替える（見出しの `▶` が現在の対象）|
| `j` / `k`、`↓` / `↑` | 1 行ずつ移動 |
| `PageDown` / `PageUp`、`Ctrl+d` / `Ctrl+u` | ページ / 半ページ移動 |
| `g` / `G` | 先頭へ / 末尾へ（`G` は最新への追従も再開）|

上へスクロールした領域は**最新への追従を止め**、見出しに `未読 N 行` を出します。
もう一方の領域は更新を続け、録音・保存・自動要約も止まりません。
新しい発言や要約の更新で**読んでいる位置が勝手に飛ぶことはありません**。

<a id="setup-mcp"></a>

### MCPの追加依存と事前確認

- **Zellij または tmux のセッション内**で、`panecom` が使えること
- AI クライアント（Claude Code / Codex 等）が MCP に対応していること

手動CLIの録音にはこの節の依存は不要です。MCPを使う場合のみ、先に導入します。

```sh
brew install zellij            # または brew install tmux
```

[panecomの導入手順](https://github.com/konono/panecom#インストール)でバイナリを用意し、
**MCPプロセスからも見えるPATH**へ置きます。ソースからビルドする場合はpanecom側のGo要件にも従ってください
（手元で確認した版はGo 1.27以上、Zellij 0.45以上またはtmux 3.2以上）。
Zellij/tmuxを起動した中のAI用paneから、同じ作業ディレクトリで確認します。

```sh
command -v panecom
panecom register assistant     # 現在のAI用paneを登録。既存のroleがあればその運用に従う
panecom whoami
./bin/sokki mcp --check-panecom
```

新しく開く録音paneにもffmpegと、選択したWhisper/Qwen/要約ツールが必要です。
GUIから起動するMCPクライアントはターミナルのPATHを引き継がないことがあるので、クライアントの環境設定も確認します。

**Qwenのbackend・Python・モデル、共通LLMのモデル・URL、翻訳の有効化はYAMLで設定してください。**
`start_or_attach` の `profile` で通常config.yaml内の名前を選べます。
省略時は同ファイルの共通rootだけを使います。
ツールにはこれら全てを直接渡す引数はありません。
登録先の `command` も、新機能をビルドしたsokkiの絶対パスにします。

> panecom や多重化セッションが使えない場合、**音声デバイスを開かずにエラー**を返します
> （画面の無い録音を意図せず始めないため）。
> MCP クライアントが Zellij / tmux の環境変数を落とす場合は、MCP サーバーが
> 親プロセスからセッション名と pane ID を復元します。復元できない場合でも、
> **Zellij 自体が使えないとは限りません**。呼び出し元のシェルで
> `panecom whoami` を確認してください。画面のない直接録音には切り替えません。
> MCP と同じ経路の読み取り専用チェックは `./bin/sokki mcp --check-panecom` で行えます。
>
> 開いた pane の role を解決できない場合（AI の pane と panecom の namespace が
> 異なる場合）も、**録音を開始せずに**原因を返します。その際は
> `--panecom-dir`（または環境変数 `SOKKI_PANECOM_DIR`）に AI pane と同じ
> 作業ディレクトリを指定してください。

### AI クライアントへの登録

```json
{
  "mcpServers": {
    "sokki": {
      "command": "/absolute/path/to/bin/sokki",
      "args": ["mcp"]
    }
  }
}
```

`sokki mcp` 自体は**音声デバイスを開きません**。録音は専用 pane の別プロセスで動きます。

### 使い方

1. AI に「会議の文字起こしを始めて」と頼む（AI が `start_or_attach` を呼ぶ）
2. 新しい会議ごとに専用 pane が開き、録音が始まる。**フォーカスは AI の pane に残る**
3. 上側で発言ログ、下側で会議ボードを見る
4. 聞き逃したら AI に質問する。AI が答え、会議ボードを更新する
5. AI に「録音を止めて」と頼むか、録音 pane で `Ctrl-C`

### 自動要約

MCP の `start_or_attach` と手動 CLI で始めた会議は、**質問しなくても**会議ボードが
自動で作られます。不要な場合は `--auto-summary=false` または設定ファイルの
`summary.enabled: false` で無効にできます。

| 設定 | 既定 | 意味 |
|---|---|---|
| `--auto-summary` | 有効 | 発言から会議ボードを自動更新 |
| `--summary-provider` | `claude` | 共通 `--llm-provider` の互換別名 |
| `--summary-model` | Claude CLI の既定 | 共通 `--llm-model` の互換別名。Ollama では必須 |
| `--summary-ollama-url` | `http://127.0.0.1:11434` | 共通 `--llm-ollama-url` の互換別名 |

更新のきっかけは「前回から **90 秒**以上経っていて、確定行が **8 行**以上たまった」とき。
未処理の発言があれば遅くとも **180 秒**で更新します。ただし最初の要約は、
予告や挨拶だけで作らないよう確定行を最低 **3 行**待ちます。
**発言が無い間は要約生成を呼びません。** Ollama を明示選択した場合のみ、
モデル準備と会議中の保持更新を背景で行います。
AI は発言ごとに項目を増やすのではなく、同じ話題や繰り返しを統合して
会議ボード全体を書き直します。

設定ファイルでも指定できます。

```yaml
summary:
  enabled: true
  provider: claude            # 既定。ollama は明示指定
  model: ""                   # Claude では省略時に CLI の既定
  # ollama_url: http://127.0.0.1:11434
  command: []                 # ollama と併用不可
  min_new_lines: 8
  min_interval: 90s
  max_interval: 180s
  max_chars: 2000
```

ローカル要約を試す場合は、Ollama server とモデルを別途用意してから明示します。
録音開始はモデルのロードを待ちません。準備中は未反映の発言を保持し、
`get_status` の `summary.readiness` が `loading` / `ready` / `failed` に変わります。
`summary.state` は要約処理そのものの状態です。

```sh
./bin/sokki --summary-provider ollama --summary-model 'qwen3.5:9b' \
  --summary-ollama-url http://127.0.0.1:11434
```

YAML では共通設定の `llm.provider: ollama`、`llm.model: qwen3.5:9b`、
`llm.ollama_url: http://127.0.0.1:11434` を指定します。旧 `summary.*` 名も使えますが、対応する `llm.*` があればそちらが優先されます。
設定の優先順位は明示した CLI フラグ、YAML、既定値の順です。
戻す場合は `--summary-provider claude --summary-model ""`、または YAML の
`llm.provider: claude` と `llm.model: ""` を指定します。YAML に Ollama のモデル名が
残ると Claude CLI にも渡るため、モデル名も一緒に戻します。
Ollama 選択時はモデル名が必須で、`summary.command` との併用はエラーです。
要約・翻訳を両方止めた `--auto-summary=false --translate ""` のときは Ollama にアクセスしません。

Ollama へは `think:false`、JSON schema、temperature 0、seed 42、context 16384、
出力上限 4096 token を指定します。要約 HTTP は最大 60 秒、背景準備は最大 120 秒です。
`keep_alive: 5m` で会議中は約 4 分ごとに保持を更新しますが、server 側の期限や
他アプリの使用状況によって再ロードが生じ得るため、常時 ready や一定の応答時間は保証しません。
終了時はこの会議の更新通信だけを止め、共有 Ollama のモデルを強制 unload しません。
その後は server の TTL で解放されます。準備失敗・応答失敗時も録音は続き、
発言は未反映のまま残り、Claude への自動切替は行いません。
準備中に録音を止めた場合は保存後に準備をキャンセルし、最終要約を再ロードせず
`summary.final_state: failed` と理由を表示します。

> プロバイダーを起動できない場合（コマンドが無い、未対応の provider など）は、
> **自動要約だけを無効にして録音を続けます**。pane の見出しと `start_or_attach`
> の応答、`get_status` の `auto_summary` は実際の状態を返します。

> 要約のため、**確定した会議テキストが AI プロバイダーへ送られます**。
> 起動時の表示と `get_status` で有効かどうかを確認できます。
> 要約用の子プロセスにはツール実行・MCP・会話履歴を渡していません。
> `codex` はツールを無効にした実行形を確認できていないため、プリセットとしては選べません。
> 任意のコマンドを使う場合は設定ファイルの `summary.command` に配列で指定します。

要約生成に失敗したときは反映位置を進めず、間隔を空けて再試行します。
Ollama の背景準備または保持更新が失敗した場合は、自動再ロードしません。
文字起こしは影響を受けません。状態は `get_status` の `summary` で確認できます。

録音を止めると、確定行の保存を終えてから**最終要約**を 1 回行います。
`stop_session` は保存完了時点で応答し、最終要約の結果は `get_status` の
`summary.final_state` に出ます。

### 保存されるファイル

文字起こしに加え、要約が反映されると次の関連ファイルが作られます。
録音終了時に会議タイトルが付いていれば、どのファイルも `2026-10-16_150000_タイトル` の名前に変わります。

| ファイル | 内容 |
|---|---|
| `2026-10-16_150000.txt` | 文字起こし（確定行のみ） |
| `2026-10-16_150000.md` | **最新の会議ボード**（これが議事録） |
| `2026-10-16_150000.history.md` | 会議ボードの更新履歴（過去の版） |
| `.2026-10-16_150000.board.json` | 会議ボードの控え（終了後も版を引き継ぐため） |

### MCP ツール

| ツール | 動作 |
|---|---|
| `start_or_attach` | 録音中ならその会議を返す。無ければ pane を開いて起動（自動要約も開始）|
| `get_status` | 会議 ID・状態・開始時刻・pane role・保存先 |
| `read_transcript` | 指定位置以降の確定行（`next_from` で続きから） |
| `read_context` | 確定行 + 現在の暫定行 + 会議ボード |
| `publish_summary` | 会議ボードを手動で上書き（通常は自動更新に任せる）|
| `stop_session` | 通常終了を依頼し、確定行の保存を待つ（最終要約は `pending` で続行、結果は `get_status`）|

### 動作の約束

- **AI が接続を閉じても録音は続きます**（録音の寿命は AI の接続から独立）
- **会議ボードは発言から自動で作成・更新されます**（MCP 起点の録音は既定で有効）。
  質問しなくても、確定した発言が 8 行以上たまり前回から 90 秒経つと更新されます
- **二重起動しません**。録音中に `start_or_attach` を呼ぶと既存の会議に接続します
- **会議の内容を pane のシェルに注入しません**。要約の受け渡しはローカル IPC（Unix
  domain socket）で行います
- 自動要約が有効な場合は、停止時に未処理の確定行を対象に最終要約を 1 回行います
- 最後の要約以降に話した内容は、**録音終了後でも** AI に頼んで Markdown へ反映できます。
  終了後の `publish_summary` は版を引き継いで `.md` と履歴を更新します
  （画面には反映できないため、応答の `screen_updated` が `false` になります）
- 画面反映と Markdown 保存は**同じ操作**です。最新 `.md`・履歴・控えのすべてが
  書けたときだけ版が進みます。保存先が書けない場合（権限、ディレクトリで塞がれている、
  `chflags uchg` による変更不可、通常ファイル以外など）は**何も書き換えずに失敗**を
  返すので、「公開は失敗したのにファイルだけ新しい」状態になりません。
  置き換えの途中で失敗した場合も、それまでに書いた分を元の内容へ戻します
- `stop_session` は**未処理の確定行が保存され、ファイルを閉じるまで待って**から返します。
  直後に `read_transcript` しても最後の発言を取りこぼしません
- **別の Zellij / tmux セッションの録音には接続しません**。会議 ID を省略した操作
  （接続・状態確認・停止）は、今いるセッション内の録音だけを対象にします。
  セッションを特定できない場合（Zellij / tmux の外）は、会議を自動選択せず
  エラーを返します。会議 ID を明示した場合も、**録音中の会議**なら所属を検証します
  （終了済みの会議は別セッションからでも読み書きできます）
- 起動前（**設定ファイルのエラー**・モデル不在・デバイス不在・whisper 起動失敗など）に
  終了した場合も、**原因が `failed` 状態として記録**され `get_status` で読めます
- `start_or_attach` は**実際に録音が始まる（`recording`）まで待ってから**成功を返します。
  準備中（`starting` / `loading`）のまま時間切れになった場合は、その状態を添えて
  エラーを返します（成功と報告したあとに初期化が失敗することはありません）

### 手動実行との関係

`--pane-role` も `--session-id` も付けずに起動した場合、MCP からの操作はできません。
自動要約が有効なら、TTY では発言ログと会議ボードを上下に表示します。
`--auto-summary=false` の手動実行と非 TTY（リダイレクト）では、従来どおりの行出力になります。

## 動作の仕組み

```
設定した入力デバイス (Loopback / BlackHole 2ch など, 48 kHz / stereo)
  → ffmpeg (avfoundation, -ac 1 で Ch1&2 を統合, 16 kHz s16le)
  → 無音区間検出 (VAD) で発話区間を作る
  → 選択した backend (既定: whisper-server、明示指定: Qwen worker) で認識
  → 選択した確定処理 (既定: cohere は全体1回の whole、それ以外は全体+分割/C7の hybrid)
  → 重複・無音由来の定型句を除去 → ターミナル表示 + ファイル追記
```

直前の区間と時間が近く、内容も重なる場合は重複を抑制します。
無音区間で whisper が出しやすい定型句（「ご視聴ありがとうございました」等）も除外します。

仮想デバイスから ASR までの流れと、認識精度のための工夫（施策と効果）は [docs/asr-pipeline.md](docs/asr-pipeline.md) にまとめています。

## エラーが出たら

| メッセージ | 対処 |
|---|---|
| `command not found` / 新しいフラグがない | `./bin/sokki --help` と `command -v ffmpeg` を確認。追加ツールは選択した構成だけ個別に `command -v whisper-server` / `command -v claude` / `command -v ollama` / `command -v panecom`。Qwenは指定venvのPythonを確認。新機能を含むソースで `make build` する |
| Qwen Python / `mlx_audio` が見つからない | `requirements-qwen.txt` を入れたvenvのPythonを `--qwen-python` に絶対パスで指定。別Pythonのpipへ入れていないか確認 |
| Qwenモデル・`config.json`・`model.safetensors` が見つからない | 指定revisionのディレクトリ全体を取得。Ollama用モデルやWhisper `.bin` は代用不可 |
| Qwenで `model` / `language` / `prompt` エラー | `--model "" --lang ja` を指定し、`--prompt` と `--server-url` を外す |
| Claude認証・コマンド起動エラー | sokkiと同じユーザー・PATHで `claude` に認証し、[生成確認](#setup-claude)を行う。文字起こしのみなら `--auto-summary=false` |
| Ollama接続拒否 / モデル404 | サーバーの起動、URL、`ollama list` を順に確認。**同じサーバー**へ対象モデルをpullしておく |
| Ollama URLエラー | `http://127.0.0.1:11434` のように数値loopback IPを使用。`localhost` は不可 |
| Ollama応答理由・JSON・上限エラー | 本体バージョン、モデルのschema/think対応を確認。HTTP200だけでは正常完了と扱わない。前の要約と未反映行は保持 |
| 既存 `--server-url` 接続なのにWhisperモデル不在エラー | 現行の起動検証はローカルモデルの指定も必要。`--model` に存在するGGMLモデルを指定 |
| `入力デバイス '...' が見つかりません` | 表示された一覧から正確な名前を `capture.device` か `--device` に指定（名前は `sokki list` で確認）。仮想デバイス（Loopback / BlackHole 2ch）が有効かも確認 |
| `モデルが見つかりません` | `transcription.model` か `--model` で ggml 形式の `.bin` を指定（→「モデルを持っていない場合」）|
| `設定ファイルの内容が不正です` | 表示された行番号とキー名を確認（→「設定ファイルのエラー」）|
| `設定ファイルが見つかりません` | `--config` のパスを確認。既定値で動かすなら `--config` を外す |
| `capture.type: "app" は未対応です` | 現在は `device` のみ。Loopback / BlackHole の仮想デバイス名を `capture.device` に指定 |
| `panecom を利用できません` | `./bin/sokki mcp --check-panecom` と呼び出し元シェルの `panecom whoami` で接続先を確認（→「AI と連携する（MCP）」）|
| `録音中の会議がありません` | AI に `start_or_attach` を頼む |
| `録音プロセスに接続できません` | 録音 pane が終了している。`get_status` で確認し、必要なら再開 |
| `開いた pane の role ... を解決できません` | `--panecom-dir` に AI pane と同じ作業ディレクトリを指定（録音は開始していません）|
| `会議ボードの履歴を開けません` | 保存先の権限を確認。古い版を失わないため公開していません |
| `保存の完了を確認できませんでした` | `get_status` で録音プロセスの状態を確認 |
| `音声入力デバイスを 1 つも検出できませんでした` | システム設定 → プライバシーとセキュリティ → マイク で、実行元のターミナルアプリを許可 |
| **会議音声が聞こえなくなった** | Loopback の「Mute when capturing」を無効化（冒頭の設定手順を参照）|
| `whisper-server がリダイレクトを返しました` | 音声を外部へ送らないため転送を拒否した。`--server-url` の指定先を確認 |
| `whisper-server が起動しませんでした` | `brew install whisper.cpp`、モデルが ggml 形式か確認 |
| `設定ファイルに複数の YAML 文書があります` | 文書区切り `---` を削除し、設定を 1 つの文書にまとめる |
| `capture.device が空です` | 値を入れるか、その行ごと削除して既定値を使う（空欄は既定デバイスへ戻さず停止します）|
| `文字列で指定してください` | 数値や真偽値に見える名前は引用符で囲む（例: `device: "123"`）|
| 強制終了後も会議音声が戻らない | 下記「強制終了した場合」を参照 |

### 強制終了した場合

`sokki` は `ffmpeg` と `whisper-server` を**独立した process group** で起動します
（端末の `Ctrl-C` が子プロセスを直接止めてしまい、最後の発話を保存できなくなるため）。

`Ctrl-C` での通常終了では子プロセスも確実に停止します。ただし `kill -9` などで
**強制終了した場合は子プロセスが残り**、`ffmpeg` が入力デバイスを掴んだままになります
（Loopback の "Mute when capturing" が有効だと会議音声が聞こえないままになります）。

残っていないかの確認と後始末:

```sh
pgrep -fl 'ffmpeg.*avfoundation|whisper-server'   # 残留確認
pkill -f 'ffmpeg.*avfoundation'; pkill -f whisper-server   # 後始末
```

Windows では PowerShell で確認します。

```powershell
# 残留確認: ffmpeg の PID と起動引数を表示する
Get-CimInstance Win32_Process -Filter "Name = 'ffmpeg.exe'" | Select-Object ProcessId, CommandLine
# 後始末: CommandLine に sokki の入力 (-f dshow ... -i audio=<デバイス名>) がある PID だけを止める
Stop-Process -Id <PID> -Force
```

ほかの録画・配信・変換の ffmpeg まで止めないよう、名前でまとめて止めず PID を指定してください。

<a id="asr-eval"></a>

## 認識精度の比較 (sokki eval)

`sokki eval` は、人手の正解テキスト付きの公開音声データで backend を自動採点します。
聞き取りや正解データ作りは不要です。sokki 本体と同じ経路で backend を起動し、
文字誤り率（CER）と処理速度（RTF、処理時間 ÷ 音声長）を出します。

FLEURS 日本語 test（650 発話）での結果（Apple Silicon、2026-12 時点）:

| backend | CER | RTF |
|---|---|---|
| cohere（Cohere Transcribe 2、2B） | 2.32% | 0.028 |
| whisper（large-v3-turbo） | 4.74% | 0.026 |
| qwen（Qwen3-ASR 1.7B） | 5.32% | 0.035 |

Cohere は Whisper より有意に低い CER でした（差 −2.42 pt、95% 区間 [−2.75, −2.10]）。
ただし FLEURS の文が学習データに含まれている可能性は確かめていません。会議音声での差は別途確認してください。

### FLEURS（日本語）で比較する

[google/fleurs](https://huggingface.co/datasets/google/fleurs)（CC BY 4.0）の
日本語 test（650 発話、読み上げ音声）を取得します。データはリポジトリに入れません。

```sh
mkdir -p ~/.cache/sokki-eval/fleurs-ja && cd ~/.cache/sokki-eval/fleurs-ja
curl -LO https://huggingface.co/datasets/google/fleurs/resolve/main/data/ja_jp/test.tsv
curl -LO https://huggingface.co/datasets/google/fleurs/resolve/main/data/ja_jp/audio/test.tar.gz
tar xzf test.tar.gz   # test/ に WAV が展開される
```

backend ごとに採点し、結果を比較します（`--limit 20` で先に少数だけ試せます）。

```sh
F=~/.cache/sokki-eval/fleurs-ja; R=~/.cache/sokki-eval/results
./bin/sokki eval run --fleurs $F --backend whisper \
  --model /absolute/path/to/ggml-large-v3-turbo.bin --out $R/whisper.jsonl
./bin/sokki eval run --fleurs $F --backend cohere \
  --cohere-python /absolute/path/to/python --cohere-model /absolute/path/to/model --out $R/cohere.jsonl
./bin/sokki eval run --fleurs $F --backend qwen \
  --qwen-python /absolute/path/to/python --qwen-model /absolute/path/to/model --out $R/qwen.jsonl
./bin/sokki eval report $R/whisper.jsonl $R/cohere.jsonl $R/qwen.jsonl
```

`report` は 1 つ目を基準に、同じ発話どうしで CER の差と 95% 区間
（発話単位の paired bootstrap）を出し、区間が 0 をまたぐかで「有意差あり／誤差の範囲」を判定します。

- 採点前に NFKC・小文字化・句読点/記号/空白の除去で表記を揃えます。漢数字と算用数字
  （「一つ」と「1つ」）、漢字とかなの違いは揃えないため、CER の絶対値より backend どうしの差を見てください。
- 音声の読込や認識に失敗した発話は「全文字削除」として数えます（除外すると落ちやすい backend が有利になるため）。
- `--out` は全発話を処理できたときだけ作られます。途中で止まると `<out>.partial` が残り、
  発話集合が揃わない結果どうしは `report --partial` を付けない限り比較しません。
- 発話は 1 本ずつ丸ごと backend に渡します。録音時の VAD による区切り・暫定表示・
  `final_strategy` は通らないため、録音時の体感とは差があります。
- FLEURS は Wikipedia 文の読み上げで、会議の話し言葉・複数話者・雑音は含みません。
  自前の音声で測る場合は「音声パス<TAB>正解」の TSV を `--manifest` に渡します。

### 録音時と同じ経路で比べる（--long）

上の比較は発話を 1 本ずつ backend に渡すため、区間検出・確定処理・後処理の違いは測れません。
`--long N` は FLEURS の発話を N 本ずつ、0.3〜2 秒の間（ま）と弱い雑音を挟んでつないだ長い音声を作り、
録音時と同じ経路（区間検出 → 確定処理 `--final-strategy` → 整形・雑音除去 → 重複抑制）で採点します。

```sh
./bin/sokki eval run --fleurs $F --long 5 --final-strategy whole --backend cohere \
  --cohere-python /absolute/path/to/python --cohere-model /absolute/path/to/model --out $R/long5-cohere-whole.jsonl
```

- 同じ文の別話者録音は 1 本だけ使います（FLEURS は同じ文を複数人が読んでおり、続けてつなぐと
  sokki の重複抑制が正しく消した分まで誤りになるため）。321 文から 65 本（約 75 分）になります。
- 発話ごとに音量をそろえてからつなぎます。FLEURS には録音レベルが極端に低い発話（約 -58 dBFS）が
  1 割ほどあります。`--raw-level` を付けると音量をそろえず元のレベルのままつなぎ、小さい声の話者を
  区間検出が拾えるかを測れます。
- `--bg-noise FILE --bg-level -50` で、雑音の音声ファイル（ffmpeg で読める形式）を指定の音量（dBFS、RMS）で全体に重ねます
  （短いファイルは繰り返します）。空調・キーボード・電源ハムなどの雑音下での区間検出を測れます。
- `--vad-threshold` などの区間検出の設定は録音時と同じフラグで変えられます。
- 間の長さと雑音は `--seed` で決まり、同じ種なら毎回同じ音声になります。

結果（FLEURS 日本語、5 発話ずつ 65 本、Apple Silicon、2026-12 時点。長い発話を 12 秒ちょうどで区切っていたときの測定）:

| backend | final_strategy | CER | RTF |
|---|---|---|---|
| cohere | whole | **3.59%** | 0.030 |
| cohere | hybrid | 4.03% | 0.055 |
| whisper | whole | 6.72% | 0.043 |
| whisper | hybrid | 6.90% | 0.102 |

Cohere では `whole` が `hybrid` より有意に良く（差 −0.44 pt、95% 区間 [−0.65, −0.25]）、Whisper では差は誤差の範囲でした。
発話ごとの評価（Cohere 2.32%、Whisper 4.74%）との差は、区間の切れ目での誤りや重複抑制など経路由来の分です。
現在の既定（最長 20 秒、手前 5 秒のうち最も静かな位置で区切る）では、Cohere `whole` は 2.91% です
（[docs/asr-pipeline.md](docs/asr-pipeline.md) の 2.2）。

#### 小さい声・雑音下での区間検出

区間検出の既定値（`--vad-*`）を見直した前後の比較です（Cohere、`whole`、上と同じ 65 本。12 秒ちょうどで区切っていたときの測定）。
「元の音量」は `--raw-level`、雑音は `--bg-noise` で重ねたもので、括弧内は雑音の音量（dBFS）です。

| 条件 | 見直し前 | 見直し後 |
|---|---|---|
| 音量をそろえた音声 | 3.65% | 3.59% |
| 元の音量（1 割が約 -58 dBFS の小さい声） | 14.13% | **3.62%** |
| 元の音量 + ブラウンノイズ (-60) | 14.42% | **12.46%** |
| 元の音量 + 電源ハム (-65) | 14.12% | **6.45%** |
| ピンクノイズ (-40) | 6.93% | **4.08%** |
| ブラウンノイズ (-45) | 3.86% | **3.59%** |
| ブラウンノイズ (-55) | 3.56% | 3.48% |
| キーボード (-45) | 3.62% | 3.65% |
| 電源ハム (-50) | 3.54% | 3.60% |

太字は有意な改善（95% 区間が 0 をまたがない）で、有意に悪化した条件はありません（残りは誤差の範囲）。
Whisper でも、音量をそろえた音声で 7.41% → 6.72%、元の音量で 18.01% → 6.46% でした。
雑音だけの音声（キーボード・息・和音・純音・ハム）では、どちらの設定でも文字は 1 文字も挿入されませんでした。
見直し前は小さい声の発話が区間検出の閾値を下回り、丸ごと落ちていました。

sokki に backend が無いモデル（Python 専用のモデルなど）は、外部のツールで認識した結果を
`{"id","hyp","audio_sec","proc_sec","error"}` の JSONL に書き、`eval score` で同じ規則で採点できます。
`id` は FLEURS ならファイル名から `.wav` を除いたものです。全発話が揃っていない結果は受け付けません。

```sh
./bin/sokki eval score --fleurs $F --hyp hyp-othermodel.jsonl --out $R/othermodel.jsonl
./bin/sokki eval report $R/whisper.jsonl $R/othermodel.jsonl
```

## テスト

```sh
make test         # 単体テスト（音声デバイス不要）
make test-e2e     # 実機テスト（whisper-server + 実モデルを使用）
```

`make test-e2e` は `say` で生成した日本語音声を使い、
区間検出 → whisper.cpp → 重複抑制 → 保存 の全段を通します（音声デバイスは使いません）。

## リリース管理者向け

`.github/workflows/release.yml` は `main` へのPRとpushでmacOSとWindows・Go 1.26の
`go test ./...` / `go vet ./...` を実行します。通過した `main` pushだけが
[release-please v5](https://github.com/googleapis/release-please-action)を動かします。
Conventional Commits（例 `feat: add ...`、`fix: correct ...`）からRelease PRを更新し、
そのPRをマージしたpushでtagとGitHub Releaseを作ります。同じworkflowの後続jobが
tagを直接checkoutして[GoReleaser](https://goreleaser.com/)でDarwin arm64/amd64とWindows amd64の
アーカイブと `checksums.txt` を添付します。別のtag-pushイベントには依存しません。

リリース時に管理者が次を確認します。

1. 公開する変更と依存・設定の案内をレビューし、公開 `main` へ反映する承認を得る。
2. GitHub Actionsのworkflow権限を確認する。通常のtest jobは読取のみ、
   release-pleaseには `contents: write` / `issues: write` / `pull-requests: write`、
   GoReleaserには `contents: write` が必要。リポジトリ・組織の設定で許可する。
   `RELEASE_PLEASE_TOKEN` を使わない場合は
   **Allow GitHub Actions to create and approve pull requests** を有効にする。
   自動PRのCIを承認操作なしで走らせたい場合は、同権限を持つGitHub App tokenまたは
   fine-grained PATをsecret `RELEASE_PLEASE_TOKEN` に登録する。
   PAT/App tokenにも同じリポジトリへの書込権限を与える。
3. 初回は `.release-please-manifest.json` の `0.0.0`、
   `initial-version: 0.1.0`、`bootstrap-sha` を起点にする。
   起点以降の `feat:` などを含むpushでRelease PRを作り、提案版が `v0.1.0`、
   `internal/version/version.go` とmanifestが同じ版になったことを確認してからマージする。
   `bootstrap-sha` は初回PR生成の範囲を区切るための設定で、初回公開後は不要。
4. `GITHUB_TOKEN` で作成したRelease PRは、PRイベントからのCI起動を当てにしない。
   管理者がActionsの **Run workflow** でRelease PRのブランチを指定し、
   `workflow_dispatch` のtest成功を確認してからマージする。
   この手動実行ではrelease-please/GoReleaser jobはスキップされる。
   PAT/App tokenで作成したPRなら通常のPR CIが起動する。
   公開直前にもmain pushのtestが必須gateになる。
5. Releaseの3アーカイブとchecksum、`./sokki --version`、
   公開後の `go install github.com/konono/sokki/cmd/sokki@latest` を確認する。
   アセット添付が途中で失敗したら、同じworkflowの失敗したGoReleaser jobを再実行する。
   `keep-existing` でrelease-pleaseの本文を維持し、既存アセットは再アップロード時に
   置換できる設定なので、新しいtagを手作業で作らない。

release-pleaseが作るGitHub ReleaseとGoReleaserのアセット添付は同じworkflow内で連結しています。
Release PRとCIの関係は[release-pleaseの案内](https://github.com/googleapis/release-please-action#other-actions-on-release-please-prs)、
tokenによるイベント連鎖は[GitHub公式説明](https://docs.github.com/en/actions/concepts/security/github_token)を参照してください。

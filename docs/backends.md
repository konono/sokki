# sokki — 音声認識 (Cohere / Whisper / Qwen) の準備

[← README に戻る](../README.md)

<a id="setup-cohere"></a>

## Cohere Transcribe 2で文字起こしする準備（既定）

[Cohere Transcribe 2](https://huggingface.co/CohereLabs/cohere-transcribe-2.0)（2B、Apache-2.0）を
ローカルのPython workerで動かします。FLEURS日本語test（650発話）では
CER 2.32%で、Whisper large-v3-turbo（4.74%）より有意に低い結果でした
（[認識精度の比較](eval.md#asr-eval)）。ただし実会議音声での優位はまだ確かめていません。

**通常は何もしなくてかまいません。** 初回の起動時に確認のうえ、次のものを
`~/.local/share/sokki/cohere`（`$XDG_DATA_HOME` があれば `$XDG_DATA_HOME/sokki/cohere`、Windows は `%LOCALAPPDATA%\sokki\cohere`）に用意します。
先に用意しておく場合や、AI（MCP）から起動する場合は `sokki setup` を実行します。

```sh
sokki setup            # 準備済みなら何もしない。--force で作り直す
```

| 用意するもの | 内容 |
|---|---|
| Python 3.12 の隔離環境（約 1 GB） | uv があれば uv で作る（Python が無ければ uv が取得）。無ければ `python3.12` を使う |
| 依存 | [`internal/cohere/requirements.txt`](../internal/cohere/requirements.txt) の固定版。transformers は Cohere Transcribe 2 対応が正式版に入るまで、**未リリースのmainの固定commit**（ソースアーカイブ。Git 不要） |
| モデル（約 4 GB） | `CohereLabs/cohere-transcribe-2.0` の固定revision |
| ffmpeg | 依存の imageio-ffmpeg が同梱する静的ビルド（macOS は AVFoundation、Windows は DirectShow に対応）。PATH に ffmpeg があればそちらを優先 |

- 最後にモデルを実際に読み込んで確認し、成功したときだけ準備完了として記録します。途中で止まっても次回やり直します（モデルの取得は続きから）。
- sokki の更新で依存かモデルの版が変わった場合は、起動時に作り直しを確認します。
- PyTorch は Apple Silicon の MPS（GPU）で動きます。Windows では CPU で動きます（`sokki setup` が入れる Windows 版 PyTorch は CPU 版のため、NVIDIA GPU があっても使いません）。
  CPU では認識に時間がかかり、メモリが 16 GB 未満なら省メモリの形式 (bfloat16) を使います。会議中はモデルの重み（約 4 GB）のメモリを使い続けます。
- 対応言語は **`--lang ja` / `en`**。`--prompt`、`--server-url` は使えません。
- 逐次（ストリーミング）出力はありませんが、sokkiはVADで区切った区間ごとに認識するので、そのまま使えます。
- `--final-strategy` を省略すると `whole`（区間全体を1回認識）になります。録音時と同じ経路での評価（[録音時と同じ経路で比べる](eval.md#録音時と同じ経路で比べる--long)）で、
  `whole` は `hybrid` より CER が低く（3.59% 対 4.03%、有意差あり。長い発話を 12 秒ちょうどで区切っていたときの測定）、推論時間も約半分だったためです。`--final-strategy hybrid` も指定できます。

<a id="install-locations"></a>

### 入る場所と片付け方

sokki 自身が書き込むのは下の表の場所だけです。管理者権限は使わず、PATH・レジストリ・サービス・ドライバーも変更しません。
Go・uv・仮想オーディオデバイス（Loopback / BlackHole / VB-CABLE）・Claude Code はご自身で入れたもので、sokki は入れも消しもしません。

| 中身 | macOS | Windows |
|---|---|---|
| sokki 本体 (`go install`) | `~/go/bin/sokki` | `%USERPROFILE%\go\bin\sokki.exe` |
| Cohere の環境（Python 環境・依存・ffmpeg・モデル、約 5 GB） | `~/.local/share/sokki/cohere` | `%LOCALAPPDATA%\sokki\cohere` |
| oMLX の環境（`sokki setup --omlx` のときだけ。Python 環境・oMLX・翻訳モデル・oMLX の設定とログ、約 5 GB） | `~/.local/share/sokki/omlx` | — |
| uv が取得した Python 3.12（Cohere の環境が参照する） | `~/.local/share/uv/python` | `%APPDATA%\uv\python` |
| uv のダウンロードキャッシュ（約 1 GB） | `~/.cache/uv` | `%LOCALAPPDATA%\uv\cache` |
| 設定ファイル（自分で作った場合だけ） | `~/.config/sokki/config.yaml` | `%USERPROFILE%\.config\sokki\config.yaml` |
| 文字起こし・議事録 | 既定はカレントディレクトリの `transcripts/` | 同左 (`transcripts\`) |
| セッションの記録（AI/MCP から起動したときだけ） | `~/.local/state/sokki/sessions` | `%USERPROFILE%\.local\state\sokki\sessions` |

- uv の Python とキャッシュは uv の置き場所にあり、ほかの uv のプロジェクトと共有されます。**uv の Python を消すと Cohere の環境が動かなくなります**（`sokki setup --force` で作り直せます）。キャッシュは消しても動作に影響しません。
- oMLX の設定・ログ・キャッシュも `~/.local/share/sokki/omlx/home` に置き、`~/.omlx` には書きません。
- sokki を片付けるときは、Cohere の環境のフォルダー（oMLX を用意した場合は oMLX の環境のフォルダーも）と sokki 本体を消します。uv も使わないなら `uv cache clean` と `uv python uninstall 3.12` を実行してから uv を削除します。
  文字起こし・設定ファイル・セッションの記録は自動では消えないので、要らなければ手で消してください。

自分で用意した Python とモデルを使う場合は、両方を**絶対パス**で指定します
（YAMLでは `transcription.cohere_python` / `cohere_model`）。指定した場合、sokki は環境を用意しません。

```sh
sokki --cohere-python /absolute/path/to/python --cohere-model /absolute/path/to/cohere-transcribe-2.0
```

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
sokki --backend whisper --final-strategy hybrid \
  --model "$HOME/models/ggml-large-v3-turbo.bin" --auto-summary=false --translate ""
```

入力が既定の `Conference Output` と違う場合は `--device "BlackHole 2ch"` などを加えます。
通常はsokkiが `whisper-server` を起動・終了するため、手でサーバーを常駐させる必要はありません。

モデル未指定時は次の順で探索します。

1. `~/Library/Application Support/superwhisper/ggml-large-v3-turbo.bin`
2. `~/.local/share/talknote/models/ggml-large-v3-turbo.bin`

Superwhisperの `models/` 配下にあるCoreML形式は対象外です。
上記以外に置いた `.bin` は `transcription.model` または `--model` で指定します。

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

[`requirements-qwen.txt`](../requirements-qwen.txt)が `mlx-audio` の固定commit、`mlx` / `mlx-metal`、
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
sokki --backend qwen --final-strategy whole --lang ja --model "" \
  --qwen-python "$HOME/.venvs/sokki-qwen/bin/python" \
  --qwen-model "$HOME/models/Qwen3-ASR-1.7B-bf16" --auto-summary=false --translate ""
```

要約を使う場合は `--auto-summary=false` を `--auto-summary=true` に変え、[Claude](ai.md#setup-claude)または
[Ollama](ai.md#setup-ollama)の準備・設定を追加します。

- 現行Qwen経路は **`--lang ja` のみ**。`auto` / `en`、`--prompt`、`--server-url` は使えません。
- `--model ""` は既存YAMLのWhisperモデル指定を空にします。Qwen専用YAMLでも `transcription.model: ""` にします。
- Pythonとモデルは**絶対パス**を指定します。YAML内では `$HOME` や `~` を展開せず、`/Users/あなた/...` と書いてください。
- `--final-strategy hybrid` も選択可能です。`whole` は区間全体1回、`hybrid` は全体と分割・必要時retryを合流します。
- Whisperへ戻すときは `--backend whisper --final-strategy hybrid --model /absolute/path/to/ggml-model.bin` を指定します。
- 音声認識モデルのロードは録音開始前に行います。**要約LLMの背景ロードとは別**です。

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

または `sokki --model /Users/you/models/ggml-large-v3-turbo.bin`

> [Whisperの既定探索先](#setup-whisper)に置けば、モデルパスの指定なしでも読み込まれます。

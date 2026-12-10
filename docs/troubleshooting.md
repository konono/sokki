# sokki — エラーが出たら

[← README に戻る](../README.md)

## エラーが出たら

| メッセージ | 対処 |
|---|---|
| `command not found` / 新しいフラグがない | `sokki --help` と `command -v ffmpeg` を確認。追加ツールは選択した構成だけ個別に `command -v whisper-server` / `command -v claude` / `command -v ollama` / `command -v panecom`。Qwenは指定venvのPythonを確認。新機能を含むソースで `make build` する |
| Qwen Python / `mlx_audio` が見つからない | `requirements-qwen.txt` を入れたvenvのPythonを `--qwen-python` に絶対パスで指定。別Pythonのpipへ入れていないか確認 |
| Qwenモデル・`config.json`・`model.safetensors` が見つからない | 指定revisionのディレクトリ全体を取得。Ollama用モデルやWhisper `.bin` は代用不可 |
| Qwenで `model` / `language` / `prompt` エラー | `--model "" --lang ja` を指定し、`--prompt` と `--server-url` を外す |
| Claude認証・コマンド起動エラー | sokkiと同じユーザー・PATHで `claude` に認証し、[生成確認](ai.md#setup-claude)を行う。文字起こしのみなら自動要約を有効にしない（既定は無効。`--auto-summary` や設定ファイルの `summary.enabled: true` を外す） |
| Ollama接続拒否 / モデル404 | サーバーの起動、URL、`ollama list` を順に確認。**同じサーバー**へ対象モデルをpullしておく |
| Ollama URLエラー | `http://127.0.0.1:11434` のように数値loopback IPを使用。`localhost` は不可 |
| Ollama応答理由・JSON・上限エラー | 本体バージョン、モデルのschema/think対応を確認。HTTP200だけでは正常完了と扱わない。前の要約と未反映行は保持 |
| 既存 `--server-url` 接続なのにWhisperモデル不在エラー | 現行の起動検証はローカルモデルの指定も必要。`--model` に存在するGGMLモデルを指定 |
| `入力デバイス '...' が見つかりません` | 表示された一覧から正確な名前を `capture.device` か `--device` に指定（名前は `sokki list` で確認）。仮想デバイス（Loopback / BlackHole 2ch）が有効かも確認 |
| `モデルが見つかりません` | `transcription.model` か `--model` で ggml 形式の `.bin` を指定（→「[モデルを持っていない場合](backends.md#モデルを持っていない場合)」）|
| `設定ファイルの内容が不正です` | 表示された行番号とキー名を確認（→「[設定ファイルのエラー](configuration.md#設定ファイルのエラー)」）|
| `設定ファイルが見つかりません` | `--config` のパスを確認。既定値で動かすなら `--config` を外す |
| `capture.type: "app" は未対応です` | 現在は `device` のみ。Loopback / BlackHole の仮想デバイス名を `capture.device` に指定 |
| `panecom を利用できません` | `sokki mcp --check-panecom` と呼び出し元シェルの `panecom whoami` で接続先を確認（→「[AI と連携する（MCP）](ai.md#ai-と連携するmcp)」）|
| `録音中の会議がありません` | AI に `start_or_attach` を頼む |
| `録音プロセスに接続できません` | 録音 pane が終了している。`get_status` で確認し、必要なら再開 |
| `開いた pane の role ... を解決できません` | `--panecom-dir` に AI pane と同じ作業ディレクトリを指定（録音は開始していません）|
| `会議ボードの履歴を開けません` | 保存先の権限を確認。古い版を失わないため公開していません |
| `保存の完了を確認できませんでした` | `get_status` で録音プロセスの状態を確認 |
| `音声入力デバイスを 1 つも検出できませんでした` | システム設定 → プライバシーとセキュリティ → マイク で、実行元のターミナルアプリを許可 |
| **会議音声が聞こえなくなった** | Loopback の「Mute when capturing」を無効化（[Loopback の設定手順](audio.md#audio-setup)を参照）|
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

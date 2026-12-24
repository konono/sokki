# sokki — AI 連携 (自動要約・翻訳の AI・MCP)

[← README に戻る](../README.md)

<a id="setup-claude"></a>

## Claudeで自動要約する準備（既定の AI）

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

以下は[Qwen音声認識の準備](backends.md#setup-qwen)も済ませた場合の起動例です。
Whisperを使う場合は[Whisperの起動例](backends.md#setup-whisper)の `--auto-summary=false` を外し、
同じ `--auto-summary` と要約用フラグを加えます。

```sh
sokki --backend qwen --final-strategy whole --lang ja --model "" \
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

<a id="setup-omlx"></a>

## oMLXでローカル要約する準備（任意・評価前）

Apple Silicon の Mac では、OpenAI 互換 API を持つ [oMLX](https://github.com/jundot/omlx) で要約できます。
**利用者が起動した oMLX サーバーと、そこに置いた要約用モデルを使います。**
sokki は要約用の oMLX を起動せず、モデルも取得しません。
`sokki setup --omlx` で用意される oMLX には翻訳用の小さいモデルしか入っていないため、要約には使いません。

品質は **Muse-Glimmer-1.5-30B-MLX-4bit** が最も良く推奨しますが、1 回の更新が下の上限（60 秒）を超えるため、今は会議終了時の仕上げ用です。Qwen4-35B-A3B-4bit は会議中の更新に間に合いますが、事実の取り違えなどが残るため推奨しません（比較の結果と既知の問題は README の「[ローカル LLM で要約するときのモデル](../README.md#ローカル-llm-で要約するときのモデル)」）。Claude からの切替は明示した場合だけで、既定は Claude のままです。

モデルは `/v1/models` が返す ID をそのまま指定します（oMLX ではモデルディレクトリ下のフォルダ名）。
`sokki setup --omlx` 済みなら、その oMLX をそのまま自分で起動できます。

```sh
# 例: 要約用モデルを置いたディレクトリで oMLX を起動する (sokki とは別ターミナル)
~/.local/share/sokki/omlx/venv/bin/omlx serve --model-dir ~/models/omlx --host 127.0.0.1 --port 8000
curl --fail --max-time 5 http://127.0.0.1:8000/v1/models   # 使うモデルの id を確認
```

```sh
sokki --auto-summary --llm-provider omlx --llm-model MODEL_ID \
  --llm-base-url http://127.0.0.1:8000/v1
```

YAML では共通設定の `llm.provider: omlx`、`llm.model: MODEL_ID`、`llm.base_url: http://127.0.0.1:8000/v1` を指定します。

- URL は **数値の loopback IP + HTTP + ポート**（`/v1` までのパス付き）。`localhost`、HTTPS、認証付き URL は使えません。プロキシとリダイレクトは使いません。
- `llm.base_url` は `omlx` 専用です。Ollama は従来どおり `llm.ollama_url` を使います。`summary.command` との併用はできません。
- ある層（root・profile・CLI）で共通の provider を変え、その層に `llm.base_url` が無ければ、下の層の URL は引き継ぎません。
- 翻訳が共通設定に従う場合（`translation.provider` 未指定）は、翻訳も同じサーバーとモデルを使います。翻訳だけ別のモデルにする場合は `translation.provider` / `translation.model` を指定します。`llm.base_url` が無い共通 `omlx` の翻訳は、sokki が起動する翻訳用 oMLX と固定モデルを使い、`llm.model` は引き継ぎません。
- 要求には思考の無効化（`reasoning_effort: "none"` と `chat_template_kwargs.enable_thinking: false`）、会議ボードの JSON schema（`response_format`）、temperature 0、seed 42、出力上限 4096 token を指定します。
- 録音開始はモデルのロードを待ちません。1 token だけ生成させる背景準備（最大 120 秒）と、会議中約 4 分ごとの保持更新を行います。要約 HTTP は最大 60 秒です。
- 準備失敗・応答失敗でも録音は続き、発言は未反映のまま残ります。Claude への自動切替は行いません。終了時にサーバーやモデルを停止しません。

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
sokki mcp --check-panecom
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
> MCP と同じ経路の読み取り専用チェックは `sokki mcp --check-panecom` で行えます。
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

自動要約を有効にすると、**質問しなくても**発言から会議ボードが自動で作られます。
**既定は無効**です。`--auto-summary` か、設定ファイルの `summary.enabled: true` で有効にします
（MCP の `start_or_attach` は、`auto_summary` 引数を省略すると設定ファイルの値に従います）。
明示していないときは、起動時に「自動要約は無効です」と有効にする方法を 1 行表示します。

| 設定 | 既定 | 意味 |
|---|---|---|
| `--auto-summary` | 無効 | 発言から会議ボードを自動更新（会議テキストを AI へ送る） |
| `--summary-provider` | `claude` | 共通 `--llm-provider` の互換別名 |
| `--summary-model` | Claude CLI の既定 | 共通 `--llm-model` の互換別名。Ollama では必須 |
| `--summary-ollama-url` | `http://127.0.0.1:11434` | 共通 `--llm-ollama-url` の互換別名 |
| `--llm-base-url` | 空 | `--llm-provider omlx` で使う起動済み oMLX の URL（[oMLX](#setup-omlx)） |
| `--summary-update` | `whole` | 会議中の更新のしかた。`whole` は毎回全体を書き直す、`topic` は今の話題だけ（下記） |

更新のきっかけは「前回から **90 秒**以上経っていて、確定行が **8 行**以上たまった」とき。
未処理の発言があれば遅くとも **180 秒**で更新します。ただし最初の要約は、
予告や挨拶だけで作らないよう確定行を最低 **3 行**待ちます。
**発言が無い間は要約生成を呼びません。** Ollama か oMLX を明示選択した場合のみ、
モデル準備と会議中の保持更新を背景で行います。
AI は発言ごとに項目を増やすのではなく、同じ話題や繰り返しを統合して
会議ボード全体を書き直します。

**今の話題だけ更新する（`summary.update: topic`）**: 全体を書き直すと、1 回の更新に
かかる時間が会議ボードの長さに比例して伸びます。`topic` にすると、AI が書き直すのは
最後の 2 つの話題（■ 見出し）と新しい話題だけで、それより前の話題は確定させて
参照用に渡します。確定した話題は、新しい発言から誤りと分かった項目だけを
1 項目ずつ置き換えられます。書き直した話題の項目が半分未満になった応答、編集中の話題を落とした応答
（今の話題の区切り直しによる改名・分割は除く）、確定した話題を返した応答は、
要点の欠落や話題の重複を避けるため反映せず、次の更新でやり直します。遅いローカルモデル（oMLX の Glimmer 等）で
会議中の更新を 60 秒以内に収めるための速報向けで、全体を書き直す場合より
取り違えが増えることがあります（README「ローカル LLM で要約するときのモデル」）。
会議終了時の書き直しは、この設定にかかわらず会議全体から作り直します。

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
  update: whole               # topic: 今の話題だけ書き直す (遅いローカルモデル向け)
  # max_chars: 2000          # 今は使いません (書いても無視します)
```

ローカル要約を試す場合は、Ollama server とモデルを別途用意してから明示します。
録音開始はモデルのロードを待ちません。準備中は未反映の発言を保持し、
`get_status` の `summary.readiness` が `loading` / `ready` / `failed` に変わります。
`summary.state` は要約処理そのものの状態です。

```sh
sokki --summary-provider ollama --summary-model 'qwen3.5:9b' \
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

<a id="summary-final"></a>

### 会議終了時だけ別の AI で仕上げる（速報版と完成版）

会議中は速いモデルで会議ボードを更新し（速報版）、会議終了時だけ別の AI に
**会議全体を読み直させて**会議ボードを書き直せます（完成版）。
`summary.final` を書かなければ従来どおりで、会議中と同じ AI が最終要約まで行います
（Claude だけで使う場合も変わりません）。

```yaml
summary:
  enabled: true
  final:                      # 会議終了時 (完成版)
    provider: omlx            # claude / ollama / omlx (任意のコマンドは command)
    model: Muse-Glimmer-1.5-30B-MLX-4bit
    # base_url: http://127.0.0.1:8000/v1   # 省略時: 同じ omlx なら llm.base_url
    timeout: 10m              # 書き直し 1 回の上限 (既定 10m)
llm:                          # 会議中 (速報版): 速いローカルモデル
  provider: omlx
  model: Qwen4-35B-A3B-4bit
  base_url: http://127.0.0.1:8000/v1
```

完成版に Claude を使う例（会議中はローカル、最後だけ Claude）:

```yaml
summary:
  enabled: true
  final:
    provider: claude
    # model: ""               # 省略時は Claude CLI の既定
    timeout: 5m
```

- 録音を止めると、まず会議中の AI で通常の最終要約を行い（速報版を最新にする）、
  続けて最終モデルが会議全体の発言を読み直して会議ボード全体を書き直します。
- 書き直しに失敗・タイムアウトしても会議ボードは速報版のまま残ります。成功した場合も、
  速報版は会議ボードの履歴（`.history.md`）に残ります。
  会議全体からの書き直しなので、速報版より短くなっても反映します。
- 完成版のプロンプトは会議中の更新と分けています。会議中の「終わった話題は短く」の指示を外し、
  すべての話題に具体的な情報を残すよう指示したうえで、発言の行数から見出しと項目の数の目安
  （発言 12 行につき見出し 1 個、4～16 個。見出しごとに項目 3 個）を示します。
  目安を示さないと、会議全体を一度に読むモデルは長い会議ほど話題を省いて短くまとめました
  （README「ローカル LLM で要約するときのモデル」）。それでも、少しずつ更新した速報版より
  短くなることがあります。
- ローカルの最終モデル（ollama / omlx）は、録音開始時から背景で準備と保持更新を行います。
  終了時に準備が終わっていなければ、`timeout` の範囲で待ちます。
  会議中の AI と最終モデルを同じ oMLX に置く場合は、両方のモデルを同時に読み込めるメモリが要ります。
- 書き直しは時間がかかります。手元の測定では、Dense 30B（4bit）で
  1000 行を超える会議を読み直すと約 7～8 分かかりました。
- 書き直しは裏で動かし続けず、前面で終わるまで待ちます。録音の場合、書き直しの前に
  文字起こしと速報版の保存先を表示し、書き直し中に**もう一度 Ctrl-C** を押すと
  書き直しだけを中止して、速報版を残してすぐ終了します（`final_rewrite: canceled`）。
  `sokki transcribe --summary` では、書き直し中の Ctrl-C はほかの処理中と同じく中断で、
  そのファイルは完了扱いにせず次の実行で作り直します。
- `provider` を変えた層で `model` / `base_url` / `command` を書かなければ、下の層の値は引き継ぎません。
  `base_url` は ollama / omlx 専用です。`command` は ollama / omlx と併用できません。
- `summary.final` に `timeout` だけを書くと、最終モデルは使わず、会議中と同じ AI の
  最終要約の上限を変えます（既定 60 秒。ローカルモデルの会議中の更新は従来どおり 60 秒で打ち切ります）。
- 結果は起動・終了時の表示と `get_status` で確認できます。`summary.final_rewrite`（`done` /
  `failed` / `timeout` / `canceled`）は録音中も停止後も返します。録音中はこのほか
  `summary.final_provider`、`summary.final_readiness`（最終モデルの準備状態）、
  `summary.final_rewrite_error` も返します（停止後は記録に残さないため返しません）。
- 最終モデルを用意できない場合（コマンドが無い、URL の誤りなど）は、自動要約全体を無効にして
  録音を続けます（完成版を作るつもりで速報版だけになるのを防ぐため）。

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
- **自動要約を有効にした場合**、会議ボードは発言から自動で作成・更新されます（既定は無効。設定ファイルの `summary.enabled` に従う）。
  質問しなくても、確定した発言が 8 行以上たまり前回から 90 秒経つと更新されます。
  無効でも、AI が `publish_summary` でボードを書けるので、AI から始めた録音ではボードを表示します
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
自動要約が無効（既定）の手動実行と非 TTY（リダイレクト）では、従来どおりの行出力になります。
会議ボードは自動要約か AI 連携が有効なときだけ既定で表示し、`--board` / `--board=false` で変えられます。

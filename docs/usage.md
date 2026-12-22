# sokki — 使い方

[← README に戻る](../README.md)

## 名前付きprofileを選ぶ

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
sokki profiles                 # 同じ設定ファイルの名前とパスを一覧。録音しない
sokki --profile japanese
sokki --profile english
sokki --profile transcription-only
sokki --config ./other.yaml --profile english
sokki profiles --config ./other.yaml
```

見本は[config-profiles.yaml](../examples/config-profiles.yaml)に、japanese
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
`summary.enabled`、profileなしでは共通rootの `summary.enabled`（どちらにも無ければ無効）です。
明示した `auto_summary` が最優先です。`summary_provider` を省略すれば
共通rootとprofileのLLM設定を使います。`output_dir` を省略した場合は
root/profile適用後の `output.directory`、明示した場合は `output_dir` が優先です。
profileが無い・名前やYAMLが不正な場合はpaneを作る前にエラーを返します。
すでに同じセッションで録音中なら既存会議へ接続し、指定したprofileを
稼働中の会議に適用したとは扱いません。
新しいbinaryへ更新した後も、起動済みMCP serverは旧tool schemaのままです。
AI側でprofile引数を使うにはMCP接続を再起動・再接続してください。
録音processは別なのでMCP接続の更新では止まりません。手動CLIは新binaryからすぐ使えます。

初回の起動では、既定の音声認識 (Cohere) の環境を用意するか確認されます
（[Cohere の準備](backends.md#setup-cohere)。`sokki setup` で先に用意することもできます）。
Whisper または Qwen を使う場合は、[Whisper](backends.md#setup-whisper) / [Qwen](backends.md#setup-qwen) の**モデルパス付き起動例**を使います。
入力・モデル・要約の設定を[設定ファイル](configuration.md#設定ファイル)に保存した後は、次で起動できます。

```sh
sokki list   # 入力デバイス名を確認
make run           # 保存した設定で起動。または sokki
```

設定なしでは入力 `Conference Output`（Windows は `CABLE Output`）、音声認識 Cohere、Claude要約が選ばれます。
Whisper を使う場合、`$HOME/models` に取得しただけのモデルは既定探索の対象ではないため、起動例の `--model` またはYAML指定が必要です。

AI から使う場合は「[AI と連携する（MCP）](ai.md#ai-と連携するmcp)」を参照してください。

終了は `Ctrl-C` です。終了時にファイルを閉じ、保存先を表示します。

```
入力デバイス : [6] Conference Output
認識 backend : cohere
確定処理     : whole
モデル       : /Users/<name>/.local/share/sokki/cohere/model
言語         : ja
cohere 起動中 (モデル読み込みに時間がかかります)...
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

## 保存先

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

## 動画・音声ファイルを文字起こしする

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

英語を認識し（既定の Cohere、または Whisper）、保存された確定原文だけを、選んだ AI（Claude、既存のローカル Ollama、または oMLX）に渡します。Qwen ASR はこの英語翻訳モードでは使えません。

<a id="translation-omlx"></a>

#### 翻訳だけローカル LLM (oMLX) で速く訳す（Apple Silicon の Mac）

会議テキストを外に出さずに、確定した英語を 1 行ずつすぐ訳します。要約は共通設定（既定は Claude）のままにできます。

```sh
sokki setup --omlx      # 初回だけ: oMLX と翻訳モデル Gemma 4 E2B (約 3.6 GB) を ~/.local/share/sokki/omlx に用意
sokki --profile en --translation-provider omlx --translation-strategy line
```

設定ファイルなら次のとおりです。

```yaml
translation:
  provider: omlx
  strategy: line
```

- `base_url` を書かなければ、sokki が用意した oMLX を空いている loopback のポートで起動し、録音の終了時に止めます。起動とモデルの読み込みは録音を始めた後に背景で行い、その間の原文は保存を続けます。
- sokki が起動する oMLX の prefix キャッシュ（会議の入力から作る KV キャッシュ）は、起動ごとに `~/.local/share/sokki/omlx/home/session-cache/` の下へ別々に置き、上限は 4GB です。止めたときに消し、異常終了で残ったものは次回以降の起動時に（起動した sokki が動いていなければ）消します。oMLX の既定（ディスクの空きの半分まで使う）では数十 GB 溜まることがあるためです。以前の版が使っていた `home/cache` は `sokki setup --omlx` で消えます（録音していないときに手で消してもかまいません）。自分で起動した oMLX では sokki はキャッシュに触れないので、`omlx serve --paged-ssd-cache-max-size 4GB` のように上限を付けることをおすすめします。
- 自分で常駐させた oMLX（`omlx serve` や Mac アプリ）を使う場合は、`base_url: http://127.0.0.1:8000/v1` と `model:`（`/v1/models` の `id`）を書きます。sokki は起動も停止もしません。
- `strategy: line` は確定行ごとに 1 つの訳を作り、次の行が来ても前の訳を消しません。直前の最大 2 行は文脈としてだけ渡します。既定の `pair` は従来どおりです（下記）。
- `translation.provider` を共通設定と違う AI にした場合、`llm.model` は翻訳に引き継ぎません。`provider: ollama` なら `translation.model` が必要です。

<a id="translation-plamo"></a>

#### PLaMo Translate を使う

翻訳専用モデル [PLaMo 3 Translate](https://huggingface.co/pfnet/plamo-3-translate-2b-MLX-4bit)（Preferred Networks）は独自のプロンプト形式を使い、system プロンプトを受け付けません。`translation.prompt_format: plamo` にすると、sokki はその形式で `/v1/completions` に送ります。

**sokki は PLaMo を取得・同梱しません。** モデルは各自で Hugging Face から取得し、[PLaMo Community License](https://plamo.preferredai.jp/info/plamo-community-license-ja) に従って使ってください。個人・非商用の利用は無料です。業務での利用（組織内部での利用を含む）には、PFN への登録、または売上規模によっては別途の契約が必要です。

**sokki に oMLX を起動させる（おすすめ）**: 取得したモデルのディレクトリを `model_dir` に書くと、sokki が用意した oMLX にそのモデルを載せて録音開始時に起動し、終了時に止めます。

```sh
sokki setup --omlx --plamo   # 初回だけ: oMLX に、PLaMo の読み込みに必要な numba を入れる (PLaMo 本体は取得しない)
```

```yaml
translation:
  mode: en-ja
  provider: omlx
  strategy: line
  model_dir: ~/models/plamo-3-translate-2b-MLX-4bit  # 自分で取得したモデル (絶対パスか ~/)
  prompt_format: plamo                               # CLI は --translation-prompt-format plamo
  trust_remote_code: true                            # CLI は --translation-trust-remote-code
```

- モデル ID はディレクトリ名です（`translation.model` は省略できます。書く場合はディレクトリ名と同じにします）。
- PLaMo の読み込みには、モデルに同梱された Python コードの実行（`trust_remote_code`）が必要です。sokki は `trust_remote_code: true` を書いたときだけ、そのモデルに限って有効にします。使う版のコードを確認してからにしてください。書かずに `prompt_format: plamo` を指定すると、録音の前に止まります。
- 起動ごとに専用の設定・キャッシュの置き場所を `~/.local/share/sokki/omlx/user-models` の下に作り、終了時に消します。`sokki setup --omlx` の翻訳モデル（Gemma）の設定には触れず、sokki を並べて起動しても互いのモデルや `trust_remote_code` は混ざりません。モデル本体はコピーせず、リンクして使います。
- `sokki setup --omlx --force` で環境を作り直した場合は、`--plamo` も付けて numba を入れ直してください。
- `model_dir` と `base_url` は同時に指定できません。

**自分で起動した oMLX を使う**: 常駐させた oMLX（`omlx serve` や Mac アプリ）に PLaMo を載せている場合は、`model_dir` の代わりに `base_url` と `model`（`/v1/models` の `id`）を書きます。sokki は起動も停止もしません。その oMLX のモデル設定で `trust_remote_code` を有効にし、oMLX と同じ Python 環境に `numba` を入れてください。

```yaml
translation:
  mode: en-ja
  provider: omlx
  base_url: http://127.0.0.1:8000/v1
  model: plamo-3-translate-2b-MLX-4bit
  prompt_format: plamo
```

- 既定の `chat` は従来どおり、共通の system プロンプトで `/v1/chat/completions` に送ります。`translation.provider` を変えた層で `prompt_format`・`model_dir` を書かなければ、下の層の値（`trust_remote_code` を含む）は引き継ぎません。`model_dir` を別のモデルに変えた層（profile や CLI）で `trust_remote_code` を書かなければ、許可は引き継がず無効に戻ります。

<a id="translation-interim"></a>

##### 確定前の暫定行も仮に訳す（実験的、既定は無効）

話している途中の暫定行にも仮の日本語を付けます。確定を待たずに大意がつかめる代わりに、仮訳は話が進むと変わります。

```yaml
translation:
  provider: omlx
  strategy: line
  interim: true      # CLI は --translation-interim
```

- 使えるのは `strategy: line`、ローカルの AI（`omlx` / `ollama`）、暫定表示あり（`--interim`、既定で有効）、端末の分割画面のときだけです。条件を満たさないときは理由を表示し、確定訳だけを続けます。
- 仮訳は暫定行の下に `JA（仮）:` と出します。新しい仮訳ができるまで前の仮訳を残します。発話が確定したら、その行の翻訳枠へ仮訳を引き継ぎ、確定訳ができた時点で一度に置き換えます。
- 確定訳を常に優先します。確定訳の待ちがあれば仮訳は始めず、行が確定したら作成中の仮訳を取り消します。仮訳は同時に 1 件、開始は 1 秒に 1 回までです。
- 仮訳は画面にだけ出します。文字起こし・`.translation.jsonl`・`.ja.txt`・会議ボード・MCP（`read_transcript` など）・端末以外の出力には入りません。確定が雑音・重複・保存失敗で捨てられたときや終了時は、仮訳も消します。

参考値（M4 Max、sokki が起動した oMLX と Gemma 4 E2B 4bit、架空の会議 6 行を 2 回。録音開始から翻訳の準備完了まで約 7 秒）: 確定行を受け取ってから最初の日本語が出るまで中央値 0.04 秒、訳し終わるまで中央値 0.16 秒（最大 0.23 秒）。実際の会議での精度と速度は未評価です。音声認識が行を確定するまでの待ち（発話の終わりの無音 0.5 秒と認識時間）はこれとは別にかかります。

#### Claude または Ollama で訳す

Claude CLI の認証、または Ollama server とモデルは事前に利用者が用意してください。Claude と Ollama では、sokki は daemon 起動やモデル取得をしません。

[Claude](ai.md#setup-claude)の準備後、組み込みの `en` profile で始められます:

```sh
sokki --profile en      # = sokki --lang en --translate en-ja (音声認識は Cohere)
```

Whisper で認識する場合:

```sh
sokki --backend whisper --lang en \
  --model "$HOME/models/ggml-large-v3-turbo.bin" \
  --translate en-ja --llm-provider claude --llm-model ""
```

モデルのパスは準備した実ファイルに合わせます。入力デバイスは既存YAMLまたは `--device` で指定します。
[Ollama](ai.md#setup-ollama)で使う場合は、起動済みサーバーへ翻訳用モデルを事前に取得します:

```sh
ollama pull gemma4:e4b
ollama list
sokki --backend whisper --lang en \
  --model "$HOME/models/ggml-large-v3-turbo.bin" \
  --translate en-ja --llm-provider ollama --llm-model gemma4:e4b \
  --llm-ollama-url http://127.0.0.1:11434
```

自動要約は既定で無効なので、両例とも翻訳だけが動きます（設定ファイルで `summary.enabled: true` にしていれば要約も動きます）。要約も使う場合は `--auto-summary` を追加します。`translation.provider`（`--translation-provider`）を指定しなければ、要約と翻訳は同じLLMを使います。指定すれば翻訳だけ別のAIにできます（[oMLX で翻訳](#translation-omlx)）。

設定ファイルなら `transcription.language: en` と、`translation.mode: en-ja`、`llm.provider: ollama`、`llm.model: gemma4:e4b` を指定します。優先順位は明示CLI > 選択profile > 共通root > 既定値です。既定の翻訳は無効で、無効時には翻訳用 Ollama へ一切アクセスしません。戻す場合は `--translate ""`、または選択profileの `translation.mode: ""` でrootからの継承も含めて無効化します（profileなしならrootに設定）。`translation.provider` を指定しない場合、要約と翻訳のprovider/modelは共通で、Ollama指定時は有効な要約も同じモデルを使います。`translation.provider` を指定した場合、翻訳は `translation.model` / `translation.base_url` を使い、要約は共通設定のままです。共通の `llm.provider: omlx` に `llm.base_url` を書いた場合は、翻訳もそのサーバーと `llm.model` を使います（[oMLXでの要約](ai.md#setup-omlx)）。翻訳に使うproviderがある層で変わり（`translation.provider` でも、それに従う共通の `llm.provider` でも）、その層で `translation.model` / `base_url` を書いていなければ、下の層の値は引き継ぎません。翻訳だけを止めても共通設定は残ります。既存の `--summary-provider/model/ollama-url` と `summary.provider/model/ollama_url` は共通設定の別名として維持します。CLIの新旧同時指定は同じ項目ごとにエラーです。同じ階層では `llm.*` が対応する `summary.*` より優先し、`llm.model: ""` は旧モデル値を明示的に消します。`summary.command` は、翻訳が共通設定を使う場合（`translation.provider` 未指定）は翻訳有効時に使えません。`translation.provider` を指定すれば併用できます。

原文は従来どおり `<会議>.txt` と IPC に保存されます。翻訳on時は日本語を主表示し、`EN:` に確定原文を併記します。別の `<会議>.ja.txt` に現在の訳と状態、`<会議>.translation.jsonl` にunit/versionの更新履歴を残します。原文のまとめ方は `translation.strategy` で選びます。既定の `pair` では、確定原文1行で訳を開始し、次の確定行が最初の行の受領から15秒以内なら2行をまとめて訳し直します。2行目がなければ15秒または終了時にそのunitを閉じます。15秒は原文をまとめる期限で、訳が完成する期限ではありません。`line` では確定行ごとに1つのunitを作ってすぐ閉じ、次の行が来ても前の訳を消したり訳し直したりしません。どちらも先行2原文は文脈だけに使い、訳す対象には含めません。

TTYは英語原文と日本語訳を同じ表示位置で更新し、訳の待機中は「翻訳中…」と表示します。各翻訳unitの番号・状態ヘッダーは表示しません。非TTYはunit/version/state付きの追記で改訂を示します。読み込み中・失敗・終了期限超過でも英語原文と未訳理由を残し、録音と原文保存は続きます。モデル準備は録音開始後の背景処理です。通常の翻訳通信は最大60秒、録音終了後の翻訳処理・保存待ちは原文EOFから最大30秒、その後の最終表示・端末復元待ちは最大2秒です。Claude は安全なCLIプリセットでツール・MCP・セッション履歴を使わず、readinessは実行ファイルの存在のみで認証成功を保証しません。Ollama の `keep_alive:5m` は会議中の常時メモリ保持を保証せず、長い無音の後に再ロードする場合があります。終了時に共有 Ollama モデルを強制unloadしません。

英語原文の確定を待ってから翻訳するため、音声認識の待ち時間もあります。画面の「確定」は表示単位を閉じた意味で、正確な翻訳の保証ではありません。合成英文の製品試験では両providerで否定・条件・金額訂正を保持しましたが、実会議全般の精度は未評価です。Ollamaでは不自然な数値表現があり、要約には原文にない補完も観測しています。Claudeは利用枠・課金の対象になり、次の行での訳し直しも追加呼び出しになります。

### 速さと正確さの調整

```sh
sokki --interim-after 500ms --interim-interval 500ms   # もっと速く出す
sokki --silence 1s                                     # 語尾の切れを防ぐ
sokki --interim=false                                  # 暫定表示を止める
```

- **表示が遅い / 反応が鈍い** → `--interim-after` と `--interim-interval` を短く
- **暫定の誤りが気になる** → `--interim-interval` を長く、または `--interim=false`
- **文が途中で切れる** → `--silence` を長く（例 `800ms`）
- **確定が遅い** → `--silence` を短く（例 `300ms`）

（`--vad-threshold` や `--max-segment` など他の調整は
「[調整の目安](configuration.md#調整の目安)」を参照）

> 間隔を短くするほど CPU / GPU の負荷は上がります。暫定の更新ごとに
> 発話開始からの音声をすべて認識し直すためです。

## 日本語と英語が混ざる会議

この節はWhisper経路向けです。現行Qwen経路は `ja` のみ対応します。

`language` に `auto` を指定すると、**区間ごとに**言語を自動判定します。

```yaml
transcription:
  language: auto
```

または `sokki --lang auto`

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

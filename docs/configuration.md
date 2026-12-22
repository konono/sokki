# sokki — 設定ファイルとオプション

[← README に戻る](../README.md)

## 設定ファイル

毎回フラグを指定しなくて済むよう、YAML で設定できます。

```sh
mkdir -p ~/.config/sokki
cp sokki.example.yaml ~/.config/sokki/config.yaml
sokki list                           # 正確なデバイス名を確認
$EDITOR ~/.config/sokki/config.yaml        # capture.device を書き換える
```

profile未指定なら `~/.config/sokki/config.yaml` の共通rootを**自動で読み込みます**
（無ければ従来どおり既定値で動作）。自動で読む場所はこの1つだけです。
他の場所に置いた設定は `--config` で、同じファイル内の名前付きprofileは
`--profile` で明示してください。両方同時にも指定できます。

別の場所に置いた設定を使う場合:

```sh
sokki --config /path/to/config.yaml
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
  # 置換辞書と用語集 (下記「固有名詞を直す（置換辞書）」)
  # dictionaries:
  #   - ~/.config/sokki/dictionaries/private.yaml
  # replacements:
  #   - from: "クバネティス"
  #     to: "Kubernetes"
output:
  directory: transcripts
```

全項目の説明は同梱の [`sokki.example.yaml`](../sokki.example.yaml) を参照してください。

<a id="replacements"></a>

### 固有名詞を直す（置換辞書）

社名・製品名・人名など、毎回同じように誤認識される語は置換辞書で直せます。
認識した文に機械的に当てるので、どの backend でも使えます。特に Cohere / Qwen は `--prompt`
（固有名詞のヒント）が使えないため、表記を直す手段はこれだけです。

sokki には技術・製品名の辞書が内蔵されていて、設定ファイルに何も書かなくても使われます
（下記「内蔵の辞書」）。自分の辞書は、設定ファイルに直接書くか、辞書ファイルに分けて
`transcription.dictionaries` で読み込みます。両方を併用できます。

```yaml
transcription:
  # 辞書ファイル (複数可、書いた順に読む)
  dictionaries:
    - ~/.config/sokki/dictionaries/private.yaml  # 手元だけに置く辞書 (顧客名など)
  # 設定ファイルに直接書く置換
  replacements:
    - from: "ソッキ"
      to: "sokki"
    - from: "えーと、"     # to: "" で削除
      to: ""
```

辞書ファイルには `replacements:`（置換）、`terms:`（用語集）、`keep:`（用語集で直さない語）を書きます
（下記「読みで直す（用語集）」）。どれか 1 つだけでも構いません。

```yaml
replacements:
  - from: "エーシー商事"
    to: "AC商事"
terms:
  - term: "AC商事"
    readings: ["エーシーショウジ"]
keep:
  - "エーシーケーブル"
```

辞書ファイルの最上位と `terms` の各語に知らないキーがあると、警告を表示してそのキーだけ読み飛ばします
（新しい版の sokki 向けに書いた辞書を、古い版でも読めるようにするため）。書き間違いでも止まらないので、
開始時の警告を確認してください。`replacements` の各件は `from` と `to` 以外を書くとエラーになります。

- 画面表示・保存・要約・翻訳のすべてに、置換後の文が使われます（音声は対象外）。
- 書いた文字列と完全に一致した部分だけを置き換えます。大文字・小文字、全角・半角は区別します。
- 同じ位置に複数の `from` が当てはまる場合は長い方を優先します。置換後の文字列をさらに置換することはありません。
- 自分の辞書は「辞書ファイル (書いた順) + 直接書いた `replacements`」です。
  この中で `from` が重複していると、どこの何件目と重なったかを示してエラーになります。`from` が空の場合もエラーです。
- `dictionaries` の相対パスは設定ファイルのあるディレクトリが基準です。`~/` はホームディレクトリを表します。
  見つからないファイルはエラーになります。
- profile は `dictionaries` と `replacements` をそれぞれ丸ごと置き換えます。たとえば profile に
  `dictionaries` だけを書くと、辞書ファイルの一覧は profile のものになり、`replacements` は共通の設定を引き継ぎます
  （`dictionaries: []` / `replacements: []` で無効化）。
- 録音と `sokki transcribe` の開始時に、使う辞書の件数を表示します（例: `置換辞書     : 内蔵 29 件 + 設定 31 件`、
  `用語集       : 内蔵 464 語 + 設定 5 語`）。

#### 読みで直す（用語集）

置換辞書は書いたとおりに一致した部分しか直せないので、「クバネティス」「クーベネテス」「クバネテス」のように
認識のたびに少しずつ違う語は、すべてを書き並べる必要があります。用語集は、正しい表記と読みを書いておくと、
**読みが近い認識結果も**その表記に直します。

```yaml
terms:
  - term: "Kubernetes"
    readings: ["クバネティス", "クーバネティス"]
  - term: "MetalLB"
    readings: ["メタルエルビー"]       # 「メタルLB」(英字はアルファベットの読みにして比べる) も直る
  - term: "vLLM"
    readings: ["ブイエルエルエム"]
  - term: "Red Hat"
    readings: ["レッドハット", "レッドハート"]   # よく出る聞き違いも読みとして書いてよい
```

- 置換辞書のあとに当てます。画面表示・保存・要約・翻訳のすべてに、直したあとの文が使われます。
- 認識結果の「カタカナ・英数字のかたまり」を、読みの拍ごとに比べます。シ/チ、フ/プ のような近い音や、
  長音（ー）・促音（ッ）の有無は小さな違いとして扱います。読みが長いほど、大きな違いまで許します
  （3 拍以下は完全一致のみ）。2 拍以下の読みは誤りが多いので使いません。
- かたまりの先頭や途中が 5 拍以上の読みと完全に一致すれば、そこだけ直します
  （「クバネティスクラスター」→「Kubernetesクラスター」、「ウィズレッドハット」→「ウィズRed Hat」）。
  4 拍以下の読みは、普通の語の一部と重なりやすい（「ワークロード」の中の「クロード」など）ので、かたまり全体と
  一致するときだけ使います。4 拍以下の誤認識を語の途中でも直したい場合は、置換辞書に書きます。
- 読みには英字も書けます（`ハイパーV`）。英字はアルファベットの読みにして比べます。
- 英大文字・数字だけの用語（OCP、H100 など）と、英単語を含むかたまりは、完全一致のときだけ直します。
- 読みが近くても、実在の語（「スケジュール」「パイロット」「テラターム」など、内蔵の一覧
  [`dictionaries/guard-ja.txt`](../dictionaries/guard-ja.txt)）が認識されたときは直しません。
  この一覧で止まるのは「読みが近いだけ」の場合で、読みと完全に一致した語は直します。
- **直したくない語は `keep:` に書きます**。`keep` の語がそのまま認識されたときは、読みと完全に一致していても、
  かたまりの先頭に出てきても直しません（例: 内蔵の用語集で直る語を、自分の会議では別の意味で使う場合）。
- `term` と同じ読みは書く必要がありません（そのまま出てきた場合は直す必要がないため）。
- 同じ読みが複数の用語にあれば、先に書いた用語を使います。自分の辞書の用語は内蔵の用語集より先に使われます。
- `term` が重複していると、どこの何件目と重なったかを示してエラーになります。
- 用語集と `keep` は辞書ファイルにだけ書けます（設定ファイルに直接は書けません）。profile の `dictionaries` は
  用語集と `keep` も置き換えます。

#### 内蔵の辞書

sokki には置換辞書 [`dictionaries/tech-ja.yaml`](../dictionaries/tech-ja.yaml) と
用語集 [`dictionaries/terms-ja.yaml`](../dictionaries/terms-ja.yaml) が内蔵されています。
実際の会議やスライドで使われる、Red Hat・OpenShift・Kubernetes・AI・ネットワークなどの製品名・技術用語と、
一般の用語の誤認識を集めたものです。製品名は英語表記にそろえます（例: オープンシフト → OpenShift）。
辞書は実行ファイルに入っているので、`sokki update` で sokki を更新すると辞書も新しくなります。

- **用語集**（terms-ja.yaml）: 製品名・技術用語のほとんど。よく出る聞き違いも読みとして入っています。
- **置換辞書**（tech-ja.yaml）: 読みでは直せないもの（漢字の誤変換、英字の綴り違い、空白を含むもの）と、
  4 拍以下で語の途中にも出る誤認識だけ。

- **内蔵の語を直す**: 辞書ファイルか `replacements` に同じ `from` を書くと、内蔵の語の代わりにそちらを使います（エラーにはなりません）。
  用語集も同じで、辞書ファイルの `terms` に同じ `term` を書くと、内蔵の読みの代わりにそちらの読みを使います。
- **内蔵の語を止める**: `to` に `from` と同じ語を書きます（例: `from: "アンソロピック"` / `to: "アンソロピック"`）。
- **内蔵の辞書を使わない**: `transcription.builtin_dictionary: false`（置換辞書と用語集の両方）。profile ごとにも切り替えられます。

足したい語がある場合は、リポジトリの `dictionaries/terms-ja.yaml`（読みで直せるもの）・`dictionaries/tech-ja.yaml`
（それ以外）への PR を歓迎します（顧客名など手元だけの語は自分の辞書ファイルへ）。直すときは
[`dictionaries/testdata/cases-ja.yaml`](../dictionaries/testdata/cases-ja.yaml) に「直したい例」と
「変わってはいけない例」を足し、`go test ./internal/config/` で全件を確かめてください。

### 優先順位

**明示した CLI フラグ > 設定ファイル > 既定値**

```sh
# 設定ファイルに device: "BlackHole 2ch" と書いてあっても、
# この実行では Loopback 側を使う
sokki --device "Conference Output"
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

## モデル・言語を変える

この節のモデルファイル・言語・prompt指定はWhisper経路向けです。

```sh
sokki --model ~/models/ggml-large-v3.bin
sokki --lang en
sokki -l ja                               # --lang の短縮形
sokki --lang auto                           # 日英混在の会議
sokki --prompt "KDDI, Red Hat, OpenShift"   # 固有名詞のヒント
```

設定ファイルなら:

```yaml
transcription:
  language: auto
  model: "/Users/you/models/ggml-large-v3-turbo.bin"
```

`--prompt` はWhisper経路だけの認識ヒントです。表記改善は保証せず、別の箇所が変化することもあります。

## 主なオプション

`sokki --help` はよく使うオプションだけを、`sokki help options` は録音のすべてのオプションを見出し別に表示します。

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
| `--llm-provider` | `claude` | 要約と翻訳で共有する AI (`claude` / `ollama` / `omlx`) |
| `--llm-model` | 空 | 共通モデル。Ollama・oMLX では必須 |
| `--llm-ollama-url` | `http://127.0.0.1:11434` | 共通の既存 Ollama server (数値loopbackのみ) |
| `--llm-base-url` | 空 | 共通の起動済み oMLX (`omlx` 用。`http://127.0.0.1:8000/v1` の形、数値loopbackのみ)。YAML は `llm.base_url` |
| `--translation-provider` | 共通の `--llm-provider` | 翻訳だけに使う AI (`claude` / `ollama` / `omlx`)。YAML は `translation.provider` |
| `--translation-model` | provider が共通と同じなら共通のモデル | 翻訳だけに使うモデル。`omlx` で省略すると `sokki setup --omlx` のモデル。YAML は `translation.model` |
| `--translation-base-url` | `ollama` は共通の Ollama URL、`omlx` は sokki が起動 | 翻訳 API の URL (数値loopbackのみ。`omlx` は `http://127.0.0.1:8000/v1` の形)。YAML は `translation.base_url` |
| `--translation-prompt-format` | `chat` | `plamo` は PLaMo Translate 用の形式 (`omlx` で `--translation-model-dir` か `--translation-base-url` を指定したとき)。YAML は `translation.prompt_format`。[詳細](usage.md#translation-plamo) |
| `--translation-model-dir` | 空 | 自分で取得したモデルのディレクトリ (絶対パスか `~/`)。sokki が起動する oMLX に載せる (`omlx` 用、`--translation-base-url` とは併用不可)。YAML は `translation.model_dir` |
| `--translation-trust-remote-code` | `false` | `--translation-model-dir` のモデルに同梱された Python コードの実行を許す (PLaMo に必要)。YAML は `translation.trust_remote_code` |
| `--translation-strategy` | `pair` | `line` (確定行ごとにすぐ訳す) / `pair` (15 秒以内の 2 行目で訳し直す)。YAML は `translation.strategy` |
| `--translation-interim` | `false` | 確定前の暫定行も仮に訳して表示する (実験的。`line`・ローカルの AI・分割画面のとき。仮訳は保存しない)。YAML は `translation.interim`。[詳細](usage.md#translation-interim) |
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
  （詳しくは「[リアルタイム表示の挙動](usage.md#リアルタイム表示の挙動)」）

入力プロセスが生きたまま音声サンプルを 10 秒間返さなくなった場合、
`sokki` は途中の発言を確定してから取り込みを再接続します。
画面に再接続の警告を出し、その間の音声は記録できません。

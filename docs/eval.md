# sokki — 認識精度の比較 (sokki eval)

[← README に戻る](../README.md)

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
sokki eval run --fleurs $F --backend whisper \
  --model /absolute/path/to/ggml-large-v3-turbo.bin --out $R/whisper.jsonl
sokki eval run --fleurs $F --backend cohere \
  --cohere-python /absolute/path/to/python --cohere-model /absolute/path/to/model --out $R/cohere.jsonl
sokki eval run --fleurs $F --backend qwen \
  --qwen-python /absolute/path/to/python --qwen-model /absolute/path/to/model --out $R/qwen.jsonl
sokki eval report $R/whisper.jsonl $R/cohere.jsonl $R/qwen.jsonl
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
sokki eval run --fleurs $F --long 5 --final-strategy whole --backend cohere \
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
（[docs/asr-pipeline.md](asr-pipeline.md) の 2.2）。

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
sokki eval score --fleurs $F --hyp hyp-othermodel.jsonl --out $R/othermodel.jsonl
sokki eval report $R/whisper.jsonl $R/othermodel.jsonl
```

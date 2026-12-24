# sokki — 会議音声のローカル文字起こし

会議アプリの音声を、手元の PC（macOS / Windows）で文字起こしします。
結果はターミナルに逐次表示し、会議ごとにテキストファイルへ保存します。

- **音声認識はすべて手元の PC で動きます**（既定は Cohere Transcribe 2。whisper.cpp と Qwen3-ASR も選べます）
- **音声は保存しません**（テキストのみ）
- 会議ボードの**自動要約**は既定で無効です。有効にすると（`--auto-summary`、または設定ファイルに `summary.enabled: true`）、**確定した会議テキストを設定した AI（既定は Claude）へ送ります**
- 録画・録音済みの**動画や音声ファイル**も文字起こしできます（`.txt` と字幕 `.srt`）

会議の音は、仮想オーディオデバイス（macOS は Loopback か無料の BlackHole、Windows は無料の VB-CABLE）経由で取り込みます
（→「[会議の音を取り込む設定](docs/audio.md)」）。

<a id="quickstart"></a>

## すぐに使う

Apple Silicon の Mac を推奨します（既定の音声認識が GPU (MPS) で動きます）。Windows は[こちら](#quickstart-windows)。

<a id="prerequisites"></a>

### 事前に用意するもの・自動で用意されるもの

既定の構成（Cohere で文字起こし。自動要約は無効）の場合です。

| | macOS | Windows |
|---|---|---|
| **自分で用意する** | Go 1.26 以上と uv（`brew install go uv`）<br>Loopback か BlackHole 2ch（会議の音を取る仮想デバイス） | Go 1.26 以上と uv（`winget`）<br>VB-CABLE（会議の音を取る仮想デバイス） |
| **初回に許可する** | ターミナルアプリのマイク利用（初回に macOS が確認） | 設定の「デスクトップ アプリがマイクにアクセスできるようにする」 |
| **sokki が自動で用意する**（初回起動時に確認、または `sokki setup`） | Python 3.12 の隔離環境・依存・モデル（約 5 GB）と ffmpeg を `~/.local/share/sokki/cohere` に | 同じものを `%LOCALAPPDATA%\sokki\cohere` に |
| **任意**（自動要約・ライブ翻訳を使う場合だけ） | Claude Code CLI（`claude`）か Ollama | 同左 |
| **要らない** | Homebrew の ffmpeg、Python、Hugging Face のアカウント、設定ファイル、whisper.cpp | ffmpeg、Python、Git、Hugging Face のアカウント、設定ファイル |

- uv が無い macOS では `python3.12`（`brew install python@3.12`）でも用意できます。Windows は uv が必須です。
- [GitHub Releases](https://github.com/konono/sokki/releases) のアーカイブを使う場合は Go も要りません。
- 用意に必要なネット接続と空き容量（約 5 GB）は初回だけです。会議中の文字起こしはオフラインで動きます（自動要約は Claude との通信が必要）。
- whisper.cpp・Qwen・Ollama・MCP を使う場合だけ、それぞれの準備が追加で必要です（[できることと、選ぶ構成](#できることと選ぶ構成)）。
- 入る場所の一覧と片付け方は「[入る場所と片付け方](docs/backends.md#install-locations)」にあります。

```sh
brew install go uv                               # uv は音声認識用の Python を用意するのに使う
go install github.com/konono/sokki/cmd/sokki@latest
export PATH="$PATH:$(go env GOPATH)/bin"         # go install の置き場所 (~/go/bin) を PATH に加える
sokki                                            # 初回は音声認識の環境を用意するか確認されます
```

日本語の会議はそのまま `sokki`（または `sokki --profile ja`）、英語の会議を日本語に訳しながら記録するなら
`sokki --profile en` です。どちらも組み込みの profile で、設定ファイルは要りません。

`export PATH=...` の行は、次回以降のターミナルでも有効になるよう `~/.zshrc` にも追記してください。

1. **会議アプリの音を仮想オーディオデバイスに流す設定**が必要です（[Loopback](docs/audio.md#audio-setup) または [BlackHole 2ch](docs/audio.md#blackhole-2ch-を使う無料)）。
   入力デバイスの既定名は `Conference Output` です。BlackHole なら `sokki --device "BlackHole 2ch"`（`sokki list` で名前を確認）。
2. 初回の起動で、音声認識 (Cohere Transcribe 2) の Python 環境とモデル、ffmpeg を
   `~/.local/share/sokki/cohere` に用意します（約 5 GB、回線により数分〜十数分）。`sokki setup` で先に用意することもできます。
   uv が無い場合は `python3.12`（`brew install python@3.12`）を使います。
3. 初回はmacOSがマイク（入力デバイス）の利用許可を求めます。ターミナルアプリを許可してください。
4. 会議ボードの自動要約は既定で無効です。使う場合は `--auto-summary`（または設定ファイルに `summary.enabled: true`）を指定し、
   Claude Code CLI（`claude`）を用意します（[Claude](docs/ai.md#setup-claude)）。`claude` が無ければ要約だけ無効になり、文字起こしは続けます。

保存先は既定でカレントディレクトリの `transcripts/` です。設定ファイルで変えられます（[設定ファイル](docs/configuration.md#設定ファイル)）。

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
4. 自動要約（既定は無効）を使う場合は、Mac と同じく Claude Code CLI（`claude`）を使います。

AI からの録音操作（`sokki mcp`）は Zellij / tmux を前提にしているため、Windows では使えません。

## 基本の使い方

```sh
sokki                        # 録音して文字起こし (Ctrl-C で終了)
sokki --profile en           # 英語の会議を、日本語に訳しながら記録
sokki list                   # 入力デバイスの名前を調べる (--device "<名前>" で指定)
sokki transcribe talk.mp4    # 録画・録音したファイルを文字起こし (.txt と .srt)
sokki update                 # 最新版に更新
sokki --help                 # よく使うオプション (すべては sokki help options)
```

保存先は既定でカレントディレクトリの `transcripts/` です（`--out` か設定ファイルで変更）。

```
# 会議文字起こし  開始: 2026-10-16 09:55:29
[00:00:03] 本日の会議を始めます
[00:00:07] 議題は来週のリリース計画についてです
# 終了: 2026-10-16 10:42:11  (124 行)
```

入力デバイスや保存先を毎回指定したくない場合は、設定ファイル（`~/.config/sokki/config.yaml`）に書きます
（→「[設定ファイルとオプション](docs/configuration.md)」、見本は [sokki.example.yaml](sokki.example.yaml)）。
詳しい使い方は「[使い方](docs/usage.md)」にあります。

## できることと、選ぶ構成

**音声認識を1つ、要約・翻訳で共通に使うLLMを1つ選び、必要なものだけ用意してください。** 翻訳だけ別のLLM（ローカルの oMLX など）にすることもできます（`translation.provider`）。
既定は **Cohere で文字起こしだけ**（自動要約・翻訳は無効）です。要約は `--auto-summary`、翻訳は `--translate en-ja` で有効にします。

| やりたいこと | 選択・設定 | 追加で必要なもの | 準備手順 |
|---|---|---|---|
| 会議を文字起こしして `.txt` 保存 | `--backend cohere`（既定） | 初回起動時（または `sokki setup`）に自動で用意（約 5 GB） | [Cohere](docs/backends.md#setup-cohere) |
| whisper.cppで文字起こし | `--backend whisper` | whisper.cpp の `whisper-server` + GGML音声認識モデル | [Whisper](docs/backends.md#setup-whisper) |
| Qwenで日本語を文字起こし | `--backend qwen --final-strategy whole` | Apple Silicon、Python 3.12隔離環境、MLX系依存、Qwen3-ASR BF16モデル | [Qwen](docs/backends.md#setup-qwen) |
| 文字起こしだけ使う | 指定不要（既定） | LLM用ツール不要 | 上の音声認識をどれか準備 |
| Claudeで会議ボード・議事録を自動更新 | `--auto-summary`（AI は `--llm-provider claude` が既定） | Claude Code CLI、利用可能な認証・契約、ネット接続 | [Claude](docs/ai.md#setup-claude) |
| ローカルLLMで自動要約を試す | `--auto-summary --llm-provider ollama --llm-model MODEL` | 起動済みOllama、取得済みローカルLLM | [Ollama](docs/ai.md#setup-ollama) |
| oMLXで自動要約を試す（Apple Silicon、評価前） | `--auto-summary --llm-provider omlx --llm-model MODEL_ID --llm-base-url http://127.0.0.1:8000/v1` | 起動済みoMLX、要約用モデル | [oMLX](docs/ai.md#setup-omlx) |
| 英語会議を日本語にライブ翻訳 | `--profile en`（= `--lang en --translate en-ja`） | 共通設定で選ぶClaudeまたはOllama（音声認識は既定の Cohere。whisper も可） | [翻訳](docs/usage.md#setup-translation) |
| 翻訳だけローカル LLM で速く訳す（Apple Silicon） | `--profile en --translation-provider omlx --translation-strategy line` | `sokki setup --omlx`（oMLX と翻訳モデル、約 5 GB） | [oMLX で翻訳](docs/usage.md#translation-omlx) |
| 録画・録音済みのファイルを文字起こし | `sokki transcribe FILE\|DIR...` | ffmpeg（`sokki setup` が用意）。要約は `--summary` 指定時だけ | [ファイル](docs/usage.md#transcribe-files) |
| AIに録音開始・停止や議事録参照を頼む | `sokki mcp` | MCP対応クライアント、panecom、Zellijまたはtmux | [MCP](docs/ai.md#setup-mcp) |

構成ごとに要るもの・要らないものの補足は「[インストールと準備](docs/install.md#構成ごとに要るもの)」にあります。

### ローカル LLM で要約するときのモデル

oMLX で要約する場合、品質は **Muse-Glimmer-1.5-30B-MLX-4bit** が最も良く、推奨します。
ただし会議ボード全体を書き直すと 1 回の更新に 80～100 秒かかり、会議中の更新の上限（60 秒）を超えます。
会議中に使う場合は **`summary.update: topic`**（今の話題だけ書き直す、[docs/ai.md](docs/ai.md)）にしてください。
最後の 2 つの話題だけを書き直すので、比較では更新が 60 秒以内に収まりました（中央値 37～40 秒）。
ただし速報向けで、全体を書き直す場合より事実の取り違えが増えます（下の表）。
会議終了時の仕上げ（`summary.final`）は会議全体から作り直すので、この影響を受けません。

| Glimmer（130 行・74 行の 2 件） | 全体を書き直す（`whole`） | 今の話題だけ（`topic`） |
|---|---|---|
| 1 回の更新にかかる時間（中央値） | 79～99 秒 | 37～40 秒（最長 57 秒）※ |
| Claude の要点の再現（合計） | 99/131 | 94/131 |
| 事実の取り違え（2 件の合計） | 約 2 件 | 4～5 件 |

※ 比較の途中で電池残量が下がり生成が遅くなった区間は除いています（出力の内容は変わりません）。

Qwen4 は `topic` にすると要点の再現が下がり（148/204、`whole` は 167/204）、
「〜と述べた」のような発言の報告が増えたため、`whole` のまま使ってください。

**Qwen4-35B-A3B-4bit も指定できますが、推奨しません。** 会議中の更新に間に合う速さですが、
下の問題が残っています。Qwen での要約の改善は、今は凍結しています。

**比較のしかた**: 保存済みの実際の会議 3 件（74 行・130 行・139 行）の文字起こしを、
sokki と同じ間隔で少しずつ流し込み、会議ボードを最後まで更新させました。
できたボードを、同じ会議を Claude で要約したボードと見比べています（Glimmer は 130 行と 74 行の 2 件のみ）。
プロンプトは今の版（見出しごとに項目 2～6 個、言い切りの文体、形式の例、
発言の後ろに確認事項）で、temperature 0・seed 42 です。

| | Glimmer | Qwen4 |
|---|---|---|
| 1 回の更新にかかる時間（中央値、手元の Mac。比較では 60 秒で打ち切っていない） | 80～100 秒 | 14～18 秒 |
| 事実の取り違え（1 会議あたり） | 約 1 件 | 1～2 件 |
| 中国語・英語の一般語の混入（合計） | 0 | 中国語 1・英語 2 |
| 項目が 1 つだけの見出し（会議ごと） | 0・0 | 2・1・2 |
| Claude の要点の再現（合計） | 未集計 | 167/204 |

Qwen4 で残っている問題:

- **事実の取り違え**: 音声認識の聞き間違いをそのまま解釈し、別の物の話にしたり、
  日数と週数を取り違えたり、ある人の経歴を別の人に結び付けたりします。
- **中国語・英語の混入**: 日本語の文の途中に、中国語の語句や英語の一般語が混ざることがあります。
- **見出しの粒度**: 項目が 1 つだけの見出しが残ることがあります。

試したが効果が無かった対策（いずれも上の Qwen4 の数字と比べたもの）:

| 対策 | 結果 |
|---|---|
| 思考（thinking）を有効にする | 見出しと言語は改善したが、1 回の更新が 32～46 秒になり、取り違えは減らなかった |
| 更新のたびに校正の呼び出しを追加する | 取り違えは減らず、新しい取り違えが出た。更新は 25～34 秒になった |
| 反映済みの直前 8 行を参考として渡す | 取り違え・要点の再現（164/204）ともに変わらなかった |

取り違えはモデルの能力の限界と見ています。
会議中は Qwen4 で速く更新し、会議終了時だけ別のモデルで仕上げる使い方
（`summary.final`）であれば、取り違えが最後の書き直しで直る可能性があります（まだ確かめていません）。

**完成版（`summary.final`）の長さ**: 会議全体を一度に読ませると、会議中に少しずつ更新した
速報版より大幅に短くなりました（Glimmer で 130 行の会議が見出し 6 個・約 1,200 字、
1,137 行の会議でも見出し 7 個）。完成版専用のプロンプトで、すべての話題に具体性を残す指示と、
発言の行数に応じた見出し・項目の数の目安を示すようにしています。同じ会議で比べた結果
（Glimmer、temperature 0・seed 42）:

| | 会議中と同じプロンプト | 具体性を残す指示だけ | 指示 + 量の目安（今の版） |
|---|---|---|---|
| 短い会議 3 件の Claude の要点の再現（合計） | 103/204 | 100/204 | 120/204 |
| 短い会議 3 件の文字数（合計） | 3,591 | 3,587 | 4,793 |
| 1,137 行の会議の見出し数・文字数 | 7・2,189 | 7・2,474 | 12・3,333 |
| 1,137 行の会議の Claude の要点の再現 | 65/262 | 89/262 | 81/262 |
| 書き直し 1 回の時間（短い会議 / 1,137 行） | 80～197 秒 / 393 秒 | 82～101 秒 / 390 秒 | 97～129 秒 / 433 秒 |

事実の取り違えは、今の版で読み比べた 2 件（74 行・130 行）とも 1 会議あたり 1 件以下でした。
それでも速報版（2 件で要点の再現 99/131、今の版の完成版は 72/131）より短く、
特に長い会議では話題をまとめすぎる傾向が残っています。
速報版を土台に渡して直させる方法も試しましたが、モデルが速報版をそのまま返し、訂正されませんでした。

## ドキュメント

| 知りたいこと | ページ |
|---|---|
| 導入方法の詳細（配布版・`go install`・ソースからのビルド・更新）、会議前チェック | [インストールと準備](docs/install.md) |
| Loopback / BlackHole / VB-CABLE の設定、入力デバイスの選び方 | [会議の音を取り込む設定](docs/audio.md) |
| 音声認識（Cohere / Whisper / Qwen）の準備、モデルの入手、入る場所と片付け方 | [音声認識の準備](docs/backends.md) |
| profile、保存されるファイル、ファイルの文字起こし、リアルタイム表示、ライブ翻訳、日英混在の会議 | [使い方](docs/usage.md) |
| 設定ファイル、置換辞書・用語集、オプション、発話区間の検出 (VAD) の調整 | [設定ファイルとオプション](docs/configuration.md) |
| 自動要約（Claude / Ollama）、AI からの操作 (MCP) | [AI 連携](docs/ai.md) |
| エラーが出たとき、強制終了したとき | [エラーが出たら](docs/troubleshooting.md) |
| 認識精度の比較 (`sokki eval`) | [認識精度の比較](docs/eval.md) |
| 仕組み、テスト、リリース手順 | [開発者向け](docs/development.md) |

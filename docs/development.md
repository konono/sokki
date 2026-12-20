# sokki — 開発者向け

[← README に戻る](../README.md)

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

仮想デバイスから ASR までの流れと、認識精度のための工夫（施策と効果）は [docs/asr-pipeline.md](asr-pipeline.md) にまとめています。

## テスト

```sh
make test         # 単体テスト（音声デバイス不要）
make test-e2e     # 実機テスト（whisper-server + 実モデルを使用）
```

`make test-e2e` は `say` で生成した日本語音声を使い、
区間検出 → whisper.cpp → 重複抑制 → 保存 の全段を通します（音声デバイスは使いません）。

<a id="replay"></a>

## 保存済み会議の棚卸しと再生（開発用）

ローカル LLM の評価用に、保存済みの会議を読み取り専用で扱う開発ツール `sokki-replay` があります。配布物には含めません。
音声認識の評価（`sokki eval`）とは別のツールです。

```sh
go run ./cmd/sokki-replay inventory -src ~/path/to/transcripts -out /tmp/sokki-replay
go run ./cmd/sokki-replay translate -src ~/path/to/transcripts -out /tmp/sokki-replay \
  -meeting 2030-01-02_100000 -provider omlx -strategy line -speed 1 -runs 3
go run ./cmd/sokki-replay board -src ~/path/to/transcripts -out /tmp/sokki-replay \
  -split tune -provider omlx -base-url http://127.0.0.1:8000/v1 -model MODEL_ID
go run ./cmd/sokki-replay translate-blind -src ~/path/to/transcripts -out /tmp/sokki-replay \
  -meeting 2030-01-02_100000 -run /tmp/sokki-replay/translate-2030-01-02_100000-omlx-line-run1.json
```

- `inventory` は文字起こし・会議ボード・履歴・控えを同じベース名で結びます（更新日時では結びません）。会議ごとに言語の推定、行数、長さ、数字を含む行の割合、履歴の版と各版の反映行を記録します。次の問題も記録します: 片側の欠け、版の飛び、控えと履歴の版の違い、履歴の最新版と一致しない会議ボード（手で直した可能性）、終了行の無い記録。会議ボードを作った AI はファイルに記録が無いため `unknown` とし、推定で埋めません。
- 会議は開始日時のハッシュだけで調整用（`tune`）と最終評価用（`final`）におよそ半々に分けます。会議が増えても既存の会議の割当ては変わらず、同じ開始日時の会議は必ず同じ側になります。
- `translate` は確定行を保存時の間隔（`-speed` 倍）で録音時と同じ翻訳ワーカーへ渡し、版ごとに、行を渡してから最初の日本語が出るまでと訳し終わるまでを測ります。`pair` で 2 行目により置き換わった版と未訳は件数で数え、時間の集計には入れません。`-provider omlx` で `-base-url` を省略すると `sokki setup --omlx` の oMLX を 1 回だけ起動し、`-runs` の 1 回目が初回ロード、2 回目以降が常駐後になります。
- `board` は保存済みの Claude の会議ボード（履歴）を対照に、ローカルの AI に同じ区間で会議ボードを作り直させます。会議の本文を外部へ送りません。
  - 履歴の各版に反映行の記録があり、版ごとに必ず増えていれば、その位置ごとに 1 回ずつ更新します（`mode=history`）。同じ反映行の版（手動公開など）があれば次の規則に切り替えます。各回に渡すのは、そのモデル自身の直前のボードと次の発言だけです。Claude の反映が会議の途中までなら同じ範囲で比べ、`partial=true` として全件完了の評価と分けます。
  - 記録が無ければ、録音時と同じ時間・行数の規則（90 秒以上かつ 8 行以上、未処理があれば 180 秒、初回は 3 行以上、終了時は未反映分があるときだけ）で更新位置を決め、最終版だけを比べます（`mode=rules`）。
  - 録音時と同じく、大幅に短くなった要約や失敗した更新は反映せず、その行は次の回にまとめて渡します。最終更新には 60 秒の上限を掛けます。
  - 同じ範囲の有効な対照と比べられないとき（Claude の履歴が無い、ローカルの AI が最後まで反映できなかった、記録の無い未完了の会議）は比較用ファイルを作らず、正解のファイルに `comparable: false` と理由を書いて採点対象から外します。所要時間と失敗の記録は残します。
  - 画面には匿名 ID ごとに更新回数・失敗・未反映の行数・所要時間（中央値・p95・最大、最終更新）・要約の文字数だけを出します。
  - `-out` に、各回の結果（`board-<匿名ID>.json`）、左右を伏せた比較用の Markdown（`board-pair-<匿名ID>.md`。タイトル・今の話題・要約だけで、版・更新日時・ファイル名を含まない）、正解（`board-key-<split>.json`。どちらがローカルの AI か）を書きます。左右は会議 ID のハッシュで決めます。採点が終わるまで正解は開かないでください。
  - `-meeting` で 1 件、`-split tune|final` で会議ボードを再生できる会議をまとめて扱います（`-max` で件数の上限）。プロンプトや設定の調整は `tune` の会議だけで行い、`final` は最終評価にだけ使います。
- `translate-blind` は保存済みの翻訳ログ（`.translation.jsonl`、録音時の Claude の訳）を対照に、`translate` の結果と訳の質を比べるためのファイルを作ります。
  - 対照の翻訳単位（行の範囲）ごとに、同じ行を覆うローカルの訳を集めます。ローカルは単位ごとに最後に訳し終わった版を使い、`line` 方式なら行ごとの訳をつなげます。
  - 次の区間は比べずに理由ごとの件数だけを数えます: 対照が訳し終わっていない、ローカルの訳が無い行がある、ローカルの単位が対照の範囲をはみ出す（`pair` で 2 行のまとめ方が違う）、同じ番号の英語が一致しない。
  - `-out` に、区間ごとに左右を伏せた比較用の Markdown（`translate-pair-<匿名ID>.md`。英語と A/B の訳だけで、行番号・時刻・会議名・モデル名を含まない）と、正解（`translate-key-<匿名ID>.json`。区間ごとに A がローカルの AI か）を書きます。左右は会議 ID と区間の番号のハッシュで決めます。比べられる区間が無ければ比較用ファイルを作らず、前回のものがあれば消します。
  - `-run` は同じ会議の `translate` の結果でなければ拒否します。
- 原本（`-src`）は読むだけで、名前の変更も上書きもしません。`-out` は `-src` の外でなければ拒否します。
- 使える AI はローカルの `omlx` / `ollama` だけです。`claude` は会議の本文を外部 API へ送るため拒否します。
- 画面には件数と時間だけを出します。`-out` の JSON や Markdown にはタイトル・訳文・要約が入るので、Git・CI・外部サービスへ出さないでください。テストは架空の会議（`internal/replay/testdata`）だけを使います。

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

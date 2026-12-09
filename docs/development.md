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

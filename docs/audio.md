# sokki — 会議の音を取り込む設定

[← README に戻る](../README.md)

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

## BlackHole 2ch を使う（無料）

Loopback を持っていない場合、無料の [BlackHole](https://github.com/ExistentialAudio/BlackHole) が使えます。
会議音声を BlackHole と自分のヘッドホンの**両方**へ流すために、
macOS の **Multi-Output Device** を作成します。

### 1. BlackHole 2ch をインストール

```sh
brew install blackhole-2ch
```

インストール後、`sokki list` に `BlackHole 2ch` が出れば成功です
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

または `sokki --device "BlackHole 2ch"`

### 音が聞こえない場合の確認

| 症状 | 確認すること |
|---|---|
| 自分に会議音声が聞こえない | Multi-Output Device に**ヘッドホンも**含まれているか。会議アプリの出力先が Multi-Output Device になっているか |
| 文字起こしが始まらない（無音のまま）| 会議アプリの出力先が Multi-Output Device か。`capture.device` が `BlackHole 2ch` か |
| 音が途切れる・ずれる | Multi-Output Device で BlackHole 2ch の**ドリフト補正**が有効か。主装置が自分のヘッドホンか |
| `BlackHole 2ch` が一覧に出ない | インストール後に Mac を再起動。`sokki list` で名前を再確認 |

## 入力デバイスを変える

```sh
sokki list                           # 一覧を表示
sokki --device "Jabra Elite 10"      # その実行だけ変える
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

# YakuRelay

Claude Code の対話モードで、日本語で質問し、英語の最終回答の後に日本語訳を表示する Go 製 CLI です。メインエージェントが応答を終えるたびに同期の [Stop Hook](https://code.claude.com/docs/en/hooks#stop) が動きます。途中経過、ツール出力、サブエージェントの終了、中断、エラーは対象外です。

**有効にすると、最終回答の全文を OpenAI に送信します。** 本文に引用された入力、社外秘のコード、パス、秘密情報もそのまま含まれます。送信してよい環境でのみ使ってください。送る会話データは `last_assistant_message` だけです。履歴ファイルは読みません。訳文を Claude に渡したり、応答を再開させたり、会話履歴を書き換えたりしません。

## インストール

Go 1.26 以上でリポジトリのルートからビルドします。初回は Go modules の取得が必要です。

```sh
go build -o yakurelay ./cmd/yakurelay
mkdir -p "$HOME/.local/bin"
install -m 755 yakurelay "$HOME/.local/bin/yakurelay"
export PATH="$HOME/.local/bin:$PATH"
```

Windows では `go build -o yakurelay.exe ./cmd/yakurelay` を実行し、PATH の通ったディレクトリに配置します。実行時は OS 用のバイナリ 1 本で動きます。翻訳指示は [prompt.txt](internal/translate/prompt.txt) を編集して再ビルドすると変更できます。Codex CLI や API キーは不要です。

## ログインとモデルの選択

```sh
yakurelay login
yakurelay status
```

端末に表示された認可 URL をブラウザで開き、Sign in with ChatGPT を完了し、YakuRelay に ChatGPT プランの利用を許可してください。プレビュー機能のためアカウントやワークスペースによっては利用できません。翻訳はプランの利用枠を消費します。[ChatGPT の設定](https://chatgpt.com/#settings) で使用状況とアプリの権限を確認できます。

- ブラウザは自動起動しません。`xdg-open` は不要です。`login` は `127.0.0.1:1455/auth/callback` で最大 5 分待ちます。ポートが使用中なら空きポートに切り替えます。例として `yakurelay login --port 18080 --timeout 600` で希望ポートと待ち時間（秒）を指定できます。
- 認可 URL と待ち受け先は標準エラー出力に表示します。[再認可](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)では保存済みのクライアント ID を使い、表示する URL に ID トークン（`id_token_hint`）を含めません。アカウント選択画面では初回と同じアカウントを選んでください。新たに受け取った ID トークンを検証し、本人識別子が異なる場合は保存済みの認証情報を上書きしません。
- `status` は必要に応じてトークンを更新し、[モデル一覧](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference)から選択モデルと各行に slug、表示名を出します。`YAKURELAY_MODEL` が未指定の場合は初回に一覧を取得し、`visibility=list` の中から [GPT-6 Luna](https://developers.openai.com/api/docs/models/gpt-6-luna)（`gpt-6-luna`）を優先します。Luna がなければ表示対象の先頭を使います。自動選択したモデル名はトークンの更新後も取得から最大 7 日間再利用します。翻訳 API が HTTP 400・403・404 を返した場合は次回の翻訳で一覧を再取得します。保存先は `~/.config/yakurelay/model.json` です。`status` は常に最新の一覧を取得します。Luna の場合のみ、翻訳の待ち時間を抑えるため `reasoning.effort` に `none` を指定します。
- 固定するには次の値を一覧の slug に置き換えます。指定時は翻訳前の一覧取得を省きます。同じシェルから Claude Code を起動してください。

```sh
export YAKURELAY_MODEL='一覧のslug'
yakurelay status
# 自動選択に戻す場合
unset YAKURELAY_MODEL
```

### SSH や Dev Container でコールバックが届かない場合

```sh
yakurelay login --paste
```

1. 表示された OpenAI の認可 URL を手元のブラウザで開きます。
2. 認可後にブラウザが `http://127.0.0.1:ポート/auth/callback?...` に接続できない場合、そのアドレスバーの URL 全体をコピーします。
3. YakuRelay の非表示の入力欄に貼り付けて Enter を押します。別の試行の URL や形式が異なる URL は再入力できます。通常のコールバックが届けば貼り付けは不要です。

**認可後の URL には認可コードが含まれます。** コマンド引数、シェル履歴、ログ、チャットに残さないでください。貼り付けには対話端末が必要です。

### 認証情報の管理

[OSS 向け OAuth](https://developers.openai.com/siwc/token-sharing-open-source) で専用のホスト ID と登録を使用します。PKCE、state、ID トークンの署名・発行元・宛先・期限・nonce・本人の一致、プランの権限を検証します。保存先は`~/.config/yakurelay/auth.json` です。Unix ではディレクトリ 0700、ファイル 0600、Windows ではユーザー単位の DPAPI で保護します。残り 1 分未満で更新し、ロック中に最新データを読み直して一時ファイルから置換します。共有ストレージに置いたり、別端末にコピーしたりしないでください。

`yakurelay logout` は更新トークンの失効を試み、通信に失敗しても保存済みの各トークンを消します。失効に失敗した場合はエラー終了するので ChatGPT 側でも権限を確認してください。[再認可](https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions) 用にホスト ID、発行されたクライアント ID、本人識別子だけは保持します。単一アカウント用です。

## Claude Code なしで試す

```sh
time yakurelay translate <<'TEXT'
## Verification
- The tests passed, but I couldn't reproduce the timeout.
- Do not run `go test ./...` unless /tmp/demo is available.
See https://example.org/docs for details.
TEXT
```

標準出力には訳文だけが出ます。否定や条件、断定の強さ、コマンドや URL が保たれているか確認してください。翻訳指示には原文の保持を指定していますが、生成結果に誤りがあり得るため、コマンドは英語の原文と照合してください。

`translate` と `hook` は同じ処理を使います。空文、Markdown のコードブロックやインラインコードだけの文は送信しません。装飾のないコードやコマンドは簡易判定のため誤判定する場合があります。文章と混在する場合はコードを含む全文を 1 回の推論で処理します。[Responses API の制約](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) に合わせ、入力を配列にし、`store: false`、`stream: true` で送信します。ツールは渡しません。完了イベントまで待ち、途中結果は表示しません。

## Claude Code に追加する

[設定ファイル](https://code.claude.com/docs/en/settings) はユーザー全体なら `~/.claude/settings.json`、特定プロジェクトだけなら `.claude/settings.local.json` を使います。既存ファイルをバックアップし、元の [language](https://code.claude.com/docs/en/settings-reference) の値を控えてください。以下は空のファイルの場合です。

```json
{
  "language": "english",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          { "type": "command", "command": "yakurelay hook", "timeout": 65 }
        ]
      }
    ]
  }
}
```

既存の `hooks.Stop` 配列には上記の中の `{ "hooks": [...] }` 要素だけを追加し、他のキーや Hook は残してください。Claude Code から実行ファイルが見つからない場合は信頼できる絶対パスを指定します。非同期 Hook はメッセージの届け先が変わるため `async` は指定しません。無効化するときは追加した要素だけを削除し、言語設定を元に戻します。

Claude Code を起動し直し、`/hooks` で登録を確認します。日本語で「README を読んで、途中で進捗を一度伝え、最後に要点を三つ挙げてください」と依頼し、次の質問も続けてください。途中の発言とツール出力はそのままで、各ターンの英語の最終回答の後だけに日本語が出ることを確認します。

### 表示と長文

[共通出力仕様](https://code.claude.com/docs/en/hooks#json-output) のトップレベルの `systemMessage` を使用します。警告用の欄で、通常の Markdown 表示とは異なります。各文字列の上限は 10,000 文字です。超過時は Claude Code がセッションディレクトリに全文を保存し、パスと先頭最大 2,000 文字のプレビューに置き換えます。YakuRelay は訳文を切り詰めません。**Claude Code 側には訳文のファイルが残る場合があります。**

Claude Code 2.1.354 の対話モードを疑似端末で動かし、模擬の英語応答に続いて固定の日本語を表示するテストを行いました。短文は英語の下に `Stop says:` と表示されました。長文では見出し、箇条書き、コードフェンスの記号が残り、十分な高さの端末で末尾まで確認できました。11,258 文字では保存先とプレビューが表示され、保存ファイルに末尾まで入っていました。実アカウントでの訳文や端末ごとのスクロール挙動は未確認です。

- 画面に収まらない場合はスクロールし、上限超過時は表示されたパスを `less "保存先のパス"` で開きます。上限内でも読みにくい場合は英語の原文をコピーして `yakurelay translate | less` に入力し Ctrl+D で確定できます。これは別途翻訳を行うため利用枠を消費し、訳文が変わる場合があります。
- `hook` と `translate` の内部期限は認証とモデル選択を含めて 60 秒です。既存の Claude Code 設定でも `yakurelay hook` の `timeout` を 15 から 65 に変更してください。翻訳 API への HTTP 通信はリクエストごとに最大 60 秒ですが、全体の残り時間を超えることはできません。認証の HTTP 通信は最大 30 秒です。
- 翻訳に失敗すると Hook は `systemMessage` に処理段階やエラーの種類を返して正常終了します。原文や API のエラー本文は表示しません。Claude Code が先にプロセスを終了するとメッセージは返せません。再試行やブラウザ起動はありません。`status` と `translate` で切り分けてください。

### 呼び出し回数と時間

ログイン後に次のように起動します。標準では記録しません。

```sh
YAKURELAY_METRICS=1 claude
```

別のシェルで確認できます。

```sh
wc -l < ~/.config/yakurelay/metrics.tsv
tail ~/.config/yakurelay/metrics.tsv
```

1 回につき結果（`ok`、`skip`、`timeout`（内部期限超過または通信タイムアウト）、`failed`）と経過ミリ秒だけを追記します。累計行数の前後差が今回の呼び出し回数です。時間には認証情報の取得と必要なモデル一覧の取得が含まれ、Claude の生成時間や描画時間は含まれません。本文、トークン、パス、セッション ID は記録しません。

## 開発

- `cmd/yakurelay/` に CLI のエントリーポイントとコマンドのテストがあります。
- `internal/auth/` は認証とトークン管理、`internal/translate/` は翻訳とモデル選択、`internal/hook/` は Stop Hook の入出力と計測を担当します。
- 各パッケージにテストを置き、模擬 HTTP 通信の共通処理を `internal/testutil/` にまとめています。

```sh
go test ./...
go vet ./...
go test -race ./...
go build -o yakurelay ./cmd/yakurelay
```

テストは一時ディレクトリ、ループバック、模擬 HTTP 応答を使い、実アカウントや外部 API を必要としません。

### 配布ファイルの作成と手動リリース

Linux または macOS で Bash、Go、tar、zip、sha256sum（または shasum）を用意します。リポジトリのルートで次のように実行します。

```sh
./scripts/release.sh v0.2.0
```

スクリプトは現在の作業ツリーで `go test ./...` と `go vet ./...` を実行し、CGO を無効にしてビルドします。バージョンは出力先、ファイル名、`yakurelay --version` の表示に使います。タグの作成、プッシュ、アップロードは行いません。未コミットの変更もビルドに含まれるため、公開時は配布したいコミットに作業ツリーを合わせてください。

出力先は `dist/v0.2.0/` です。以下の 7 ファイルを作成し、SHA-256 を検証します。同じバージョンで再実行すると同名ファイルを置き換えます。

| 対象 | ファイル |
|---|---|
| Linux | `yakurelay_0.2.0_linux_amd64.tar.gz`、`yakurelay_0.2.0_linux_arm64.tar.gz` |
| macOS | `yakurelay_0.2.0_darwin_amd64.tar.gz`、`yakurelay_0.2.0_darwin_arm64.tar.gz` |
| Windows | `yakurelay_0.2.0_windows_amd64.zip`、`yakurelay_0.2.0_windows_arm64.zip` |
| チェックサム | `checksums.txt` |

1. [GitHub のリリース作成画面](https://github.com/tamuto/YakuRelay/releases/new) を開きます。
2. ビルドと同じバージョンのタグを選択します。新規タグを作る場合はビルドしたコミットを対象にします。
3. タイトルと変更内容を入力し、該当バージョンのディレクトリから上記 7 ファイルを添付します。
4. タグ、対象コミット、添付ファイルを確認して **Publish release** を押します。

### 初版の実装と検証記録

| コマンド | 役割 |
|---|---|
| `yakurelay login` | ブラウザで ChatGPT の利用を認可 |
| `yakurelay status` | ログイン状態、選択モデル、モデル一覧を表示 |
| `yakurelay logout` | 更新トークンの失効と保存トークンの削除 |
| `yakurelay translate` | 標準入力の英文を翻訳し、訳文だけを標準出力に返す |
| `yakurelay hook` | Stop の JSON を受け取り、訳文またはエラーを含む JSON または `{}` を返す |

認証情報、更新時の排他制御に使う `auth.lock`、任意の計測ファイル `metrics.tsv` はすべて `~/.config/yakurelay/` 以下に置きます。旧試作版を使用していた場合は、終了中に旧ディレクトリ `~/.yakurelay` を新しい場所に移してください。新しい保存先に既存のデータがある場合は上書きしないでください。自動移行は行いません。

YakuRelay 専用のクライアント ID と認証情報を使用します。自動選択では公式のモデル一覧を使います。翻訳は最終回答だけを配列形式で送り、応答の完了後に一括表示します。常駐プロセスや Web UI はありません。

#### 初版で確認した範囲

Go 1.27.5 の Linux 環境で `go test ./...`、`go vet ./...`、`go test -race ./...`、ビルドが成功しました。Windows amd64 と macOS arm64 はクロスビルドのみ確認しています。

- 最終回答だけを 1 回送信し、長文、Markdown、コード、URL、コマンド、パスを含む入力を保持することを模擬通信で検証しました。
- 対象外イベントやコードだけの入力を除外し、未ログイン、通信失敗、利用制限、タイムアウト、空の結果、途中切断でも原文を重複表示しないことを確認しました。エラー本文に含めた模擬の秘密情報も出力されませんでした。
- 同時アクセス 10 件と独立プロセス 4 件の各テストで、トークン更新が 1 回で済むことを確認しました。
- Claude Code の通常表示で確認した短文の例を以下に示します。実際の ChatGPT アカウントでの認証、翻訳の自然さ、実通信の待ち時間は未確認です。

```text
● English reply.

  ⎿ Stop says: 短文の表示を確認します。
```

計測ファイルの形式例です。数値は実測値ではありません。

```text
ok	1820
skip	0
timeout	60000
```

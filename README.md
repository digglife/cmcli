# cmcli

[![CI](https://github.com/digglife/cmcli/actions/workflows/ci.yml/badge.svg)](https://github.com/digglife/cmcli/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/digglife/cmcli)](https://github.com/digglife/cmcli/releases/latest)

Classmethod Members API (CMAPI v2) の CLI です。
[cmapi-go](https://github.com/digglife/cmapi-go) を使用し、同梱仕様の
**regular API 全188操作**にアクセスできます。公式ツールではありません。
Go **1.26 以上**が必要です。

## インストール

`cmcli` と依存ライブラリ `cmapi-go` は公開リポジトリです。
インストールにGitHubの認証や `GOPRIVATE` の設定は不要です。

### リリースバイナリ（Goのインストール不要）

[GitHub Releases](https://github.com/digglife/cmcli/releases) から対応するアーカイブと
`checksums.txt` を取得してください。Linux・macOSは `.tar.gz`、Windowsは `.zip` です。
各OSで amd64 / arm64 を提供し、アーカイブ内に `cmcli`（Windowsは `cmcli.exe`）を含みます。
タグを公開するまではリリースアセットは作成されません。

```sh
# ダウンロードしたファイルをSHA-256で検証（Linuxの例）
sha256sum --ignore-missing -c checksums.txt
# macOSでは対象アーカイブの shasum -a 256 の出力を checksums.txt と照合
```

検証後にアーカイブを展開し、バイナリをPATHの通ったディレクトリへ配置してください。
バイナリのOSコード署名・公証は行っていません。

### Homebrew（macOS / Linux）

```sh
brew install digglife/tap/cmcli
```

### Goからインストール

```sh
go install github.com/digglife/cmcli/cmd/cmcli@latest
```

`cmcli` は `$GOBIN` または `$(go env GOPATH)/bin` にインストールされます。

ソースからのビルド:

```sh
git clone https://github.com/digglife/cmcli.git
cd cmcli
make build
./bin/cmcli --help
```

## 認証

APIキーは **`CMAPI_API_KEY` 環境変数からのみ**読み込みます。
コマンドラインのフラグや設定ファイルにはAPIキーを保存しません。
例として、対話シェルから履歴にキーを残さず設定する場合:

```sh
read -r -s -p 'CMAPI API key: ' CMAPI_API_KEY; printf '\n'
export CMAPI_API_KEY
cmcli me
```

APIキーは Classmethod ID ユーザーごとに発行され、そのユーザーの権限で動作します。
権限のないAPIはエラーになります。Swagger UIのBasic認証用ユーザー名・パスワードは
APIキーではありません。本ツールはそれらの認証情報を含まず、実行時にSwaggerに接続しません。
環境変数も同一ユーザーのプロセスから参照される可能性があるため、安全な実行環境で使用してください。

## よく使うコマンド

```sh
cmcli me
cmcli orgs list --output table
cmcli orgs get --org 123
cmcli projects list --org 123 --q 'production'
cmcli projects get --org 123 --project 456
cmcli accounts list --org 123
cmcli accounts get --org 123 --project 456 --account 123456789012
cmcli users list --org 123
cmcli invoices list --org 123
cmcli invoices download --org 123 --invoice INVOICE-ID --file invoice.pdf
cmcli events list --org 123
cmcli billings monthly --org 123 --month 2026-11
cmcli billings summary --org 123 --month 2026-11
cmcli invitations list --org 123
```

月等の値はAPI仕様に記載された形式で指定してください。
`cmcli COMMAND --help` にパラメータの説明を表示します。
パスパラメータには `--org`、`--project`、`--account`、`--invoice`、`--user`、
`--event` 等の短い名前を使用します。クエリパラメータは kebab-case です。
配列パラメータはフラグを繰り返します:

```sh
cmcli projects list --org 123 --project-id 456 --project-id 789
```

## ページング

```sh
cmcli orgs list --page 2 --size 50
cmcli orgs list --all --size 50
cmcli projects list --org 123 --all --output table
```

ページ番号は1から始まります。`--all` は開始ページ（未指定なら1）から
`page.totalPages` まで取得し、JSONでは次の形式でまとめて出力します:

```json
{"content": [], "pagesFetched": 3}
```

デフォルトで最大1000ページです。`--max-pages` で変更できます。
上限超過、途中のAPI失敗、不正なページメタデータの場合はエラーになり、
途中までの結果をstdoutやファイルに書き込みません。APIのページングは
スナップショットではないため、取得中のデータ変更による重複・欠落は防げません。
`--all` はcatalogに `page` パラメータのあるGET操作に限定されます。

## 全188操作へのアクセス

```sh
cmcli operations list --output table
cmcli operations list --method GET --search invoice
cmcli operations describe updateProjectName

cmcli call getOrganization --path organizationId=123
cmcli call listProjects --path organizationId=123 --query page=2 --query size=50
cmcli call downloadInvoice --path organizationId=123 --path invoiceId=INVOICE-ID --file invoice.pdf
```

`call` の操作ID、パス・クエリのキーはAPI仕様と同じ camelCase です。
`--path NAME=VALUE` / `--query NAME=VALUE` は繰り返し指定できます。
必須パラメータ、整数・真偽値・列挙値、重複した単一値、未知のキーを検証します。
`--org` / `--project` または環境変数の既定値も `call` に利用できます。

`operations describe` はリクエストボディの解決済みスキーマをJSONで表示します。
ボディの検証はJSON構文・Content-Typeまでで、フィールドの妥当性や権限はサーバーが検証します。

## 更新・削除

GET / HEAD / OPTIONS以外のリクエストには **`--yes` が必須**です。
対話での確認や自動リトライは行いません。

```sh
cmcli call updateProjectName --org 123 --project 456 \
  --data '{"name":"New project name"}' --yes

cmcli call updateProjectName --org 123 --project 456 --data @request.json --yes
cat request.json | cmcli call updateProjectName --org 123 --project 456 --data @- --yes
```

`--data` はinline JSON、`@FILE`、`@-`（stdin）を受け付けます。
ボディの上限は8 MiBです。機密データを含む場合はシェル履歴に残るinline形式より
stdinや適切な権限のファイルを使用してください。再送の安全性はアプリケーション側で判断してください。

## Raw API

同梱仕様にない新しいエンドポイントにも対応できます:

```sh
cmcli api GET /me
cmcli api GET /orgs --query q=example --query size=50
cmcli api PATCH /orgs/123 --data @request.json --yes
```

パスは設定済みの **v2サーバーを基準**とし、`/me` のように指定します。
絶対URL、`//host`、フラグメント、`..` 等のdot segmentは拒否します。
Raw APIは仕様によるパラメータ・ボディの検証を行わず、`--all` も利用できません。
別オリジンへのリダイレクトはSDKが拒否し、APIキーの漏洩を防止します。

## 出力とダウンロード

- `--output json`（既定）: インデント付きJSON。大きな整数の精度を保持します。
- `--output table`: 最大8列の簡易テーブル。完全なデータにはJSONを使用してください。
- `--output raw`: レスポンスのバイト列をそのままstdoutに出力します。
- `--file PATH`: レスポンスを新規ファイルにストリーミング保存します。
- `--file -`: レスポンスのバイト列をstdoutに出力します。

PDF・CSV・ZIP等は `--file` または `--output raw` を指定してください。
`--file` は既存ファイル・シンボリックリンクを上書きしません。
ファイル権限は `0600`、失敗時には部分ファイルを削除します。
単一レスポンスのファイル保存は出力フォーマットにかかわらずraw形式です。
`--all --file` のみ集約JSONを保存します。
メモリに読み込むJSONは合計32 MiBに制限されます。ストリーミング保存にはこの上限はありません。

stdoutは結果のみ、stderrはエラーのみです。エラーボディは自動出力しません。
コマンド結果自体にAPIキーや個人情報が含まれる場合があるため、保存先やパイプ先に注意してください。

## 設定

設定の優先順位は **フラグ > 環境変数 > 明示的な設定ファイル > デフォルト**です。
既定の設定ファイルを暗黙に読み込むことはありません。

| フラグ | 環境変数 | デフォルト |
|---|---|---|
| `--base-url` | `CMAPI_BASE_URL` | `https://api.members.classmethod.net/v2` |
| `--timeout` | `CMAPI_TIMEOUT` | `30s` |
| `--output` | `CMAPI_OUTPUT` | `json` |
| `--org` | `CMAPI_ORG_ID` | 未設定 |
| `--project` | `CMAPI_PROJECT_ID` | 未設定 |

```yaml
# config.yaml — APIキーを記載しない
org: "123"
project: "456"
timeout: 60s
output: json
```

```sh
cmcli --config config.yaml projects list
cmcli --config config.yaml config  # APIキーを含まない有効設定を表示
```

タイムアウトは正の値が必須です。JSON・テーブル出力ではリクエスト全体に適用されます。
`--file` / `--output raw` のストリーミング保存では、接続とレスポンスヘッダー受信までの
上限となり、ボディ転送自体は制限しません（大きなPDF・ZIPが途中で切れないため）。
転送の中断はCtrl-Cで行ってください。`--base-url` のHTTPはループバック（`localhost` / `127.0.0.1` / `::1`）の
ローカルテストサーバーにのみ許可され、それ以外のホストへはAPIキーの平文送信を
防ぐためエラーになります。実際のAPIキーは必ずHTTPSで送信してください。
`CMAPI_API_KEY` は設定ファイルによって変更されません。

## 終了コード

| コード | 意味 |
|---|---|
| 0 | 成功 |
| 1 | 通信・サーバー・I/Oエラー等 |
| 2 | 引数・設定・入力エラー、APIキー未設定、未確認の更新操作 |
| 3 | HTTP 401 / 403（認証・権限エラー） |
| 4 | HTTP 404 |
| 5 | HTTP 429 |
| 130 | キャンセル・割り込み |

Ctrl-C / SIGTERMでリクエストのcontextをキャンセルします。

## 開発

```sh
make test             # mock HTTP serverによるテスト（race detector付き）
make vet
make generate         # pinned SDKのOpenAPIからcatalogを再生成
make build
cmcli completion bash # bash / zsh / fish / powershell
```

公開されている依存ライブラリを更新して仕様を追従する場合は、
`go get github.com/digglife/cmapi-go@<commit-or-tag>`、`go generate ./...` を実行し、
catalogの差分とテスト結果を確認してください。生成はGoだけで実行でき、同梱catalogの
実行時利用にはGitHub・Swaggerへの接続は不要です。

## リリース

`v` から始まるSemVerタグをpushするとRelease workflowを実行します。
同じタグのコミットに対して既存CI（Go 1.26.0 / 1.27.x、lint、生成差分、脆弱性検査）を
すべて実行し、成功した場合のみGoReleaserで6種類のバイナリをGitHub Releaseへ公開します。

```sh
# 公開するコミットを確認した上で実行（初回リリースの例）
git tag -a v0.1.0 -m 'cmcli v0.1.0'
git push origin v0.1.0
```

アセット名は `cmcli_<version>_<os>_<arch>.tar.gz`（Windowsは `.zip`）です。
SHA-256の `checksums.txt` と変更履歴を含み、`cmcli --version` にリリースバージョンを埋め込みます。
`v0.1.0-rc.1` 等はGitHubのprereleaseとして公開します。
公開権限はタグ用workflowのpublish jobだけに限定し、標準の `GITHUB_TOKEN` を利用します。
追加のアクセストークンやシークレットは不要で、Pull Requestからリリースは公開しません。

ローカルで公開せずに検証する場合（GoReleaser v2.20.6）:

```sh
goreleaser check
goreleaser release --snapshot --clean --skip=publish,validate
```

出力は `dist/` に作成されます。タグ・GitHub Releaseは自動作成せず、実際の公開はタグpushで行います。

## GitHub Actions

push（`main`）、Pull Request、手動実行、週次スケジュールでCIを実行します。
Go 1.26.0（最低対応バージョン）と最新のGo 1.27.xでCLIビルド・race test・
シャッフル実行・モジュール整合性・オフラインのCLI smoke testを検証します。
カバレッジは14日間保存します。最新のGo 1.27.xで `go vet`、golangci-lint、
catalogの再生成差分、govulncheckも確認します。脆弱性検査には最新パッチを使用します。
GitHub ActionsはコミットSHAで固定し、DependabotがGo依存とActionsの更新を週次で提案します。
SDKは公開されているため追加のリポジトリアクセス用シークレットは不要です。
実際のAPIキー・Swagger認証情報は使用せず、CMAPIへのビジネスリクエストは送信しません。

CMAPIには後方互換性のない変更・廃止があり、個別の変更通知はありません。
同梱仕様はスナップショットです。最新仕様は
<https://api.members.classmethod.net/v2/swagger-ui/index.html> で確認してください。
admin APIやOAuth専用の操作をAPIキーで使えるようにするものではありません。
提供元は利用方法・お客様の実装レビュー等のサポートを提供していません。

## ライセンス

[MIT License](LICENSE) です。

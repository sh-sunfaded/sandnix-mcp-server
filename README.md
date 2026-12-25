# sandnix-mcp-server

sandnix用の専用MCPサーバです。Goで実装し、Vibe WorkのカスタムMCPコネクタから使うことを目指しています。ただしsandnixのゲートウェイは`127.0.0.1`だけで待ち受けるため、クラウド上のVibe Workからは現状接続できません。到達経路は[sandnixの未決事項](https://github.com/sh-sunfaded/sandnix/blob/main/docs/open-issues.md)です。現在は `ping`、ワークロードでのコマンド実行、Oracle Cloudのモックを収録したプロトタイプです。

## sandnixとの関係

設計契約は次のとおりです。

- [sh-sunfaded/sandnix](https://github.com/sh-sunfaded/sandnix)はLinux OS、コンテナイメージ、隔離、リソース制限、MCPサーバのビルドと起動設定を担当します。
- 本リポジトリはMCPサーバ本体を担当します。sandnixは固定コミットのソースからGoでビルドし、イメージに組み込みます。現在の固定コミットは`12eb4c2017cd3ddc8cb7d0adad77cb23e9404e35830b39dfd4f6962196031cdd`、基準とするsandnixのコミットは`733abc05`です。
- MCPサーバはワークロードコンテナの外で起動します。ワークロードからは接続できません。
- にちか用のOracle Cloudリソースだけにアクセスし、通常運用側への経路は与えません。
- 認証情報はイメージやにちかのコンテナ、ログに含めず、短命・スコープ限定トークンをbrokerの起動時だけに注入します。

## 構成

一つのバイナリに二つの役割があります。別々のコンテナで動かし、標準入出力どうしをつなぎます。

```text
MCPクライアント ──HTTPS──> gateway ──stdio──> broker ──> Oracle Cloud（モック）
```

| 起動方法 | 役割 | 持つ秘密 |
| --- | --- | --- |
| `sandnix-mcp-server` | broker。ツールを実装し、allowlist、トークン検査、監査ログを担当する | Oracle Cloudの短命トークン |
| `sandnix-mcp-server gateway` | HTTPSゲートウェイ。TLSとBearerトークンを検査し、ツールの呼び出しをそのままbrokerへ渡す | TLSの鍵、接続用トークン |

## 現在の実装

- Go 1.25.0、公式MCP Go SDK v1.9.1
- Streamable HTTPのゲートウェイ（パスは`/mcp`、ステートレス）。TLSとBearerトークンは必須で、無効にする設定はありません。
- `workload_exec`: 隔離されたワークロードコンテナでbashスクリプトを実行し、出力（最大64KiB）と終了コードを返します。
- デフォルト拒否のallowlist（ツール名とコンパートメント）。許可していないツールは一覧にも表示しません。
- ツールの種別の通知。`ping`と`oci_list_instances`は読み取り専用、`oci_stop_instance`と`workload_exec`は破壊的操作です。
- stderrへのJSON監査ログ（トークンは記録しません。引数は`oci_stop_instance`だけ記録し、`workload_exec`はコマンドのSHA-256と終了コードを記録します）
- Oracle Cloudのモックアダプタ（`oci_list_instances`、`oci_stop_instance`）。実際のOracle Cloudには接続しません。

## 設定

broker:

| 環境変数 | 内容 | 未設定時 |
| --- | --- | --- |
| `SANDNIX_POLICY_FILE` | 許可ポリシーのJSONファイル | `ping`を含む全ツールを拒否 |
| `SANDNIX_TOKEN_FILE` | 短命トークンのJSONファイル | Oracle Cloud系ツールを拒否 |
| `SANDNIX_WORKLOAD_SOCKET` | コマンド実行を受け付けるsupervisorのUnixソケット | `workload_exec`を拒否 |

```json
{"version": 1, "allowedTools": ["ping"], "allowedCompartments": []}
```

```json
{"token": "...", "scope": "nichika", "expiresAt": "2026-01-01T00:00:00Z"}
```

gateway（すべて必須。欠けていれば起動しません）:

| 環境変数 | 内容 |
| --- | --- |
| `SANDNIX_GATEWAY_SOCKET` | 待ち受けるUnixソケットのパス |
| `SANDNIX_GATEWAY_TOKEN_FILE` | 接続用Bearerトークンのファイル。32文字以上 |
| `SANDNIX_TLS_CERT_FILE` | TLS証明書（PEM、中間証明書を含む） |
| `SANDNIX_TLS_KEY_FILE` | TLSの秘密鍵（PEM） |

## 承認

破壊的操作の承認は、Vibe Workの関数ごとの許可で行います。サーバ内部のファイル承認は廃止しました。sandnixは`oci_stop_instance`を既定で拒否します。**`oci_stop_instance`は手動承認のままにし、Always allowにしないでください。** このサーバは、呼び出しが承認されたものかどうかを判別できません。接続用トークンを持つ呼び出し側がallowlistにあるツールを呼べば、実行します。

## 接続契約

詳細は [docs/sandnix-integration.md](docs/sandnix-integration.md) を参照してください。

## 開発

```sh
go mod tidy
go test ./...
go vet ./...
```

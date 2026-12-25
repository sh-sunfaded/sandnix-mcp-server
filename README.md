# sandnix-mcp-server

sandnix用の専用MCPサーバです。Goで実装し、stdioで接続します。現在は `ping`、allowlist、Oracle Cloudのモックだけを収録したプロトタイプです。

## sandnixとの関係

設計契約は次のとおりです。

- [sh-sunfaded/sandnix](https://github.com/sh-sunfaded/sandnix)はLinux OS、コンテナイメージ、隔離、リソース制限、MCPサーバのビルドと起動設定を担当します。
- 本リポジトリはMCPサーバ本体を担当します。sandnixは固定コミットのソースからGoでビルドし、イメージに組み込みます。
- MCPサーバはにちかのワークロードコンテナの外で起動し、sandnixのsupervisorがstdioを仲介します。
- にちか用のOracle Cloudリソースだけにアクセスし、通常運用側への経路は与えません。
- 認証情報はイメージやにちかのコンテナ、ログに含めず、短命・スコープ限定トークンをMCPサーバの起動時だけに注入します。

## 現在の実装

- 公式Go SDKを使ったstdio MCPサーバ
- `ping`ツール
- Go 1.25.0、公式MCP Go SDK v1.9.1
- デフォルト拒否のallowlist（ツール名とコンパートメント）
- 破壊的操作（`oci_stop_instance`）の承認ゲート。人間が承認するまで待ち、拒否、期限切れ、切断の場合は実行しません。
- stderrへのJSON監査ログ（トークンは記録しません。引数は承認が必要な操作だけ記録します）
- Oracle Cloudのモックアダプタ（`oci_list_instances`、`oci_stop_instance`）。実際のOracle Cloudには接続しません。

## 設定

| 環境変数 | 内容 | 未設定時 |
| --- | --- | --- |
| `SANDNIX_POLICY_FILE` | 許可ポリシーのJSONファイル | `ping`を含む全ツールを拒否 |
| `SANDNIX_TOKEN_FILE` | 短命トークンのJSONファイル | Oracle Cloud系ツールを拒否 |
| `SANDNIX_APPROVAL_DIR` | 承認の依頼と判断を受け渡すディレクトリ | 破壊的操作をすべて拒否 |

```json
{"version": 1, "allowedTools": ["ping"], "allowedCompartments": [], "approvalTimeoutSeconds": 300}
```

```json
{"token": "...", "scope": "nichika", "expiresAt": "2026-01-01T00:00:00Z"}
```

## 承認

破壊的操作が呼ばれると、`requests/<id>.json`に依頼を書き、`decisions/<id>.json`に判断が置かれるのを待ちます。依頼には、実際に実行する引数が入ります。

```json
{"requestSha256": "依頼ファイルのSHA-256", "decision": "approve", "by": "承認者"}
```

`decision`が`approve`で、ハッシュが依頼と一致した場合だけ、1回実行します。判断を書けるのは人間だけになるように、呼び出し側が`decisions`をエージェントから隔離してください。sandnixでは`sandnix-approve`がこの役割を担います。

## 接続契約

詳細は [docs/sandnix-integration.md](docs/sandnix-integration.md) を参照してください。

## 開発

```sh
go mod tidy
go test ./...
go run .
```

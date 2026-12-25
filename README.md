# sandnix-mcp-server

sandnix用の専用MCPサーバです。Goで実装し、stdioで接続します。現在は接続確認用の `ping` ツールだけを収録した最小の骨格です。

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

allowlist、承認ゲート、監査ログ、Oracle Cloudアクセスは今後の実装対象です。初期コミットのビルドとテストは未実行です。

## 接続契約

詳細は [docs/sandnix-integration.md](docs/sandnix-integration.md) を参照してください。

## 開発

```sh
go mod tidy
go test ./...
go run .
```

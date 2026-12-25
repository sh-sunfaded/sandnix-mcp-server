# sandnixとの接続契約

sandnix側の接続契約の正本は [sandnix/docs/mcp-integration.md](https://github.com/sh-sunfaded/sandnix/blob/main/docs/mcp-integration.md) にある。

このリポジトリでは、次を満たすMCPサーバを実装する。

- stdioでsandnixのsupervisorに接続する。
- にちかのワークロードコンテナの外で動作するブローカーとして起動する。
- allowlist外の操作と未承認の破壊的操作を拒否する。
- にちか用のOracle Cloudリソースだけにアクセスし、通常運用側への経路を与えない。
- 短命・スコープ限定トークンを起動時だけに受け取り、にちかのコンテナ、イメージ、ログに残さない。

## 現在の状態

現在の実装は`ping`、デフォルト拒否のallowlist、承認ゲートの骨格、stderrへの監査ログ、Oracle Cloudのモックアダプタである。Goは`go 1.25.0`、公式MCP Go SDKは`v1.9.1`で固定する。人間の承認経路と実際のOracle Cloudアクセスは今後の実装対象である。

MCPサーバの実装を追加または変更した場合は、そのコミットをsandnix側の固定コミットとして同時に更新する。ドキュメントだけの変更はビルド固定コミットを変更しない。

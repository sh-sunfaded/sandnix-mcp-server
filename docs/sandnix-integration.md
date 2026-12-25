# sandnixとの接続契約

sandnix側の接続契約の正本は [sandnix/docs/mcp-integration.md](https://github.com/sh-sunfaded/sandnix/blob/main/docs/mcp-integration.md) にある。

このリポジトリでは、次を満たすMCPサーバを実装する。

- ワークロードコンテナの外で、brokerとHTTPSゲートウェイを別々のプロセスとして起動する。両者はstdioで接続する。
- ゲートウェイはTLSとBearerトークンを必須とし、許可の判断はせずにbrokerへ渡す。
- brokerはallowlist外の操作を拒否する。破壊的操作の承認はVibe Workの手動承認で行う。
- コマンドの実行は、supervisorのUnixソケットに依頼する。1接続で1コマンドとし、EOFまでをコマンドとして送り、出力、改行、終了コードを受け取る。
- にちか用のOracle Cloudリソースだけにアクセスし、通常運用側への経路を与えない。
- 短命・スコープ限定トークンはbrokerだけが起動時に受け取る。ゲートウェイ、ワークロード、イメージ、ログには残さない。

## 現在の状態

現在の実装は`ping`、ワークロードでのコマンド実行、デフォルト拒否のallowlist、HTTPSゲートウェイ、stderrへの監査ログ、Oracle Cloudのモックアダプタである。Goは`go 1.25.0`、公式MCP Go SDKは`v1.9.1`で固定する。実際のOracle Cloudアクセスは今後の実装対象である。

MCPサーバの実装を追加または変更した場合は、そのコミットをsandnix側の固定コミットとして同時に更新する。ドキュメントだけの変更はビルド固定コミットを変更しない。

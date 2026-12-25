# sandnix-mcp-server

sandnix用の専用MCPサーバです。現在はstdioで動く最小の骨格だけを収録しています。

## 含まれるもの

- 公式Go SDKを使ったMCPサーバ
- 接続確認用の `ping` ツール

OCIリソースへのアクセス、コンテナ操作、認証情報の扱いは、次の設計段階で実装します。

## 開発

```sh
go mod tidy
go test ./...
go run .
```

この初期コミットでは、ローカルのGoツールチェーンでビルドとテストを実行していません。

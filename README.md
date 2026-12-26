# sandnix-mcp-server

隔離環境 [sandnix](https://github.com/sh-sunfaded/sandnix) の中で、AIにコマンドを実行させるためのMCPサーバーです。Goで書いています。通常はsandnixがビルドして起動するので、単体で導入する必要はありません。

> **試作です。** Oracle Cloud用のツールは模擬で、実際のクラウドにはつながりません。

## ツール

| ツール | 内容 |
| --- | --- |
| `ping` | 接続の確認 |
| `workload_exec` | 隔離コンテナの中でbashスクリプトを実行し、出力(最大64KiB)と終了コードを返す |
| `oci_list_instances` | Oracle Cloudのインスタンス一覧(模擬) |
| `oci_stop_instance` | Oracle Cloudのインスタンス停止(模擬) |

許可リストに書いていないツールは使えず、一覧にも出ません。設定がなければ `ping` も含めてすべて拒否します。

## 仕組み

```text
MCPクライアント ──HTTPS──> gateway ──標準入出力──> broker ──> 隔離コンテナ / Oracle Cloud(模擬)
```

1つのバイナリを、2つの役割に分けて起動します。

- `sandnix-mcp-server gateway`: HTTPSで待ち受け、接続トークンを確認します
- `sandnix-mcp-server`(broker): 許可リストを確認してツールを実行し、ログに残します

AIが動くコンテナからは、どちらにも接続できません。

## 設定

broker:

| 環境変数 | 内容 | 未設定のとき |
| --- | --- | --- |
| `SANDNIX_POLICY_FILE` | 許可リスト(JSON) | すべて拒否 |
| `SANDNIX_WORKLOAD_SOCKET` | コマンド実行を受け付けるUnixソケット | `workload_exec` を拒否 |
| `SANDNIX_TOKEN_FILE` | Oracle Cloud用の短命トークン(JSON) | `oci_` で始まるツールを拒否 |

```json
{"version": 1, "allowedTools": ["ping", "workload_exec"], "allowedCompartments": []}
```

gateway(すべて必須):

| 環境変数 | 内容 |
| --- | --- |
| `SANDNIX_GATEWAY_SOCKET` | 待ち受けるUnixソケット |
| `SANDNIX_GATEWAY_TOKEN_FILE` | 接続トークン(32文字以上) |
| `SANDNIX_TLS_CERT_FILE` | TLS証明書(PEM) |
| `SANDNIX_TLS_KEY_FILE` | TLSの秘密鍵(PEM) |

## 注意

**このサーバーは、人が承認した呼び出しかどうかを判別できません。** 接続トークンを持つクライアントが許可済みのツールを呼ぶと、そのまま実行します。`oci_stop_instance` を許可する場合は、クライアント側で必ず手動承認にしてください。

sandnixとの接続の詳細は [docs/sandnix-integration.md](docs/sandnix-integration.md) にあります。

## 開発

```sh
go test ./...
go vet ./...
```

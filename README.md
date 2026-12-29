# http-relay

Tailscale メッシュネットワーク内からのみアクセス可能な、Go 製の超軽量 HTTP 取得リレーコンテナです。

クラウド環境（OCI / AWS / GCP 等）の IP 帯から WAF 等で `403 Forbidden` になる公開 Web サイトに対し、自宅や別拠点の Tailscale ノード経由で安全に `GET` リクエストを中継する目的で設計されています。

---

## 特長・セキュリティ設計

1. **ネットワーク層: Tailscale IP 限定バインド**
   - `compose.yml` は `.env` の `HTTP_RELAY_BIND_IP` 指定を必須としており、`0.0.0.0` へのフォールバックを持ちません。
   - ホストの Tailscale インターフェース IP のみにバインドすることで、LAN やインターネット側からは TCP 接続自体を受け付けません。
2. **アプリケーション層: 送信元 CIDR & 宛先ホスト検証（SSRF 対策）**
   - クライアント IP が `HTTP_RELAY_ALLOWED_CLIENT_CIDRS` に含まれない場合は `403 Forbidden` を返します。
   - 宛先 URL は `http` / `https` かつ `HTTP_RELAY_ALLOWED_HOSTS` に明示されたホストのみ許可します（未設定時は全拒否のフェイルクローズ）。
   - リダイレクト先も毎ホップごとに許可ホストか検証し、別ドメインや内部ネットワークへのオープンリダイレクト／SSRF を遮断します。
3. **コンテナの最小権限化**
   - Go 1.23 標準ライブラリのみ（外部依存ゼロ）の単一静的バイナリを `alpine:3.21` 上で実行。
   - 非 root ユーザー（UID `10001`）、`read_only: true`、`cap_drop: ALL`、`no-new-privileges:true` で動作します。

---

## クイックスタート（Docker Compose）

### 1. リポジトリの取得と `.env` 設定

```bash
git clone https://github.com/rapidtanu2/http-relay.git
cd http-relay
cp .env.example .env
```

`.env` を編集し、ホストの Tailscale IP（`tailscale ip -4` で確認）と中継を許可するドメインを設定してください。

```env
HTTP_RELAY_BIND_IP=100.x.y.z
HTTP_RELAY_PORT=18080
# 127.0.0.1 からのアクセスも許可したい場合はコメントを外す
# COMPOSE_FILE=compose.yml:compose.localhost.yml
HTTP_RELAY_ALLOWED_HOSTS=example.com,www.example.com
HTTP_RELAY_ALLOWED_CLIENT_CIDRS=100.64.0.0/10,127.0.0.0/8,::1/128,172.16.0.0/12
```

> **Note:** `.env` は `.gitignore` に含まれており、Git 管理対象外です。`HTTP_RELAY_PORT` を変更すると待受ポートも変更されます。

### 1-2. `127.0.0.1`（ローカルホスト）からのアクセス許可の切り替え

デフォルトでは安全のため Tailscale IP（`HTTP_RELAY_BIND_IP`）のみで待ち受け、同一マシン上の `127.0.0.1` からの接続は拒否します。
同一マシン内の他ツール等からも `127.0.0.1:${HTTP_RELAY_PORT}` 経由で利用したい場合は、`.env` の以下の行のコメントを外してください（再び閉じる場合はコメントアウトして `docker compose up -d` を再実行します）。

```env
COMPOSE_FILE=compose.yml:compose.localhost.yml
```

### 2. 起動

```bash
docker compose up -d --build
```

### 3. 動作確認（別の Tailscale ノードから実行）

```bash
# ヘルスチェック
curl -sS http://100.x.y.z:18080/health
# -> ok

# URL 取得リレー（URL エンコードして渡す）
curl -sS "http://100.x.y.z:18080/fetch?url=https%3A%2F%2Fexample.com%2F"
```

---

## API 仕様

| エンドポイント | メソッド | 説明 | レスポンス |
| --- | --- | --- | --- |
| `/health` | `GET` | 死活監視用 | `200 OK` (`ok\n`) |
| `/fetch?url=<URL>` | `GET` | 許可ホストの URL を中継取得 | 上流のステータスコード・`Content-Type`・本文（最大 32 MiB） |

主なエラーレスポンス:
- `403 Forbidden`: クライアント IP が許可 CIDR 外、またはターゲット URL が許可ホスト外
- `405 Method Not Allowed`: `GET` 以外のリクエスト
- `502 Bad Gateway`: 上流への接続エラー、またはリダイレクト先が許可ホスト外

---

## 環境変数・起動オプション

| 環境変数 | 必須 | 既定値 | 説明 |
| --- | --- | --- | --- |
| `HTTP_RELAY_BIND_IP` | はい | なし | ホスト側でバインドする Tailscale IP |
| `HTTP_RELAY_PORT` | いいえ | `18080` | ホスト側の待受ポート |
| `HTTP_RELAY_ALLOWED_HOSTS` | いいえ | 空（全拒否） | 中継を許可する宛先ホスト名（カンマ区切り） |
| `HTTP_RELAY_ALLOWED_CLIENT_CIDRS` | いいえ | `100.64.0.0/10,127.0.0.0/8,::1/128,172.16.0.0/12` | アクセスを許可するクライアント CIDR（カンマ区切り） |

---

## 開発・テスト

```bash
go test -v ./...
```

# http-relay

Tailscale メッシュ内からのみアクセス可能な、Go 製の軽量 HTTP 取得リレーコンテナ。

## セキュリティ設計（Tailscale 限定の二重防御）

1. **ネットワーク層（Docker ポートバインド制限）**
   - `compose.yml` は `.env` の `HTTP_RELAY_BIND_IP` を必須とし、`0.0.0.0` へのフォールバックを持ちません。
   - `.env` でホストの Tailscale インターフェース IP のみを指定することで、LAN やインターネット側からは TCP 接続自体が不可能です。
2. **アプリケーション層（クライアント IP & ターゲット URL 制限）**
   - クライアント IP が `HTTP_RELAY_ALLOWED_CLIENT_CIDRS`（既定: `100.64.0.0/10,127.0.0.0/8,::1/128,172.16.0.0/12`）に含まれない場合は `403 Forbidden` を返します。
   - ターゲット URL は `HTTP_RELAY_ALLOWED_HOSTS`（既定: 空＝全拒否）に明示されたホストのみ許可し、リダイレクト先も検証して SSRF を防止します。
3. **コンテナ強化**
   - 非 root ユーザー（UID 10001）、`read_only: true`、`cap_drop: ALL`、`no-new-privileges:true` で動作します。

## セットアップ

```bash
cp .env.example .env
# .env に Tailscale IP と許可ホストを設定（.env は .gitignore 対象）
docker compose up -d --build
```

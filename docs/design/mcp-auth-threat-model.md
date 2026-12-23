# 脅威モデル: MCP エンドポイントの認証認可 (M2)

Status: Draft (2026-12-23)
関連: [設計 §5](./mcp-first-architecture.md)、[基準線 §1.7](./mcp-spec-baseline.md)、[実装計画 M2](./mcp-first-implementation-plan.md)

M2 の完了条件の一つは、この文書の人によるレビューである。この文書は、M2 の PR ごとに、そこで入る部分を足していく。各脅威には、**対策**、**実装の箇所**、**状態** (済 / この PR / 予定 / 対象外) を書く。

## 1. 守るもの

| 資産 | 例 | 漏れたとき・改ざんされたときの被害 |
| --- | --- | --- |
| ユーザーのデータ | Resource が返すもの | 他人に読まれる |
| ユーザーの権限で行う変更 | Tool の呼び出し | 他人に実行される (破壊的な操作を含む) |
| アクセストークン | MCP クライアントが持つ Bearer トークン | 期限まで、本人として振る舞われる |
| リフレッシュトークン、認可コード (M2 の後半) | 内蔵の認可サーバーが発行するもの | 長期間、本人として振る舞われる |
| 署名鍵 (M2 の後半) | アクセストークンを署名する鍵 | 任意のユーザーのトークンを作られる |
| ブラウザのセッション | Cookie | 本人として振る舞われる |

## 2. 信頼の境界

```
 [MCP クライアント / ホスト]──Bearer──▶┐
 [ブラウザ (pwhost.js)]───Cookie──────▶├─▶ [認証 middleware (plugin/auth)] ─▶ [MCP エンドポイント (pwmcp)] ─▶ [操作]
 [他サイトのページ (攻撃者)]──────────▶┘          トークンの検証                Origin・認証の有無・スコープ
 [認可サーバー (外部 / 内蔵)] ─── 鍵 (JWKS) ───▶ 認証 middleware
```

- **トークンの検証**は、認証 middleware (`plugin/auth` の `jwt_only` の検証: 署名、`iss`、`aud`、`exp`、取り消し) が行う。
- **認可**は、MCP エンドポイントが行う。トークンを持っているか、操作のスコープを持っているか、を見る。
- エンドポイントは、トークンを自分では解釈しない。読むのは、middleware が記録した `pwruntime.Authentication` (主体とスコープ) だけである。

## 3. 脅威と対策

### 3.1 リソースサーバー (この PR)

| # | 脅威 | 対策 | 箇所 | 状態 |
| --- | --- | --- | --- | --- |
| R1 | トークンなしで操作を呼ぶ | `server.mcp_authorization_servers` を設定すると、`Authentication` が未認証のリクエストには、操作の前に 401 を返す。401 には仕様どおり `resource_metadata` とスコープを付ける | `pwmcp/endpoint.go` `Serve` | この PR |
| R2 | 別のサービス宛てのトークンを使い回す (トークンの横流し、confused deputy) | 二重に守る。認証 middleware は `auth.jwt.audience` で `aud` を検証する。それとは別に、エンドポイント自身が、記録された `Authentication.Audience` に自分の URI (`https://<origin>/mcp`) があるかを照合する。こうすると、`auth.jwt.audience` の設定を誤っても、他のサービス宛てのトークンは `invalid_token` の 401 で拒否される | `plugin/auth/jwtmiddleware.go` `tokenAudience`、`pwmcp/authorization.go` `admitsAudience` | この PR |
| R3 | 持っていないスコープの操作を呼ぶ | 操作ごとに、宣言されたスコープを `Authentication.Scope` と照合する。一覧からは隠す。名前で呼ばれたら 403 `insufficient_scope` を返し、必要なスコープを名指す (仕様の step-up) | `pwmcp/capabilities.go` `allowed` / `refuseScope` | この PR |
| R4 | 束ねたツールの `action` を使って、権限のない操作を呼ぶ | 束ねる前の操作の単位でスコープを判定する。束ねたツールを呼べても、権限のない `action` は 403 になる | `pwmcp/capabilities.go` `runBundled` | この PR |
| R5 | 拒否の理由の違いから、何を信頼しているかを探る | 不正なトークンには、理由を問わず同じ 401 を返す (既存の `refuseBearer`)。認証済みの呼び出し元にだけ、必要なスコープの名前を見せる | `plugin/auth/jwtmiddleware.go` | 既存 |
| R6 | 未認証の呼び出し元に、アプリの能力の一覧を見せる | 保護されたエンドポイントは、未認証なら `tools/list` も 401 で答える。メタデータに出るのは、スコープの名前と認可サーバーだけである | `pwmcp/endpoint.go` | この PR |
| R7 | DNS リバインディング (他サイトのページが、利用者のブラウザ経由でローカルのサーバーを呼ぶ) | 自分のオリジン以外の `Origin` には 403 を返す | `pwmcp/endpoint.go` `Serve` | 済 (#17) |
| R8 | Cookie を使った CSRF (他サイトのページから、ログイン中のブラウザで POST させる) | 他サイトの `Origin` は R7 で拒否される。ブラウザは、別オリジンへの POST に必ず `Origin` を付ける。そのため、MCP エンドポイントは synchronizer token の CSRF の対象から外している | `pwruntime/csrfconfig.go` | 済 (#17)。BFF (M2 の後半) で見直す |
| R9 | 保護されたエンドポイントのメタデータを、guard が隠してしまう (クライアントがサインインできない) | メタデータは、guard と認証より上の運用 frame で返す | `pw/middleware_runtime.go`、`pwfast/lifecycle.go` | この PR |
| R10 | トークンがログやトレースに漏れる | ツールの引数と結果は、トレースに記録しない。`Authentication` にはトークンの本体を入れない (既存の方針) | `pwmcp/trace.go` | 済 (#21) |
| R11 | 401・403 の応答がキャッシュされ、別の利用者に返る | `WWW-Authenticate` を付ける応答には、`Cache-Control: no-store` を付ける。一覧と読み取りの結果は `cacheScope: "private"` にする | `pwmcp/nethttp.go`、`pwfast/mcp.go` | この PR |

### 3.2 内蔵の認可サーバー (予定: M2 の次の PR)

| # | 脅威 | 対策 (予定) |
| --- | --- | --- |
| A1 | 認可コードの横取り | PKCE (S256) を必須にする。`plain` は受けない。認可コードは一回だけ使え、短命 (60 秒) で、クライアントとリダイレクト URI に縛る |
| A2 | オープンリダイレクト・リダイレクト URI のすり替え | 登録されたリダイレクト URI と完全一致で照合する。CIMD では、メタデータ文書の `redirect_uris` を使う |
| A3 | 別の認可サーバーの応答を混ぜる (mix-up) | 認可応答に `iss` を付ける (RFC 9207)。メタデータで `authorization_response_iss_parameter_supported` を宣言する |
| A4 | CIMD の取得を使った SSRF | クライアント ID の URL は https に限る。解決した IP が非公開の範囲 (ループバック、プライベート、リンクローカル、メタデータのアドレス) ならば拒否する。リダイレクトはたどらない。大きさと時間に上限を付ける |
| A5 | 同意の画面をだます (偽のクライアント名) | 同意の画面に、クライアント ID の URL のホストを必ず出す。表示名は補助として扱う |
| A6 | リフレッシュトークンの盗用 | 使うたびに回転させる。古いトークンが再び使われたら、その系列をすべて取り消す |
| A7 | 署名鍵の漏洩 | 鍵は設定の secret から読み、ログに出さない。回転の手順を用意する (JWKS に新旧両方を載せる期間を設ける) |
| A8 | ログインの総当たり | ログイン手段 (passkey / OIDC) 側の既存の対策と、`pwratelimit` を認可エンドポイントにかける |
| A9 | `resource` パラメータの無視 (トークンの宛先が広すぎる) | RFC 8707 の `resource` を必須にし、このサーバーが守るリソースの URI だけを受け付ける。`aud` にはその URI を入れる |

### 3.3 ブラウザ (BFF) (予定)

| # | 脅威 | 対策 (予定) |
| --- | --- | --- |
| B1 | JavaScript がトークンを盗む (XSS) | トークンはサーバー側のセッションに置く。ブラウザには HttpOnly の Cookie しか渡さない |
| B2 | Cookie 経由の CSRF | R8 の `Origin` の検査に加え、`pwhost.js` からの呼び出しには CSRF トークンを付ける |
| B3 | ログイン後のリダイレクトを悪用する | `return_to` は、同じオリジンの相対パスだけを受け付ける (既存の `WriteUpdateNavigate` と同じ規則) |

### 3.4 対象外

- 認可サーバーそのものの侵害 (外部の認可サーバーを使う場合)。信頼の起点なので、ここでは守れない。
- 操作の中のビジネスロジックの認可 (たとえば「自分の注文だけを見られる」)。これは操作のコードが `pw.Authentication` を見て判定する。スコープは、操作の種類単位の粗い認可である。

## 4. 未解決の点 (レビューで判断してほしいこと)

1. **invalid_token の 401 (R1)**: トークンが不正なときの 401 は、認証 middleware が返す。その `WWW-Authenticate` は `realm` だけで、`resource_metadata` を含まない。仕様上、クライアントは well-known の位置からメタデータを探せるので動く。ただ、ヘッダーに含める方が親切である。
2. **一覧から隠すことと step-up の両立 (R3)**: 権限のない操作は、一覧から隠す。名前で呼ばれたときだけ 403 で知らせる。最初の 401 で全スコープを要求させるので、実用上は困らないはずである。ただし、クライアントがスコープの一部しか承認しない場合に、隠れた操作に気づけない。

## 5. 確かめ方

- `pwmcp/authorization_test.go`: R1、R2 (エンドポイントの側の照合)、R3、R4、R6、メタデータ、設定の検査。
- `pw/mcp_test.go`、`pwfast/mcp_test.go`: 両方のトランスポートでの R1、R9、R11。
- `plugin/auth/tokenscopes_test.go`: `scope` / `scp` (文字列と配列) と `aud` (文字列と配列) の読み取り。
- 未着手: 実際の認可サーバーが署名したトークンで、R2 を確かめる結合テスト。`contrib/devidp` を使う予定である。

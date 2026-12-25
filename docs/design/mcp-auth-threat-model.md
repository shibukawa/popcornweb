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
| R3 | 持っていないスコープの操作を呼ぶ | 操作ごとに、宣言されたスコープを照合する。規則はすべての入口で一つ (`pwruntime.HoldsScope`): トークンは付与されたスコープだけを持ち、本人のセッションはすべてのスコープを持ち、匿名の呼び出し元は何も持たない。認可サーバーのないエンドポイントでも同じで、スコープのある操作は匿名では使えない。スコープは、人がエージェントに委ねる範囲を絞るためのもので、本人が自分で操作するときには何も委ねていないからである。一覧からは隠す。名前で呼ばれたら 403 `insufficient_scope` を返し、必要なスコープを名指す (仕様の step-up) | `pwruntime/authentication.go` `HoldsScope`、`pwmcp/capabilities.go` `allowed` / `refuseScope` | この PR、セッションの扱いは #37 でそろえた |
| R4 | 束ねたツールの `action` を使って、権限のない操作を呼ぶ | 束ねる前の操作の単位でスコープを判定する。束ねたツールを呼べても、権限のない `action` は 403 になる | `pwmcp/capabilities.go` `runBundled` | この PR |
| R5 | 拒否の理由の違いから、何を信頼しているかを探る | 不正なトークンには、理由を問わず同じ 401 を返す (既存の `refuseBearer`)。認証済みの呼び出し元にだけ、必要なスコープの名前を見せる | `plugin/auth/jwtmiddleware.go` | 既存 |
| R6 | 未認証の呼び出し元に、アプリの能力の一覧を見せる | 保護されたエンドポイントは、未認証なら `tools/list` も 401 で答える。メタデータに出るのは、スコープの名前と認可サーバーだけである | `pwmcp/endpoint.go` | この PR |
| R7 | DNS リバインディング (他サイトのページが、利用者のブラウザ経由でローカルのサーバーを呼ぶ) | 自分のオリジン以外の `Origin` には 403 を返す | `pwmcp/endpoint.go` `Serve` | 済 (#17) |
| R8 | Cookie を使った CSRF (他サイトのページから、ログイン中のブラウザで POST させる) | 他サイトの `Origin` は R7 で拒否される。ブラウザは、別オリジンへの POST に必ず `Origin` を付ける。そのため、MCP エンドポイントは synchronizer token の CSRF の対象から外している | `pwruntime/csrfconfig.go` | 済 (#17)。セッションがすべてのスコープを持つので、この Origin の検査が、Cookie で呼ばれたエンドポイントの守りの要になる。BFF (M2 の後半) で見直す |
| R9 | 保護されたエンドポイントのメタデータを、guard が隠してしまう (クライアントがサインインできない) | メタデータは、guard と認証より上の運用 frame で返す | `pw/middleware_runtime.go`、`pwfast/lifecycle.go` | この PR |
| R10 | トークンがログやトレースに漏れる | ツールの引数と結果は、トレースに記録しない。`Authentication` にはトークンの本体を入れない (既存の方針) | `pwmcp/trace.go` | 済 (#21) |
| R11 | 401・403 の応答がキャッシュされ、別の利用者に返る | `WWW-Authenticate` を付ける応答には、`Cache-Control: no-store` を付ける。一覧と読み取りの結果は `cacheScope: "private"` にする | `pwmcp/nethttp.go`、`pwfast/mcp.go` | この PR |

### 3.2 内蔵の認可サーバー (`auth.server`)

設計では別のパッケージ (`plugin/oauthserver`) としていたが、`plugin/auth` の runtime の中に置いた。認可サーバーが要るものは、runtime がすでに持っているからである。
- 同意を求める相手の、ログインのセッション
- 永続の一回限りのストア (認可コード、同意、リフレッシュトークン)
- アカウントの停止の判定
- 両方のトランスポートに対応した `Exchange`

また、これで `auth.mode` が択一であることの問題 (ブラウザのログインと Bearer の検証を同時に使えない) も、内蔵の認可サーバーについては解ける。自分が発行したトークンを、自分の鍵で、セッションと並べて検証できるからである。

| # | 脅威 | 対策 | 箇所 | 状態 |
| --- | --- | --- | --- | --- |
| A1 | 認可コードの横取り・再利用 | PKCE (S256) を必須にし、`plain` と省略は拒否する。コードは 60 秒で切れ、一回しか使えない (ストアの `Take`)。クライアント ID とリダイレクト URI に縛る。検証に失敗したコードも使い切られる | `authserver_flow.go` `exchangeCode`、`authserver_token.go` `pkceMatches` | この PR |
| A2 | オープンリダイレクト | リダイレクト URI は、クライアントのメタデータの `redirect_uris` と完全一致で照合する。ループバックの http だけは、RFC 8252 に従ってポートの違いを許す。クライアントが不明なとき、またはリダイレクト URI が一致しないときは、リダイレクトせずにエラーのページを出す | `authserver_client.go` `allowsRedirect`、`authorizeRequest` | この PR |
| A3 | mix-up | 認可の応答 (成功とエラーの両方) に `iss` を付ける。メタデータで `authorization_response_iss_parameter_supported` を宣言する | `authserver_flow.go` `redirectTo` の呼び出し元 | この PR |
| A4 | CIMD の取得による SSRF | https のみを受け付ける (開発中だけ、ループバックの http を許す)。接続の時点で、名前解決した IP を確かめる (DNS リバインディング対策)。拒否するのは、ループバック・プライベート・リンクローカル (クラウドのメタデータのアドレスを含む)・CGNAT・マルチキャスト・未指定のアドレスである。プロキシを使わず、リダイレクトをたどらず、5 秒と 64 KiB を上限にする。文書の `client_id` が取得した URL と一致しなければ拒否する | `authserver_client.go` | この PR |
| A5 | 同意画面の偽装 | クライアントが名乗った名前より先に、クライアント ID のホストを必ず表示する。frame への埋め込みを禁止する (`frame-ancestors 'none'`、`X-Frame-Options: DENY`) | `writeConsentPage` | この PR |
| A5' | 同意の決定の CSRF | 決定の POST は、`Origin` が発行者と同じときだけ受け付ける。同意はストアにあり、一回しか使えず、それを見せた同じアカウントのものでなければならない | `authorizeDecision` | この PR |
| A6 | リフレッシュトークンの盗用 | 使うたびに回転する。回転済みのトークンがもう一度来たら、二者が持っているということなので、その系列 (family) の今のトークンも取り消す。別のクライアントが出したトークンは拒否する。ただし、本来のクライアントが使えなくならないように、ストアには戻す | `refresh`、`revokeFamily` | この PR |
| A7 | 署名鍵の漏洩・管理 | 鍵は `auth.server.signing_key` (secret として扱い、ログでは伏せる) から読む。開発以外で空なら、起動を拒否する。kid は RFC 7638 の thumbprint なので、鍵を替えれば kid も変わる。ローテーションは `auth.server.verification_keys` で行う。署名には使わず、JWKS に載せて検証に使う鍵で、次の鍵の事前公開と古い鍵の猶予期間に使う。古い鍵は公開鍵だけで置けるので、秘密鍵を破棄できる。手順は 3 回のデプロイ (公開 → 交代 → `access_token_ttl` 後に削除) | `authserver_token.go`、`newAuthServer` | この PR |
| A8 | 認可エンドポイントへの総当たり・負荷 | コード、リフレッシュトークン、PKCE の verifier は 256 ビットの乱数なので、推測は脅威ではない。脅威は負荷で、特に匿名の `/oauth/authorize` が、呼び出し側の選んだ URL からクライアントのメタデータを取得させること。デプロイメントの rate limiter は認証の frame より下にあり、これらのパスを見ないので、サーバーが自分で数える。アドレスごとに `auth.server.requests_per_minute` (既定 60、無効にはできない) を `/oauth/authorize`・`/oauth/token`・`/oauth/revoke` の合計に適用し、超えたら 429 と `Retry-After`。キャッシュにないメタデータの取得は、プロセス全体で 1 分 120 回まで (超えたら 503)。数はプロセス内なので、N 台なら N 倍になる。ログインそのものは、既存のログイン手段の対策で守られる | `authserver_limit.go`、`handles`、`clientResolver.resolve` | この PR |
| A9 | 宛先の広すぎるトークン | `resource` (RFC 8707) を必須にし、`auth.server.resources` にあるものだけを受け付ける。`aud` はその一つだけにする。トークンの要求で別の `resource` を指定されたら拒否する。検証の側も、`aud` が `resources` にあるものだけを受け付ける | `authorizeRequest`、`exchangeCode`、`authenticateBearer` | この PR |
| A10 | 停止したアカウントのトークンが使われ続ける | トークンを発行するときと、トークンを使うたびに、アカウントの状態を読み直す (既存の account gate) | `issue`、`authenticateBearer` | この PR |
| A11 | トークンや認可コードが保存先から漏れる | 認可コードとリフレッシュトークンは、SHA-256 だけを保存する | `tokenHash` | この PR |
| A12 | 応答がキャッシュされる | トークンの応答、同意のページ、エラーのページ、401 には `Cache-Control: no-store` を付ける | `authserver_flow.go` | この PR |
| A13 | 開発用の緩和が本番に届く | 署名なしトークンを通すのは `pw dev` (pwdev ビルド) だけで、開発環境かつループバックからのリクエストに限る。コードはビルドタグの裏にあり、ほかのビルドには入っていない。これを開く設定はなく、`auth.server.dev.verify_tokens` は閉じる向きだけ。緩和しても audience と account gate は残し、応答に `X-Pw-Auth-Unverified` を付ける。開発以外では、`auth.server.issuer` と `resources` の平文 http は起動を拒否する | `authserver_dev_pwdev.go`、`strict.go` | この PR |
| A14 | 漏れたアクセストークン、切断したクライアントのアクセストークンが期限まで使われる | アクセストークンは `jti` と、発行元の系列を `sid` に持つ。系列を取り消すと (`/oauth/revoke` にリフレッシュトークン、または再利用の検知)、その系列のアクセストークンもすぐに使えなくなる。`/oauth/revoke` にアクセストークンを出すと、その `jti` だけを取り消し、系列は残す。どちらも、発行先のクライアントからでなければ効かない。取り消しの記録は `access_token_ttl` の間だけ残す。検証のたびにストアを読み (消費しない `Get`)、ストアが答えられなければ 503 で拒否する | `authserver.go` `isRevoked`・`revoke`、`authserver_flow.go` `handleRevoke`・`revokeFamily`、`authstate.Reader` | この PR |
| A15 | ID-JAG の悪用 (他人のアサーションの横取り、別の組織の利用者、別のサーバー宛てのアサーション) | ID-JAG は持参人のアサーションなので、クライアントの認証 (`private_key_jwt`、メタデータの文書の鍵で検証、`jti` は一回限り、寿命は 5 分まで) を必須にし、アサーションの `client_id` がそのクライアントであることを求める。`typ` は `oauth-id-jag+jwt`、`iss` は設定した IdP だけ、`aud` はこのサーバーの issuer ただ一つ、IdP の公開鍵で署名を検証し、寿命は `max_lifetime` まで。`tenant` を設定したら一致を求め、設定しないなら `tenant` を持つものは拒否する (マルチテナントの IdP のほかの組織を信頼しないため)。`resource` は `resources` のどれか一つ。利用者はログインと同じ admission を通す。リフレッシュトークンは出さない。`cnf` を持つもの (DPoP、mTLS) は、検証できないので拒否する。`private_key_jwt` を宣言したクライアントは、コードとリフレッシュでも認証を求める | `authserver_idjag.go`、`authserver_clientauth.go` | この PR |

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

1. **invalid_token の 401 (R1)**: 内蔵の認可サーバーが検証するトークンについては、解決した (`resource_metadata` を付ける)。外部の認可サーバーのトークンを `auth.jwt` で検証する場合は、まだ付かない。

   元の記述: トークンが不正なときの 401 は、認証 middleware が返す。その `WWW-Authenticate` は `realm` だけで、`resource_metadata` を含まない。仕様上、クライアントは well-known の位置からメタデータを探せるので動く。ただ、ヘッダーに含める方が親切である。
2. **一覧から隠すことと step-up の両立 (R3)**: 権限のない操作は、一覧から隠す。名前で呼ばれたときだけ 403 で知らせる。最初の 401 で全スコープを要求させるので、実用上は困らないはずである。ただし、クライアントがスコープの一部しか承認しない場合に、隠れた操作に気づけない。

## 5. 確かめ方

- `pwmcp/authorization_test.go`: R1、R2 (エンドポイントの側の照合)、R3、R4、R6、メタデータ、設定の検査。
- `pw/mcp_test.go`、`pwfast/mcp_test.go`: 両方のトランスポートでの R1、R9、R11。
- `plugin/auth/tokenscopes_test.go`: `scope` / `scp` (文字列と配列) と `aud` (文字列と配列) の読み取り。
- `plugin/auth/authserver_test.go`: A1〜A6、A9〜A14 (A14 は `authserver_revoke_test.go`、A7 は `authserver_rotation_test.go`、A8 は `authserver_limit_test.go`、A15 は `authserver_idjag_test.go`、A13 は `authserver_dev_pwdev_test.go`、`authserver_dev_test.go`、`strict_test.go`)。PKCE、クライアントの解決 (SSRF の拒否)、リダイレクト URI の規則、同意の決定の検査、コードの交換、発行したトークンでの認証 (改ざんと停止を含む)、リフレッシュの回転と再利用の検知、取り消し、設定の検査。
- `plugin/auth/mcpe2e`: ログインからトークンの取得、MCP エンドポイントの呼び出しまでを、実際のブラウザのセッションで通す結合テスト (#29)。
- `pwruntime/holdsscope_test.go`、`pwmcp/authorization_test.go` `TestProtectedEndpointGivesASessionEveryScope`: R3 の規則が入口によらず同じであること。

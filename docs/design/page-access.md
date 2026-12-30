# 設計: ページのサインイン要否と、未サインインで読めるサイト

Status: Draft (2026-12-31, 改訂: トップは必ず公開、401 のページ、MCP と Poppy を常に有効)
関連: [設計 §5](./mcp-first-architecture.md)、[脅威モデル](./mcp-auth-threat-model.md)、[ガイド: Personal Agents](../../website/src/content/docs/guides/mcp/personal-agents.md)

## 1. きっかけ

Muse (個人のエージェント) がオークション例のサイトを訪れたところ、次の二つで何も読めなかった。

1. トップを開くと、内容を出す前にサインインへ送られた。ルールも部屋の一覧も読めない。Personal Agent Protocol (Poppy) は、まず未サインインのセッションで読める範囲があり、必要になってからサインインする、という形を想定している。
2. サインインの遷移先が開発用 IdP の `https://<host>:8443/authorize` で、Muse の環境からは届かなかった。

1 の直接の原因は、例の `auth.protection.include = ["/", "/rooms", "/rooms/**"]` と、`rooms.list` / `rooms.get` の `Authorize: viewer.SignedIn` である。ただ、根はフレームワークにある。

- 操作 (Resource と Tool) は、サインインとスコープの要否を自分で宣言する (`Public`、`Scope`、`Authorize`)。MCP、`/_r/`、`/_tool/`、ページの `load` は、すべてこの宣言で判断する。
- ページだけは、設定ファイルのパスの一覧 (`auth.protection.include`) で、操作とは別に守られている。一覧はルートと離れた場所にあり、ずれても誰も気づかない。
- 「読むのはサインインなし、変えるのはサインイン」というページを書く手段がない。`load` が失敗すると、ページ全体が失敗する。

2 は開発環境の問題である。開発用 IdP が別のポートで動くので、外に見せるにはトンネルが二本要り、片方だけ届かないことが起きる。

## 2. 方針

- ページのサインイン要否は、ページ自身が宣言する。宣言は三つのどれか。
- 宣言と、ページが読み込む操作の要否が食い違うことは、生成時に検出する。
- トップ (`/`) は丸ごとサインイン必須にできない。Google Drive のように使うにはサインインが必ず要るサービスでも、トップはサービスの説明とサインインの入口を出せる。
- サインイン必須のページも、未サインインの人をいきなりログインへ送らない。そのページが何かと、サインインの入口を見せる (401 のページ)。
- MCP と Poppy は常に有効にする (§7.5)。検査は Poppy の有無で変えない。
- ページのための `auth.protection.include` はやめる。後方互換は作らない。
- 開発用 IdP は、アプリと同じオリジンの `/_pw/idp/` に載せる。

## 3. ページの宣言

### 3.1 三つの種類

| 宣言 | 未サインインの訪問者に | 使う場面 |
| --- | --- | --- |
| `pw.SignInNone` (既定) | そのまま描く。サインインの要るものは読まない | 規約、ヘルプ、公開の一覧 |
| `pw.SignInOptional` | 描く。サインインの要る読み込みは「無い」ものとして扱い、テンプレートが未サインインのときの表示を持つ | トップ、部屋の一覧、部屋の詳細 |
| `pw.SignInRequired` | 中身は描かない。401 で、そのページが何かとサインインの入口を見せる | 入札の履歴、支払い情報、アカウント設定 |

`pw.SignInRequired` は、Tool と同じく `Scope` と `Authorize` も取れる。本人のものだけ、のような条件はここに書く。サインイン済みで `Scope` か `Authorize` が拒んだときは 403 である。

```go
// pages/me/bids/page.go
var Access = pw.PageAccess{
	SignIn:      pw.SignInRequired,
	Scope:       "account:read",
	Title:       "Your bids",
	Description: "Every bid you placed, and whether it is winning.",
}
```

```go
// pages/page.go (トップ)
var Access = pw.PageAccess{SignIn: pw.SignInOptional}
```

### 3.2 置き場所

- ページの `page.go` に、`Access` という名前の `pw.PageAccess` 型の変数として書く。生成は Tool の `<Func>Options` と同じく、構文から読む。値はリテラルに限る。
- ディレクトリの配下すべてに同じ宣言を付ける場合 (`/me/**` は全部サインイン必須、など) のために、ディレクトリ単位の宣言も用意する。置き場所は、実装時に既存のディレクトリ単位のファイル (`context.go` か layout) と揃える。ページの宣言が、ディレクトリの宣言に優先する。
- 宣言はルートの表 (`pw routes`) にも出す。どのページが誰に見えるかを、一か所で読めるようにするため。

### 3.3 実行時の動き

- `SignInRequired`: 描く前、`load` より前に判定する。未サインインのときは、どの呼び出し元にも 401 を返し、`WWW-Authenticate` で保護リソースのメタデータを示す。MCP と同じ形なので、エージェントはここからサインインに進める。
  - ブラウザ (`Accept` が HTML) には、既存の状態ページ `templates/401.pw.html` を描く。ページの宣言の `Title` と `Description` (`pw.PageAccess` に持たせる) と、ログインへのリンク (`next` 付き) を渡す。いきなり 303 で送らないのは、人にもエージェントにも、どこに来たのか、なぜサインインが要るのかを見せるためである。
  - エージェントや JSON の呼び出し元には、同じ内容を `application/problem+json` で返す。
  - 雛形の `401.pw.html` は、この形 (説明とサインインのボタン) にする。
- `SignInOptional`: サインインの要る `load` が「サインインすれば通る」理由で拒まれたら (`pwruntime.SignInRequired` が真)、その `load` は「無い」になる。それ以外の失敗 (404、403、サーバーの誤り) は、今までどおりページの失敗である。
- `SignInNone`: 今の `load` と同じ。サインインの要るものを読むことは、生成時に拒む (§4)。
- MCP Apps のホストに描くとき (トークンの下) も同じ判定を使う。トークンは、宣言の `Scope` を持っていなければならない。
- Poppy の仮名のセッション (`IdentityPseudonymous`) は、未サインインとして扱う。`SignInOptional` のページは、未サインインの版を描く。

### 3.4 「無い」を書くテンプレートの手段 (tinybind への依頼)

今の `load` は、失敗するとページ全体を失敗させる。`SignInOptional` には、失敗を「無い」に変えられる `load` が要る。たとえば次のような形である (構文は tinybind 側の判断に任せる)。

```text
load viewer? = me.Get()

{if viewer}
  <p>{viewer.DisplayName}</p>
{else}
  <a href="/auth/login">Sign in to bid</a>
{/if}
```

- 「無い」にするかどうかは、フレームワークの load hook が決める。tinybind は、hook が返した「無い」を受け取り、テンプレートでは値の有無として見せるだけでよい。
- 依頼文は `docs/tinybind-go-optional-load-request.md` に書く。tinybind の対応までは、`SignInOptional` のページはサインインの要る `load` を持てない (生成時のエラー)。代わりに、ページの外部関数 (`external`) が未サインインを判断する、という回避策を書いておく。

## 4. 生成時の検査 (`pw generate`)

生成は、ページの `load` が呼ぶ関数を知っている (`Callee`)。Resource の走査結果と突き合わせると、各 `load` が「サインインが要るかもしれない」かが分かる。判定は控えめにする。`Public` でなく、`Scope` か `Authorize` を持つ Resource は、要るかもしれないとみなす。`Authorize` の中身は読めないので、未サインインを許す `Authorize` も、要るかもしれない側に入る。

| ページの宣言 | 要るかもしれない `load` があるとき |
| --- | --- |
| `SignInNone` | エラー。`SignInOptional` にして未サインインの表示を書くか、`SignInRequired` にするかを求める |
| `SignInOptional` | その `load` が「無い」を受け取る形 (§3.4) でなければエラー |
| `SignInRequired` | 問題なし |

これで、うっかり全部をサインイン必須にすることも、うっかり未サインインで壊れることも、生成の段階で止まる。

ページのフォームが、サインインの要る Tool を名指ししている場合も見る。`SignInOptional` のページで、そのフォームが「値がある」側の分岐の外にあれば注記を出す。未サインインの人が押すと、Tool が 401 で拒むからである。

## 5. `pw check` の検査

| ID | 条件 | 重さ |
| --- | --- | --- |
| 新規 | `/` が `SignInRequired` | エラー (`pw generate` でも)。トップはサービスの説明とサインインの入口を出す |
| 新規 | `SignInRequired` の宣言に `Title` がない | 警告。401 のページに、何のページかを出せない |
| 新規 | `auth.protection.include` のパスが、ページのルートに一致する | エラー。ページの `Access` で宣言する |
| 新規 | `SignInOptional` のページだけが読む Resource で、`Authorize` も `Scope` もサインインを要さないのに `Public` でない | 注記。`Public` にすれば、エージェントにも MCP で読める |

Poppy の有無で検査を変えない。Poppy は常に有効だからである (§7.5)。最後の一つは、MCP の側との釣り合いのためである。ページで未サインインに見せているものは、エージェントにも同じように読めるべきである。

## 6. `auth.protection` の扱い

- ページのルートに一致する `include` は、§5 のとおりエラーにする。
- 手書きのハンドラー (`handlers/`) のためには残す。ハンドラーには、宣言を書く場所がないからである。
- 将来、ハンドラーにも宣言の場所ができたら、`auth.protection` は廃止を検討する。

## 7. 開発用 IdP を同じオリジンに載せる

- `pw dev` は、開発用 IdP を今までどおりループバックで動かす。アプリは開発ビルド (`pwdev` タグ) で、`/_pw/idp/` をその IdP へ転送する。`/_pw/test/` と同じ予約された名前空間である。
- 発行者 (issuer) は `<アプリの公開オリジン>/_pw/idp` にする。公開オリジンは `server.origin` である (§7.5)。
- 開発用 IdP は、自分のオリジン上のリダイレクト先を受け付ける。そのため、トンネル越しの確認のために固定のクライアントを足す必要はなくなる。
- アプリ自身が IdP を呼ぶ通信 (トークンの交換、JWKS) は、開発ビルドではループバックへ向ける。公開オリジンを経由して自分に戻る遠回りをしないためである。
- `dev.idp.issuer` (#55) は削除する。`dev.idp.port` は、ループバックで待ち受けるポートとして残す。
- 本番には関係しない。本番の人のサインインは実際の IdP (Google など) に向かい、エージェント向けの OAuth は、組み込みの認可サーバーとしてアプリのオリジンで動いている。

## 7.5 MCP と Poppy を常に有効にする

AI と人の両方を第一の利用者とするので、MCP エンドポイントと Poppy の文書は、どのアプリでも常に出す。切る設定は置かない。

- `server.mcp` は、エンドポイントのパスだけを決める。既定は `/mcp` で、空にはできない。
- `server.poppy` は削除する。`/.well-known/poppy.json` は常に出す。
- Poppy の設定は `server` から出して、独立した `[poppy]` の節にする。残すのは `poppy.name` と `poppy.logo_uri` だけである。
- `server.poppy_openapi` は削除する。このフレームワークはアプリを Tool と Resource で組み立てるので、エージェントへの入口は MCP エンドポイント一つである。`poppy.json` の `apis` には MCP だけを載せる。`server.openapi` の文書は、手書きのハンドラーと、OpenAPI で読みたいクライアントのために残すが、エージェントには案内しない。
- `server.mcp_origin` は `server.origin` に改名する。MCP だけでなく、Poppy、OpenAPI、Resource の URI、開発用 IdP の発行者 (§7) のすべてが使う、サイトの公開オリジンだからである。
  - 開発 (`dev`) では、空なら `http://localhost:<port>` を使う。
  - それ以外では必須とする。空なら起動を拒み、`pw check` もエラーにする。リクエストから推測しないのは今までどおりである (DNS リバインディングへの守り)。
- `poppy.name` が空なら、アプリの名前を使う。`pw check` は、組織の表示名を設定するよう注記を出す。`pw init` の雛形は、プロジェクト名で埋める。
- Resource も Tool もないアプリでも、エンドポイントは空の一覧を返す。`pw check` は、エージェントに見せる操作がないことを注記する。
- 影響: MCP を使っていなかった例 (`helloworld`、`todo` など) と、テストの土台 (fixture) は、すべて `origin` を持つようになる。Origin の検査が全アプリにかかるので、別のオリジンからのリクエストを前提にしていたテストは直す。

## 8. オークション例

- `/` と `/rooms/{id}` は `SignInOptional` にする。`rooms.list`、`rooms.get`、ルールは `Public` にし、`rooms:read` は外す。
- 参加、入札、コメント、作成のフォームは、未サインインのときは「サインインして参加」に置き換える。
- `SignInRequired` の例として、「自分の入札」(`/me/bids`、`account:read`) を足す。
- `auth.protection.include` は消す。

## 9. ガイドライン (ドキュメントに書くこと)

- 読むのはサインインなし、変えるのはサインイン、を基本にする。
- 入口 (トップ、一覧、詳細) は `SignInOptional` にする。未サインインの人には、何ができるかと、サインインの入口を見せる。
- 本人のデータだけのページ (履歴、支払い、設定) は `SignInRequired` にする。一部だけ隠すより、ページごと守るほうが漏れにくい。
- ページで未サインインに見せるものは、Resource を `Public` にする。エージェントにも同じものが読める。
- 迷ったら `SignInRequired` から始めてよい。トップだけは生成が許さないので、入口が閉じたままになることはない。
- サインインが必ず要るサービスでも、トップは `SignInNone` か `SignInOptional` にして、サービスの説明とサインインの入口を出す。サインイン済みの人には、トップをそのままアプリの画面にしてもよい (`SignInOptional`)。

## 10. 進め方

1. tinybind への依頼文 (§3.4)
2. フレームワークの PR (1): MCP と Poppy を常に有効に、`server.origin` (§7.5)。影響が広いので単独の PR にする
3. フレームワークの PR (2): `pw.PageAccess`、実行時の判定と 401 のページ、生成時の検査 (§4 のうち `SignInNone` と `SignInRequired`)、`pw check` (§5)、`auth.protection` の扱い (§6)、ドキュメント
4. フレームワークの PR (3): 開発用 IdP を同じオリジンに (§7)
5. tinybind の対応のあと: `SignInOptional` の「無い」の受け取りと、その検査
6. 例の PR (§8)

`SignInOptional` だけが tinybind を待つ。待つ間に 2 から 4 を進め、例は最後にまとめて直す。tinybind の対応が先に出たら、5 を 3 に入れる。

## 11. 決めていないこと

- ディレクトリ単位の宣言の置き場所 (§3.2)
- `SignInOptional` のテンプレートの構文 (§3.4。tinybind の判断)
- 静的に読めない `Authorize` (未サインインを許すもの) を、検査でどう扱うか。今は控えめに、要るかもしれない側に入れる。誤検出が多ければ、`Authorize` の宣言に「未サインインも許す」の印を足す

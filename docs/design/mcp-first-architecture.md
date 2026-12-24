# 設計: MCP ファーストの Popcorn Web

Status: Draft (2026-12-22)
仕様の基準線: [mcp-spec-baseline.md](./mcp-spec-baseline.md)

## 1. 目的

Popcorn Web のアプリケーション境界を「HTTP ルート」から「MCP の能力 (capability)」に移す。

- **読み取りはリソース**として書き、**変更はツール**として書く。アプリの公開面はこの二種類だけにする。
- 同じ定義を三つの利用者に届ける。
  1. **エージェント**: 単独の MCP サーバー (Streamable HTTP) として。
  2. **チャットの中の人間**: MCP Apps / Apps in ChatGPT の UI として。
  3. **普通のブラウザの人間**: フレームワークが用意するブラウザ向けホストを通じて。MCP クライアントを持っていない一般ユーザーのため。
- 認証認可は MCP Authorization 仕様 (OAuth 2.1 リソースサーバー + RFC 9728 / RFC 8414) に従う。ブラウザもその仕組みの上に乗せる。ブラウザ専用の別系統の認証は作らない。

### AI ファースト、後方互換なし

これは**追加の層ではなく、フレームワークの作り直し**である。まだ利用者が少ないうちに、後方互換を捨てて一つのモデルにそろえる。今の API は、この設計に合うものだけを残す。

- アプリの機能の正面玄関は、ツール (操作) とする。データの読み取りも書き込みも、まずツールの形で書く。ページは、それを人間向けに描く層になる。
- 一つのことに対して、書き方を一つしか用意しない。更新は操作だけで書き、ページの `server-action` はそのツールを指定する。ページのデータは `load` で Resource を指定して取る。更新系のハンドラは置かない。
- 残す今の資産は次のとおり。
  - `net/http` の上に乗ること、TinyGo で動くこと。
  - 型付きテンプレート (`.pw.html`) と型付きクエリ (`.pw.sql` など)。
  - discovered routing (HTML の URL を決める仕組みとして)。
  - partial update / live rendering (ブラウザの再描画の手段として)。
  - `plugin/auth` のログイン手段の部品。

### 非目標

- 汎用 MCP SDK を作ること。公開面はアプリが宣言した能力に限る。サンプリングや任意のプロンプト配布は扱わない。
- 今の API との互換性。移行ガイドは書かない。`examples/` と tutorial は書き直す。

## 2. 中心概念: Capability

アプリは **Capability** の集合として書く。Capability は次の四種類。

| 種類 | MCP 上の表現 | 意味 | ブラウザ上の表現 |
| --- | --- | --- | --- |
| Resource | `resources/read`、`resources/templates/list` (+ 対の読み取りツール) | 副作用のない読み取り。中身は構造化データ (JSON) | ページの `load` が読む。`GET` で JSON としても読める |
| Tool | `tools/call` | 状態の変更 | ページの `server-action` (フォーム / fetch) |
| View | `ui://` リソース (MCP Apps) | Resource や Tool の結果を描く UI | ページの一部 |
| Page | なし (MCP には出ない) | 人間とクローラー向けの HTML 文書 | `GET` → HTML (SSR) |

**Page は Resource ではない**。Page は HTML を返す。Resource は構造化データを返す。Page は Resource を読んで描く側であり、MCP からは見えない。MCP から見えるのは、Page が読んでいる Resource の方である。

### 完全性の原則

この設計で一番守りたい性質は、次のものである。

> **ブラウザの人間が見られるデータは、すべて Resource から取れる。ブラウザの人間ができる変更は、すべて Tool でできる。**

これが守られていれば、MCP Apps に対応していない MCP クライアント (画面を持たないエージェント、CLI、別の AI 基盤) も、アプリを過不足なく使える。逆に、取得の**経路**までそろえる必要はない。

- データの**全量**は Resource が担保する。
- 画面のための**部分取得** (一覧の次のページ、一つの欄の再読み込み、検索の候補) は、GET ハンドラで書いてもよい。ただし、そのデータは Resource の部分集合でなければならない (§3.6)。
- MCP Apps の View が `resources/read` を読めることは、前提にしない。

この原則を、規約ではなく型と生成時の検査で守る。

- ページのデータは `load` で Resource からしか取れない (§3.1)。
- 部分取得のハンドラは、どの Resource の部分集合かを宣言する。生成時に出力型を照合する (§3.6)。
- 画面からの変更は `server-action` で Tool を呼ぶしかない。UI 用の POST ハンドラは置けない。

すべての Capability は、Go の型で書いた入力と出力を持つ。`pw generate` がそれを JSON Schema・コーデック・バインディングにする。今の `pw.Parse[T]` → OpenAPI と同じ仕組みの延長なので、TinyGo でも実行時リフレクションは要らない。

### 2.1 「読み取りはリソース」と実際のホストの挙動

リソースを誰が読めるかは、呼び出し元によって違う。MCP Apps 仕様 (SEP-1865, Stable 2026-01-26) と ChatGPT のドキュメントで確認した結果は次のとおり。

| 呼び出し元 | `resources/read` | 根拠 |
| --- | --- | --- |
| モデル (Claude / ChatGPT) | 呼べない。モデルが自分から呼べるのはツールだけ | MCP のリソースは application-controlled |
| MCP Apps の View (標準) | 呼べる。ただしホスト次第 | 仕様で View が使ってよいメッセージに `resources/read` が入っている。実際に通すかはホストが `hostCapabilities.serverResources` で示す |
| ChatGPT の View | 文書化されていない | `tools/call` (`window.openai.callTool`) しか書かれていない |
| フレームワーク同梱のブラウザホスト | 呼べる | 自前で実装するため |

つまり「MCP Apps で呼べるのはツールだけ」ではない。ただし、**モデルからはツールしか呼べない**ことと、ChatGPT で `resources/read` が使えるかが分からないことは事実である。だからといって、読み取りまで全部ツールとして書く必要はない。また、完全性の原則にとって大事なのは「MCP クライアントから全量が取れること」であり、「View が `resources/read` を読めること」ではない。そこで、次のように、**書くのは Resource、公開するときにツールも付ける**、という形にする。

- **読み取りは `resources/` に Resource として書く** (§3.2)。真実の源泉はここである。
- **Resource を宣言すると、読み取り専用のツールが自動で対になって生成される** (`readOnlyHint: true`)。モデルに読み取りを呼ばせる唯一の経路であり、`resources/read` を通さないホストで View が読み取りをするときの代わりにもなる。中身は、`resources/read` と同じ結果を `structuredContent` で返す薄いラッパーである。対のツールは、束ねたときの read の段階 (§3.7) に入る。
- 対のツールの公開範囲は `_meta.ui.visibility` で選ぶ。
  - 既定: `["model", "app"]`。モデルも View も呼べる。
  - `AppOnly`: `["app"]`。View からの再読み込み専用にする。モデルの tool list には出さない。
- View を持つ Resource では、対のツールの `_meta.ui.resourceUri` がその View を指す。こうしてチャット内で UI が開く。
- **View はツールだけを使う**。チャットの中の View は、自分を開いたツールの結果 (`ui/notifications/tool-result`) で最初のデータを受け取る。再読み込みは、対の読み取りツールか app 専用ツールを `tools/call` で呼ぶ。`resources/read` は使わないので、ホストの `serverResources` に左右されない。
  - チャットの中の View は、既定では GET ハンドラを使えない。理由は次のとおり。
    - View は、ホストが用意した**別オリジン**の sandbox の iframe で動く (仕様の Sandbox proxy)。アプリのオリジンではないので、アプリの Cookie は送られない。そもそも、チャットから使っている人は、ブラウザでアプリにログインしていないことも多い。
    - OAuth のアクセストークンを持っているのは MCP クライアント (ホスト) だけである。Claude.ai や ChatGPT のようなリモートのコネクタでは、トークンはホストのサーバー側にあり、MCP のリクエストもホストのサーバーから来る。View の JavaScript には渡されない。
    - View が外部に通信すること自体は、`_meta.ui.csp` の接続先に書けばできる。ただし、送れる認証情報がない。
  - View から直接取りたくなる場面は、二つに分けて扱う。どちらも、View に認証情報を持たせずに済む。
    - **データの部分取得**: app 専用ツール (`Visibility: AppOnly`) を `tools/call` で呼ぶ。app 専用ツールはモデルのツール一覧に出ないので、予算を消費しない。認証はホストのトークンのまま通る。
    - **画像やファイル**: Resource やツールの結果に、オブジェクトごとの署名付き URL (今の S3 presign と同じもの) を入れる。URL 自体が「その一つのファイルを数分だけ読める」権限なので、ユーザーやセッションとの紐付けは要らない。
  - 汎用の **View トークン** (View の JavaScript が持ち、GET ハンドラを呼べるトークン) は、最初は作らない。作るとしたら、次のように設計する (§11)。
    - ツールの呼び出しの中で発行する。そこにはホストのアクセストークンから得たユーザー (`sub`) があるので、ユーザーとの紐付けは自然にできる。紐付ける先は、ブラウザの Cookie セッションではなく、**そのホストへの OAuth の許可 (grant)** である。ユーザーが `/account/connections` でその接続を取り消せば、View トークンも使えなくなる。
    - 使うたびに、grant が生きているかと、`pw.Authorize` を確かめる。スコープは、grant のスコープと対象の Resource のスコープの共通部分に限る。
    - 難しいのは、iframe の中で盗まれたときである。View が WebCrypto で取り出せない鍵を作り、その公開鍵をツールで送り、トークンをその鍵に縛る (DPoP, RFC 9449)。こうすれば、XSS でトークンの文字列だけを持ち出されても、ほかの場所では使えない。
  - 部分取得のハンドラは、まずブラウザのページ (と同じオリジンの宣言的 View) のためのものである。

この結果、「読み取りはリソース、変更はツール」という書き手のモデルを保ちつつ、どのホストでも読み取りが動く。`resources/read` そのものは、MCP Apps 以外の MCP クライアント (Resource を直接扱えるもの) のために出す。

## 3. 宣言 API (案)

ルーティングと同じく、宣言の方法は二つ用意する。**discovered** (ディレクトリ規約で見つける) を主にし、**registered** (Go のコードで明示的に書く) を逃げ道にする。

| | discovered (主) | registered (逃げ道) |
| --- | --- | --- |
| Page (HTML) | `generate.pages` のツリー (今の discovered routing) | なし (registered router のハンドラで書く) |
| Resource (読み取り) | `generate.resources` のツリー (新設) | `pw.Resource(...)` |
| Tool (変更) | `generate.tools` のツリー (新設) | `pw.Tool(...)` |

**読み取りは `resources/`、変更は `tools/`** と、ツリーで分ける。どちらに書くか迷う余地をなくすためである。`tools/` に読み取り専用の操作を書くと、`pw check` がエラーにして `resources/` に移すよう促す。

### 3.1 discovered: ページのツリー

今の discovered routing を、そのまま HTML ページのインタフェースにする。ページは **Resource を読み、Tool を呼ぶ側**であり、データも更新も自分では持たない。

- **読み込み**: ページの `load` で Resource を指定すると、SSR がそれを読んで描く。
- **更新**: `server-action` でツールを指定すると、フォームの送信がそのツールの呼び出しになる。

今の `Load` と `server-action` の名前と書き心地は残す。どちらも中身を「ページの中に書く Go 関数」から「Resource / Tool の参照」に変える。

```html
<!-- pages/users/id_/page.pw.html -->
package page

import users "app/resources/users"

load user  = users.Get(id: id)                    <!-- Resource users/{id} -->
load teams = users.Teams(userID: id, limit: 20)   <!-- Resource users/{userID}/teams -->

export component Page(id: int): html {
  <h1>{user.Name}</h1>
  <form server-action="users.retire">             <!-- Tool -->
    <input type="hidden" name="id" value={id}>
    <input name="reason" required>
    <button>退職扱いにする</button>
  </form>
}
```

#### `load`: Resource を指定して読み込む

- `load <名前> = <pkg>.<Name>(<引数>)` で、`resources/` の Resource を指定する。指定できるのは Resource だけである。読み込みは副作用がないので、キャッシュ・並行実行・再試行・クローラーからのアクセスを、安全に扱える。ツールを指定すると、生成時にエラーになる。
- 引数は、ページのパスパラメータとクエリパラメータから、Resource の URI テンプレートの変数に名前で対応付ける。`ctx` と認証情報は、生成コードが渡す。
- SSR は HTTP を通らずに、その Go 関数を直接呼ぶ。`load` が複数あれば、並行して呼ぶ。今の `external async` と同じ仕組みを使う。今のレンダーキャッシュ・データキャッシュも、Resource 単位でかけられる。
- **ページのデータは `load` からしか取れない**。テンプレートの `external` は、同じパッケージの純粋な補助関数 (書式の整形など) だけに使う。データの取得には使わない。こうすると、ページに表示される情報は必ず Resource (とその対のツール) からも取れ、「画面でしか見られない情報」は構造上できなくなる。§3.6 の「情報取得系で全部取れる」を、規約でなく型で保証するということである。
- `load` の Resource が返すエラーは、そのまま HTTP の応答になる。`pw.ErrNotFound` は 404、未認証はログイン画面への遷移、スコープ不足は 403 になる (§5.4)。
- ページに自分の Go は置かない。応答を直接書く `Load(w, r)` はなくし、`Guard` も設けない (2026-12-25 に決定。`examples/auction` を書き直して、要る場面がないことを確かめた)。データ以外の判断は次のように置く。サインインの要求は `auth.protection`。ロールや機能フラグは、ページが `load` する Resource の `Authorize`。見ているのが誰かで決まるリダイレクト (初期設定がまだの人を案内する、など) は、`Authorize` が `pw.SeeOther` を返す Resource を `load` する。`Guard` は MCP に効かない守りの層を一つ増やし、「画面では守られているがエージェントからは読める」という取り違えを招くので、置かない。
- ページは、読んだ Resource を `<link rel="alternate" type="application/json" href="…">` で示す。クローラーとエージェントは、ここから同じ内容を構造化データとして取れる (§7)。
- これにはテンプレート言語の拡張が要る。`import` と `load` の二つの構文を足す。

#### `server-action`: ツールを指定して更新する

- `<form server-action="users.retire">` は、操作 `users.retire` の呼び出しになる。操作の ID は、ツリーの位置から決まる (`tools/users/retire.go` → `users.retire`)。
- 生成時に、ツールの入力スキーマとフォームのフィールドを照合する。存在しない操作や、名前・型の不一致は、ビルドエラーになる。
- 送信先は、そのページ自身のパスへの POST である。中では `tools/call` と同じディスパッチ (スコープの検査、確認、`Invalidates`) を通る。成功すると、今と同じく PRG で同じページに戻る。戻った先では、`load` がツールを呼び直す。失敗したときは、入力を保ったまま、エラーを付けてページを描き直す。
- スクリプトのある環境では、送信は partial update になる。チャットの中の宣言的 View では、ランタイムが `tools/call` の postMessage に変える (§4)。
- ページの外から呼ぶ場合 (スクリプトやほかのクライアント) は、`POST /_tool/users.retire` を使う。`/_tool/…` でも `Origin` を検証する。
- 今の「ページのパッケージに書く Go 関数」としての server action (`ServerAction(fn)`、`/_action/<hash>/…`) はなくす。ページに閉じた小さな操作も、app 専用ツールとして `tools/` に書く (§3.6)。

### 3.2 discovered: リソースのツリー

```
resources/                  # popcornweb.toml: generate.resources = ["resources"]
  users/
    get.go                  # → Resource ID users.get
    teams.go                # → users.teams
    search.go               # → users.search
```

```go
// resources/users/get.go
package users

// URI テンプレート。ページの URL とは別の名前空間である。
const GetURI = "users/{id}"

// Get はユーザーの詳細を返す。
func Get(ctx context.Context, in GetInput) (UserDetail, error)

type GetInput struct {
    // ユーザー ID。URI テンプレートの {id} と、名前で対応する
    ID int `input:"id" check:"min=1"`
}

// 任意
var GetOptions = pw.ResourceOptions{
    Scope: "users:read",
    View:  "user-card",          // ui:// の View。対のツールの _meta.ui.resourceUri になる
}
```

- **規則は `tools/` と同じ**にする (§3.3)。ファイル名と同じ名前の exported 関数が Resource になる。ファイル名と対応しない exported 関数はエラーにする。doc コメントが説明になる。
- **URI テンプレート**: `<関数名>URI` 定数で書く。RFC 6570 なので、一覧や検索も `users{?q,limit,cursor}` のように Resource で書ける。完全な URI は、`[auth] resource` を基点にした `https://app.example.com/_r/users/42` になる。この URL は、そのまま `GET` で JSON を返す HTTP の入口にもなる (Cookie または Bearer で認証する)。Resource の全量を JSON で取りたいスクリプトは、これを使えばよい。
- **入力の bind は一本にする**: Resource の入力 struct は、`path` / `query` ではなく `input` タグで書く。どの入口から来ても、値は一度 JSON オブジェクトに集めてから、tinybind の `BindObject<Type>` (U1) で bind する。`default` と `check` も、そこで一回だけ働く。
  - `resources/read`: URI をテンプレートに当てて変数を取り出す。
  - `GET /_r/…`: パスとクエリから変数を取り出す。
  - 対のツールの `tools/call`: `arguments` のオブジェクトをそのまま使う。
  
  テンプレートの変数とクエリは文字列で届く。そこで、入力スキーマの型 (`integer` / `number` / `boolean` / その配列) を見て JSON の値に直してから、オブジェクトに入れる。直せない文字列 (`id=abc`) は文字列のまま渡す。こうすると、`BindObject` が `Bind[T]` と同じエラーを返す。
  
  入力のフィールドに使えるのは、スカラーとスカラーの配列だけである。URI テンプレートでは、入れ子のオブジェクトを運べないからである。tinybind の `BindObject` は `path` / `query` などのフィールドを持つ型を拒むので、この制約は生成時に自然に検査される。
- **公開されるもの**: 一つの Resource から、次の四つが出る。
  - `resources/templates/list` と `resources/read`。
  - 対の読み取りツール (§2.1)。
  - `GET /_r/…` の JSON。
  - ページの `load` から呼べる Go 関数。
- **副作用の禁止**: Resource の関数には、書き込みのできないデータベースの接続 (読み取り専用のトランザクション) だけを渡す。読み取りに見せかけた更新は、型で防ぐ。
- **既定値**: ログインが必要。`Public: true` を書くと、未ログインでも読める。sitemap・JSON-LD・Markdown の対象になる (§7)。

### 3.3 discovered: ツールのツリー

ツールはページのツリーとは**別のツリー**で見つける。ツールは動詞であり、URL の階層に属さないからである。ページのツリーに混ぜると、「このツールはどのページのものか」という、本来ない関係を作ってしまう。

```
tools/                      # popcornweb.toml: generate.tools = ["tools"]
  users/
    retire.go               # → 操作 ID users.retire
    invite.go               # → users.invite
  billing/
    refund.go               # → billing.refund
```

`page.pw.html` を置けば URL になるのと同じく、**`tools/` のツリーにファイルを置けばツールになる**。指示子による opt-in は要らない。ツリーに置くこと自体が「公開する」という宣言になる。

```go
// tools/users/retire.go
package users

// Retire はユーザーを退職扱いにする。
// 退職したユーザーはログインできなくなるが、記録は残る。
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[UserDetail], error)

type RetireInput struct {
    // 対象ユーザーの ID
    ID int `input:"id" check:"min=1"`
    // 退職理由。監査ログに残る
    Reason string `input:"reason" check:"required"`
}

// 任意。書かなければ下の既定値になる。
var RetireOptions = pw.ToolOptions{  // Invalidates は M3 で入る
    Scope:       "users:write",
    Invalidates: []string{"pages/users/id_"},
}
```

- **対象**: ファイル名と同じ名前の exported 関数 (`retire.go` → `Retire`) がツールになる。形は `func(ctx, In) (Out, error)` でなければならない。
- **うっかり公開を防ぐ規則**: 指示子をやめる代わりに、ツリーの中では曖昧さを許さない。
  - ツリーの中の exported 関数で、ファイル名と対応しないものは `pw generate` が**エラー**にする。黙って無視も公開もしない。ヘルパーは unexported にするか、`internal/` などツリーの外に置く。
  - exported な型 (入力・出力の struct) と unexported な宣言は、自由に置いてよい。共有のヘルパーだけを書いたファイル (`helpers.go`) も、exported 関数がなければ許す。
  - 対応する関数の形が違ったら、それもエラーにする。
- **名前**: 操作 ID は、ディレクトリとファイル名から決める (`users/retire.go` → `users.retire`)。一つのファイルに一つの操作を置く。ページの `load` と `server-action`、app 専用ツールの名前は、この ID をそのまま使う。モデルに見せる名前は束ね方 (§3.7) で決まる。2026-07-28 ではツールの名前にドットを使えるので、束ねなければ `users.retire` がそのままツールの名前になる。束ねれば `users.write` の `action: "retire"` になる。
- **説明**: 関数の doc コメントがそのままツールの `description` になる。doc コメントのないツールは `pw check` が警告する。モデルが読む文章が Go の通常の書き方で書け、コードレビューの対象にもなる。
- **オプション**: `<関数名>Options` という名前の `pw.ToolOptions` 変数があれば、それを読む。Go の値なので、型検査と補完が効く。`pw generate` はこれを定数として解析する。動的な値は許さない。
  - `Title`、`Scope`: 表示名と、必要なスコープ。
  - `Effect`: `pw.EffectDestructive` (既定) か `pw.EffectAdditive`。MCP の `destructiveHint` になる。
  - `Idempotent`、`ClosedWorld`: `idempotentHint` と、`openWorldHint` の否定。
  - `AppOnly`: モデルに見せない (`_meta.ui.visibility: ["app"]`)。
  - どのフィールドも、**ゼロ値が一番慎重な値**になるように名前を選んでいる (破壊的、冪等でない、外の世界に触れる、モデルに見える)。MCP 仕様のアノテーションの既定値と同じである。そのため、書き忘れは常に安全側に倒れる。`Destructive bool` や `OpenWorld bool` のように、ゼロ値が緩い側になる名前は使わない。
  - 読み取り専用のものは `tools/` には置かず、`resources/` に書く。Resource の方は `pw.ResourceOptions{Title, Scope, Public}` を持つ。
  - 予定: `Invalidates` (成功時に更新するページ。M3)、`Public` (未ログインでも呼べる。M2)。
- **安全側の既定値**: オプションを書かないツールは、次の扱いになる。
  - ログインが必要。
  - `destructiveHint: true`。これは MCP 仕様の既定と同じで、ブラウザでは確認を挟む。
  - `readOnlyHint: false`。
  
  置くだけで公開される代わりに、公開されたものは最初から一番慎重に扱われる。緩めるときは、オプションに明示的に書く。

- **ブラウザからの呼び出し**: ページからは `server-action` で、ページの外からは `POST /_tool/<操作 ID>` で呼ぶ (§3.1)。

### 3.4 registered: Go のコードで書く

ツリーの規約に収まらないもの (動的に組み立てる、外部パッケージから持ち込む、OpenAPI のハンドラを公開する) は、明示的に登録する。

```go
package users

// Resource: URI テンプレートがそのままブラウザのパスにもなる
var User = pw.Resource("users/{id}", LoadUser,
    pw.Title("ユーザー"),
    pw.View(UserCard),          // UserCard.pw.html の export component
    pw.Scope("users:read"),
)

type UserRef struct {
    ID int `input:"id" check:"min=1"`
}

func LoadUser(ctx context.Context, in UserRef) (UserDetail, error) {
    return queries.GetUser(ctx, in.ID) // .pw.sql の型付きクエリ
}

// Tool: 変更
var Retire = pw.Tool("retire_user", RetireUser,
    pw.Description("ユーザーを退職扱いにする"),
    pw.Destructive(),            // destructiveHint → ブラウザでは確認ダイアログ、MCP では elicitation
    pw.Scope("users:write"),
    pw.Invalidates(User),        // 成功時に notifications/resources/updated と画面の再描画
)

type RetireInput struct {
    ID     int    `input:"id" check:"min=1"`
    Reason string `input:"reason" check:"required"`
}

func RetireUser(ctx context.Context, in RetireInput) (pw.ToolResult[UserDetail], error)
```

- `pw generate` は `pw.Resource` と `pw.Tool` の呼び出しを解析して、スキーマ・ディスパッチ表・`ui://` リソースを生成する。生成物は `capabilities_pw_gen.go` とする。discovered のツリーから生成したものと同じ表に入る。名前がぶつかったら、生成時にエラーにする。

### 3.5 共通の規則

- `pw.ToolResult[T]` は三つの経路に出力を分ける。経路ごとに見せる相手が違う。
  - `Structured` (T): `outputSchema` に合う構造化データ。モデルにも UI にも渡る。
  - `Text`: モデル向けの要約。省略すると、`Structured` から既定の書式で作る。
  - `Meta`: UI だけに渡すデータ。モデルのコンテキストには入れない (`_meta`)。
- アノテーション (`readOnlyHint` / `destructiveHint` / `idempotentHint` / `openWorldHint`) は MCP にそのまま出す。同時にブラウザでの挙動も決める。HTTP メソッド、確認 UI、二重送信防止がそれで決まる。

### 3.6 何を Resource / Tool にし、何をハンドラにするか

Resource と Tool は、画面を見ない MCP クライアントからも使われる。だから **アプリの機能の正面玄関は Resource と Tool にし、HTTP ハンドラは補助に回す**。サーバーレンダリングでは、Resource の Go 関数を `load` から直接呼ぶ。HTTP を経由する必要はない。

| 種類 | 位置づけ | 使いどころ |
| --- | --- | --- |
| 情報取得系 = Resource | **推奨** | 画面の初期化など、まとまった情報を一度に取る。`resources/` に書けば、対の読み取りツールと `GET /_r/…` の JSON が自動で付く |
| 情報更新系ツール | **推奨** | 状態の変更の正規の経路。粒度は粗くする (下記) |
| GET ハンドラ | 補助 | ブラウザの画面のための部分取得 (一覧の続き、一つの欄の再読み込み、検索の候補)。返すデータは Resource の部分集合であることを宣言する (下記)。画像の生成やファイルのダウンロードなど、JSON でない応答にも使う |
| POST などの更新系ハンドラ | **非推奨** | 下の例外だけ |

#### 部分取得のハンドラは Resource の部分集合を宣言する

```go
// handlers/users.go
var _ = pw.PartialOf(TeamsPage, users.Teams) // TeamsPage の応答は Resource users.teams の部分集合

func TeamsPage(w http.ResponseWriter, r *http.Request) {
    in := pw.Parse[TeamsPageInput](r)
    pw.WriteAPI(w, r, http.StatusOK, loadTeamsPage(r.Context(), in)) // []TeamSummary
}
```

- `pw generate` は、ハンドラの出力型 (`pw.WriteAPI[T]` の `T`) が、宣言した Resource の出力型の部分集合になっているかを照合する。照合は、フィールドの名前と型を構造的に比べて行う。Resource にないフィールドを返していたら、エラーにする。これで、「ハンドラでしか取れないデータ」は構造上できなくなる。
- 認可も、宣言した Resource のスコープを引き継ぐ。ハンドラが、Resource より緩い認可で同じデータを出すことはない。
- JSON 以外の応答 (画像、ファイル) を返すハンドラは、`pw.PartialOf` の代わりに `pw.Binary` を宣言する。完全性の検査の対象外にする。その代わり、そのファイルの取得方法 (署名付き URL など) は、Resource の出力に含める。
- 部分取得のハンドラは、MCP には出ない。MCP クライアントは同じデータを、Resource (と対のツール) の `limit` / `cursor` で取る。

#### ツールの粒度とコンテキストの消費

ツールの定義は、MCP クライアントのコンテキストを常に消費する。しかも利用者は、一つのクライアントに複数の MCP サーバーをつなぐ。クライアントにはツール数の上限がある (VS Code Copilot は 100 程度を目安にしている)。コンテキストが狭いクライアント (Codex App など) もある。そう考えると、**一つのサーバーがモデルに見せるツールは、全体で 30 程度を予算にする**。この予算は、ツールの数だけでは決まらない。束ね方は §3.7 で扱う。

- **更新系ツールは、エンティティ単位にまとめる**。`users.set_name`、`users.set_email` のように一つずつ作らず、省略可能なフィールドを持つ `users.update` を一つ作る。省略されたフィールドは変更しない。同じ入力を二度送っても結果が同じになるようにし、`idempotentHint` を付ける。
- **パラメータで動きが変わるツールは、予算のために受け入れる**。ただし、それを手で書かせはしない。書くときは一操作一ファイルのまま、公開するときにフレームワークが束ねる (§3.7)。
- **画面の都合だけの細かい操作は、app 専用ツールにする**。`Visibility: pw.AppOnly` を付けたツールは、モデルのツール一覧に出ない。予算も消費しない。並べ替え・トグル・下書きの自動保存のような細かい操作は、これで書く。今の「ページのパッケージに書く server action」が担っていた役割は、ここに移る。
  - MCP Apps に対応していないクライアント (そのリクエストの `_meta` の `clientCapabilities.extensions` に `io.modelcontextprotocol/ui` がないもの) には、`tools/list` の段階で app 専用ツールを返さない。仕様は「一覧を接続で変えてはならない」としているが、能力はリクエストごとの宣言なので、この判断は許されると読む。ただし、`cacheScope` との整合は Phase 1 で確かめる。
  - **確認の重さに注意する**: MCP Apps の draft は、View から `readOnlyHint: false` のツールを呼ぶときに確認を求めるよう、ホストに勧めている。細かい更新ツールを View から呼ぶたびに確認が出るなら、使い物にならない。その場合は、細かい変更を View の状態 (`viewState` / ChatGPT の `widgetState`) に貯めて、一回の更新ツールでまとめて送る。並べ替えや下書きは、この形にする。確認の粒度は、Claude と ChatGPT で実測してから決める ([基準線](./mcp-spec-baseline.md) §7)。
- **取得系ツールの結果も、コンテキストを消費する**。まとまった取得をするときは、結果を分けて返す。
  - モデルに要る要約は `content` (Text) と `structuredContent` に入れる。
  - 画面だけが使う大きなデータ (一覧の全行、表示用の付加情報) は `_meta` に入れる。`_meta` はモデルに渡らない。
  - 一覧には `limit` / `cursor` を必ず付ける。`pw check` は、上限のない一覧を返すツールを警告する。

#### POST ハンドラを残してよい例外

ツールの形に合わない、機械相手の入口だけは、ハンドラのまま書く。

- 外部サービスからの Webhook (決済・Git ホスティングなど)。署名の検証と再送の扱いが、相手の仕様で決まっているからである。
- OAuth / OIDC のコールバックと、認可サーバーのエンドポイント (§5)。
- 大きなファイルのアップロード。ツールの引数に base64 で載せるとコンテキストを食う。そのため、ツールは署名付き URL を発行するだけにし (`files_create_upload`)、本体はオブジェクトストレージに直接送らせる。
- 外部システム向けの公開 REST API。OpenAPI を正として、今の registered router で書く。

`pw check` は、この例外に当たらない POST ハンドラ (ページのフォームから呼ばれているもの) を見つけたら、ツールに移すよう提案する。

### 3.7 操作 (operation) と公開ツールを分ける

予算の問題は、**書く単位と公開する単位を分ける**ことで解く。

- **操作 (operation)**: `tools/` のツリーの一ファイル一関数 (§3.3)。型・doc コメント・スコープ・アノテーションは、操作ごとに持つ。テスト・レビュー・認可の判定は、すべてこの単位で行う。
- **公開ツール**: MCP の `tools/list` に出る単位。`pw generate` が操作を束ねて作る。

#### 束ね方

既定では、ディレクトリ (= グループ) ごとに、**危険度の段階** で束ねる。一つのグループからは、多くても三つの公開ツールしか出ない。

| 段階 | 判定 (操作の `ToolOptions`) | 公開ツール名の例 | アノテーション |
| --- | --- | --- | --- |
| read | `resources/` の Resource の対のツール (§2.1) | `users.read` | `readOnlyHint: true` |
| write | `Effect: pw.EffectAdditive` | `users.write` | `destructiveHint: false` |
| destructive | 既定 (何も書かない) か `Effect: pw.EffectDestructive` | `users.danger` | `destructiveHint: true` |

```jsonc
// users.write の inputSchema (生成)
{
  "type": "object",
  "properties": {
    "action": { "enum": ["update", "invite"] },
    "args":   { "anyOf": [ { "$ref": "#/$defs/update" }, { "$ref": "#/$defs/invite" } ] }
  },
  "required": ["action", "args"]
}
```

- **確認とアノテーションが崩れない**: 段階ごとに束ねるので、一つの公開ツールの中に、危険度の違う操作は混ざらない。ホストの確認画面と `destructiveHint` は、束ねたあとも正しいままになる。
- **認可は操作の単位で行う**: スコープは操作ごとに検査する。束ねたツールを呼べても、スコープのない `action` は `insufficient_scope` で拒否する。`tools/list` の `action` の enum も、トークンのスコープで絞る。
- **説明**: 束ねたツールの `description` は、各操作の doc コメントの一行目を並べて作る。詳しい説明は `$defs` の各スキーマに入れる。
- **間違えたときの戻し方**: `action` と `args` が合わないとき、エラーには、その `action` の正しいスキーマと例を入れて返す。モデルが一回で直せるようにするためである。
- **View とブラウザは操作の単位で呼ぶ**: 各操作は app 専用ツール (`users.retire` など) としても公開する。app 専用ツールはモデルの予算を消費しない。View と `<form server-action>` は、こちらを名前で直接呼ぶ。こうすると、UI の側は細かいスキーマと操作ごとの確認をそのまま使える。

#### 束ね方を変える

実装メモ (2026-12-23): 束ね方は、ビルドの設定ではなく実行時の設定 `server.mcp_bundle` (`tier` / `none`) になった。どの操作を束ねるかは、`pwruntime.ExposeTools` が集合全体から一度だけ決め、リクエストごとにはスコープで中身を絞るだけにした。こうすると、ツールの名前が呼び出し元で変わらない。`catalog` 方式と `group.go` による上書きは、まだ作っていない。予算の検査は `pw generate` が警告として出す (推定トークン数はまだ出さない)。

- `popcornweb.toml` の `[mcp] bundle` で方式を選ぶ。
  - `"tier"`: 上の既定。
  - `"none"`: 操作をそのまま公開する。小さいアプリ向け。
  - `"catalog"`: 大きいアプリ向け。下を参照。
- グループ単位の上書きは、`tools/users/group.go` の `var Group = pw.ToolGroup{...}` で書く。名前・説明・段階の統合 (read と write を一つにする、など) を変えられる。
- `"catalog"` は、公開ツールを `search_operations` と `call_operation` の二つだけにする方式である。モデルは使う前に検索して、スキーマを受け取る。予算はほぼ消費しないが、往復が一回増え、モデルの精度も下がりやすい。操作が数百あるアプリの最後の手段にする。

#### 予算の検査

- `pw check` は、`tools/list` の**推定トークン数**と公開ツールの数を出す。数が `[mcp] budget` (既定 30) を超えたら警告する。数よりもトークン数の方が効くことがあるので、両方を出す。
- dev console は、トークンのスコープごとに、モデルに見える `tools/list` をそのまま表示する。
- 接続先ごとにツールの集合を分けたいとき (管理者用とサポート用など) は、`/mcp/admin` のように**プロファイル別のエンドポイント**を宣言できる。一つの接続に見えるツールを減らす、もう一つの手段である。

## 4. 投影と拡張

一つの Capability 表から、次の三つのエンドポイント群を生成する。

```
                 ┌──────────────── Capability Registry ────────────────┐
                 │  Resources / Tools / Views  (型・スキーマ・スコープ) │
                 └───────┬───────────────────┬───────────────────┬─────┘
                         │                   │                   │
              (A) /mcp  Streamable HTTP   (B) ui://  View     (C) Browser host
              JSON-RPC (agents, hosts)    (MCP Apps / ChatGPT)  SSR page + pwhost.js
                                                                (View を iframe で)
```

### (A) MCP サーバー

MCP 本体 2026-07-28 を基準にする ([仕様の基準線](./mcp-spec-baseline.md) §1)。この版はステートレスなので、サーバーレスとも TinyGo とも相性が良い。

- **`POST /mcp` だけを置く**。GET と DELETE には 405 を返す。セッションはなく、`Mcp-Session-Id` は無視する。リクエストは一つずつ独立していて、前のリクエストの状態に頼らない。セッションストアは要らない。
- 応答は `application/json` か、そのリクエストの中だけの SSE (進捗の通知用) である。SSE は既存の `pw/stream.go` の基盤を使う。
- 毎回のリクエストの `_meta` から、版 (`protocolVersion`) とクライアントの能力 (`clientCapabilities`、`extensions` を含む) を読み、`pw.Context` に載せる。拡張の対応も、この宣言を見てリクエストごとに判断する。
- 応答するメソッド:
  - `server/discover` (必須)。`ttlMs` / `cacheScope` 付きで返す。Capability 表から生成するので、ビルドごとに固定である。
  - `tools/list`、`tools/call`
  - `resources/list`、`resources/templates/list`、`resources/read`
  - `subscriptions/listen`: `Invalidates` を `notifications/resources/updated` として流す。サーバーレスでは張れないので、そのときは `server/discover` で宣言しない。
  - 拡張のメソッド (§4 (D))
- **確認と追加の入力は MRTR で行う**。操作の中で `pw.Ask(ctx, …)` を呼ぶと、`resultType: "input_required"` と elicitation の要求を返す。それまでの状態は `requestState` に入れてクライアントに持たせる。クライアントの再試行で、続きから実行する。`requestState` は、サーバーの鍵で認証付き暗号 (AEAD) にかけて、改ざんと盗み見を防ぐ。状態をサーバーに持たないので、ステートレスのまま確認ができる。
- **ヘッダーの検査**: `MCP-Protocol-Version`、`Mcp-Method`、`Mcp-Name` を本文と照合する。`Origin` は必ず検証する (仕様の MUST)。今の `internal/requestorigin` を使う。
- **2025-11-25 の互換**: `initialize` で始めるクライアントのために、最小限の互換の層を置く。対象は `initialize`、`tools/*`、`resources/*` である。互換の層ではセッション ID を発行せず、MRTR の代わりの elicitation も行わない。確認は、ホストのアノテーションによる確認に任せる。主要なクライアントが新しい版に移ったら、この層は消す。
- JSON-RPC のコーデックも生成コードにする。TinyGo では `encoding/json` のリフレクションを避ける。
- 単独の MCP サーバーとして配るときは、`pw build --target=mcp` で (B) と (C) を外したバイナリを作れるようにする。

### (B) MCP Apps / Apps in ChatGPT

- View (`.pw.html` の component) をビルド時に自己完結した HTML にまとめ、`ui://<app>/<view>` リソースとして配る。MIME は MCP Apps の `text/html;profile=mcp-app` にする。ChatGPT も MCP Apps 標準を実装しているので、まず標準だけで作る。`openai/*` の `_meta` や `window.openai.*` は、標準でできないことにだけ使う (ChatGPT のドキュメントもそう勧めている)。
- **View とホストの通信は、MCP Apps 標準の postMessage JSON-RPC そのものにする**。独自のブリッジ API は作らない。
  - View が送るもの: `ui/initialize`、`tools/call`、`resources/read`、`ui/open-link`、`ui/message`、`ui/update-model-context`、`ui/request-display-mode`、`ui/notifications/size-changed`
  - View が受け取るもの: `ui/notifications/tool-input`、`ui/notifications/tool-result`
  - View のスクリプトからは、公式 SDK (`@modelcontextprotocol/ext-apps` の `App`) をそのまま使ってよい。`pwbrowser` が用意するのは、その上の薄い便利層だけにする。たとえば、`tool-result` を受けて View を再描画する処理。
- こうすると、Popcorn Web の View は「どの MCP Apps ホストでも動く普通の MCP App」になる。逆に、他所で作られた MCP App の View も、(C) のブラウザホストでそのまま動く。
- CSP と外部接続先は View の宣言から `_meta.ui.csp` に出す。今の `security-headers` の宣言を流用する。

### (C) ブラウザ投影 (一般ユーザー向け)

ここが「MCP をラップしてブラウザでも使える」部分になる。方針は **フレームワークが MCP Apps のホストを同梱し、ブラウザの中でチャットのホストと同じ役を演じる** こと。View から見ると、ChatGPT の中にいるのか、普通のブラウザにいるのかは区別できない。

```
 ┌───────────── ブラウザのページ (SSR された HTML 文書) ─────────────┐
 │  シェル: ヘッダー / ナビ / ページ本文 (discovered pages)            │
 │                                                                     │
 │   pwhost.js  ── MCP Apps ホストの実装                               │
 │     │  ▲  postMessage (JSON-RPC, MCP Apps 標準)                     │
 │     ▼  │                                                            │
 │   ┌──────── <iframe sandbox> View (ui://…) ────────┐               │
 │   │  チャットの中と同じ HTML・同じスクリプト         │               │
 │   └─────────────────────────────────────────────────┘               │
 │     │                                                               │
 │     └─ fetch POST /mcp  (Cookie セッション + CSRF) ──▶ バックエンド  │
 └─────────────────────────────────────────────────────────────────────┘
```

1. **ページはこれまでどおり SSR する**: `GET /users/42` は、discovered pages のツリーから完全な HTML 文書を返す。データは `load` で Resource から読む。検索エンジン・AI クローラー・スクリプトなしの環境が見るのは、この文書である (§7)。フォーム (`<form server-action>`) もこの文書の中で、スクリプトなしで動く。
2. **View を埋め込む**: ページに `<pw-view src="ui://app/user-card" tool="users.get" args='{"id":42}'>` を置く。インラインで描くか iframe の島にするかは、View の種類で決まる (次の節)。iframe の場合は `pwhost.js` が sandbox の iframe を作り、View はチャットの中と同じ手順 (`ui/initialize`) でホストに話しかける。
   - MCP Apps の仕様では、ウェブのホストは、**ページと別のオリジン**の iframe (`sandbox="allow-scripts allow-same-origin"`) に View を入れなければならない。iframe の文書も、ホストが管理するサーバーから配信する。そこで、アプリは sandbox 用の別オリジン (`[ui] sandbox_origin`、たとえば `https://sandbox.app.example.com`) からも View を配信する。`pw dev` では、別のポート (`localhost:8081`) をそれに当てる。
   - sandbox のオリジンには、アプリの Cookie は届かない。そのため、View がアプリのデータに触れる経路は、ブラウザでもチャットでも同じ「postMessage → ホスト → `/mcp`」だけになる。
3. **ホストが受けたメッセージをバックエンドに投げる**:
   - `tools/call` と `resources/read` は、同じオリジンの `/mcp` に `fetch` で転送する。認証は Cookie セッションで、CSRF トークンを付ける。応答は postMessage で View に返す。
   - `ui/*` はホストの中で処理する。`ui/open-link` はブラウザの遷移になり、`size-changed` は iframe の高さの調整になる。`ui/message` と `ui/update-model-context` はチャットがないので無視する。どれを受け付けるかは、`ui/initialize` の応答の `hostCapabilities` で正直に伝える。
   - 仕様が定めるホストの義務も、そのまま守る。`visibility` に `app` を含まないツールの呼び出しは拒否する。`destructiveHint` のツールはユーザーの確認を挟む。
4. **初回表示を待たせない**: SSR の時点で、View を開くツールの結果を求めておき、ページに埋め込む。View が `ui/notifications/initialized` を送ってきたら、`pwhost.js` はすぐに `tool-input` と `tool-result` を送る (仕様の順序どおり)。こうして、View が自分でデータを取りに行く往復を一回省く。
5. **更新**: `Invalidates` で指定したリソースは、MCP では `notifications/resources/updated` で知らせる。ブラウザでは、ページ本文は今の partial update / live rendering で再描画し、View の島には新しい tool result を postMessage で送り直す。購読の内部表現は一つにまとめる。

#### iframe を使う理由

View を iframe に入れず、同じ window で postMessage を受ける案も検討したが、採らない。

- iframe がないと `window.parent === window` になり、View が送ったリクエストが View 自身の listener にも届いてしまう。要求と応答を区別するには、View 側のトランスポートを差し替えるしかない。そうなると「標準の postMessage をそのまま使う」という前提が崩れる。
- iframe の sandbox (`allow-same-origin` を付けない) にすれば、View は Cookie も `/mcp` も直接触れない。**バックエンドに届く経路は、必ずホストが仕様どおりに検査した postMessage だけになる**。チャットの中と同じ安全性の模型を、ブラウザでも保てる。

その代わり、次の費用を払う。

- スクリプト View は、iframe 一つごとに読み込みの費用がかかる。一画面に何十個も置く設計には向かない。まず宣言的 View で書き、宣言では足りないまとまった UI だけをスクリプト View にする。この使い分けを guide に書く。
- 島の中身は、検索エンジンからはページ本文として扱われない。SEO に効かせたい内容は、ページ本文に SSR する (§7)。

#### インラインか iframe かは、View の種類で決める

置き方を、エンドポイントや呼び出し元で切り替えることはしない。同じ View が URL によって違う安全性の模型で動くと、テストもレビューも二重になる。どこで何が動いているのかも説明しにくくなる。置き方は **View の種類** から、ビルド時に静的に決める。

| View の種類 | 判定 | チャットの中 | ブラウザ |
| --- | --- | --- | --- |
| 宣言的 View | テンプレートと `<form server-action>` / `tool-call` 属性だけで書かれている。独自のスクリプトがない | `ui://` の iframe。フォームの送信は、フレームワークのランタイムが `tools/call` の postMessage に変える | **インライン**。ページ本文と一緒に SSR する。フォームは POST + partial update で動く |
| スクリプト View | 公式 SDK や postMessage を直接使うスクリプトを持つ | `ui://` の iframe | **iframe**。`pwhost.js` がホストを務める |
| 外部の View | 他の MCP サーバーから来た `ui://` | iframe | **iframe**。常に |

- 宣言的 View では、postMessage を使うのはフレームワークのランタイムだけで、アプリのコードには出てこない。だから、ブラウザでは iframe を使わずに済む。インラインなら SEO に効き、読み込みの費用もかからず、partial update とも素直につながる。
- スクリプト View は、postMessage の相手が親フレームにいることを前提にしている。だから、どこでも iframe に入れる。
- `pw generate` が種類を判定し、`pw check` と dev console が、各 View がどちらで描かれるかを表示する。
- 宣言的 View でも、あえて隔離したいとき (利用者が入力した HTML を描くなど) は `isolate` を付けて iframe にできる。逆方向 (スクリプト View をインラインにする) の指定は用意しない。

#### アクセシビリティツリーもエージェントのインタフェースである

画面を操作するエージェント (computer use、ブラウザに組み込まれたエージェント) の多くは、DOM そのものではなく、アクセシビリティツリーを読んで操作する。意味の通る HTML は、人間の支援技術とエージェントの両方に効く。そこで、`pw generate` と `pw check` が、ページのテンプレートを次のように検査する。

- **エラーにするもの** (`server-action` のフォームの中):
  - ラベルのない入力欄 (`<label>`、`aria-label`、`aria-labelledby` のどれもない)。
  - 名前のないボタン (`<button>` の中身が空で、`aria-label` もない)。
  - `server-action` のフォームの外に置かれた送信ボタン。
- **自動で付けるもの**:
  - 入力の検証に失敗して描き直すとき、該当する入力欄に `aria-invalid="true"` を付ける。エラーの文言を `aria-describedby` で結ぶ。フォームの先頭に `role="alert"` の要約を出す。
  - 入力スキーマの `check` タグから、`required`、`min`、`max`、`pattern`、`type` などの HTML の属性を出す。エージェントは、送信する前に制約を読める。
  - `destructiveHint` のツールを呼ぶボタンには、確認の画面へ進むことを `aria-describedby` で示す。
- **警告にするもの**: レイアウトに `<main>` や `<nav>` のランドマークがない。見出しの階層が飛んでいる。

この検査は、§4 (E) の WebMCP の宣言的な形 (フォームの属性) が標準になったときの準備にもなる。

### (D) MCP 拡張: Tasks / Skills / Events

三つの拡張は、それぞれこの設計の穴を埋める。三つとも、ディレクトリ規約 (discovered) で書けるようにする。そうすると、アプリの形は次の五つのツリーにそろう。

| ツリー | MCP 上の表現 | 役割 |
| --- | --- | --- |
| `pages/` | なし (HTML) | 人間とクローラー向けの表示 |
| `resources/` | Resource (+ 対の読み取りツール) | 読み取り |
| `tools/` | Tool (+ Tasks) | 変更 |
| `events/` | Events | 外で起きたことを知らせる |
| `skills/` | Skills | ツールの使い方を教える |

どの拡張も、クライアントが対応を宣言したときだけ使う。対応していないクライアントには、拡張なしの形で応答する。

#### Skills (`io.modelcontextprotocol/skills`): 最優先

ツールの予算 (§3.7) と相性がとても良い。

- ツールの説明は短くしておく。「どの順でどのツールを呼ぶか」という手順の知識は、Skill に書く。Skill はホストが選んで有効にするまで、コンテキストを消費しない。束ねたツールの `action` の使い分けや、業務の手順を書く場所として最適である。
- 書き方: `skills/<name>/SKILL.md` と、その補助ファイルを置く。`pw generate` は次のことをする。
  - frontmatter (`name`、`description`) を検査する。ディレクトリ名と `name` が一致しなければエラーにする。
  - 全ファイルの SHA-256 と大きさのマニフェストを作り、バイナリに埋め込む。
  - `skill://<name>/…` の `resources/read` と、`skills/list` / `skills/get` を生成する。
- **生成する参照ファイル**: 各 Skill に、そこで言及したツールの操作の一覧 (操作 ID、doc コメント、入力スキーマの要約) を `references/operations.md` として自動で添える。手順は人間が書き、ツールの正確な形は生成で最新に保つ。
- `pw check` は、`SKILL.md` が存在しない操作 ID を参照していたらエラーにする。
- これは、今リポジトリにある `skills/popcornweb-skill` (アプリを**書く**コーディングエージェント向け) とは別物である。こちらは、アプリを**使う**エージェント向けである。
- Skill の配信は、静的なファイルの配信だけで済む。実装の費用が小さいので、Phase 1 に入れる。

#### Tasks (`io.modelcontextprotocol/tasks`): 長い操作

- 仕様では、タスクにできるのは `tools/call` だけで、タスクにするかどうかはサーバーが決める。そこで、操作の `ToolOptions` に `Task: true` を付ける (または戻り値を `pw.Task[T]` にする)。Resource はタスクにしない。クライアントが Tasks を宣言していなければ、同期で実行する。同期で答えられない操作なら、`-32021` を返す。すると、対応するクライアントには `CreateTaskResult` を返し、処理を続ける。エクスポート、一括処理、外部 API 待ち、AI 処理などに使う。
- 仕様では、タスクは応答を返す前に永続化しなければならない。そこで、タスクの状態は既存のストア (`sessionstore` と同じ sqlite / postgres / mysql / redis / dynamo / firestore) に置く。サーバーレスでも、ポーリング (`tasks/get`) で動く。
- **確認を `input_required` で行う**: 実行中に人間の判断が要るとき (`destructiveHint` の確認、追加の入力) は、操作のコードが `pw.Ask(ctx, …)` を呼ぶ。同じ `pw.Ask` が、タスクでない操作では MRTR (§4 (A)) に、タスクの操作では、タスクの `input_required` と `tasks/update` の `inputResponses` になる。操作を書く人は、この違いを意識しない。
- キャンセルは協調的に行う。操作の `ctx` がキャンセルされる。
- ブラウザでは、`server-action` の送信がタスクになったら、ページはその場で「処理中」を描く。進捗は今の live rendering で更新し、完了したら `Invalidates` で再描画する。`pwhost.js` は、View からのタスクを `tasks/get` のポーリングで扱う。
- 今の `pw.Pending[T]` (非同期描画) は描画のための仕組みで、Tasks とは役割が違う。両方を残す。

#### Events (`io.modelcontextprotocol/events`): 外で起きたこと

- `events/<group>/<name>.go` に、イベントの型 (購読の引数の struct とペイロードの struct) を置く。`pw generate` が、`events/list` 用の `inputSchema` / `payloadSchema` を作る。
- イベントを出すのは、操作のコードである (`pw.Emit(ctx, orders.Created{...})`)。出したイベントは、同じトランザクションでアウトボックスの表に書く。これで、カーソル (アウトボックスの位置) による再送と、`eventId` による重複排除ができる。
- 配送の方式は、段階的に入れる。
  1. **poll** (`events/poll`): ステートレスで、サーバーレスでも動く。Claude Code が対応している。最初に入れる。
  2. **webhook**: ChatGPT が対応しているのは webhook である。そのため push より先に入れる。Standard Webhooks の署名、配送先の確認の手順、SSRF 対策 (配送先の IP の検査) が要る。この三つがそろうまでは有効にしない。
  3. **push** (`events/stream`): 長いリクエストで、今の stream 基盤を使う。サーバーレスでは使えない。
- 認可は、購読の時点と配送の時点の両方で `pw.Authorize` を通す。トークンが取り消されたら、購読を終わらせる (§5.5 の取り消し画面と連動する)。
- **`Invalidates` との関係**: `Invalidates` (画面の再描画、`notifications/resources/updated`) はペイロードのない「変わった」という知らせで、接続中の画面向けである。Events はペイロード付きで、ユーザーがいないときにエージェントが反応するためのものである。内部では、操作が出したイベントから両方を導く。
- ペイロードは、クライアントにとって信頼できない入力である (仕様の注意どおり)。そのため、ペイロードに利用者の自由記述を含むイベントには、`pw check` が注意を出す。

### (E) WebMCP: ブラウザのエージェント

**WebMCP** は、ページが JavaScript でツールを登録し、ブラウザに組み込まれたエージェントがそれを呼ぶ仕組みである ([基準線](./mcp-spec-baseline.md) §8.1)。仕様は W3C の CG の draft で、Chrome 149 と Edge 150 で origin trial になっている。ChatGPT Desktop と Opera も対応している。

これで、利用者が四種類になる。

| 利用者 | 入口 |
| --- | --- |
| MCP クライアント | `/mcp` (§4 (A)) |
| チャットの中の人間 | MCP Apps の View (§4 (B)) |
| ブラウザの人間 | ページ (§4 (C)) |
| **ブラウザのエージェント** | **ページが登録する WebMCP のツール** |

この設計では、ページがどの Resource を `load` し、どのツールを `server-action` で呼ぶかを、生成時に知っている。だから、ページを開いたときに、**そのページに関係するツールだけを自動で登録**できる。アプリを書く人の追加の手間はない。

```js
// pw generate が出す、ページごとのブート (概略)
if ("toolManager" in window) {
  const ac = new AbortController();           // ページを離れるときに abort → 登録解除
  toolManager.registerTool({
    name: "users.retire",                     // 操作 ID をそのまま使う (名前の規則は MCP と同じ)
    naturalLanguageProperties: {
      title: "退職扱いにする",
      description: "…",                        // 操作の doc コメント
      inputSchema: {/* 生成 */}, outputSchema: {/* 生成 */},
      annotations: { consequentialHint: true },  // destructive の操作
    },
    execute: (input, { signal }) => pwhost.callTool("users.retire", input, { signal }),
  }, { signal: ac.signal });
}
```

- **登録するもの**:
  - そのページが `load` している Resource の対の読み取りツール。`readOnlyHint: true` を付ける。
  - そのページの `server-action` が呼ぶ操作。`destructiveHint` の操作には `consequentialHint: true` を付ける。
  - そのページの View が使う app 専用ツールは登録しない。
  
  ページ単位の小さな集合なので、§3.7 の予算は問題にならない。束ねもしない。
- **`untrustedContentHint`**: 利用者の自由記述 (コメント、プロフィールの文章) を出力に含む Resource とツールに付ける。プロンプトインジェクションへの注意を、エージェントに伝えるためである。Resource の出力型のフィールドに `pw:"untrusted"` タグを付けると、生成時にこのヒントが伝わる。
- **実行の経路**: `execute` は、`pwhost.js` の転送と同じ道を通る。つまり、同じオリジンの `/mcp` に、Cookie と CSRF トークンを付けて `tools/call` を送る。ブラウザの人間が操作したときと同じ認可・同じ確認・同じ `Invalidates` が働き、ページも同じように再描画される。
- **確認**: WebMCP の仕様には確認の API がない。そのため、`destructiveHint` の操作を `execute` で呼んだときは、`pwhost.js` がページの中に確認のダイアログを出す。その場には人間がいるからである。人間が承認するまで、`execute` の Promise は解決しない。
- **iframe**: WebMCP は、既定ではトップレベルと同じオリジンの iframe でしか動かない。sandbox のオリジンの View (§4 (C)) からは登録しない。
- **設定**: `[webmcp] enabled = true` と、origin trial のトークン (`origin_trial_token`) を `popcornweb.toml` に書く。トークンがあれば、ページの `<head>` に `<meta http-equiv="origin-trial">` を出す。API がないブラウザでは、何もしない。
- **宣言的な形**: フォームに `toolname` / `tooldescription` を書く宣言的な形は、まだ仕様に入っていない (explainer の段階)。標準になったら、`<form server-action>` の生成に属性を足すだけで対応できる。それまでは命令的な API だけを使う。

## 5. 認証認可

### 5.1 方針: 一つの設定、一つの認可経路

MCP の認可の仕組み (OAuth 2.1 のリソースサーバー + 認可サーバー) を、ウェブアプリの認証にもそのまま使う。**ブラウザもまた、この認可サーバーの OAuth クライアントの一つ**にすぎない。ブラウザ用の別系統は作らない。

- 設定は一つ (`[auth]`)。同じ設定で、MCP サーバーとしてもウェブアプリとしても動く。
- 認可の判定はどの経路でも一箇所 (`pw.Authorize(ctx, operation)`) で行う。判定するのは、アクセストークンの `sub` とスコープである。ブラウザのリクエストも、最後はアクセストークンの検証を通る。
- 今の `auth.mode` (`oidc_only` / `passkey_only` / `jwt_only` などの択一) は廃止する。「どうやってログインするか」は、認可サーバーのログイン手段の一覧になる。「トークンをどう受け取るか」は、Bearer と Cookie の両方を常に受け付ける。

```
  MCP クライアント (Claude / ChatGPT / VS Code / エージェント)     ブラウザ
       │ OAuth 2.1 + PKCE (公開クライアント)                         │ 同じフロー (第一者の機密クライアント)
       │ Authorization: Bearer at+jwt                               │ Cookie ─▶ サーバー側でトークンに引き直す (BFF)
       ▼                                                            ▼
 ┌──────────────────────────────── Popcorn app ────────────────────────────────┐
 │ トークンの受け口 ── Bearer │ Cookie(+CSRF) ──▶ 同じ検証 ──▶ Principal + scopes │
 │                                                    └──▶ pw.Authorize(op)     │
 │ リソースサーバー: /mcp, ページ, /_tool/*                                     │
 │   /.well-known/oauth-protected-resource      (RFC 9728)                      │
 │ 認可サーバー (内蔵 / 外部):                                                  │
 │   /.well-known/oauth-authorization-server    (RFC 8414)                      │
 │   /oauth/authorize  /oauth/token  /oauth/revoke  同意画面                    │
 │   クライアント: CIMD / DCR / 第一者 (web)                                    │
 │   ログイン手段: passkey, oidc:google, oidc:entra, oauth:x … (今の plugin/auth)│
 └──────────────────────────────────────────────────────────────────────────────┘
```

### 5.2 設定

```toml
[auth]
# このアプリのリソース識別子 (RFC 8707)。アクセストークンの audience になる。
# 同じオリジンの /_r/… とページも、この audience のトークンを受ける。
resource = "https://app.example.com/mcp"   # MCP サーバーの正規の URI

# "builtin" か、外部の認可サーバーの issuer URL
authorization_server = "builtin"

# ログイン手段。上から順に画面に並ぶ。
login = ["passkey", "oidc:google"]

[auth.clients]
registration = ["cimd"]          # MCP クライアントの登録方法。CIMD が既定。DCR (非推奨) は "dcr" を足したときだけ
web = true                       # 第一者のブラウザクライアントを自動で登録する

[auth.oidc.google]
client_id = "..."
client_secret = { secret = "GOOGLE_CLIENT_SECRET" }
```

- **メタデータの必須項目**: 認可サーバーのメタデータには、`code_challenge_methods_supported: ["S256"]`、`client_id_metadata_document_supported: true`、`authorization_response_iss_parameter_supported: true` (RFC 9207) を必ず出す。ChatGPT は S256 がないサーバーに対応しない。また `iss` を返せば、固定のリダイレクト URI を使える。
- **スコープは書かない**: スコープの一覧は、操作の `ToolOptions.Scope` と Resource の `Scope` から `pw generate` が集める。同意画面に出す説明は、スコープを宣言した操作の doc コメントから作る。設定とコードで、スコープの一覧が二重になることはない。
- **ページの保護も同じ語彙で書く**: 今の `auth.protection.include` (パスの一覧) の代わりに、ページの `resource.go` にスコープを書く。ログインだけ要るページは `pw.Authenticated` と書く。

### 5.3 ブラウザは第一者クライアント (BFF)

ブラウザのログインは、MCP クライアントと同じ認可コードフローを、サーバー側で代わりに実行する。これは OAuth の「browser-based apps」BCP で言う BFF の構成である。

1. 未ログインのブラウザが保護されたページを開くと、`/auth/login?return_to=…` に送られる。
2. `/auth/login` は、第一者クライアント `web` として `/oauth/authorize` に PKCE 付きで遷移する。認可サーバーが内蔵の場合、この遷移はプロセス内で短絡してよい。HTTP の往復が増えることはない。
3. ユーザーは、MCP クライアントのときと**同じログイン画面**でログインする。第一者クライアントには、同意画面を出さない。
4. コールバックでトークンを受け取ると、サーバー側のセッション (今の `session/` と `sessionstore/`) に保存する。ブラウザには、不透明なセッション Cookie だけを返す。
5. 以降のリクエストでは、Cookie からトークンを引き直す。Bearer のリクエストと**同じ検証**を通したあと、`Principal` とスコープを作る。リフレッシュもサーバー側で行う。

- JavaScript はトークンに触れない。`pwhost.js` の `/mcp` への転送も、Cookie と CSRF トークンで行う。
- Cookie で運ぶリクエストだけ、CSRF 検証 (`pw/csrf.go`) を必須にする。Bearer のリクエストには、CSRF 検証を要らないものとする。
- サーバーレスでセッションストアを持ちたくない構成では、暗号化したトークンを Cookie に入れる方式も選べる。

### 5.4 未認証・権限不足のときの応答

判定は一箇所で行い、返し方だけをリクエストの種類で変える。

| リクエスト | 未認証 | スコープ不足 |
| --- | --- | --- |
| MCP (`/mcp`、Bearer) | `401` + `WWW-Authenticate: Bearer resource_metadata="…"` | `403` + `error="insufficient_scope", scope="…"` (step-up) |
| ブラウザの文書 (`Accept: text/html`) | `303` で `/auth/login?return_to=…` | 追加の同意を求める画面へ遷移する |
| `pwhost.js` の転送・フォームの fetch | `401` (JSON)。`pwhost.js` がログイン画面へ遷移させる | `403` (JSON)。`pwhost.js` が追加の同意を求める |

`tools/list` と `resources/list` は、トークンのスコープで見えるものに絞る。束ねたツールの `action` の候補も絞る (§3.7)。

### 5.5 同じユーザー、同じ管理画面

- チャットのホストからつないだときも、ブラウザからログインしたときも、同じ認可サーバーの同じログイン手段を通る。だから、どちらも**同じユーザー**になる。アカウントを紐付ける画面は要らない。
- ユーザーは、`/account/connections` で、自分に発行されたトークンを一覧して取り消せる。ここには、MCP クライアントへの許可とブラウザのセッションが並ぶ。この画面も、ページと app 専用ツールとして書いた普通の画面である。
- 失効は今の `jwt_only` の revocation (`jti` 単位、`sub` 単位) を引き継ぐ。ログアウトは、そのセッションのトークンを取り消すことと同じになる。

### 5.6 内蔵か外部か

**内蔵の認可サーバーを推奨する**。外部の IdP (Google、Entra、Auth0 など) は、内蔵の認可サーバーの**ログイン手段**としてつなぐ (federation)。

- 理由: MCP クライアントが必要とする機能 (CIMD または DCR、`resource` パラメータ、PKCE) を、多くの IdP はそろえていない。内蔵の認可サーバーの後ろに IdP を置けば、IdP の対応状況にかかわらず MCP が動く。スコープも、アプリの操作の単位で切れる。
- 外部の認可サーバーを直接使う構成 (`authorization_server = "https://…"`) も選べる。そのときの pw は、リソースサーバーと、ブラウザ用の第一者クライアントとしてだけ動く。`pw check` は、その認可サーバーのメタデータを読み、MCP クライアントに必要な機能が欠けていれば警告する。
- 開発中: `pw dev` は内蔵の認可サーバーを使い、ログイン手段として `contrib/devidp` をつなぐ。MCP クライアントもブラウザも、本番と同じフローで、すぐにログインできる。

### 5.7 人間の確認

`destructiveHint` の操作は、MCP では `pw.Ask` による elicitation (MRTR か Tasks の `input_required`) で確認を求める (クライアントが elicitation を宣言している場合)。宣言していなければ、ホストがアノテーションを見て出す確認に任せる。ブラウザでは確認ダイアログか確認画面を出す。どちらに確認を求めるかは、トランスポートではなくアノテーションで決める。

## 6. 今の機能の扱い

| 今 | 扱い |
| --- | --- |
| discovered routing (`page.pw.html`) | 残す。HTML の URL を決める。ページ自体は MCP には出ない。データは `load` で Resource から取る (§3.1) |
| `page.go` の `Load(w, r)` | なくす (`pw generate` が拒否する)。データは `load`、変更は `server-action`、サインインは `auth.protection`、ロールとリダイレクトは Resource の `Authorize` |
| `server-action` | 属性名は残し、`tools/` の操作を指定する形に変える。`ServerAction(fn)` と `/_action/…` はなくす |
| registered router + OpenAPI | 残す。ただし用途を、GET の補助と §3.6 の例外 (Webhook、公開 API など) に限る。`pw check` は、それ以外の POST ハンドラをエラーにする |
| `.pw.sql` / dynamo / firestore | 変更なし。操作の実装から呼ぶ |
| partial update / live / signals | ブラウザの再描画の手段として残す。その源泉は `Invalidates` と `resources/subscribe` に一本化する |
| `pw/stream.go` | Streamable HTTP と progress 通知の土台 |
| `plugin/auth` の `auth.mode` | **廃止**。`[auth]` に一本化する (§5)。passkey / OIDC / OAuth の部品と、`jwt_only` の検証と失効の実装は使い回す |
| `contrib/devidp` | 開発用の IdP。内蔵の認可サーバーのログイン手段としてつなぐ |
| `skills/popcornweb-skill`、tutorial、guide、`examples/` | 全面的に書き直す。tutorial は `tools/` の操作を書くところから始める |

## 7. 検索エンジンと AI クローラー

SEO は、AI クローラーにとっても主要なインタフェースである。この設計では、AI クローラーを **MCP を話さないエージェント** として扱う。人間向けの HTML はページが出し、構造化データは、そのページが `load` している公開の Resource (`Public: true`) が出す。

| 表現 | 対象 | 生成元 |
| --- | --- | --- |
| SSR の HTML と `<link rel="canonical">` | 検索エンジン、人間 | ページ |
| JSON-LD (`schema.org`) | 検索エンジン、AI クローラー | ページが `load` した Resource の出力型。`pw.SchemaOrg("Person")` で対応付ける。ページの `<head>` に埋め込む |
| JSON (`GET /_r/…`) | エージェント、スクリプト | Resource。ページからは `<link rel="alternate" type="application/json">` で示す |
| Markdown (`Accept: text/markdown`、または `.md` の別 URL を `<link rel="alternate">` で示す) | AI クローラー、LLM | ページが `load` した Resource の出力を、既定の書式で整形する。ページの HTML から変換するのではない |
| `sitemap.xml` | クローラー全般 | `load` を持つページと、その Resource の列挙関数 (`pw.Enumerate`) |
| `llms.txt` と MCP サーバーの案内 | AI エージェント | 公開の Resource と Tool の表 |

- 同じ URL に対して、内容交渉で表現を選ぶ。`Vary: Accept` を付けて、レンダーキャッシュとも整合させる。
- ページの HTML と、Resource の JSON / Markdown / MCP は、同じ Resource の出力から作られる。だから、「クローラーに見せる内容」と「エージェントに見せる内容」がずれない。
- 認証が必要な Resource は、どの表現でも同じ認可を通る。sitemap と llms.txt には載せない。
- クローラーの区別と制限には、既存の `internal/botdetect` と `pwratelimit` を使う。下の Web Bot Auth で、署名で身元を確かめられるクローラーを区別する。

### 7.1 利用条件の表明 (IETF AI Preferences)

`Content-Usage` で、「AI の学習に使ってよいか」「AI の利用 (回答の生成など) に使ってよいか」「検索に使ってよいか」を表明する ([基準線](./mcp-spec-baseline.md) §8.3)。

```toml
[crawler]
content_usage = "train-ai=n, search=y"     # サイト全体の既定。書かなければ何も出さない

[[crawler.content_usage_paths]]
path = "/docs/"
usage = "train-ai=y"
```

- `pw build` は、この設定から `robots.txt` に `Content-Usage:` の行を出す。ページの応答には、`Content-Usage` ヘッダーを付ける。ページの `page.go` の `Options` で、ページごとに上書きできる。
- 既定では何も出さない。どうするかはサイトの持ち主が決めることなので、`pw init` で尋ねる。
- 語彙の draft は、まだワーキンググループの合意を反映していない、と自ら書いている。そこで、設定の値は文字列のまま出力するだけにし、語彙を型に固めない。
- 仕様の言うとおり、これは安全のための仕組みではない。守らないクローラーへの対策は、Web Bot Auth と rate limit で行う。

### 7.2 クローラーとエージェントの身元 (Web Bot Auth)

User-Agent の文字列は、誰でも名乗れる。Web Bot Auth は、クローラーやエージェントが、HTTP Message Signatures (RFC 9421) でリクエストに署名する仕組みである ([基準線](./mcp-spec-baseline.md) §8.2)。

- **検証**: `internal/botdetect` に、署名の検証を足す。
  1. `Signature-Agent` の URL から `/.well-known/http-message-signatures-directory` を取り、JWKS (Ed25519) をキャッシュする。
  2. `Signature-Input` の `tag="web-bot-auth"`、`created` / `expires` (24 時間以内)、`keyid` (JWK の thumbprint) を確かめる。
  3. 署名の対象に `@authority` か `@target-uri` が含まれているかを確かめる。
  4. 署名を検証する。
  
  成功したら、`pw.Agent(ctx)` に、検証済みのエージェントの URL を載せる。
- `Signature-Agent` の書き方は、WG の draft (辞書の形) と Cloudflare の実装 (ただの文字列) で食い違っている。両方を受け付ける。
- **使い道**: 検証済みのエージェントごとに、`pwratelimit` の上限を変えたり、許可の一覧を作ったりする。署名が示すのは「どの運営者のエージェントか」だけであり、ユーザーの認可ではない。データへの認可は、これまでどおり OAuth (§5) で行う。
- **送る側にもなる**: アプリ自身も、外へ取りに行くことがある (CIMD のクライアントのメタデータ、Events の webhook の配送先の確認)。その要求に Web Bot Auth で署名し、`/.well-known/http-message-signatures-directory` で自分の公開鍵を配る。これは任意の機能とし、鍵は `[auth]` の署名鍵とは分ける。

### 7.3 schema.org と NLWeb

NLWeb (Microsoft) は、サイトの schema.org のデータを元に、自然言語の窓口 (`/ask`) と MCP の窓口 (`/mcp`) を作る仕組みである ([基準線](./mcp-spec-baseline.md) §8.4)。参照実装は Python で、標準化の団体はない。

- **NLWeb のプロトコルそのものは実装しない**。この設計の `/mcp` が、すでに同じ役目 (構造化データをエージェントに渡す) を果たしているからである。自然言語の検索窓口 (`/ask`) が欲しいアプリは、それを一つの Resource (`search{?q}`) として書けばよい。
- **取り入れるのは、前提の方である**。NLWeb が頼っているのは、schema.org の JSON-LD の質である。そこで、`pw.SchemaOrg` の対応付けを、Resource の出力型に対して次のように丁寧に行う。
  - 一覧の Resource は `ItemList` にする。各要素に `url` (そのページの canonical URL) を付ける。
  - 出力型のフィールドに `schema:"name"` のようなタグを付けると、JSON-LD の項目に対応付けられる。
  - `pw check` は、公開の Resource で schema.org の型が付いていないものを知らせる。
- NLWeb が標準化の道に乗ったら、`/ask` の互換の窓口を、Resource の上の薄いアダプタとして足すことを考える。

## 8. 開発体験 (AI 中心)

- **`pw dev` が MCP の接続 URL を出す**: 起動ログに `MCP: http://localhost:8080/mcp` と、開発用トンネルの URL を出す。Claude や ChatGPT のコネクタにそのまま登録できる。認可は devidp が自動で通す。
- **dev console に MCP Inspector を入れる**: Capability の一覧、モデルに見える `tools/list` とその推定トークン数、スキーマ、各ホストでの View のプレビュー (Claude / ChatGPT / ブラウザを並べて表示)、ツール呼び出しの履歴をまとめて見られるようにする。
- **コーディングエージェントが自分のアプリを使って検証する**: 開発中のアプリの `/mcp` を、そのアプリを書いているエージェントの MCP サーバーとして登録できる。これで「ツールを足し、呼び、結果を見る」を一つのループで回せる。`pw init` がその設定 (`.mcp.json`) も書き出す。
- **テスト**: `pwtest` に二つの視点を用意する。
  - `pwtest.Agent(t).Call("users.retire", ...)` は MCP として呼ぶ。
  - `pwtest.Browser(t).Submit(...)` はフォームとして呼ぶ。
  - 両者が同じ結果と同じ認可判定になることを、生成テストで保証する。
- **トレース (OpenTelemetry)**: エージェントのどの判断が、どのツールの呼び出しになり、どの SQL になったかを、一本のトレースで追えるようにする。OpenTelemetry の MCP の規約は、まだ Development の段階である ([基準線](./mcp-spec-baseline.md) §8.5)。そこで、規約の版を固定し、`pwobservability` の中のアダプタに閉じ込める。
  - **親の受け取り**: `/mcp` のリクエストの `params._meta` の `traceparent` / `tracestate` / `baggage` (接頭辞なし) を取り出し、MCP のサーバーのスパンの親にする。HTTP のヘッダーから来た文脈は、リンクとして付ける。
  - **スパン**: `tools/call users.write` (kind は SERVER) を作り、次の属性を付ける。
    - `mcp.method.name`、`gen_ai.operation.name=execute_tool`、`gen_ai.tool.name`、`jsonrpc.request.id`、`mcp.protocol.version`
    - `network.transport=tcp`、`network.protocol.name=http`
    - 束ねたツールでは、`gen_ai.tool.name` は公開ツールの名前 (`users.write`) になる。そこで、操作の ID を `pw.operation.id=users.retire` として別に付ける。
  - `mcp.session.id` は付けない。2026-07-28 にはセッションがないからである。
  - **Resource の読み取り**: `resources/read` のスパンを作る。URI はそのまま付けると値の種類が増えすぎるので、テンプレート (`users/{id}`) を `pw.resource.id` に付ける。
  - **入口をそろえる**: 同じ操作は、MCP・`server-action`・WebMCP・View のどこから呼ばれても、同じ名前のスパンになる。違いは `pw.surface` (`mcp` / `browser` / `webmcp` / `view`) で区別する。その下に、今の SQL のスパンが続く。
  - **エラー**: `isError: true` の結果には `error.type` を付ける。
  - **既定で記録しないもの**: ツールの引数と結果 (`gen_ai.tool.call.arguments` / `result`) は、個人情報を含みうるので、既定では記録しない。dev では記録する。
  - **dev console**: 今の dev telemetry viewer で、「エージェントの呼び出し → 操作 → SQL」を一続きに見せる。
- **説明文は型の隣に書く**: 操作の doc コメントがツールの説明になり、フィールドの doc コメントがスキーマの `description` になる。tinybind は今でもフィールドの godoc を OpenAPI の `description` にしているので、新しいタグは要らない。モデルが読む文章を、コードレビューの対象にするためである。`pw check` は、説明がないツールや `outputSchema` がないツールを警告する。

## 9. 進め方

| Phase | 内容 | 完了条件 |
| --- | --- | --- |
| 0 | 仕様の固定 (**済**: [mcp-spec-baseline.md](./mcp-spec-baseline.md))。残りは実機での確認 (基準線 §7) | 基準線の §7 の各項目に答えが出る |
| 1 | OpenTelemetry の MCP のスパン、Capability Registry、`generate.resources` / `generate.tools` のツリーの探索と Options の解析、対の読み取りツール、`GET /_r/…`、スキーマ生成、`/mcp` (認証なし、dev 限定)、`skills/` の配信 | Claude Code から `tools/call` と `resources/read` が通り、アプリの Skill を読める |
| 2 | リソースサーバー化 (RFC 9728、audience 検証)、内蔵の認可サーバー、ブラウザの BFF、`[auth]` の一本化、devidp の連携 | 同じ `[auth]` の設定のまま、Claude / ChatGPT のコネクタとブラウザの両方で同じユーザーとしてログインできる |
| 3 | View → `ui://` へのビルド、公式 SDK の上の `pwbrowser` 便利層 | 同じ View が Claude と ChatGPT の中で動く |
| 4 | WebMCP の自動登録 (§4 (E))、アクセシビリティの検査 (§4 (C))、ブラウザホスト `pwhost.js` (sandbox 用の別オリジン、iframe、postMessage → `/mcp` 転送、SSR で埋め込んだ初回データ)、`<form server-action>`、ページの `load` から Resource、`server-action` から Tool への参照 | `examples/todo` を書き直し、ブラウザとチャットの両方で同じコードで動かす |
| 4.5 | クローラー向け表現 (JSON-LD と schema.org の対応付け、Markdown、sitemap、llms.txt)、`Content-Usage`、Web Bot Auth の検証 | 公開 Resource の HTML / Markdown / MCP の内容が一致することを生成テストで確認する |
| 5 | `Invalidates` / subscribe と partial update / live の統合、Tasks (`pw.Ask` による確認を含む)、Events (poll) とアウトボックス | 一方の画面でした変更が他方に反映される。長い操作がブラウザとエージェントの両方で再開できる |
| 5.5 | Events の webhook (署名、配送先の確認、SSRF 対策)、push | ChatGPT が webhook でイベントを受け取れる |
| 6 | 古い API (`ServerAction(fn)`、`Load(w, r)`、`auth.mode`、UI 用の POST ハンドラ) の削除。docs・tutorial・skill・`examples/` の全面改訂 | 古い API への参照がリポジトリから消え、tutorial が `resources/` と `tools/` から始まる |

## 10. この設計が向かない用途

- 外部システム向けの公開 REST API が主役のサービス。この設計でも registered router で書けるが、正面玄関がツールであることの利点が薄い。
- データを持たない静的なサイト。動きはするが、ツールと Resource の仕組みはほとんど使われない。静的サイト生成器の方が素直である。

## 11. 未決事項

1. **仕様の版**: Phase 0 で固定した ([基準線](./mcp-spec-baseline.md))。残りは実機での確認である (基準線 §7)。特に、2025-11-25 の互換の層をいつまで持つか。
2. **Resource の URI**: `https://<origin>/_r/…` にする。仕様では、`https://` はクライアントが直接取りに行ける場合だけ使う。そのため、`/_r/…` は `/mcp` と同じアクセストークンで `GET` できるようにして、直接取りに行ける状態を保証する。残る問題は、`/mcp` の audience のトークンを `/_r/…` でも受けることを、仕様の「自分宛てのトークンだけを受ける」とどう整合させるかである。同じオリジンの同じリソースサーバーとして扱う案が有力である。
3. **ステートレス性**: 2026-07-28 で解消した。`/mcp` はステートレスで、確認は MRTR の `requestState` で行う。状態が要るのは、Tasks (ストアに保存) と、`subscriptions/listen` / Events の push (長い接続) だけである。サーバーレスでは、後の二つを宣言しない。
4. **View のバンドル**: ブラウザでは SSR の HTML と同じテンプレートを使う。チャット向けには自己完結した HTML にする。両者でスタイル (Tailwind の出力) を二重に持たないための仕組み。
5. **`load` の引数**: パスとクエリ以外 (Cookie にある表示設定、ログイン中のユーザー自身の ID など) を `load` の引数に渡す書き方。ユーザー ID は `ctx` から操作の中で取るのを基本にするか。
6. **マルチテナント**: 一人のユーザーが複数のテナントに属するとき、トークンとツールの一覧をテナントごとに分けるか。
7. **ツリーの粒度**: 2026-07-28 でツールの名前にドットを使えるようになったので、`users.retire` の形にした。ディレクトリが深いとき (`tools/admin/users/retire.go` → `admin.users.retire`) に、128 文字の上限と束ね方 (どの階層で束ねるか) をどう決めるか。
8. **ツールのオプションの書き方**: `<関数名>Options` 変数を名前で対応させる案にしたが、関数の doc コメントの指示子 (`//pw:tool destructive`) の方が読みやすいという考え方もある。
9. **束ねたスキーマの互換性**: `args` の `anyOf` を、各ホストとモデルがどこまで正しく扱うか。OpenAI の strict モードには、スキーマの書き方の制約がある。Phase 0 で、Claude・ChatGPT・VS Code・Codex のそれぞれで試す。
10. **View トークン**: app 専用ツールと署名付き URL で足りない用途が実際に出てくるか。出てきたら、grant への紐付けと DPoP で設計する (§2.1)。署名付き URL のためにも、ホストが View の通信をどこまで許すか (CSP の `connectDomains`、画像なら `resourceDomains`) を、ホストごとに Phase 0 で確かめる。

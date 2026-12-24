# 実装計画: MCP ファーストの Popcorn Web

Status: Draft (2026-12-22)
関連: [設計](./mcp-first-architecture.md)、[仕様の基準線](./mcp-spec-baseline.md)

## 1. 前提

### 1.1 コードのどこに手が入るか

実装を左右する事実は三つある。

1. **型の解析とテンプレートのコンパイラは、このリポジトリにない**。`.pw.html` の parser・型検査・呼び出し箇所の解析 (`pw.Parse[T]` など)・JSON のコーデック・OpenAPI の生成は、上流の `github.com/shibukawa/tinybind-go` (v0.6.0) にある。
   - このリポジトリの `internal/pwgen/options.go` は、呼び出しの型 (`generator.NewCallRegistry()`) を宣言しているだけである。
   - `internal/pwcli/generate.go` は、tinybind の `generator` を目的 (purpose) ごとに呼び分けている。
   - したがって、新しい構文 (`load`、ツールを指す `server-action`) と、新しい呼び出しの型は、**上流への依頼**になる。依頼は、今までと同じく `docs/tinybind-go-*-request.md` に書く。
2. **トランスポートが二つある**。net/http (`pw`) と fasthttp (`pwfast`) である。
   - アプリのコードは、`internal/pwgen/transport.go: FastTransform` で fasthttp 版に書き換わる。
   - フレームワーク側の入口 (`pw/middleware_runtime.go: documentationEndpoints` と `pwfast/lifecycle.go: DocumentationEndpoints`) と、実行時の補助は、二回書く必要がある。
   - これを避けるため、MCP の中核は `pwruntime` と同じく**トランスポートに依存しない形**で書く。二つのトランスポートには、薄い接続だけを置く (`plugin/auth` の `Exchange` と同じやり方)。
3. **再利用できる部品が多い**。
   - 開発用の OpenID Provider (`contrib/devidp`): 認可エンドポイント、トークン、PKCE、JWKS、署名。
   - 一回だけ使う状態のストア (`authstate.Store[T]`): sqlite / postgres / mysql / redis / dynamo / firestore。
   - JWT (`contrib/jwt`)、Bearer の検証 (`plugin/auth/jwtverify.go`)、トレース (`pw/trace.go`、`pwruntime/querylog.go`)、パスの探索 (`routetree`)。

### 1.2 進め方の原則

- **危険の大きいものを先に確かめる**。ホストの実機の挙動 (基準線 §7) 次第で、設計 (§3.6 の app 専用ツール、§3.7 の束ね方) が変わる。そこで、最初のマイルストーンの中で、手書きの最小の MCP サーバーを使って先に測る。
- **縦に細く通す**。全部の層を少しずつ作り、早い段階で「Claude Code から `pw dev` のアプリのツールを呼べる」状態にする。
- **古い API は、置き換えた PR の中で消す**。後方互換を持たないので、新旧の二重の保守はしない (`ServerAction` と `Load(w, r)` は M3 で、`auth.mode` は M2 で消す)。
- **上流の依頼は、早く・小さく出す**。tinybind の変更の待ち時間が、全体の律速になりやすい。

## 2. 作業の流れ (workstream)

| ID | 流れ | 主な場所 | 上流への依存 |
| --- | --- | --- | --- |
| W1 | MCP プロトコルの中核 | 新しい `pwmcp/` (トランスポートに依存しない)、`pw` / `pwfast` への接続 | なし |
| W2 | Capability の実行時 (登録表、ディスパッチ、束ね、認可の口) | `pwruntime/capability*.go`、`pw` の公開 API | なし |
| W3 | 生成器 (`resources/` と `tools/` の探索、検証、登録表の生成) | `internal/pwcli/project.go`、`generate.go`、新しい `internal/pwgen/capability/` | **U1** |
| W4 | ページとの統合 (`load`、ツールを指す `server-action`) | `internal/pwgen/pages.go`、`pw/action.go`、`pwruntime/pageactions.go` | **U2**、U4 |
| W5 | 認証認可 (`[auth]` の一本化、リソースサーバー、内蔵の認可サーバー、BFF) | `plugin/auth`、新しい `plugin/oauthserver`、`contrib/devidp` から部品を移す | なし |
| W6 | View と MCP Apps (`ui://` のビルド、`pwbrowser`、`pwhost.js`、sandbox のオリジン) | `pwbrowser/`、`internal/pwcli` (ビルド)、`pwruntime` | U2 (宣言的 View) |
| W7 | 拡張 (Skills、Tasks、Events) | `pwmcp/ext/*`、`authstate` 系のストア | なし |
| W8 | ウェブの標準 (WebMCP、アクセシビリティ、クローラー、OpenTelemetry) | `pwbrowser/`、`internal/botdetect`、`pwobservability` | U3 (アクセシビリティの検査) |
| W9 | 開発体験と文書 (`pw dev`、dev console、`pwtest`、`pw init`、skill、tutorial、examples) | `internal/pwcli`、`pwtest`、`website/`、`skills/` | なし |

### 2.1 上流 (tinybind-go) への依頼

| ID | 依頼 | 使う場所 | 必要になる時期 |
| --- | --- | --- | --- |
| **U1** (**済**: tinybind-go v0.6.1) | **型の成果物の API**: 名前付きの型 (操作の入力と出力) を渡すと、次のものを返す。<br>・jsonbind のコーデック<br>・JSON Schema 2020-12 (`check` / `enum` / `default` タグと、フィールドの doc コメントを反映)<br>・JSON オブジェクトから入力 struct への、検証付きの bind (MCP の `arguments` 用)<br>・フォームから入力 struct への bind (今の httpbind を流用)<br>呼び出し箇所の解析ではなく、型を直接指定する形にする。 | W3 | M1 |
| **U2** | **テンプレート言語の拡張**:<br>・`import` (別のパッケージの参照)<br>・`load <名前> = <pkg>.<Name>(<引数>)`<br>・`server-action="<操作 ID>"` (別のパッケージの操作を指し、入力スキーマとフォームのフィールドを照合する)<br>・`external` を同じパッケージの純粋な関数に限るモード<br>・ページの「参照している Resource / Tool の一覧」をメタデータとして出すこと | W4、W6、W8 (WebMCP) | M3 |
| U3 | フォームの検査と属性の生成: `check` タグから HTML の属性を出す。ラベルのない入力欄と名前のないボタンを検出する。検証エラーの描き直しで `aria-*` を付ける | W8 | M6 |
| U4 | routetree: ページの Resource の参照から、`Invalidates` の対象 (ページのパス) を解決する | W4、W5 | M3 |

U1 は、tinybind-go v0.6.1 として出た (2026-12-23)。依頼からの変更点と、それを受けたこちらの判断は次のとおり。

- **成果物の種類**: コーデック、フォームの binder、`BindObject<Type>` は、型を宣言したファイルの通常の `ArtifactBinding` に入る。独立の成果物になったのはスキーマ (`ArtifactTypeSchema`、`const <Type>Schema`) だけである。→ `generationPurposes.keeps` で、`resources` / `tools` の目的に `ArtifactBinding` と `ArtifactTypeSchema` を残す。
- **名前**: `generator.ObjectBindFuncName` と `generator.SchemaConstName` で決まる。→ 登録表の生成器は、名前を自分で組み立てずに、この関数を使う。
- **`BindObject` は `path` / `query` などのフィールドを拒む**。→ Resource の入力を `input` タグで書き、値を JSON オブジェクトに集めてから bind する形にした (設計 §3.2)。追加の依頼は要らない。
- **スキーマは向きで一つに決まる**。入力は binder が読む名前で、出力は encoder が書く名前で描かれる。両方で読みが食い違う型は拒まれる。
- **`GeneratePackage` は `Types` を拒む**。→ `pw generate` が使っている `GenerateArtifactsWithRoutes` が `Types` を受けるかを確かめる。受けなければ、`Options.TypeRequests` を使う。



## 3. マイルストーン

各マイルストーンは、**外から観察できる完了条件**で区切る。並べた順は依存の順である。M2 と M3 は並行できる。

### M0: 実機での確認 (spike) — 設計の分岐点をつぶす

手書きの最小の MCP サーバー (Go、`examples/` の外の使い捨て) を、2026-07-28 と 2025-11-25 の両方で話せるように作る。これを開発用のトンネルで公開し、各ホストで測る。

- [ ] Claude、ChatGPT、VS Code、Codex、Claude Code が、どちらの版を話すか (基準線 §7-4)
- [ ] 束ねたツール (`users.write` の `{action, args}` + `anyOf`) を、各モデルが正しく使えるか (§7-3)
- [ ] 手書きの `ui://` の View から、`readOnlyHint: false` の app 専用ツールを呼んだときに、確認がどの粒度で出るか (§7-2)
- [ ] ChatGPT が `size-changed`、`open-link`、`request-display-mode` を中継するか (§7-1)

**完了条件**: 結果を基準線 §7 に書き込み、それに合わせて設計を直す。たとえば、確認が重ければ §3.6 の `viewState` の方針にし、束ねが通らなければ §3.7 の既定を変える。

### M1: MCP の縦の一本 (設計の Phase 1)

| 作業 | 内容 |
| --- | --- |
| W1 | `pwmcp`:<br>・JSON-RPC 2.0 の枠組み<br>・`_meta` の版と能力の読み取り<br>・`server/discover`、`tools/list|call`、`resources/list|templates/list|read`<br>・エラーの符号 (`-32602`、`-32021`、`-32022`、`-32020`)<br>・ヘッダーの照合、`Origin` の検証<br>・2025-11-25 の互換 (`initialize` の最小限)<br>・コーデックは U1 か手書き。TinyGo でリフレクションを使わない |
| W1 | `POST /mcp` を `documentationEndpoints` と `pwfast.DocumentationEndpoints` に足す |
| W2 | `pwruntime` の Capability の登録表、ディスパッチ、`pw.ToolResult[T]` (Structured / Text / Meta)、`Visibility`、スコープの口 (M1 では常に許可) |
| W3 | `generate.resources` / `generate.tools` の目的を足す。<br>・`generationScope`、`generatePurposes` (`optional: true`)、`generationPurposes.keeps`、`splitByAnalysis` (ページより前の段) を変える<br>・探索の規則: ファイル名 = 関数名、ツリーの中の対応しない exported 関数はエラー、`<Name>Options` / `<Name>URI` を定数として解析<br>・`capabilities_pw_gen.go` の生成<br>・`dist/routes.json` への載せ方 |
| W2/W3 | Resource の対の読み取りツール、束ね (`tier`、`none`)、`pw check` の予算 (数と推定トークン数) |
| W7 | Skills: `skills/` の検査、マニフェスト (SHA-256)、`skills/list|get`、`skill://` の `resources/read` |
| W8 | OpenTelemetry: `_meta.traceparent` を親にした MCP のサーバーのスパン、`pw.operation.id`、`pw.surface` |
| W9 | `pw dev` の起動ログに MCP の URL を出す。`pwtest.Agent(t)` (自前の最小のクライアント) |

**完了条件**:
- 新しい fixture (`internal/capfixture`: `resources/`、`tools/`、`skills/`) の生成物が、golden テスト (`-update` の仕組み) で固定されている。
- net/http と fasthttp の両方の harness (`testutil` / `fasttestutil`) で、同じ MCP の表のテストが通る。
- Claude Code から `pw dev` のアプリに接続し、Resource の読み取り、束ねたツールの呼び出し、Skill の取得ができる (認証なし、dev 限定)。
- TinyGo のビルドが通る。

### M2: 認証認可 (設計の Phase 2)

| 作業 | 内容 |
| --- | --- |
| W5 | `[auth]` の一本化: `auth.mode` を消し、`login = [...]` と `authorization_server` にする。`configbind_gen.go` は生成し直す |
| W5 | リソースサーバー:<br>・`/.well-known/oauth-protected-resource`<br>・`WWW-Authenticate` の `resource_metadata` / `insufficient_scope`<br>・audience = 正規の URI (`…/mcp`)<br>・スコープを Capability 表から集め、`pw.Authorize` を一箇所に置く<br>・一覧をスコープで絞る |
| W5 | `plugin/oauthserver` (内蔵の認可サーバー):<br>・`devidp` の authorize / token / PKCE / JWKS / 署名を、本番用に作り直す (状態は `authstate` 系の永続ストア、鍵の回転)<br>・RFC 8414 のメタデータ (S256、CIMD、`iss`)<br>・CIMD の取得 (SSRF 対策: 宛先の IP の検査)<br>・リフレッシュの回転、取り消し<br>・同意画面 (ページとして書く) |
| W5 | ブラウザの BFF: `/auth/login` → 内蔵の認可サーバー (プロセス内で短絡) → コールバック → セッションにトークン → Cookie から引き直して同じ検証<br>・CSRF は Cookie の経路だけ |
| W5 | `/account/connections` (許可の一覧と取り消し)。`devidp` は内蔵の認可サーバーのログイン手段として接続する |
| W1 | MRTR: `pw.Ask` → `input_required` + `requestState` (AEAD)。破壊的な操作の確認 |

**完了条件**:
- 同じ `[auth]` の設定のまま、Claude と ChatGPT のコネクタ (開発用のトンネル経由) とブラウザが、同じユーザーとしてログインでき、同じスコープの判定を受ける。
- 内蔵の認可サーバーの脅威モデルの文書があり、レビューが済んでいる。
- `plugin/auth` の e2e (`authfaste2e` など) が、新しい形で通る。

### M3: ページとの統合 (設計の Phase 4 の前半) — M2 と並行できる

| 作業 | 内容 |
| --- | --- |
| W4 | U2 を取り込む。ページの `load` (Resource だけ、並行実行、エラーから HTTP の状態への対応付け)、`server-action` (操作 ID → `tools/call` と同じディスパッチ → PRG / partial update) |
| W4 | `page.go` の `Load(w, r)`、`ServerAction(fn)`、`/_action/<hash>/…` を**消す** (済: #30、#35)。`Guard` は設けない (§3.1。Resource の `Authorize` で足りる) |
| W4 | `Invalidates` (U4) → partial update による再描画 |
| W4 | `GET /_r/…` (Resource の JSON)、`POST /_tool/…`、`pw.PartialOf` の部分集合の照合 |

**完了条件**: `examples/todo` を `resources/`・`tools/`・`pages/` で書き直し、ブラウザ (スクリプトなし、partial update あり) と Claude Code の両方で、同じコードで動く。

### M4: View とブラウザホスト (設計の Phase 3 と 4 の後半)

| 作業 | 内容 |
| --- | --- |
| W6 | View → `ui://` の自己完結した HTML へのビルド (Tailwind の出力を埋め込む)、`_meta.ui` (csp、domain、prefersBorder)、ツールの `resourceUri` |
| W6 | `pwbrowser` を作り直す: 公式 SDK (`@modelcontextprotocol/ext-apps`) の上の薄い便利層。宣言的 View では、フォーム → `tools/call` の postMessage |
| W6 | `pwhost.js`: MCP Apps のホストの実装 (メッセージの順序、`hostCapabilities`、`visibility` の強制、確認)、`/mcp` への転送 |
| W6 | sandbox のオリジン (`[ui] sandbox_origin`、`pw dev` では別のポート)、宣言的 View とスクリプト View の判定 (`pw check` に表示) |

**完了条件**: 同じ View が、Claude、ChatGPT、ブラウザ (`pwhost.js`) の三か所で動く。宣言的 View は、ブラウザではインラインで描かれる。

### M5: 拡張 (設計の Phase 5)

- Tasks: `Task: true`、ストア (`authstate` 系の engine を流用)、`tasks/get|update|cancel`、`pw.Ask` のタスク版、ブラウザでの「処理中」の表示。
- Events:
  - `events/` の探索 (W3 と同じ規則)
  - `pw.Emit` とアウトボックス (`.pw.sql` の表と同じトランザクション)
  - `events/poll`
  - webhook (Standard Webhooks の署名、配送先の確認、SSRF 対策)
  - push は最後
- `Invalidates` と Events の内部表現を一つにまとめる。`subscriptions/listen` (長い接続が使える構成だけ)。

**完了条件**: 長い操作を、ブラウザとエージェントの両方で再開できる。Claude Code (poll) と ChatGPT (webhook) が、イベントを受け取れる。

### M6: ウェブの標準

- WebMCP: U2 のページのメタデータから、ページごとのブートを生成する。origin trial のトークン、`consequentialHint` / `untrustedContentHint`、`pwhost.js` の確認のダイアログ。
- アクセシビリティ: U3 を取り込み、`pw check` の検査に入れる。
- クローラー:
  - JSON-LD と schema.org の対応付け (`ItemList`、`schema:` タグ)
  - Markdown の表現、`sitemap.xml`、`llms.txt`
  - `Content-Usage` (robots.txt とヘッダー)
  - Web Bot Auth の検証 (`internal/botdetect`。`Signature-Agent` の二つの書き方を両方受け付ける)

**完了条件**: Chrome の origin trial で、ページのツールがテスト用の拡張機能から呼べる。公開の Resource の HTML / Markdown / JSON / MCP の内容が一致することを、生成テストで確かめている。

### M7: 仕上げ (設計の Phase 6)

- dev console の MCP Inspector (`tools/list` の見え方、推定トークン数、ホストごとの View のプレビュー、呼び出しの履歴)。
- `pwtest.Browser(t)` と `pwtest.Agent(t)` が同じ結果になることの生成テスト。
- `pw init` の新しいプリセット (`.mcp.json` も書き出す)。
- `skills/popcornweb-skill`、tutorial、guide、`examples/` の全面改訂 (docs-quality の skill に従う、英語と日本語)。
- 2025-11-25 の互換の層を残すかどうかの判断 (M0 の結果と、その後のクライアントの移行状況による)。

## 4. PR の切り方 (M1〜M3)

進み具合 (2026-12-23): #1 は未着手 (実機が要る)。#2 は済 (U1 は上流で実装、v0.6.1)。#3・#4 は #15、#5 は #17、#6 はこの計画の次の PR で入った。CI は #16 で入った。

進み具合 (2026-12-24): #7〜#10 と #12・#13 は入った (内蔵の認可サーバー、jti の失効、鍵のローテーション、レート制限、ID-JAG、E2E のテスト)。U2 は tinybind v0.6.2、ページの POST の登録 (U5: `RegistryRoute.Operations` と `Symbols.DispatchOperations`) は v0.6.3 で上流に入った。`external live` を context の禁止から外すこと (U6) は v0.6.4 で入った。#16 は、`load`、操作 ID の `server-action`、フォームと入力の照合、`pw.ServerAction` とページのハンドラーの server function の削除までを入れた。ページの `Load(w, r)` の削除は、`examples/auction` の書き直しと合わせて #18 に回す。

一つの PR を、一つの観察できる変化にする。

| # | PR | 依存 |
| --- | --- | --- |
| 1 | M0 の spike の結果を、基準線 §7 と設計に書き込む (コードは使い捨てなので入れない) | — |
| 2 | tinybind への依頼 U1 の文書 | — |
| 3 | `pwmcp`: JSON-RPC の枠組み、`_meta`、エラー、`server/discover` (手書きのコーデック)。表のテスト | — |
| 4 | `pwruntime` の Capability の登録表とディスパッチ。`pwmcp` の `tools/*` / `resources/*` | 3 |
| 5 | `POST /mcp` を net/http と fasthttp に接続する。`Origin` の検証とヘッダーの照合 | 4 |
| 6 | 生成器: `generate.resources` / `generate.tools` の探索と検証。`capabilities_pw_gen.go`。`internal/capfixture` の golden | 4、U1 (仮の実装で先行) |
| 7 | 対の読み取りツール、束ね、`pw check` の予算 | 6 |
| 8 | Skills | 3 |
| 9 | OpenTelemetry の MCP のスパン | 5 |
| 10 | `pw dev` の MCP の URL、`pwtest.Agent` | 5 |
| 11 | tinybind への依頼 U2 / U4 の文書 | — (M1 のうちに出す) |
| 12 | `[auth]` の一本化とリソースサーバー (`auth.mode` を消す) | 5 |
| 13 | `plugin/oauthserver` (+ 脅威モデルの文書) | 12 |
| 14 | ブラウザの BFF と `/account/connections` | 13 |
| 15 | MRTR と `pw.Ask` | 5 |
| 16 | ページの `load` / `server-action` (U2)。古い `ServerAction` / `Load` を消す | 6、U2 |
| 17 | `/_r/…`、`/_tool/…`、`pw.PartialOf` | 16 |
| 18 | `examples/todo` の書き直し | 16、17 |

## 5. テストの方針

- **プロトコル**: `pwmcp` は、リクエストと応答の組を並べた表のテストで固める。仕様の MUST の一つ一つに、テストを一つずつ対応させる (基準線の節番号をテスト名に入れる)。
- **二つのトランスポート**: 同じ表を、`testutil.NewHarness` (net/http) と `fasttestutil.NewHarness` (fasthttp) の両方に流す。
- **生成器**: `internal/capfixture` を golden で固定する (`pagesfixture` と同じ `-update` の仕組み)。探索の規則の違反 (対応しない exported 関数、関数の形の違い、存在しない操作 ID) は、temp dir のプロジェクトのテスト (`generate_test.go` の形) で一つずつ確かめる。
- **相互運用**: CI に、公式の MCP の SDK (TypeScript か Go) をクライアントにした結合テストの job を置く。SDK が 2026-07-28 に対応しているかは、M0 で確かめる。対応していなければ、互換の層 (2025-11-25) でつなぐ。
- **TinyGo**: `examples/todo` と `internal/capfixture` を、TinyGo でもビルドする job を置く。`pwmcp` と `plugin/oauthserver` が使う暗号 (AEAD、Ed25519、SHA-256) が TinyGo で動くかは、M1 の最初に確かめる。
- **実機**: M0 の spike の手順を `scripts/` に残す。ホストの仕様が変わったら、同じ手順で測り直せるようにする。

## 6. 危険と対策

| 危険 | 影響 | 対策 |
| --- | --- | --- |
| 上流 (tinybind) の変更待ち | M1 (U1) と M3 (U2) が止まる | 依頼を早く小さく出す。U1 の前は、自前の go/ast と手書きのコーデックで仮に進める |
| 仕様の変化 (MCP Apps の draft、2026-07-28 の普及の遅れ) | 実装のやり直し | ホスト別の差はアダプタに閉じ込める。M0 で版の普及を測り、互換の層の寿命を決める |
| ホストの確認が重く、app 専用ツールが使い物にならない | §3.6 の方針の変更 | M0 で最初に測る。重ければ、`viewState` にまとめる方針に切り替える |
| 内蔵の認可サーバーの安全性 | 認証の事故 | 脅威モデルの文書とレビューを M2 の完了条件にする。`devidp` のコードを本番に持ち込むときは、全関数を見直す |
| sandbox のオリジンの運用 (二つ目のホスト名と証明書) | 導入の手間、サーバーレスでの配備 | 宣言的 View を既定にし、sandbox のオリジンはスクリプト View を使うときだけ要るようにする。`pw build` が配備の設定の雛形を出す |
| fasthttp との二重の実装 | 工数が倍になる | 中核を `pwruntime` / `pwmcp` に置き、トランスポートには薄い接続だけを置く |
| TinyGo の制約 (暗号、リフレクション) | TinyGo のビルドが壊れる | M1 の最初に確かめる。CI に TinyGo のビルドの job を置く |

## 7. 最初の一歩

1. M0 の spike を作り、実機で測る (PR #1 の材料)。
2. 並行して、U1 の依頼の文書を書く (PR #2)。
3. `pwmcp` の枠組み (PR #3) から実装を始める。

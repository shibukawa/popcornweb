# Phase 0: 仕様の基準線

Status: 調査結果 (2026-12-22)
関連: [mcp-first-architecture.md](./mcp-first-architecture.md)

この文書は、MCP ファースト設計 (以下「設計」) が対象にする仕様の版を固定する。各仕様について、設計に効く事実と、それを受けた判断を記録する。出典は各節の末尾に置いた。**[未確認]** は、ページを読めなかったか、要約でしか読めなかった箇所である。

## 0. 結論

| 対象 | 基準にする版 | 状態 |
| --- | --- | --- |
| MCP 本体 | **2026-07-28** (主)。2025-11-25 は互換として受ける | 仕様の索引で現行の版。状態と公開日は明記されていない |
| MCP Apps (`io.modelcontextprotocol/ui`) | **2026-01-26** (Stable)。draft の一部 (§2.4) を先取りする | Stable |
| Tasks (`io.modelcontextprotocol/tasks`) | 2026-07-28 | ext-tasks の README で Stable |
| Skills (`io.modelcontextprotocol/skills`) | `specification/beta` | SEP-2640 は Final。仕様は beta |
| Events (`io.modelcontextprotocol/events`) | `specification/beta` | SEP-3415 は Final。拡張は Beta |

設計を大きく変える事実は、次の五つである。

1. **MCP 本体 2026-07-28 はステートレスになった**。`initialize` と `Mcp-Session-Id` と GET のストリームがなくなった。能力の宣言は、リクエストごとに `_meta` で送られる。サーバーからクライアントへのリクエスト (elicitation など) は、MRTR (`resultType: "input_required"` + `requestState`) になった。→ サーバーレスと TinyGo に向いている。設計 §4 (A) を書き直した。
2. **MCP Apps のウェブのホストは、View を別オリジンの iframe に入れなければならない** (`allow-scripts allow-same-origin`)。→ 同梱のブラウザホスト (`pwhost.js`) には、**sandbox 用の別オリジン**が要る。`srcdoc` の案は捨てた。
3. **MCP Apps の draft は、ホストに「`readOnlyHint: false` のツールを View から呼ぶときは確認を求める」よう勧めている**。→ app 専用の細かい更新ツールが、毎回確認を求められるかもしれない。実機で確かめる必要がある (§5)。
4. **DCR は非推奨になり、CIMD が優先になった**。ChatGPT も CIMD を推している。PKCE の `S256` と RFC 9207 の `iss` も、事実上必須である。→ 内蔵の認可サーバーは、CIMD を既定にする。
5. **Events は、クライアントによって配送の方式が違う**。Claude Code は poll / push、ChatGPT は webhook である。→ 「webhook は最後」という順序を見直した。

## 1. MCP 本体 2026-07-28

### 1.1 主な変更 (2025-11-25 から)

- プロトコルのセッションと `Mcp-Session-Id` を廃止した。一覧の結果は、接続ごとには変わらない。
- `initialize` / `notifications/initialized` を廃止した。どのリクエストも、`_meta` に版と能力を持つ。
- `server/discover` を追加した。サーバーは**必ず実装する**。
- HTTP の GET ストリームと `resources/subscribe` / `unsubscribe` を廃止し、`subscriptions/listen` に置き換えた。
- `ping`、`logging/setLevel`、`notifications/roots/list_changed` を廃止した。
- Tasks を本体から拡張に移した。
- サーバーから始めるリクエストを廃止し、MRTR に置き換えた。すべての結果は `resultType` を持つ。
- SSE の再開 (`Last-Event-ID`) を廃止した。
- 一覧と読み取りの結果に、`ttlMs` と `cacheScope` を足した。
- not found のエラーは `-32602` に変わった (`-32002` から)。
- RFC 9207 の `iss` の検証を足した。
- DCR を非推奨にし、Client ID Metadata Documents (CIMD) を優先にした。
- `inputSchema` / `outputSchema` で、JSON Schema 2020-12 のどのキーワードも使えるようになった。
- 非推奨: Roots、Sampling、Logging、HTTP+SSE、DCR。

### 1.2 ライフサイクルと能力

- どのリクエストの `params._meta` にも、次のものが入る。
  - `io.modelcontextprotocol/protocolVersion` (必須)
  - `io.modelcontextprotocol/clientCapabilities` (必須)
  - `io.modelcontextprotocol/clientInfo` (SHOULD)
  
  必須のものが欠けていたら、`-32602` / HTTP 400 を返す。
- サーバーは、クライアントが宣言しなかった能力に頼ってはならない。必要な能力がなければ、`-32021` (`MissingRequiredClientCapabilityError`) で、`data.requiredCapabilities` を付けて返す。
- 版の交渉はない。サーバーは、リクエストごとに受けるか拒むかを決める。拒むときは `-32022` で、`data.supported` を付ける。
- `server/discover` の結果には、`supportedVersions`、`capabilities` (`extensions` を含む)、`serverInfo`、`ttlMs`、`cacheScope` が入る。
- 古いクライアントとの見分け方: クライアントは、まず新しい形のリクエストを送る。サーバーが新しい形のエラー本文付きの 400 を返したら、新しい版のサーバーだと判断する。そうでなければ `initialize` に戻る。
- **[未確認]** `server/discover` の専用ページとスキーマ。

### 1.3 トランスポート (Streamable HTTP)

- エンドポイントは一つで、**POST だけ**を受ける。GET と DELETE には 405 を返す。`Mcp-Session-Id` は無視し、発行しない。
- 応答は `application/json` か `text/event-stream` である。SSE は、そのリクエストの中だけのストリームで、進捗の通知を流せる。
- 前のリクエストの状態を、次のリクエストに持ち越してはならない。呼び出しをまたぐ状態は、引数の識別子で渡す。
- 必須のヘッダー:
  - `MCP-Protocol-Version`
  - `Mcp-Method`
  - `Mcp-Name` (`tools/call`、`resources/read`、`prompts/get`)
  - `x-mcp-header` の付いたツールの引数は、`Mcp-Param-{Name}` にも写す。
  
  ヘッダーと本文が一致しなければ、`-32020` を返す。
- **`Origin` を検証し、不正なら 403 を返すこと** (MUST)。
- キャンセルは、SSE の応答のストリームを閉じることで行う。
- `subscriptions/listen` は、`toolsListChanged`、`resourcesListChanged`、`resourceSubscriptions` (URI の一覧) などを指定して張る、長いストリームである。最初に `notifications/subscriptions/acknowledged` を送る。再送の仕組みは書かれていない。

### 1.4 ツール

- 名前は 1〜128 文字で、`A-Z a-z 0-9 _ - .` を使える。**ドットを使ってよい**。
- 引数のないツールでも、`inputSchema` は必須である (`{"type":"object","additionalProperties":false}`)。
- `outputSchema` があれば、`structuredContent` はそれに従う。互換のため、同じ JSON をテキストでも返す (SHOULD)。
- 実行時のエラーは `isError: true` で返す。プロトコルのエラーは JSON-RPC のエラーで返す。
- ツールの一覧は、接続ごとに変えてはならない。**認証情報によって変えるのはよい**。
- `tools/call` は `input_required` (MRTR) を返せる。再試行のリクエストには、新しい `id`、`inputResponses`、`requestState` が入る。
- **[未確認]** アノテーションの一覧と既定値は、このページでは読めなかった。2025-11-25 の既定は `destructiveHint: true`、`readOnlyHint: false` である。設計はこの既定を前提にしている。

### 1.5 リソース

- テンプレートは RFC 6570 である。
- `https://` のスキームは、「**クライアントが自分で直接取りに行ける場合にだけ**」使う (SHOULD)。
- 更新の通知は、`subscriptions/listen` の `resourceSubscriptions` で受ける。
- 見つからないときは `-32602` を返す。空の `contents` で代用してはならない。
- `resources/read` も `input_required` を返せる。

### 1.6 Elicitation

- `form` と `url` の二つのモードがある。`form` で使えるのは、平らなオブジェクト (文字列、数値、真偽値、enum、複数選択の enum) だけである。
- パスワード・API キー・トークンを `form` で求めてはならない。`url` を使う。
- `tools/call` / `resources/read` / `prompts/get` の中から、`InputRequiredResult` として返せる。状態は `requestState` に入れてクライアントに持たせる。サーバーは `requestState` を検証しなければならない。
- 応答は `accept` / `decline` / `cancel` である。

### 1.7 認可

- 対象の仕様: OAuth 2.1、RFC 6750 / 8414 / 7591 / 8707 / 9728 / 9207、CIMD、OIDC Discovery。
- MCP サーバーは RFC 9728 を実装する (MUST)。認可サーバーは、RFC 8414 か OIDC Discovery の少なくとも一つを実装する。
- クライアント登録は、CIMD・事前登録・DCR のどれかで行う。DCR は非推奨である。**[未確認]** 優先順のページ。
- 401 のときは `WWW-Authenticate: Bearer resource_metadata="…", scope="…"` を返す。
- スコープが足りないときは、403 で `error="insufficient_scope"`、`scope`、`resource_metadata` を返す。クライアントは、前に要求したスコープとこのスコープを合わせて、数回まで再試行する。
- RFC 8707 の `resource` は、**MCP サーバーの正規の URI** (例 `https://mcp.example.com/mcp`) である。認可のリクエストとトークンのリクエストの両方で送られる。
- サーバーは、自分宛てに発行されたトークンだけを受ける (MUST)。トークンをクエリ文字列に入れてはならない。
- Enterprise-managed authorization の拡張が、Stable として載っている。**[未確認]** その中身。

出典: https://modelcontextprotocol.io/specification/2026-07-28/changelog 、basic.md、basic/versioning.md、basic/transports/streamable-http.md、basic/patterns/subscriptions.md、basic/patterns/mrtr.md、basic/authorization.md、server/tools.md、server/resources.md、client/elicitation.md、https://modelcontextprotocol.io/extensions/overview.md

## 2. MCP Apps

### 2.1 形式

- UI のリソースは `ui://` で、MIME は `text/html;profile=mcp-app` である。本文は HTML5 の文書である。
- リソースの `_meta.ui` には、次のものを書く。
  - `csp`: `connectDomains`、`resourceDomains`、`frameDomains`、`baseUriDomains`
  - `permissions`: camera、microphone、geolocation、clipboardWrite
  - `domain`
  - `prefersBorder`
- CSP を書かなければ、既定は `default-src 'none'; connect-src 'none'` に、自分のスクリプトとスタイル、`img-src 'self' data:` を足したものになる。
- ツールの `_meta.ui` には、`resourceUri` と `visibility` (既定は `["model","app"]`) を書く。平らな `_meta["ui/resourceUri"]` は非推奨である。

### 2.2 メッセージ

- **View からホストへのリクエスト**:
  - `ui/initialize`、`tools/call`、`resources/read`
  - `ui/open-link`、`ui/message`、`ui/request-display-mode`、`ui/update-model-context`
  - `ping`
- **View からホストへの通知**: `ui/notifications/initialized`、`ui/notifications/size-changed`、`notifications/message`
- **ホストから View への通知**:
  - `tool-input-partial` (任意)
  - `tool-input` (必須で、一回だけ。`tool-result` より前に送る)
  - `tool-result`
  - `tool-cancelled`
  - `host-context-changed`
  
  ホストは、取り壊す前に `ui/resource-teardown` を送らなければならない。
- `hostCapabilities` には、`openLinks`、`serverTools`、`serverResources`、`logging`、`sandbox`、`updateModelContext` などがある。
- `hostContext` には、`toolInfo`、`theme`、`styles`、`displayMode`、`containerDimensions`、`locale`、`timeZone`、`platform`、`safeAreaInsets` などがある。
- ホストは、`ui/notifications/initialized` を受け取る前に、View へ何も送ってはならない。

### 2.3 sandbox

- ウェブのホストは、View を iframe に入れなければならない (MUST)。**ホストと iframe のオリジンは違わなければならない**。sandbox の属性は `allow-scripts allow-same-origin` である。
- Stable の版は、二重の iframe (sandbox proxy) を前提にしている。draft の版は、要件を満たせば枠の作り方を問わない。その代わり、「**View を載せる iframe の文書は、ホストが管理するサーバーから配信しなければならない**」としている。
- ホストは、宣言していない宛先への接続を止めなければならない。View の通信に、どんな認証情報を付けるかは書かれていない。draft は、View に認証情報やトークンを保存しないよう求めている (SHOULD NOT) **[要約]**。

### 2.4 draft の差分 (先取りするもの)

- `_meta.ui.entrypoints` (`global` / `thread`): ホストが、自分の UI (アプリの一覧など) から、会話の外で View を開ける。→ ブラウザのシェルの「アプリのトップ画面」と同じ考え方である。
- `ui/set-view-state` と `hostContext.viewState`: View の状態をホストに預ける。
- `ui/download-file`: sandbox の中では、ダウンロードが止められているため。
- View がホストにツールを登録できる (ホストから View への `tools/call` / `tools/list`)。
- `availableDisplayModes` / `preferredDisplayMode` を、リソースの `_meta.ui` に書ける。
- 推奨の上限: 一つのアプリあたりツール 50、タイムアウト 30 秒、結果 10 MB **[要約]**。
- **View からのツール呼び出しで、`readOnlyHint: false` か、アノテーションのないものは、確認を求めるべきである** **[要約]**。確認の粒度 (アプリ・サーバー・ツールごと) は、ホストが決める。

### 2.5 ホストの対応

- MCP Apps の概要ページによると、MCP Apps に対応しているのは、Claude、Claude Desktop、VS Code GitHub Copilot、Microsoft 365 Copilot、Goose、Postman、MCPJam、Archestra.AI である。

出典: https://raw.githubusercontent.com/modelcontextprotocol/ext-apps/main/specification/2026-01-26/apps.mdx 、同 draft/apps.mdx、https://modelcontextprotocol.io/docs/extensions/apps 。**[未確認]** Stable の版の後ろ 3 分の 1 と、draft の版の後ろ 3 分の 2 は、要約でしか読めていない。

## 3. ChatGPT

- MCP Apps 標準を実装している。ブリッジが対応するのは、「初期化、通知、ツール呼び出し、メッセージ、モデルに見せるコンテキスト」である。**[未確認]** `resources/read`、`ui/request-display-mode`、`ui/open-link`、`size-changed` を中継するか。
- 標準と `window.openai` の対応:

  | 標準 | `window.openai` |
  | --- | --- |
  | `_meta.ui.resourceUri` | `openai/outputTemplate` |
  | `tool-input` | `toolInput` |
  | `tool-result` | `toolOutput` |
  | `tools/call` | `callTool` |
  | `ui/message` | `sendFollowUpMessage` |

- 標準にない機能は `window.openai` で使う。
  - `widgetState` / `setWidgetState`
  - `uploadFile`、`selectFiles`、`getFileDownloadUrl`
  - `requestModal`、`requestClose`、`notifyIntrinsicHeight`、`openExternal`、`setOpenInAppUrl`
  
  ファイルを引数に取るツールは、`_meta["openai/fileParams"]` を使う。
- 認証:
  - MCP の認可仕様 (OAuth 2.1 + PKCE) に従う。
  - 認可サーバーのメタデータに `code_challenge_methods_supported: ["S256"]` がなければ、そのサーバーには対応しない。
  - クライアント登録は **CIMD が優先** (`client_id_metadata_document_supported: true`) である。DCR と事前登録も使える。
  - `resource` パラメータをそのまま返すこと。
  - RFC 9207 の `iss` を返せば、リダイレクト URI は固定の `https://chatgpt.com/connector_platform_oauth_redirect` になる。
  - ChatGPT は、mTLS のクライアント証明書を提示する。
  - client credentials、JWT bearer、API キーは使えない。公開の審査では、固定のトークンも認められない。
- 審査: 一つのプラグインにつき MCP サーバーは一つである。正例 5 件と負例 3 件のテストケース、デモの録画、URL 4 つ (サイト、サポート、プライバシー、規約) が要る。
- ツールの数や応答の大きさの上限は、書かれていない。

出典: https://developers.openai.com/plugins/build/chatgpt-ui.md 、plugins/reference.md、plugins/build/auth.md、plugins/deploy/submission.md 。**[未確認]** plugins/build/security.md は 404 だった。

## 4. 拡張 (Tasks / Skills / Events)

### 4.1 Tasks

- タスクにできるのは `tools/call` だけである。タスクにするかどうかは**サーバーだけが決める**。クライアントは希望を伝えない。
- `CreateTaskResult` は、タスクを永続化してから返す (MUST)。対応を宣言していないクライアントには、返してはならない。タスクでしか答えられないなら、`-32021` を返す。
- `ttlMs` を過ぎたら、捨ててよい。そのあとの `tasks/get` は `-32602` になる。
- `input_required` のときは、`tasks/get` が `inputRequests` を返す。クライアントは、`tasks/update` の `inputResponses` で答える。
- キャンセルは協調的に行う。止めなくてもよい。`tasks/list` はない。`isError: true` で終わったツールは、`completed` として扱う。
- HTTP では、`Mcp-Name` にタスク ID を入れる。

### 4.2 Skills

- 本体の 2026-07-28 以降が要る。
- サーバーは、`resources` と `io.modelcontextprotocol/skills` を宣言する。`skills/list` と `skills/get` を実装する (MUST)。`resources/directory/read` は任意である (`directoryRead: true`)。
- 各 Skill は、`uri`、`frontmatter`、`resources` を持つ。`resources` は、`{uri, digest: "sha256:…", size}` の完全な一覧か、`"dynamic"` である。
- 上限の目安は、一つの Skill あたり 512 ファイル、16 MiB である。
- ホストは、ファイルを先読みしてはならない。承認は、URI とダイジェストの組に縛られる。組が変わったら、承認は取り消される。

### 4.3 Events

- 本体の 2026-07-28 以降が要る。
- メソッドは、`events/list`、`events/poll`、`events/stream`、`events/subscribe`、`events/unsubscribe` である。
- poll: `cursor`、`truncated`、`hasMore`、`nextPollMs` を返す。`cursor: null` は「今から」の意味である。`maxAgeMs` で、さかのぼる範囲を限る。
- push: 長いリクエストで、`notifications/events/event` などを送る。ハートビートは 30 秒が推奨である。
- webhook:
  - Standard Webhooks の署名 (`webhook-id`、`webhook-timestamp`、`webhook-signature`) と `X-MCP-Subscription-Id` を付ける。
  - `ttlMs` と `refreshBefore` で期限を決め、`events/subscribe` を呼び直して延長する。
  - 配送先の確認の手順がある **[要約]**。
- 認可は、購読の時点と配送の時点の両方で確かめる。取り消されたら、購読を終わらせる。

### 4.4 クライアントの対応 (client matrix)

コミュニティが手で更新している表である。空欄は「記録がない」の意味で、「対応していない」の意味ではない。

| クライアント | Apps | Tasks | Skills | Events |
| --- | --- | --- | --- | --- |
| Claude Code | (空欄) | (空欄。ただし Claude Code のドキュメントは 2026-07-28 の Tasks に対応と書いている) | (空欄) | poll, push (実験的。claude.ai のコネクタはまだ) |
| ChatGPT | (空欄。OpenAI のドキュメントでは対応) | (空欄) | Partial | **webhook** |
| Claude (web / Desktop)、VS Code、Cursor | (空欄。Apps の概要ページでは対応) | (空欄) | (空欄) | (空欄) |
| Codex | 表になし | | | |

出典: https://tasks.extensions.modelcontextprotocol.io/specification/2026-07-28/tasks.html 、https://github.com/modelcontextprotocol/ext-skills/blob/main/specification/beta/skills.mdx 、https://github.com/modelcontextprotocol/ext-events/blob/main/specification/beta/events/events.mdx 、https://modelcontextprotocol.io/extensions/client-matrix.md 、https://code.claude.com/docs/en/mcp 。**[未確認]** Skills と Events の仕様は、後半を要約でしか読めていない。

## 5. クライアントの制約

| クライアント | ツールの数 | 結果の大きさ | 絞り込み |
| --- | --- | --- | --- |
| VS Code Copilot (Local) | **1 リクエストあたり 128 まで** | 記載なし | ツールのグループごとに有効・無効を切り替える。超えたときに束ねる実験的な設定 (`virtualTools.threshold`) がある |
| Codex | 上限の記載なし | ツールごとに `output_token_limit` | `enabled_tools` / `disabled_tools` |
| Claude Code | 上限の記載なし (ツールの検索が既定 **[未確認]**) | 既定で 25,000 トークン (`MAX_MCP_OUTPUT_TOKENS`)。10,000 で警告。`_meta["anthropic/maxResultSizeChars"]` で 500,000 文字まで | — |
| MCP Apps (draft の推奨) | 一つのアプリあたり 50 | 10 MB | — |

→ 予算の 30 は、128 を複数のサーバーで分け合うことを考えると妥当である。結果の大きさは Claude Code の 25,000 トークンを目安にし、`pw check` の警告の既定値にする。

## 6. 設計への反映

| # | 事実 | 設計の変更 | 設計書の箇所 |
| --- | --- | --- | --- |
| 1 | 本体がステートレスになり、POST だけ・`_meta` で能力・`server/discover` 必須・MRTR | `/mcp` は、POST だけのステートレスな JSON-RPC にする。セッションストアは要らない。2025-11-25 の `initialize` は、互換として受ける | §4 (A) |
| 2 | 確認と追加の入力は、MRTR の `input_required` + `requestState` で行う | `pw.Ask` は、短いものは MRTR (`requestState` を HMAC で守る) で、長いものは Tasks の `input_required` で実現する | §4 (D)、§5.7 |
| 3 | ツールの名前にドットを使える | 操作 ID (`users.retire`) を、そのままツールの名前にできる。束ねたツールも `users.write` にする | §3.3、§3.7 |
| 4 | 一覧は認証情報で変えてよいが、接続で変えてはならない | スコープで絞るのはよい。「Apps の拡張を宣言しなかったクライアントには app 専用ツールを返さない」は、能力がリクエストごとの `_meta` で来るので、そのリクエストの宣言で判断する。ただし `cacheScope` との整合は要確認 | §3.6 |
| 5 | View は別オリジンの iframe で、文書はホストのサーバーから配信する | `pwhost.js` は、sandbox 用の別オリジン (`[ui] sandbox_origin`) から View を配信する。`srcdoc` はやめる。宣言的 View はインラインのまま | §4 (C) |
| 6 | draft は、`readOnlyHint: false` のツールを View から呼ぶときの確認を勧めている | app 専用の細かい更新ツールが、チャットの中で毎回確認を求められるおそれがある。Claude と ChatGPT で実測する。確認が重いなら、細かい更新は View の状態 (`viewState` / `widgetState`) に貯めて、まとめて一回の更新ツールで送る形を guide に書く | §3.6 |
| 7 | `https://` の URI は、クライアントが直接取りに行ける場合だけ | Resource の URI は `https://<origin>/_r/…` にし、同じアクセストークンで `GET` できるようにする (直接取りに行ける状態を保証する) | §3.2、§11 |
| 8 | `resource` は MCP サーバーの正規の URI。CIMD が優先。S256 と `iss` | `[auth] resource` の既定は `https://<origin>/mcp` とする。`/_r/…` とページも、同じ audience のトークンを受ける。登録は `["cimd"]` を既定にし、`dcr` は任意にする。メタデータに S256 と `iss` を必ず出す | §5.2 |
| 9 | Events: ChatGPT は webhook、Claude Code は poll / push | poll → webhook → push の順にする | §4 (D)、§9 |
| 10 | Tasks は `tools/call` だけで、サーバーが決める | `Task: true` の操作だけがタスクになる。Resource はタスクにしない | §4 (D) |
| 11 | VS Code は 128 まで。Claude Code の結果は 25,000 トークン | 予算 30 を維持する。結果の大きさの警告の既定値を 25,000 トークンにする | §3.7 |
| 12 | `Origin` の検証は MUST | `/mcp` と `/_tool/…` で `Origin` を検証する。今の `requestorigin` を使う | §4 (A) |

## 7. 残っている確認 (実機で行う)

1. ChatGPT のブリッジが、`ui/notifications/size-changed`、`ui/open-link`、`ui/request-display-mode` を中継するか。
2. Claude と ChatGPT が、View からの `readOnlyHint: false` のツール呼び出しに、どの粒度で確認を求めるか (#6)。
3. 束ねたツールの `{action, args}` の `anyOf` を、Claude、ChatGPT、VS Code、Codex の各モデルが正しく使えるか。
4. 主要なクライアントのうち、どれが 2026-07-28 を話し、どれが 2025-11-25 のままか。互換の層をいつまで持つかは、これで決まる。
5. ツールのアノテーションの既定値が、2026-07-28 で変わっていないか (スキーマで確かめる)。
6. CIMD の優先順と、Enterprise-managed authorization の拡張の中身。

## 8. MCP 以外のウェブの標準

設計 §4 (E)・§7・§8 が前提にする標準である。どれもまだ draft か Development の段階なので、版を記録しておく。

### 8.1 WebMCP

- 状態: W3C Web Machine Learning CG の「Draft Community Group Report, 18 December 2026」である。W3C の標準化の道には乗っていない。
- 実装:
  - Chrome 149 と Edge 150 で origin trial。手元では `chrome://flags/#enable-webmcp-testing` で有効になる。
  - ChatGPT Desktop と Opera (Opera AI、Neon) が対応している。
  - Brave は 1.102.2 (2027-01-05 予定) で対応する。
  - Firefox と Safari は、標準化への立場の issue だけがある。
- API:
  - `window.toolManager.registerTool(tool, {signal, exposedTo})` で登録する。登録の解除は `signal` を abort して行う。`updateTool` はない。
  - tool には、`name` (1〜128 文字、`A-Za-z0-9_-.`、MCP と同じ規則)、`execute(input, {signal})`、`naturalLanguageProperties` を書く。`naturalLanguageProperties` の中身は、`description`、`inputSchema`、`outputSchema`、`title`、`annotations` である。`naturalLanguageProperties` のないツールは、エージェントに見えない。
  - annotations は `readOnlyHint`、`untrustedContentHint`、`consequentialHint`、`debugging` で、すべて既定は `false` である。
  - ページの中から使う側の API は `document.modelContext.getTools({fromOrigins})` で、イベントは `toolchange`、`toolactivated`、`toolcancel` である。
- 安全:
  - 既定では、トップレベルと同じオリジンの iframe でだけ動く。別オリジンの iframe では `allow="tools"` が要る。
  - オリジンをまたいで使うには、両側の同意 (`exposedTo` と `fromOrigins`) が要る。
  - annotations はヒントであり、守らせるのはエージェントの側である。
  - 確認の API は、仕様に見当たらなかった。
- 宣言的な形 (`<form toolname tooldescription toolautosubmit>`、`SubmitEvent#respondWith()`) は、explainer の段階で、仕様にはない。
- **[未確認]**:
  - Gemini in Chrome が使うかどうか (Chrome のページは「テスト用の拡張機能は Gemini in Chrome とは別」とだけ書いている)。
  - 仕様の後半。
  - Chrome の宣言的 API のページ。

出典: https://webmachinelearning.github.io/webmcp/ 、https://github.com/webmachinelearning/webmcp (README、implementation-status.md、declarative-api-explainer.md)、https://developer.chrome.com/docs/ai/webmcp

### 8.2 Web Bot Auth

- 状態: IETF の webbotauth WG (Active) がある。プロトコルは draft-ietf-webbotauth-httpsig-protocol-01 (2026-10-29 更新、Standards Track を目指す) である。
- 仕組み:
  - RFC 9421 の `Signature` / `Signature-Input` / `Signature-Agent` を使う。
  - `tag` は `web-bot-auth` で、`created`、`expires`、`keyid` が必須である。`expires` は 24 時間以内が推奨である。
  - 署名の対象に、`@authority` か `@target-uri` の少なくとも一つを含める。
  - `keyid` は JWK の thumbprint である。nonce の追加の要件はなく、再利用への対策は短い `expires` で行う。
- 鍵の配布: `/.well-known/http-message-signatures-directory` で、`application/http-message-signatures-directory+json` の JWKS として配る。Cloudflare が受けるのは Ed25519 だけである。鍵の一覧の応答そのものにも署名する。
- 検証する側の規則: 鍵を解決して検証するまでは、方針 (上限・許可) を結び付けてはならない。署名は、「誰がそのエージェントを運営しているか」の証明ではない。
- 食い違い: `Signature-Agent` の書き方が違う。WG の draft (-01) は辞書の形を MUST にしている。Cloudflare の実装は、ただの文字列だけを受ける。
- **[未確認]**: OpenAI、Anthropic、Google の署名の対応状況。

出典: https://datatracker.ietf.org/wg/webbotauth/about/ 、https://datatracker.ietf.org/doc/draft-ietf-webbotauth-httpsig-protocol/ 、https://developers.cloudflare.com/bots/concepts/bot/verified-bots/web-bot-auth/ 、https://blog.cloudflare.com/verified-bots-with-cryptography

### 8.3 IETF AI Preferences (aipref)

- 状態:
  - 語彙は draft-ietf-aipref-vocab-09 (2026-12-14 更新) である。この draft は、内容が「ワーキンググループの合意を反映していない」と自ら書いている。
  - 付け方は draft-ietf-aipref-attach-05 (2026-08-18 更新) で、RFC 9309 (robots.txt) を更新する。
- 語彙: `train-ai` (学習)、`ai-use` (AI での利用)、`search` (検索) で、値は `y` / `n` である。Structured Fields の辞書で、たとえば `train-ai=y, search=n` と書く。一つでも `n` があれば、`n` になる。`search` は、ほかの分類より優先される。
- 付け方:
  - HTTP ヘッダーでは `Content-Usage: train-ai=n` と書く。
  - robots.txt では、グループの中に `Content-Usage: train-ai=n` や `Content-Usage: /ai-ok/ train-ai=y` と書く。
  - 適用されるのは、Allow / Disallow でクロールしてよいパスだけである。
- 「安全のための仕組みではない」と明記されている。

出典: https://datatracker.ietf.org/wg/aipref/about/ 、https://datatracker.ietf.org/doc/draft-ietf-aipref-vocab/ 、https://datatracker.ietf.org/doc/draft-ietf-aipref-attach/

### 8.4 NLWeb

- 状態: Microsoft による MIT ライセンスの Python の参照実装で、標準化の団体はない。GitHub の星は約 6.3k である。
- プロトコル:
  - `/ask` は `query` (必須) を受け、`site`、`prev`、`mode` (`list` / `summarize` / `generate`)、`streaming` を指定できる。結果は `url`、`name`、`score`、`schema_object` などの配列で、schema.org の `ItemList` に移る予定である。
  - サーバー側に状態は持たない。
  - どの NLWeb のインスタンスも、MCP サーバー (`/mcp`) として動く。
- サイトに求めるのは、schema.org と RSS の既存のマークアップと、検索の基盤 (ベクトル DB など) である。
- **[未確認]**: https://nlweb.ai/spec は TLS のエラーで読めなかった。

出典: https://github.com/nlweb-ai/NLWeb 、docs/nlweb-rest-api.md

### 8.5 OpenTelemetry の GenAI / MCP の規約

- 状態: 規約は、専用のリポジトリ `open-telemetry/semantic-conventions-genai` に移った。MCP の規約も `execute_tool` の規約も、**Development** の段階である。
- MCP のスパン:
  - 名前は `"{mcp.method.name} {対象}"` (例 `tools/call get-weather`) で、kind はサーバー側が SERVER である。
  - 属性は `mcp.method.name`、`gen_ai.tool.name`、`gen_ai.operation.name=execute_tool`、`jsonrpc.request.id`、`mcp.session.id`、`mcp.protocol.version`、`network.transport` (HTTP なら `tcp`)、`network.protocol.name=http` である。
  - 引数と結果 (`gen_ai.tool.call.arguments` / `result`) は opt-in である。
  - `isError: true` には `error.type` を付ける。
- 文脈の伝播:
  - `params._meta` に、接頭辞なしの `traceparent` / `tracestate` / `baggage` を入れる (SEP-414)。
  - サーバーは、これを MCP のサーバーのスパンの親にし (SHOULD)、まわりの文脈はリンクとして付ける。
- **[未確認]**: resource の読み取りのスパンと、それに付ける属性。

出典: https://github.com/open-telemetry/semantic-conventions-genai/blob/main/docs/mcp/README.md 、docs/gen-ai/execute-tool.md

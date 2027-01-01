---
title: エージェントのテスト
description: pwtest.Agent で、人に見えるものを確かめるテストの横で、エージェントに見えるものを確かめます。OAuth の流れは plugin/auth/mcpe2e と同じ形で通しで試します。
sidebar:
  order: 8
---

利用者が二種類いるアプリケーションには、両側からのテストが要ります。ブラウザの
テストは、人が項目を足せることを示します。エージェントが足せることは示しません。
エージェントは同じ関数に別の入口から届き、名前 (束ねたツールと action) も、失敗の形
(`422` ではなく `isError` の結果) も、認証も違うからです。`pwtest.Agent` はテストの
ための MCP クライアントです。エージェントと同じようにエンドポイントを呼ぶので、
人に見えるものを確かめるテストの横で、エージェントに見えるものを確かめられます。

:::note[前提]
ここでのテストは、[テスト](/ja/productivity/testing/)のハーネスを使います。
ミドルウェアの連なりとデータベースとともにアプリケーションを起動するものです。
このページで足すのは、MCP に固有のところだけです。
:::

## 最初のエージェントのテスト

`pwtest.NewAgent` は、テスト、リクエストを一つ本物のサーバーに通す `Exchanger`、
エンドポイントのパスを受け取ります。MCP エンドポイントはアプリケーションの
ミドルウェアの連なりの一部なので、サーバーは `main` と同じように起動し、
テストが届くアドレスを `server.origin` に設定したアプリケーションでなければなりません。それをするのが
`testutil.TestRun` で、数行で、その動いているサーバーを exchanger にできます。

```go
package main

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/popcornweb/testutil"
)

// served は Agent のリクエストを動いているテストサーバーに通す。エージェントは
// デプロイと同じミドルウェアの連なりを全部通る。
type served struct {
	t      *testing.T
	server *testutil.Server
}

func (s served) Exchange(request pwtest.Request) pwtest.Response {
	s.t.Helper()
	built, err := http.NewRequest(request.ResolvedMethod(), s.server.URL+request.ResolvedTarget(), bytes.NewReader(request.Body))
	if err != nil {
		s.t.Fatal(err)
	}
	for _, header := range request.SortedHeader() {
		built.Header.Add(header.Name, header.Value)
	}
	response, err := s.server.Client().Do(built)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return pwtest.Response{Status: response.StatusCode, Header: response.Header, Body: body}
}

func TestAgentReadsTheList(t *testing.T) {
	server := testutil.TestRun(t, mux(), func(config *testutil.Config) {
		config.Update(func(server *pw.ServerConfig) {
			server.MCP = "/mcp"
			server.Origin = "http://127.0.0.1"
		})
	})
	agent := pwtest.NewAgent(t, served{t, server}, "/mcp")

	t.Logf("tools/list: %v", agent.ToolNames())
	if result := agent.Call("todos.list", ""); result.IsError {
		t.Fatalf("todos.list: %s", result.Text)
	}
}
```

`mux()` は、`main` と同じように組み立てたアプリケーション自身の mux です。todo の例は
テストのファイルで一度だけ定義しています。`TestRun` には、Resource に要るデータベース
とマイグレーションのオプションを、[テスト](/ja/productivity/testing/#オプション)の
とおりに渡します。todo のリストは PostgreSQL を読むので、例では
`testutil.WithDatabase` と `testutil.WithMigrations` を足しています。アプリケーション
を挟まずにエンドポイントだけを試すテストなら、すでに exchanger である
`testutil.NewHarness(t, handler)` を渡せます。

エージェントが話すのは改訂 2026-07-28 で、セッションもハンドシェイクもありません。
呼び出しはどれも、自分の `_meta` とトランスポートが求めるヘッダを運ぶ一回の
`POST` なので、エージェントに準備は要りません。

メソッドは、クライアントのすることをそのまま写しています。`Tools` は `tools/list`
を、各ツールのスキーマとヒント (`ReadOnly`、`Destructive`、`Idempotent`、
`OpenWorld`、`AppOnly`) 付きで返し、`ToolNames` は名前だけを返します。
`Call(name, arguments)` は JSON の引数オブジェクト (無ければ `""`) で `tools/call`
を走らせ、最初のテキストブロックを `Text`、構造化された結果を `Structured`、そして
`IsError` を返します。`Read` は絶対 URI に `resources/read` を走らせ、`Data` を返します。

失敗の分け方には意図があります。JSON-RPC のエラーは、呼び出しがツールに届かなかった
ということなので、すぐにテストを失敗させます。`pw.ToolFailure` のようなツール自身の
失敗は `IsError` の結果で、テストがそれを調べます。プロトコルのエラーを期待して
いるときは `CallRaw` を使います。失敗させる代わりに、コードと HTTP ステータスを持つ
`*pwtest.ProtocolError` として返します。`server/discover` や `skills/list` のような
他のメソッドは `RequestRaw` で送ります。

他の種類のクライアントは、二つの変形で表します。`AsHost()` は、Claude や ChatGPT と
同じく MCP Apps 拡張を宣言するエージェントを返します。これには app 専用の操作と、
束ねた操作のそれぞれが自分の名前でも見えます。そのツールはホストが開く `View` を、結果は
ホストが見せる `Page` と `PageHTML` を報告します（[MCP App でページを見せる](/ja/guides/mcp/apps/#テスト)）。`agent.Origin` を設定すると `Origin`
ヘッダを送り、よそのページが拒否されることをテストで示せます。

## 通しのテストの形

真似るべき形は `examples/todo/popcornweb/cmd/popcornweb/app_test.go` です。
`main` と同じ組み立てで、テストのプロセスの中で動く本物の PostgreSQL を相手に、
`config.dev.toml` が有効にするセッション、CSRF、部分更新もそのままにアプリケーション
を起動し、上の `served` を通して、同じサーバーにブラウザとエージェントの両方で
テストします。

テストはエージェントとして変更を加え、人にそれが見えることを確かめます。

```go
func TestAgentOverMCP(t *testing.T) {
	server := app(t)
	agent := pwtest.NewAgent(t, served{t, server}, "/mcp")
	tools := map[string]pwtest.Tool{}
	for _, tool := range agent.Tools() {
		tools[tool.Name] = tool
	}

	added := callOperation(t, agent, tools, "todos.add", `{"title":"from an agent"}`)
	if added.IsError || !strings.Contains(string(added.Structured), `"title":"from an agent"`) {
		t.Fatalf("todos.add: %+v", added)
	}
	if refused := callOperation(t, agent, tools, "todos.delete", `{"id":42}`); !refused.IsError ||
		!strings.Contains(refused.Text, "there is no todo item 42") {
		t.Errorf("todos.delete of nothing: %+v", refused)
	}

	read := agent.Read(origin + "/_r/todos")
	if !strings.Contains(string(read.Data), `"title":"from an agent"`) {
		t.Errorf("resources/read: %s", read.Data)
	}

	// ページにも同じデータが出る。
	if _, page := newBrowser(t, server).get("/"); !strings.Contains(page, "from an agent") {
		t.Errorf("the page does not show the agent's change:\n%s", page)
	}
}
```

`app`、`newBrowser`、`origin` はそのファイル自身の補助です。そのまま写す価値がある
のは `callOperation` です。エンドポイントが操作をどう見せていても、ID で操作を
呼びます。段階に一つだけなら自分の名前のツールとして、共有していれば束の `action`
としてです。操作 ID に対して書いたテストは、グループに新しいツールが加わって一つの
ツールが束に変わっても、通り続けます。

操作にサインインした人が要るアプリケーションでは、exchanger が人の Cookie を運び
ます。`examples/auction/cmd/auction/app_test.go` は開発用のアイデンティティプロバイダ
でブラウザをサインインさせ、そのブラウザのクライアントを exchanger として包むので、
エージェントはそのアカウントとして呼びます。同じテストは続けて、記録についての規則が
ツール自身のメッセージとしてエージェントに届くことも確かめます。

## OAuth の流れ

セッションを使うテストは、`server.mcp_authorization_servers` を設定した後に本物の
MCP クライアントがたどる経路を通りません。そのテストの手本は、リポジトリの
`plugin/auth/mcpe2e` です。本物のリスナーと開発用のアイデンティティプロバイダを
使い、経路の全体を一つのプロセスで走らせます。

1. トークンのない呼び出しは `401` を受け取り、チャレンジは保護リソースの
   メタデータを指す。
2. メタデータはデプロイ自身の認可サーバーを名指しし、そのメタデータが
   エンドポイントとスコープを示す。
3. 人が Cookie を持つクライアントでログインして同意し、エージェントは PKCE の
   verifier で認可コードを引き換える。
4. ツールはアクセストークンで、その人として走る。
5. リフレッシュトークンを失効させると、アクセストークンもすぐに終わる。

二つ目のテストは、ツールのスコープなしでトークンを求め、`403` がそのスコープを名指し
することを確かめます。アプリケーションに独自のスコープがあるなら、この形を写します。
流れが通ることを示すテストを一つと、スコープごとに、それを持たないトークンが拒否
されることを示すテストを一つずつです。フレームワークの設定はプロセスごとに一度しか
読まないので、このパッケージは独立していて、あなたのものも独立させるべきです。

## この方法で試さないもの

関数のロジックをエージェントで試すことはしません。`todos.Add` は Go の関数なので、
単体テストで context と入力を渡して直接呼びます。エージェントのテストは、
エンドポイントだけが足すものを確かめるためのものです。モデルに見える名前、束ね方、
アノテーション、スコープと `Authorize` の答え、そして一方の利用者の変更がもう一方に
見えることです。

`pw dev` の下なら、[MCP エンドポイント](/ja/guides/mcp/endpoint/#クライアントをつなぐ)
のとおりに本物のクライアントをつなぐこともできます。モデルがあなたの説明を実際に
どう使うかを読む、いちばん早い方法です。

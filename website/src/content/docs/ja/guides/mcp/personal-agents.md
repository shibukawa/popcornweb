---
title: 個人のエージェント
description: Personal Agent Protocol の発見用の文書を配信し、一人の人のために働くエージェントが、サイトの API、サインイン、各 OAuth スコープでできることを見つけられるようにします。
sidebar:
  order: 10
---

一人の人のために働くエージェント、たとえばその人の代わりに予約や買い物をするアシスタントは、
初めて見るサイトにいくつも出会います。何かをする前に、そのサイトが誰か、どんな API があるか、
人はどこでサインインするか、求めるかもしれない許可がそれぞれ何を許すのかを知る必要があります。
[Personal Agent Protocol](https://personalagentprotocol.org/docs/1.0/spec)（「Poppy」）は、
サイトがそれを伝える方法です。`/.well-known/poppy.json` の一つの文書で伝えます。

Poppy は独自の API を定義しません。サイトがすでに持っている API、つまり MCP サーバーと
OpenAPI の文書をエージェントに指し示すだけです。ですから Popcorn Web のアプリケーションは、
自分が何であるかを記述するだけで対応できます。それは設定一つで済みます。

:::note[始める前に]
このページは、[MCP エンドポイント](/ja/guides/mcp/endpoint/)が有効で、`server.mcp_origin` を
設定していることを前提にしています。サイトが人をサインインさせるなら、[認可](/ja/guides/mcp/authorization/)も
知っている前提です。
:::

## 文書を配信する

```toml
# config.prod.toml
[server]
mcp = "/mcp"
mcp_origin = "https://shop.example.com"
openapi = "/openapi.json"
poppy = true
poppy_name = "Example Shop"
poppy_logo_uri = "https://shop.example.com/logo.png"
```

すると `https://shop.example.com/.well-known/poppy.json` が、組織とそのドメイン
（`mcp_origin` から取ります）、サイトの API としての MCP エンドポイントと OpenAPI の文書、
そしてサイトが人をサインインさせるなら、認可サーバーと操作が宣言するすべての OAuth スコープを
返します。文書は公開されていて、どの guard よりも上で配信します。エージェントは、資格情報を
持つ前にこれを読むからです。

## 各スコープで何ができると伝えるか

Poppy は、スコープごとに説明と、エージェントがそのスコープを求める前に人に見せる 2 つの
ヒントを求めます。そのスコープが何かを変えるか（`changes` が `none`、`reversible`、
`irreversible` のどれか）と、個人データに触れるか（`personal_data`）です。これらは手で書かず、
操作から導くので、コードのしていることとずれません。

- Resource と読み取り専用の Tool だけが必要とするスコープは `none` です。
- 破壊的な Tool が必要とするスコープは `irreversible` です。これは `Effect` の既定値なので、
  削除や課金をするツールはそのとおりに伝わります。
- それ以外のスコープは `reversible` です。

説明は、スコープの操作をそのタイトルで並べます。たとえば「Lets an agent read your orders;
track an order.」です。個人データはフレームワークには見えない唯一のものなので、操作が
`PersonalData` で申告します。

```go
// resources/orders/list.go（抜粋）
var ListOptions = pw.ResourceOptions{Title: "Your orders", Scope: "orders:read", PersonalData: true}
```

スコープの中に一つでもそう申告する操作があれば、そのスコープは個人データに触れると伝えます。
人自身のアカウント、連絡先、注文、メッセージを見せたり変えたりする操作には、すべて印を付けて
ください。エージェントはこれを見て、人がこれから何を許すのかを伝えます。印が欠けると、
実際より軽く伝わってしまいます。

## サインイン

`server.mcp_authorization_servers` が発行者を指定していると、文書はそれを名指しし、
`/.well-known/oauth-protected-resource` はドメイン自身をその発行者の保護されたリソースとして
記述します。エージェントが最初に見るのはここです。MCP エンドポイントは、そのパスの下に自分の
メタデータを持ったままです。組み込みの[認可サーバー](/ja/guides/mcp/authorization/)を使うと、
発行者のメタデータの `protected_resources` に、サイトのオリジンと MCP エンドポイントが載ります。
Poppy は文書を信頼する前に、これを確かめます。

発行者がなければ、文書はサインインを提供せず、ドメインのメタデータは 404 を返します。Poppy は
それをまさに「サインインなし」と読みます。サインインなしで使える操作は、それでも記述します。

## サインイン前のセッション

エージェントは、サイトの API へのすべてのリクエストに `Poppy-Session` ヘッダを付けます。そのリクエストの
ためだけに署名した JWT で、エージェント、セッション、そしてエージェントがこのサイト向けに割り当てた
ユーザー ID を示します。`server.poppy` が有効なら、認証のプラグインがこれを検証します。委任を
エージェントがクライアントのメタデータで公開している鍵で、JWT を委任された鍵で、claim をサイトと
リクエストに照らして確かめます。検証に通らないヘッダには `400` と `invalid_session` を、
`Poppy-Version` がないか互換でないときは `version_unsupported` を返します。

検証に通ったセッションは、誰もサインインさせずに、エージェントのユーザーを識別します。呼び出し元は
仮名です。`pwruntime.IdentityOf(ctx)` は `pwruntime.IdentityPseudonymous` で、スコープは持たず、
サインインの要るものは引き続きサインインを求めます。セッションが与えるのは安定したキー
`pwruntime.RequestAuthentication(ctx).Pseudonym` で、カートや下書きのような状態を、サインイン前の
エージェントのユーザーに付いて回らせられます。

```go
// tools/cart/add.go（抜粋）
func Add(ctx context.Context, in AddInput) (Cart, error) {
	owner := pwruntime.RequestAuthentication(ctx).Pseudonym
	if owner == "" {
		return Cart{}, pw.ToolFailure("a cart needs a signed-out session or an account")
	}
	return carts.Add(ctx, owner, in.ItemID)
}
```

仮名は、サインイン前の状態にだけ使ってください。これはエージェントが選んだ識別子で、そのエージェントの
中でだけ通じます。一人の人のために動く 2 つのエージェントは、それぞれ別の仮名を持ち、仮名から人に
ついて何かを読み取ることはできません。

## 人に承認を求める

エージェントは、人がその場にいないあいだにも動けます。返金や取り消しのように、人のいないところで
起きてほしくない操作には、ツールに印を付けます。

```go
// tools/orders/cancel.go（抜粋）
var CancelOptions = pw.ToolOptions{Title: "Cancel an order", Approval: true}
```

Personal Agent Protocol のセッション経由でこれを呼ぶエージェントは、最初は断られ、その呼び出しが
何をするかを受け取ります。ツールのタイトルを要約に、正確な引数を条件にした operation で、承認できる
期間は 10 分です。エージェントはそれを人に見せ、人の承認を付けてもう一度呼びます。MCP では
`_meta` で、`POST /_tool/` では `Poppy-Approval` ヘッダで送ります。サイトは、その承認がその引数に
対するもので、同じエージェントと利用者からのもので、まだ有効であることを確かめてから、ツールを
最大 1 回だけ実行します。繰り返しの呼び出しには最初の結果を返し、承認と違う呼び出しは、実行せずに
新しい revision で断ります。operation は認証のプラグインの状態の保存先に置くので、承認はどの
インスタンスに戻ってきてもかまいません。

承認を求めるツールが一つでもあれば、`poppy.json` は Operations 拡張を宣言します。`Poppy-Extensions` で
それを宣言しないエージェントは、`extension_required` で断ります。Personal Agent Protocol の
エージェントでない呼び出し元には求めません。ブラウザや MCP のホストは、それぞれのやり方で人に
確かめるからです。

## まだ対応していないこと

Popcorn Web のアプリケーションは、Poppy の共有のブラウザセッション、Web サイト上での operation の
承認、サイト自身のエージェントとの会話を、まだ提供していません。組み込みの認可サーバーは、Poppy のサインインに
必要なものをすでに備えています。PKCE、Client ID Metadata Document、ES256 か PS384 で署名した
クライアントの assertion、`iss` パラメータ、失効、そして人が目の前にいないエージェントのための
端末グラントです。

## 使わないほうがよい場面

VPN の内側の社内ツールのように、人のエージェントに操作させるべきでないサイトや、API が自分たちの
クライアント専用のサイトでは、`poppy` を切ったままにしてください。この文書は、尋ねてきたどの
エージェントにも API を知らせます。認可はそのまま効きますが、エージェントに見つけられたくない
サイトが公開する理由はありません。

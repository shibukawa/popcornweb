---
title: サーバーアクション
description: ページのフォームから、プロジェクトの tools/ ツリーにあるツールを名指しします。フォームを送信する人と、MCP でツールを呼ぶエージェントが、同じコードを走らせます。
sidebar:
  order: 8
---

何かを変えるフォームは、どこかで Go を走らせます。その Go がページの中にあると、
人にはできて MCP でつないだエージェントにはできないことが生まれます。同じ規則を
2回書き、2回守ることになります。だからページは更新処理を持ちません。変更は
プロジェクトの `tools/` ツリーにあるツールで、フォームはそのツールを操作 ID で
名指しします。

```go
// tools/users/retire.go
package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// RetireInput は Retire が受け取るものです。input タグの名前は、フォームの
// フィールドと MCP クライアントの引数の両方が使います。
type RetireInput struct {
	ID     string `input:"id" check:"required"`
	Reason string `input:"reason" check:"required"`
}

// Retired は退会の結果です。
type Retired struct {
	ID string `json:"id"`
}

// Retire はユーザーを退会させます。
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[Retired], error) {
	if in.ID == "busy" {
		return pw.ToolResult[Retired]{}, pw.ToolFailure("このユーザーは今は退会させられません")
	}
	// …変更を保存する…
	return pw.ToolResult[Retired]{Structured: Retired{ID: in.ID}, Text: "retired " + in.ID}, nil
}
```

```html
<!-- pages/users/id_/page.pw.html -->
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string): html {
  <h1>{user.Name}</h1>
  <form server-action="users.retire">
    <input type="hidden" name="id" value={id}/>
    <label>理由 <input type="text" name="reason" required/></label>
    <button type="submit">退会させる</button>
  </form>
}
```

`tools/users/retire.go` は `users.retire` を公開します。MCP の `tools/call` が
走らせるのはこの関数で、このフォームが走らせるのも同じ関数です。ページは
[`load`](/ja/reference/template-syntax/#load--リソースを読む) でユーザーを読み、
ツールでユーザーを変えます。ページ自身の Go はありません。

:::note[前提]
これは[ページツリー](/ja/guides/cross-layer/discovered-routing/)の機能です。
ツールのディレクトリは
[`generate.tools`](/ja/reference/build-configuration/#generate) に並べておく
必要があり、フォームには `security.csrf` の設定が要ります。CSRF の設定は
`pw init` が書きます。無い場合どうなるかは
[チェックを切っているとき](#チェックを切っているとき)にあります。
:::

## フォームが何になるか

生成が書くのは `method="post"`、`users.retire` を運ぶ hidden の `_action`
フィールド、そして `_csrf` トークンです。`action` は**意図的に書きません**。
`action` の無いフォームはドキュメント自身の URL に送信するので、受け取るのは
ページ自身の `POST` ルートです。生成はそのルートを `GET` と並べて登録します。

そのルートは、`tools/call` とまったく同じやり方でツールを走らせます。同じ
バインダがフィールドを `RetireInput` に読み込むので、送ったのが人でも
エージェントでも、`check:"required"` などの規則がそのまま効きます。ツールが
成功すると、ルートはページへの `303` を返します。リロードしても再送信は起きず、
ページは自分の load からもう一度描画されます。読み手が変化を見るのはこの描画を
通してです。

何かを作るツールは、結果に `Next` を設定すれば、そのページへ人を送れます。

```go
return pw.ToolResult[Changed]{
	Structured: Changed{RoomID: room.ID},
	Text:       "Opened auction room " + strconv.Itoa(room.ID) + ".",
	Next:       "/rooms/" + strconv.Itoa(room.ID),
}, nil
```

`Next` はこのサイトのパスでなければならず、それ以外を指したツールは、外へ
リダイレクトせずに失敗します。MCP クライアントには見えません。モデルには
移るページがなく、構造化された結果を読むからです。

同じマークアップが2通りに動き、どちらになるかを設定するものはありません。
JavaScript が無ければ、ブラウザがネイティブに POST してリダイレクトに従います。
ランタイムが読み込まれていれば、ランタイムが submit を横取りして `fetch` で
POST し、ページへ戻るナビゲーションの指示を受け取ります。ランタイムは往復を
滑らかにするだけで、往復を可能にしているわけではありません。

## 生成が確かめること

生成はツールの入力構造体を読み、各フォームをそれと突き合わせます。ツールが
受け取らないフィールドをフォームが送っていたり、`check:"required"` の入力を
いつも送るとは限らなかったりすると、`pw generate` はそのフォームの位置で落ちます。
どのツールも宣言していない操作 ID と、`<form>` 以外の要素に置いた
`server-action` も落ちます。`{if}` の中のフィールドは「いつも送るとは限らない」
扱いです。上の hidden の `id` を条件の外に置いているのはそのためです。

その hidden フィールドが要るのは、ツールが URL を見ないからです。`id` はページの
パスパラメータで、ツールが受け取るのは入力だけです。エージェントが引数として
ID を渡すのと同じように、ページもフィールドとして ID を渡します。

## 形の選び方

基本は**1つのフォームに1つの操作**で、たいていのページはこれで足ります。
フォームは1つのツールが受け取るフィールドを持ち、そのツールを名指しします。

**1つのページに複数の操作**があるなら、フォームも複数にして、それぞれが自分の
ツールを名指しします。hidden の `_action` がどれかを選び、ページの `POST`
ルートは自分のフォームが名指しした操作しか受け付けません。それ以外のツールを
名指しする細工されたリクエストは、そのツールが存在していても拒否されます。

**読み手に結果を見せたい**なら、結果を返すのではなく読めるようにします。
ツールが返したものはリダイレクトで捨てられます。ページに変化が出るのは load が
新しい状態を読むからです。送信のあとに読み手が見るべきものは、ページが load
するリソースに置いてください。そうすればエージェントも同じものを読めます。

## 誰が送信できるか

アドレスは何の権限も与えません。`POST` ルートは他のルートと同じく誰でも到達
できるので、呼び出し側が操作してよいかはツールが決めます。セッションで
ログインしている人はすべてのスコープを持つので、ツールの `Scope` で止まることは
ありません。bearer トークンで呼ぶ側はツールの `Scope` に縛られ、持っていなければ
`403` になります。

スコープが覆うのは操作全体だけです。hidden の `id` はブラウザが送るもので、
誰でも書き換えられます。1件のレコードに作用するツールは、この呼び出し側が
そのレコードに触れてよいかを自分で確かめてください。フォームから来たからと
いって、ID を MCP の引数より信用する理由にはなりません。

レコードではなく呼び出し側が誰かで決まる規則は、操作に宣言として書きます。
そうすれば、どの入口も書き忘れられません。

```go
// tools/users/promote.go
var PromoteOptions = pw.ToolOptions{Authorize: onlyAdmins}

func onlyAdmins(ctx context.Context) error {
	user, ok := auth.User(ctx)
	if !ok || !accounts.IsAdmin(ctx, user.AccountID) { // ロールの規則はアプリケーションのもの
		return pw.Forbidden()
	}
	return nil
}
```

`Authorize` は引数を bind する前に、ツールに届くすべての入口で動きます。この
フォーム、`tools/call`、`POST /_tool/` です。返したエラーがそのまま答えになるので、
`pw.Forbidden()` ならここでは `403`、`pw.NotFound()` なら操作そのものを隠せます。
拒否された MCP クライアントには、ツールが一覧にも出ません。`ResourceOptions` にも
同じフィールドがあり、すべての読み取りに効きます。`resources/read`、対の読み取りツール、
`GET /_r/`、そしてページの `load` です。`load` で拒否されたときは、何も書き出さないまま
その拒否でページを止めます。

## 失敗したとき

失敗した送信はリダイレクトしません。入力が足りない・不正なら `400`、ツールが
`pw.ErrNotFound` を返せば `404`、`pw.ToolFailure` なら `422` で、メッセージは
あなたが書いたものがそのまま返ります。送信した人に向けた文です。どれも
[problem レスポンス](/ja/guides/frontend/responses/#エラー)として返ります。

ネイティブな送信なら、そのレスポンスがブラウザの次のページとして表示されます。
ランタイムが読み込まれていれば、ページはそのままで、ランタイムが失敗を報告します。
コンソールにステータス付きのエラーを出し、`window.popcornweb.subscribe` で
聞いている相手に `failed` イベントを送ります。

```js
window.popcornweb.subscribe((kind, detail) => {
  if (kind === "failed") showToast("送信できませんでした。");
});
```

アプリケーションが自分の言葉で伝える場所は、このリスナーです。リスナーが無ければ
コントロールは busy 状態から戻るだけで、何も起きなかったボタンに見えます。上の
例のようにマークアップにも `required` を付けておけば、よくある入れ忘れは POST
する前にブラウザが止めます。

## 生成がサーバー関数を指摘したら

以前は、ルートパッケージが `func Rename(w http.ResponseWriter, r *http.Request)`
のようなハンドラを export すると、`/_action/<hash>/Rename` で到達できました。
このモデルは無くなり、`pw.ServerAction` も無くなりました。いまの `pw generate` は、
ルートパッケージが export したハンドラ形の関数で落ち、ツールとして宣言するよう
伝えます。処理を `tools/` の下のファイルに `func(ctx, In) (pw.ToolResult[T], error)`
の形で移し、操作 ID をフォームの `server-action` に書いてください。ページ
パッケージ自身の `func Load(w, r)` も同じように拒否されます。ページにはもう
それが無いからです。読み取りは `resources/` の関数の
[`load`](/ja/reference/template-syntax/#load--リソースを読む) に、変更はツールに、
サインインの確認は同じ `page.go` の
`var Access = pw.PageAccess{SignIn: pw.SignInRequired}` という宣言に移します。
[ページを誰のために描くか](/ja/guides/cross-layer/discovered-routing/#ページを誰のために描くか)
を参照してください。

## チェックを切っているとき

生成されたフォームは CSRF トークンを運び、その出どころが `security.csrf` です。

チェックが on なら、トークンは**ログインの有無に関わらず全訪問者に発行**されます。
セッションが匿名のあいだシークレットは sealed cookie に乗るので、フォームのある
ページを読んだだけのクローラにサーバレコードは書かれません。必要なのは
`session.enabled` のほうです。シークレットはセッションスロットなので。

`security.csrf.enabled = false` なら、フォームは描画されます。ただしトークン
フィールドは空で、送信を検証するものは何もありません。チェックを切るとはそういう
ことです。サーバーアクションを足すことは、プロジェクトがそれまで持っていなかった
unsafe なフォームを手に入れる瞬間でもあります。

## 1ページに1つの POST

フォームアクションを宣言したテンプレートがあると、生成はそのページ自身のパスに
`GET` と並べて `POST` を登録します。

アプリケーションが既に同じパスへ `POST` を手登録していると、起動時に重複で panic
します。Go のルータが両方の登録位置を名指しし、片方は生成レジストリです。自分の
登録を外すか、その更新をツールの側に寄せてください。

## 使わないほうがよい場面

サーバ側で何も変わらないなら、それはアクションではありません。開閉は
`<details>`、ダイアログは `<dialog>`、そして今いるページを絞り込む検索フォームは
ランタイムが既に横取りしている普通の `GET` フォームです。

ブラウザで走るなら、それはサーバー側ではなくクライアント側のハンドラです。
名指しの仕方は同じで、出どころがコンポーネント自身のスクリプトブロックになります。
[コンポーネントスクリプト](/ja/guides/interactivity/component-scripts/#マークアップから名前で呼べるハンドラ)を
参照してください。

送信にゲートをかけたいなら — 確認や、ブラウザにしかできない判定 — フォームと
その `server-action` はそのまま残します。送信ボタンにクライアントハンドラを置いて
`event.preventDefault()` を呼び、判断がついたら `form.requestSubmit()` を呼んで
ください。ランタイムはその送信も他の送信と同じように横取りします。フォーム無しで
スクリプトが操作を名前で呼ぶ方法は、今のところありません。

ページツリーと関係の無い変更なら、ツール単体でも MCP クライアントから使えます。
普通の HTTP API が欲しいなら、普通のルートを書いてください。

## リファレンス

属性の正確な lowering は
[ページツリーの `server-action`](/ja/reference/template-syntax/#ページツリーの-server-action)に、
`tools/` ツリーの宣言の仕方とファイルが操作を名乗る規則は
[ビルドツール設定](/ja/reference/build-configuration/#generate)にあります。

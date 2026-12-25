---
title: Resource
description: 読み取りを resources/ ツリーの Go の関数一つとして書くと、MCP の Resource、読み取り専用ツール、ページの load、JSON の URL に同時になります。
sidebar:
  order: 2
---

アプリケーションが提供する読み取りは、`resources/` ツリーのファイルに Go の関数
として一度だけ書きます。その一つの宣言から、`pw generate` は四つの形で公開します。
URI テンプレートの下の MCP の Resource、ツールしか呼ばないモデルのための同じ名前の
読み取り専用ツール、ページの `load` が呼べる関数、そして `GET /_r/<uri>` の JSON
です。todo の例のリストは、これで全部です。

```go
// resources/todos/list.go
package todos

import (
	"context"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput は何も受け取らない。List は常にリスト全体を返す。
type ListInput struct{}

// TodoList はすべての項目と、その数。
type TodoList struct {
	// Todos はすべての項目。古いものから順に並ぶ。
	Todos []Todo `json:"todos"`
	// Count は項目の数。
	Count int `json:"count"`
}

// Todo はリストの項目一つ。
type Todo struct {
	// ID は todos.toggle と todos.delete に項目を指すための識別子。
	ID int `json:"id"`
	// Title は項目の文面。
	Title string `json:"title"`
	// Done は項目を終えると true になる。
	Done bool `json:"done"`
}

// ListURI は Resource のアドレス。<mcp_origin>/_r/ からの相対。
const ListURI = "todos"

// ListOptions はクライアントの選択画面に出す名前を付ける。
var ListOptions = pw.ResourceOptions{Title: "Todo list"}

// List は todo の項目を古い順にすべて返す。それぞれ済んだかどうかも付く。
func List(ctx context.Context, in ListInput) (TodoList, error) {
	list := TodoList{Todos: make([]Todo, 0, 32)}
	for row, err := range queries.ListTodos(ctx) {
		if err != nil {
			return TodoList{}, err
		}
		list.Todos = append(list.Todos, Todo{ID: row.Id, Title: row.Title, Done: row.Done})
	}
	list.Count = len(list.Todos)
	return list, nil
}
```

doc コメントは飾りではありません。関数の doc コメントが Resource の説明になり、
型とフィールドのコメントがスキーマの説明になります。モデルはそれを読んで、呼ぶか
どうかを決めます。保守する人だけに向けたメモは、宣言に付かないコメントに書きます。

## ツリーの規則

**ファイルは、ファイル名に合わせた関数を一つだけエクスポートします。** `list.go` は
`List` を、`list_teams.go` は `ListTeams` を宣言します。操作 ID はツリーの根から
のパスで決まり、`resources/todos/list.go` は `todos.list` です。同じディレクトリで
他の関数をエクスポートすると、補助関数ではなく生成のエラーになります。ここで
エクスポートしたものは、名前を一つ変えれば、つないだすべてのエージェントに公開
されてしまうからです。型、エクスポートしない補助関数、関数を何もエクスポートしない
ファイルは置いてかまいません。

**関数の形は一つです。** `func(ctx context.Context, in In) (Out, error)` で、
`In` と `Out` は同じパッケージで宣言した構造体型でなければなりません。別名も、他の
パッケージの型も使えません。生成はそれぞれに、リフレクションを使わないデコーダ、
エンコーダ、JSON Schema を書きます。TinyGo で動くのはそのためで、それができるのは
生成しているパッケージの型だけです。使いたい型が別の場所にあるときは、ここでの
`queries.Todo` のように、公開する形をツリーの中で宣言して詰め替えます。この詰め替えは、
列の形が変わったときに、エージェントが読むものが黙って変わる代わりにビルドが止まる
継ぎ目にもなります。

**`<Func>URI` は必須です。** リソースの基点からの相対で URI テンプレートを書いた
文字列の定数です。無いと、生成は期待していた定数を示します。

## URI テンプレートと入力

URI テンプレートは RFC 6570 ですが、URI から曖昧さなく照合し直せる二つの形に限って
います。`/` を含まない単純なパス変数 `{id}` と、末尾に一つだけ置けるフォーム形式の
クエリ `{?q,limit,cursor}` です。オークションの例は、部屋一つをこう読みます。

```go
// resources/rooms/get.go (抜粋)

// GetInput は部屋を一つ指す。
type GetInput struct {
	// rooms.list が返す部屋の id。
	ID int `input:"id" check:"required,min=1"`
}

// GetURI は Resource のアドレスで、ページの URL ではない。
const GetURI = "rooms/{id}"
```

テンプレートの変数はどれも、`input` タグで名前の付いた入力のフィールドで、スカラーか
スカラーの配列でなければなりません。URI の値はフィールドの型に変換されるので、
`rooms/7` は `ID: 7` として届き、`rooms/x` は `Get` が走る前に拒否されます。
`check` の規則は[リクエストバインディング](/ja/reference/request-binding/)の規則で、
呼び出し元を問わず効きます。MCP クライアントにも、ページの `load` にも、
`GET /_r/` にもです。一つの URI に二つのテンプレートが合うときは、リテラルの文字が
多い方が勝つので、`users/me` は `users/{id}` より先に試されます。

`todos` のようにパス変数のないテンプレートは、`resources/list` に具体的な URI と
して並びます。パス変数のあるものは `resources/templates/list` に並びます。絶対 URI
は `server.mcp_origin` + `/_r/` + テンプレートなので、上のリストは開発環境では
`http://127.0.0.1:8082/_r/todos` です。

## オプション

`<Func>Options` は省略できる `pw.ResourceOptions` のリテラルです。生成はソースから
読むので、`Authorize` 以外の値はリテラルでなければなりません。

```go
var GetOptions = pw.ResourceOptions{
	Title:     "Auction room",
	Authorize: viewer.SignedIn,
}
```

`Title` はクライアントが選択画面に出す短い名前です。`Scope` は呼び出し元に要る
OAuth のスコープで、[認可](/ja/guides/mcp/authorization/)で説明します。
`Public: true` は、サインインしていない人にも Resource を読ませ、その読み取りを
公開キャッシュしてよいと示します。誰が訊くかで中身が変わるものには付けません。
`Authorize` は `func(context.Context) error` で、呼び出し元がそもそも Resource を
読めるかを決めます。ページの `load` を含め、読むすべての入口で走り、拒否した
呼び出し元には一覧にも Resource を見せません。

`Authorize` は、呼び出し元が誰かについての規則に使います。「サインインしている」
「管理者である」などです。「部屋の下書きは主催者だけが見られる」のように記録に
よって決まる規則は、記録を持っている関数の中に書きます。

## 見つからないとき、と対のツール

URI が何も指していなければ、`pw.ErrNotFound` を返します。ラップしていても
かまいません。

```go
if row == nil {
	return Room{}, pw.ErrNotFound
}
```

各入口は、それぞれのプロトコルの作法で答えます。`resources/read` は not found の
エラーを返し、`GET /_r/` は `application/problem+json` の `404` を返し、`load` で
これを受けたページは何も書く前に `404` で答えます。それ以外のエラーはログに残し、
詳細のない内部エラーとして伝えます。エラーの文面にテーブル名や秘密が含まれるかも
しれないからです。

どの Resource も、同じ名前の**読み取り専用ツール**としても提供されます。
`todos.list` や `rooms.get` で、入力をそのまま引数に取ります。モデルが呼ぶのは
ツールで、Resource を自分で読むことはありません。何をコンテキストに入れるかは
ホストが決めます。この対のツールがなければ、モデルが自分で選んでできることは、
アプリケーションのデータに届きません。対のツールには、読み取り専用、冪等、閉じた
世界のアノテーションが付きます。そこから返る `pw.ErrNotFound` は、モデルが読めない
エラーではなく、モデルが読むツールの結果 (「nothing was found for these
arguments」) になります。このために書くものはありません。その代わり、Resource と
Tool は同じ名前を持てません。同じ名前があると、アプリケーションは両方を名指しして
起動を拒みます。

## ページの load

ページは、Resource の関数を呼んで読みます。

```html
package id_

import "auction/resources/me"
import "auction/resources/rooms"

load viewer = me.Get()
load room = rooms.Get(id: id)
```

`load` は入力のフィールドを `input` タグの名前で指定します。この呼び出しは
`/_r/` へのリクエストではなく Go の直接の呼び出しなので、Resource がエージェントに
公開されていることでページが払うものはありません。それでも Resource の
`Authorize` は先に走るので、同じ人が MCP で読めないものをページがその人に見せる
ことはありません。`load` の `pw.ErrNotFound` は `404`、`check` に通らなければ
`400`、`Authorize` の拒否はそれが選んだステータスで答えます。構文の全体は
[テンプレートのリファレンス](/ja/reference/template-syntax/#load--リソースを読む)
にあります。

## `/_r/` の JSON

MCP クライアントに渡す URI は、そのまま URL でもあります。`GET /_r/todos` は
Resource の JSON を返し、どのテンプレートも同じです。`GET /_r/rooms/7` や、
クエリのあるものなら `GET /_r/users?q=ann&limit=10` です。この入口はエンドポイント
の規則に従います。ブラウザの `Origin` はデプロイ自身のものでなければならず、
Resource のスコープが効き、認可サーバーを設定していれば、`Public` でない限り
呼び出し元はサインインしていなければなりません。応答は
`Cache-Control: private, no-cache` で、公開の Resource なら `no-cache` です。

エージェントが読むのと同じデータを、ページのスクリプトやクローラーが欲しいときの
入口です。これを返すのはエンドポイントなので、`server.mcp` の設定が要ります。

## 落とし穴

**他のパッケージの型。** `queries.Todo` をそのまま返すと拒否されます。ツリーの外の
型には、生成がスキーマを書けないからです。形をツリーの中で宣言します。

**たまたまエクスポートした補助関数。** `resources/users/` の `func FormatName` は
生成のエラーです。エクスポートをやめるか、ツリーの外へ移します。このエラーには
意味があります。ツリーでエクスポートした関数は、公開した操作だからです。

**リテラルでないオプション。** `Title: titlePrefix + "list"` は拒否されます。
オプションはソースから読むので、そこにある値が実行される値でなければなりません。

**上限のない一覧。** Resource の結果はモデルのコンテキストに入ります。一覧が大きく
なる前に、`users{?q,limit,cursor}` のようなクエリで `limit` と `cursor` の入力を
付けます。

`popcornweb.toml` での `resources` の宣言は
[ビルドツールの設定](/ja/reference/build-configuration/#generate)にあります。

---
title: 1. はじめる
description: 人はブラウザから、Claude Code は MCP から使う ToDo リストを、1 つの Resource と 2 つの Tool と 1 枚のページで作ります。
sidebar:
  order: 1
---

この章では `todoapp` という ToDo リストを作ります。使い手は 2 種類です。人は
ブラウザで開き、項目を足して、済んだものに印を付けます。エージェント、ここでは
Claude Code は、同じプロセスに MCP でつなぎ、同じことをします。どちらにも別の実装は
ありません。両方が同じ 3 つの Go 関数を呼ぶので、エージェントが足した項目は、
次にページを描画したときにそこに並んでいます。

所要時間はおよそ 20 分。大半は 5 つの短いファイルを書く時間です。

:::note[始める前に]
Go 1.27 以降と `pw` コマンドが必要です（[インストール](/ja/start/installation/)を参照）。
7 節では [Claude Code](https://docs.anthropic.com/en/docs/claude-code) を使います。
使っていなければ、同じ呼び出しを `curl` で試す方法も 7 節にあります。Devbox は任意で、
以下はすべて `PATH` に Go があれば動きます。
:::

## 1. プロジェクトを作る

```sh
pw init todoapp --yes --router=discovered --no-database --no-redis
cd todoapp
```

`--yes` を付けると、フラグで答えなかった質問はすべて既定値になり、ウィザードは
開きません。外せば同じ質問が 1 画面ずつ出て、最後に全回答の確認画面を見てから
書き込みます。

フラグは、この章に必要なものだけを選んでいます。`--router=discovered` で `pages/` に
ページツリーができ、`page.pw.html` を持つディレクトリがそのままルートになります。
ToDo リストはメモリに置くので、`--no-database` と `--no-redis` で SQL エンジンと
Valkey を外します。Tailwind とログインは既定で入りません。どれも後から
[`pw add`](/ja/pw/project/add/) で足せます。

`pw init` はそのあと `go mod tidy` と `pw generate` まで実行するので、この時点で
もうコンパイルが通ります。この章で関わるのは 3 つです。`pages/page.pw.html` は
`/` のページ。`popcornweb.toml` は、生成の各段階がどのディレクトリを読むかを決めます。
`config.dev.toml` は `APP_ENV=dev` の実行時設定です。

`.claude/skills/popcornweb/` も書かれています。これはコーディングエージェントに
このフレームワークの規則を教えるスキルです。Claude Code はこのディレクトリで作業する
ときにこれを読むので、プロジェクトの編集を手伝うエージェントは、`pw generate` が
何を拒むかを最初から知っています。

## 2. 2 つのツリーを登録する

読み取りは **Resource**、変更は **Tool** です。どちらも 1 ファイルに 1 つの Go 関数で、
`resources/` か `tools/` のツリーに置きます。`pw generate` がツリーを読むのは、
`popcornweb.toml` に書かれているときだけです。`[generate]` の空のエントリを 2 つ
埋めてください。

```toml
# popcornweb.toml
[generate]
pages = ["pages"]
resources = ["resources"]
tools = ["tools"]
```

同じセクションの他のキーは、`pw init` が書いたままにします。

## 3. リストの置き場所

Resource と Tool は同じリストを使うので、リストは独立した普通のパッケージに置きます。
`store/` にあるものは誰にも公開されません。Resource と Tool から呼ばれるだけの、
ただの Go です。

```go
// store/todos.go
package store

import "sync"

// Todo is one item of the list.
type Todo struct {
	ID    int
	Title string
	Done  bool
}

var (
	mu     sync.Mutex
	todos  []Todo
	nextID = 1
)

// All returns a copy of every item, oldest first.
func All() []Todo {
	mu.Lock()
	defer mu.Unlock()
	return append([]Todo(nil), todos...)
}

// Add appends an open item and returns it.
func Add(title string) Todo {
	mu.Lock()
	defer mu.Unlock()
	todo := Todo{ID: nextID, Title: title}
	nextID++
	todos = append(todos, todo)
	return todo
}

// Toggle flips one item and returns it, or reports false when there is none.
func Toggle(id int) (Todo, bool) {
	mu.Lock()
	defer mu.Unlock()
	for i := range todos {
		if todos[i].ID == id {
			todos[i].Done = !todos[i].Done
			return todos[i], true
		}
	}
	return Todo{}, false
}
```

プロセスを再起動するとリストは消えます。実際のアプリケーションならデータベースに
置くところで、その方法は [2 章](/ja/tutorial/database/)で扱います。それでも
以下の Resource と Tool は変わりません。呼んでいるのはこのパッケージだけだからです。

## 4. Resource

```go
// resources/todos/list.go
package todos

import (
	"context"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: List always returns the whole list.
type ListInput struct{}

// TodoList is every item, and how many are still open.
type TodoList struct {
	// Todos is every item, oldest first.
	Todos []Todo `json:"todos"`
	// Open is the number of items not yet done.
	Open int `json:"open"`
}

// Todo is one item of the list.
type Todo struct {
	// ID identifies the item to todos.toggle.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

// ListURI is the Resource's address, which an MCP client reads as todos.
const ListURI = "todos"

// ListOptions names the Resource for a client's picker.
var ListOptions = pw.ResourceOptions{Title: "Todo list"}

// List returns every todo item, oldest first, with whether each is done.
func List(ctx context.Context, in ListInput) (TodoList, error) {
	list := TodoList{Todos: []Todo{}}
	for _, t := range store.All() {
		list.Todos = append(list.Todos, Todo{ID: t.ID, Title: t.Title, Done: t.Done})
		if !t.Done {
			list.Open++
		}
	}
	return list, nil
}
```

ファイルが `resources/todos/list.go` で関数が `List` なので、操作の名前は
`todos.list` です。名前を決めるのはパスです。だからこのツリーのファイルは、
ファイル名どおりの関数をちょうど 1 つだけエクスポートします。2 つ目をエクスポート
すると名前の無い操作がもう 1 つ増えることになり、`pw generate` はそれを拒みます。

ドキュメントコメントは飾りではありません。モデルが読むのはこれです。`List` の
コメントは Resource の説明になり、型とフィールドのコメントは JSON Schema の説明に
なります。`ListURI` と `ListOptions` は任意の付属物で、名前で見つけられます。
それぞれ Resource のアドレスと、クライアントに表示されるタイトルを決めます。

## 5. 2 つの Tool

tools パッケージには、まず 2 つの Tool が共有するものを置く、何も公開しない
ファイルを 1 つ作ります。

```go
// tools/todos/todo.go
package todos

import "todoapp/store"

// Todo is one item as a tool reports it after the change.
type Todo struct {
	// ID identifies the item.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

func fromStore(t store.Todo) Todo {
	return Todo{ID: t.ID, Title: t.Title, Done: t.Done}
}
```

型はエクスポートしていますが関数はエクスポートしていないので、これは操作には
なりません。続いて、変更ごとに 1 ファイルです。

```go
// tools/todos/add.go
package todos

import (
	"context"
	"strconv"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the item to add.
type AddInput struct {
	// The text of the new item.
	Title string `input:"title" check:"required,maxlen=200"`
}

// AddOptions: adding loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add appends a new, open item to the todo list and returns it.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Todo], error) {
	todo := store.Add(in.Title)
	return pw.ToolResult[Todo]{Structured: fromStore(todo), Text: "Added todo " + strconv.Itoa(todo.ID) + "."}, nil
}
```

```go
// tools/todos/toggle.go
package todos

import (
	"context"
	"strconv"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// ToggleInput names the item to flip.
type ToggleInput struct {
	// The item's id, as todos.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// ToggleOptions: a second toggle undoes the first, so nothing is destroyed.
var ToggleOptions = pw.ToolOptions{Title: "Toggle a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Toggle flips one todo item between open and done, and returns it.
func Toggle(ctx context.Context, in ToggleInput) (pw.ToolResult[Todo], error) {
	todo, ok := store.Toggle(in.ID)
	if !ok {
		return pw.ToolResult[Todo]{}, pw.ToolFailure("there is no todo item " + strconv.Itoa(in.ID))
	}
	return pw.ToolResult[Todo]{Structured: fromStore(todo), Text: "Todo " + strconv.Itoa(todo.ID) + " toggled."}, nil
}
```

これが `todos.add` と `todos.toggle` です。`input` タグは、フォームが送るフィールド名で
あり、エージェントが渡す引数名でもあります。1 つの名前で両方に通じます。`check` タグは、
関数が動く前に生成コードがどの入口でも検査します。だから `Add` は、どちらの側からも
空のタイトルを受け取りません。

Tool は 2 つのものを返します。`Structured` は変更後の項目で、プログラムが読みます。
`Text` はモデル向けの 1 文です。`pw.ToolFailure` は、存在しない id のように呼び出し側が
直せる間違いを伝えます。エージェントには通常のツールエラーとして届き、人にはページ上に
表示されます。

`Effect: pw.EffectAdditive` は、どちらの Tool も何も壊さないという宣言です。`Effect` を
書かなければ、その Tool は破壊的なものとして扱われ、MCP のホストはエージェントに
実行させる前に人へ確認を取ります。安全なのはその既定値のほうなので、効果を書くのは
それが本当のときだけにします。

## 6. ページ

雛形の `pages/page.pw.html` を次の内容に置き換えます。

```html
// pages/page.pw.html
package pages

import "todoapp/resources/todos"

load list = todos.List()

export component Page(): html {
  <h1>Todo</h1>
  <form server-action="todos.add">
    <input name="title" autocomplete="off" required>
    <button type="submit">Add</button>
  </form>
  <ul>
    {for todo in list.Todos}
    <li class="{todo.Done ? 'done' : 'open'}">
      {todo.Title}
      <form server-action="todos.toggle">
        <input type="hidden" name="id" value={todo.ID}>
        <button type="submit">{todo.Done ? 'reopen' : 'done'}</button>
      </form>
    </li>
    {/for}
  </ul>
  <p>{list.Open} open</p>
}
```

`.pw.html` は型付きのテンプレート言語です。`pw generate` がこのファイルを Go に
コンパイルするので、`list.Todos` や `todo.Done` は、何かが動く前に Resource の型と
突き合わされます。言語そのものは[テンプレート](/ja/guides/frontend/templates/)で
扱います。

ページと操作をつないでいるのは 2 行です。`load list = todos.List()` は、ページの描画時に
Resource をプロセス内で呼びます。ページがデータを得る方法はこれしかありません。
ページは自前のハンドラもローダーも持たないのです。`server-action="todos.add"` は、
Tool の名前を隠しフィールドに入れて、このページ自身の URL へフォームを送らせます。
ページは Tool を実行して `/` へ `303` を返すので、次の描画でリストが読み直されます。
JavaScript は関わらず、スクリプトを切ってもフォームは動きます。

## 7. 動かして、エージェントをつなぐ

先に設定することはありません。人もエージェントも利用者なので、Popcorn Web のアプリケーションは
どれも `/mcp` で MCP エンドポイントを配信します。クライアントが到達するアドレスは `server.origin`
で、開発中の既定は `http://localhost:<server.port>`、ここでは `http://localhost:8080` です。
Resource の URI はこのオリジンから組み立てられ、エンドポイントが受け入れるブラウザのオリジンも
これだけです。DNS リバインディングへの防御がこれです。アプリケーションは `127.0.0.1` ではなく
`localhost` で開いてください。この二つは別のオリジンです。ほかのアドレスで開くなら、
`config.dev.toml` の `[server]` の `origin` にそのアドレスを設定します。

ループを起動します。

```sh
pw dev
```

[`pw dev`](/ja/pw/project/dev/) はコードを生成し、ビルドしてアプリケーションを動かし、
監視しているファイルが変わるたびに再起動します。起動時の報告は、必要な 2 つの
アドレスで終わります。

```
listening on http://localhost:8080
MCP endpoint http://localhost:8080/mcp
  connect: claude mcp add --transport http todoapp http://localhost:8080/mcp
```

<http://localhost:8080/> を開き、項目を 2 つ足して、1 つに印を付けてください。それから
`todoapp` ディレクトリで別のターミナルを開き、報告に出たコマンドを実行します。
Claude Code はサーバーをそのディレクトリ用に記録します。

```sh
claude mcp add --transport http todoapp http://127.0.0.1:8080/mcp
```

同じディレクトリで `claude` を起動して、*ToDo リストに「リリースノートを書く」を足して*と頼みます。
Claude Code は `todoapp` の Tool を呼び、`Add` が返した 1 文で答えます。ブラウザの
タブを再読み込みすれば、その項目がリストにあります。

エージェントに見えた Tool は 3 つではなく 2 つです。`todos.list` は Resource で、
Resource を読まないクライアントのために読み取り専用の Tool としても提供されます。
`todos.write` は、どちらも追加的な `add` と `toggle` を束ねたもので、`action` 引数で
どちらかを選びます。束ねるのはツールの一覧を短く保つためです。クライアントは、
つないだサーバー全体で 1 つのツール枠を分け合います。破壊的な Tool が安全なものと
束ねられることはないので、ホストは実行前に人へ確認を取れます。この挙動を決める設定は
[MCP エンドポイント](/ja/guides/mcp/endpoint/)で扱います。

Claude Code が無くても、同じ入口が素の HTTP に答えます。Resource は、`/_r/` の後ろに
その URI を付けたところにある JSON です。

```sh
curl http://127.0.0.1:8080/_r/todos
```

```
{"todos":[{"id":1,"title":"Buy milk","done":true},{"id":2,"title":"Water the plants","done":false},{"id":3,"title":"write the release notes","done":false}],"open":2}
```

ページが描画に使ったデータと同じものです。ページも同じ `List` を呼んだのですから。

ここではページと同じく、エンドポイントも匿名です。このプロジェクトには誰かを
サインインさせる仕組みが無いからです。アプリケーションにログインが付けば、同じ
`[auth]` の設定がページとエンドポイントの両方を守り、MCP クライアントは MCP の認可仕様の
とおりに OAuth でサインインします。手順は[認可](/ja/guides/mcp/authorization/)にあります。

## 8. わざと壊す

ページのフォームと Tool の入力は、食い違ってはいけない 2 つのファイルです。
`pages/page.pw.html` のテキストフィールドの名前を変えてみます。

```html
    <input name="text" autocomplete="off" required>
```

保存します。`pw dev` は生成をやり直そうとして、何もビルドせずに止まります。

```
pw dev: pages: page /, component Page, line 10: the form sends "text", which todos.add does not take
page /, component Page, line 10: todos.add requires "title", which the form does not always send
```

フォームと Tool が名前について食い違い、その食い違いはプログラムが動く前に、
直すべき行で表に出ました。この検査が無ければ、人は送信のたびに「title は必須です」と
言われ、エージェントの呼び出しだけが通り続けたはずです。`name="title"` に戻せば、
`pw dev` はいつもどおり生成し、ビルドし、再起動します。

## 起動しないとき

| 見えるもの | すること |
| --- | --- |
| `listen tcp :8080: bind: address already in use` | 別のプロセス、たとえば前に起動した `pw dev` がポートを使っている。止めるか、`server.port` を変える。開発中のオリジンはポートに従う。`server.origin` を設定しているなら、それも一緒に変える |
| ページの `/_r/` へのリクエストが `403` で拒まれる | エンドポイントが受け入れないオリジン、たとえば既定の `localhost` に対して `127.0.0.1` でページを開いている。<http://localhost:8080/> を開くか、使うアドレスを `server.origin` に設定する |
| `resources/` か `tools/` のファイルを `pw generate` が拒む | ファイル名と違う名前の関数か、2 つ以上の関数をエクスポートしている。補助関数は非公開にするか、関数をエクスポートしないファイルへ移す |
| Claude Code に `todoapp` の Tool が 1 つも出ない | クライアントが接続したとき、アプリケーションが動いていなかった。先に `pw dev` を起動し、`claude` を再起動する |

## ここまでで手に入ったもの

`todoapp` は、リストが 1 つ、Resource が 1 つ、Tool が 2 つの、1 本の Go プログラムです。
ページは Resource を読んで Tool へ送信し、エージェントは同じ関数を MCP で読み、呼びます。
ページと Tool が食い違えばビルドが失敗します。

続く 4 章では、新しく `pw init memoapp` から 2 つ目のプロジェクト `memoapp` を作ります。
この章で飛ばしたもの、つまり型付き SQL で扱うデータベース、エージェントも認可を受ける
ログイン、自分で更新するページ、人に見せるフォームの検証を扱います。2 章は雛形から始まるので、`todoapp` から引き継ぐものは
ありません。

- [2. メモを保存する](/ja/tutorial/database/) — 次の章。
- [1 つのアプリ、2 種類の利用者](/ja/guides/mcp/overview/) — いま作ったものの背後にある設計。
- [Resource](/ja/guides/mcp/resources/) と [Tool](/ja/guides/mcp/tools/) — それぞれのツリーの規則の全体。

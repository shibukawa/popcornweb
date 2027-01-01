---
title: 5. フォームとバリデーション
description: server-action のフォームを Tool と突き合わせ、1 つの規則がどの入口でも悪い入力を弾くのを確かめ、Tool が作ったものへ人を送ります。
sidebar:
  order: 5
---

`memoapp` のフォームは、すでにどれも Tool へ POST しています。この章はその POST の周りの話です。
何が入力を確かめるのか、弾かれたとき人に何が見えるのか、Tool が仕事を終えたあとブラウザは
どこへ行くのか。エージェントはフォームなしで同じ Tool に同じ引数を送るので、どの答えも
その呼び出し元に対しても成り立っていなければなりません。

30分ほど。大半は 3 節です。

:::note[ここから始めます]
第4章の状態から。Resource `memos.list` と Tool `memos.add`、ページ `/`、`/about`、`/archive`、
ログイン、`pw.SignInOptional` と宣言した `/`、そして `pw.SignInRequired` と宣言した
`/archive`。
:::

## 1. フォームは Tool と突き合わされる

ホームのページのテキストエリアの名前が `body` なのは、`AddInput` が `input:"body"` を
宣言しているからです。名前を変えて保存してみてください。

```html
<!-- pages/page.pw.html、わざと間違える -->
<textarea name="text" rows="3" required maxlength="200"
  class="w-full rounded-lg border border-slate-300 p-3"></textarea>
```

`pw dev` は生成の段階で止まります。

```
pw: pages: page /, component Page, line 10: memos.add requires "body", which the form does not always send
page /, component Page, line 10: the form sends "text", which memos.add does not take
```

`server-action` のフォームは、コンパイル時に Tool の入力構造体と突き合わされます。Tool が
取らないフィールドも、フォームが送らない必須フィールドも、あとで失敗する送信ではなく、
フォームの位置で出るビルドエラーです。名前を `body` に戻してください。

生成は `server-action` を `<form>` 要素にしか許しません。データを変えるボタンやリンクは、
ボタンが 1 つだけのフォームです。

## 2. 弾かれたとき

テキストエリアの `required` と `maxlength="200"` は、フォームが受け付けるものをブラウザに
伝えています。箱を空にしたまま **Add** を押しても、**何も送られません。**ブラウザが送信を
止めて自分のメッセージを出し、200 文字を超えて貼り付ければ 200 文字目で止まります。

フォームが止めているのは、フォームからの送信だけです。Tool には別の呼び出し元があります。
`AddInput` の `check:"required,maxlen=200"` はそのすべてに対して `Add` より前に動くので、
1 つずつ試してみます。

属性を無視するブラウザのふりをして、サインインしたセッションから送ると、こうなります。

```
HTTP/1.1 400 Bad Request
Content-Type: text/html; charset=utf-8
```

返ってきたページは `templates/400.pw.html` で、`pw init` が置いていったものです。ステータス、
タイトル、詳細、コードをパラメータで受け取り、問題のどこまでをそこに入れるかは環境が決めます。
`dev` では、読むのは原因を作った開発者本人なので、全部を出します。それ以外では
ステータスとタイトルと request ID だけを出すので、同じページが公開先で出ても、何が起きたかは
言い、なぜ起きたかは言いません。

`POST /_tool/memos.add` に JSON を送るスクリプトから見ると、同じ失敗は Problem Details に
なります。

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "detail": "Validation failed",
  "code": "invalid_arguments"
}
```

Claude Code からは、空のメモを足すよう頼んでみてください。Tool の呼び出しはエラーの結果
`invalid arguments: Validation failed` として返り、モデルはそれを読んでやり直せます。

**フォームから `required` を消しても、どの答えも変わりません。**どちらの検証も無駄では
ありませんでした。フォームは打ち間違えた人を助け、`check` はあらゆる呼び出し元から Tool を
守ります。規則を書いたのは Go の中の 1 回だけで、生成がそれを、すべての入口が共有する
バインダと、エージェントが読む JSON Schema の両方へコンパイルしました。テキストエリアの
属性は、ブラウザのために手で持っておく唯一の写しです。

「同じメモがもうある」のようにデータベースが要る規則は `check` タグにできません。その場合は
Tool から `pw.ToolFailure("a memo with that text already exists")` を返します。メッセージは
呼び出し元に向けて書くものです。人は `422` のページでそれを見て、モデルはそれをエラーとして
読みます。Tool が返すそれ以外のエラーはログに残したうえで固定のメッセージに置き換えられます。
その文面にテーブル名や秘密が含まれているかもしれないからです。

## 3. フォームの次の行き先

送信に成功すると、ルートはフォームを送ったページへ `303` を返します。一覧ならそれで正しく、
人が見たいものを作るフォームなら間違いです。メモ 1 件ごとにページを与えて、そこへ人を
送りましょう。

まず、メモ 1 件を取るクエリを `queries/memos.pw.sql` に足します。

```sql
// queries/memos.pw.sql
package queries

type Memo {
  id: int
  body: string
}

export statement ListMemos(author: string): sql.many<Memo> {
SELECT id, body FROM memos WHERE author = {author} ORDER BY id DESC
}

export statement CreateMemo(author: string, body: string): sql.exec {
INSERT INTO memos (author, body) VALUES ({author}, {body})
}

// 追加: メモ 1 件。呼び出した本人のものに限る。
export statement GetMemo(author: string, id: int): sql.one<Memo> {
SELECT id, body FROM memos WHERE author = {author} AND id = {id}
}
```

`sql.one<Memo>` は `Memo` を返し、一致する行がなければ `sql.ErrNoRows` を返します。

次に、`list.go` の隣に 2 つ目の Resource を置きます。ツリーのファイルはそれぞれ関数を 1 つだけ
export するので、別のファイルです。

```go
// resources/memos/get.go
package memos

import (
	"context"
	"database/sql"
	"errors"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// GetInput はメモ 1 件を指名する。
type GetInput struct {
	// ID はメモの id。memos.list が報告するもの。
	ID int `input:"id" check:"required,min=1"`
}

// GetURI はこの Resource のアドレス。memos/3 は id が 3 のメモ。
const GetURI = "memos/{id}"

// Get はサインインしたアカウントのメモを 1 件返す。
func Get(ctx context.Context, in GetInput) (Memo, error) {
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return Memo{}, pw.Unauthorized()
	}
	row, err := queries.GetMemo(ctx, caller.Subject, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		// 他人のメモも見つからない扱いにする。存在するかどうかは
		// この呼び出し元の知ることではない。
		return Memo{}, pw.ErrNotFound
	}
	if err != nil {
		return Memo{}, err
	}
	return Memo{ID: row.Id, Body: row.Body}, nil
}
```

`GetURI` に `{id}` が入っているので、これは URI テンプレートです。MCP クライアントは
`memos/3` を読み、`GET /_r/memos/3` も同じ JSON を返します。`pw.ErrNotFound` は MCP では
not-found のエラーに、HTTP では `404` になります。`Memo` は `list.go` がすでに宣言している型です。
2 つのファイルは同じパッケージだからです。

これを見せるページは、動的セグメントを持つディレクトリです。末尾のアンダースコアで、`id_` が
セグメント `{id}` になります。

```html
// pages/memos/id_/page.pw.html
package id_

import "memoapp/resources/memos"

load memo = memos.Get(id: id)

export component Page(id: int): html {
  <p class="text-slate-500">Memo {memo.ID}</p>
  <p class="mt-2 text-xl">{memo.Body}</p>
  <a href="/" class="text-indigo-600 underline">All memos</a>
}
```

コンポーネントの引数がセグメントで、load がそれを Resource へ渡します。メモはいつも
書いた本人だけのものなので、このページもアーカイブと同じくサインインを必須にします。

```go
// pages/memos/id_/page.go
package id_

import "github.com/shibukawa/popcornweb/pw"

// Access: a memo is shown only to its author.
var Access = pw.PageAccess{
	SignIn:      pw.SignInRequired,
	Title:       "A memo",
	Description: "One of your memos.",
}
```

次は Tool です。新しいメモの ID が要り、それは INSERT の結果が持っています。そして、そのあと
人がどこへ行くかを `Next` で伝えます。

```go
// tools/memos/add.go
package memos

import (
	"context"
	"strconv"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput は保存するメモ。
type AddInput struct {
	// Body はメモの本文。必須で、200 文字まで。
	Body string `input:"body" check:"required,maxlen=200"`
}

// Added は保存したメモ。
type Added struct {
	// ID は新しいメモの id。memos.get が読むもの。
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// AddOptions: メモの追加は何も失わず、アプリの外に触れない。
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add はメモを 1 件、サインインしたアカウントのものとして保存する。
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	result, err := queries.CreateMemo(ctx, caller.Subject, in.Body)
	if err != nil {
		return pw.ToolResult[Added]{}, err
	}
	// 追加: INSERT が割り当てた id。
	id, err := result.LastInsertId()
	if err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{
		Structured: Added{ID: int(id), Body: in.Body},
		Text:       "Added memo " + strconv.Itoa(int(id)) + ".",
		// 追加: フォームを送った人は、そのメモへ進む。
		Next: "/memos/" + strconv.Itoa(int(id)),
	}, nil
}
```

保存して、ホームのページからメモを足してください。送信は `303 /memos/7` を返し、ブラウザは
いま書いたメモを表示します。アーカイブのフォームも同じ Tool へ POST するので、同じところへ
行きます。

`Next` はブラウザ専用です。モデルには行くページがないので、MCP クライアントには見えません。
代わりに構造化された結果を読みます。そこには `id` が入るようになったので、Claude Code は
続けて自分で `memos/7` を読めます。`Next` はこのサイトのパスでなければなりません。絶対 URL や
別のホストを指した Tool は、サイトの外へリダイレクトするのではなくリクエストを失敗させます。
だから入力から来た値がフォームをオープンリダイレクトに変えることはありません。

`LastInsertId` は SQLite と MySQL が提供するものです。PostgreSQL では、ステートメントを
`RETURNING id` 付きの `sql.one` として宣言してください。

## 4. フォームが Tool ではないとき

エージェントにも変えられるデータを変えるなら、そのフォームは Tool のものです。ほとんどの
フォームはそうです。そもそもオペレーションではないものもあります。オブジェクトストレージへの
ファイルのアップロード、エクスポートのダウンロード、決済プロバイダからのコールバックの受け取りは、
JSON の結果ではないバイト列を送ったり返したりするもので、どのエージェントも Tool として呼ぶべき
ではありません。それらは登録型のハンドラです。自分で持つルートで、`pw.Parse` でフォームを
バインドし、`303` も自分で書きます。その場合の話は
[ハンドラ](/ja/guides/frontend/handlers/#ハンドラが正しい場面)にあります。あくまで例外に
留めてください。行を読み書きするだけのハンドラは、MCP から誰も届かない Resource や Tool です。

## いま手元にあるもの

- Tool からずれようのないフォーム。生成が Tool の入力と突き合わせるからです。
- 1 つのバリデーション規則。人のフォームにも、スクリプトの JSON にも、エージェントの呼び出しにも
  同じようにかかります。
- 作ったものへ人を送り、エージェントには同じことをデータで伝える Tool。

チュートリアルはここまでです。`memoapp` は 1 つの Go プログラムで、ブラウザの人にも MCP の
エージェントにも、同じ関数と同じ規則で応えています。

- [サーバーアクション](/ja/guides/interactivity/server-actions/) — `server-action` のフォームが
  ブラウザのランタイムがあるときとないときに何をするか。
- [Tool](/ja/guides/mcp/tools/) — 結果、失敗、オプション、リスクの段階。
- [リクエストのバインディング](/ja/reference/request-binding/) — すべての `check` 規則。
- [pw build](/ja/pw/project/build/) — デプロイするバイナリを作る。

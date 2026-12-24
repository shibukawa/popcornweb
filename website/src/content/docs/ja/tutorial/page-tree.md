---
title: 5. 自分で更新するページ
description: ディレクトリ構成からルートを生成し、描画後のページを更新する3つの方法を学びます。
sidebar:
  order: 5
---

4 章を終えた `memoapp` は、一般的なサーバーレンダリングのアプリケーションです。
次に追加するルートでは、描画済みの文字列だけでは扱えない 3 つの機能を使います。
ページ遷移時に一部だけを更新する、レスポンス開始後に遅い部分を描画する、ページを
開いている間も更新を続ける、という機能です。

探索型のページツリーにディレクトリを作ってルートを追加し、そこにレンダリング方式を
順に適用します。1 か所だけホームのページに寄り道します。理由は 5 節で説明します。通常のリクエストとレスポンスだけで足りる
アプリケーションなら、これまで使ってきた登録型ルーターのままでも構いません。

30分ほど。コードを多く触るのは 3 節だけです。

:::note[ここから始めます]
第4章の状態から。`author` 列を持つメモのテーブル、`ListMemos` と `CreateMemo` を持つ
`queries/memos.pw.sql`、開発用 IdP を通したログイン、そして `GET /{$}` と `POST /memos` を
提供する `handlers/home_handler.go`。
:::

## 1. ルーターを入れる

```sh
pw add discovered
```

ウィザードの質問は1つで、確認画面が書き込む対象を並べます。`pages/layout.pw.html`、
`pages/page.pw.html`、そしてそれらを読ませる `generate.pages` の項目です。

これまで作ったものは何も消えません。2つのルーターは1つの mux を共有します。メモの
フォームは登録型の `POST /memos` のままで、これから書くページはファイルシステムが
記述する `GET` です。これは移行の途中ではなく、サポートされた形です。

コマンドのあと `pages/page.pw.html` は削除してください。これは `GET /{$}` を提供しますが、
そのパターンはすでにホームハンドラが持っています。同じパターンを2回登録すると標準ライブラリが
起動時に panic します。`pages/layout.pw.html` は残します。

## 2. ディレクトリがルートになる

ファイルを 1 つだけ置いたディレクトリを作ります。

```html
// pages/about/page.pw.html
package about

export component Page(): html {
  <h1 class="text-3xl font-bold">About memoapp</h1>
  <p class="mt-4 text-slate-600">Popcorn Web のチュートリアルに沿って作ったメモアプリケーション。</p>
}
```

`pw dev` を動かして `/about` を開いてください。これでルートは全部です。登録も、ハンドラも、
Go のコードも 1 行もありません。`pw generate` が `pages/` を歩き、ページテンプレートを持つ
ディレクトリを見つけ、登録を `pages/routes_pw_gen.go` に書きました。

ディレクトリの名前を変えれば URL も変わります。ファイルシステムが正本であって、ずれていく
写しではないからです。パッケージ名もディレクトリに従います。Go のほかの場所とまったく同じです。

## 3. データベースが要るページ

About ページには調べるものがありません。メモの一覧にはあります。それでもページツリーでは、
ページにハンドラは付きません。ページに出すものは Resource から来て、ページが変えるものは
Tool を通り、誰が見てよいかは設定が決めます。ページそのものはテンプレートだけです。

### 読み取り: Resource

`resources/memos/list.go` を作ります。`resources/` ツリーのファイルは、ファイル名と同じ名前の
関数を 1 つだけ export します。それが読み取りです。

```go
// resources/memos/list.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// ListInput は何も取らない。一覧は常に呼び出した本人のもの。
type ListInput struct{}

// MemoList はサインインしたアカウントのメモ。新しい順。
type MemoList struct {
	Memos []Memo `json:"memos"`
}

// Memo はメモ 1 件。
type Memo struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// ListURI はこの Resource のアドレス。ページの URL ではない。
const ListURI = "memos"

// List はサインインしたアカウントのメモを新しい順に返す。
func List(ctx context.Context, in ListInput) (MemoList, error) {
	// これが動く前に、フレームワークがセッションを解決している。
	user, ok := auth.User(ctx)
	if !ok {
		return MemoList{}, pw.Unauthorized()
	}
	list := MemoList{Memos: []Memo{}}
	for row, err := range queries.ListMemos(ctx, user.AccountID) {
		if err != nil {
			return MemoList{}, err
		}
		list.Memos = append(list.Memos, Memo{ID: row.Id, Body: row.Body})
	}
	return list, nil
}
```

第4章で `home` に書いたループを、`func(ctx, In) (Out, error)` という形の後ろへ移したものです。
`In` も `Out` もこのファイルで宣言した構造体です。生成がソースからコーデックとスキーマを書くからです。
doc コメントも飾りではありません。この関数は MCP クライアントが Resource `memos.list` として
読む関数でもあり、MCP でつながったモデルはこのコメントを Resource の説明として読みます。

`!ok` の分岐は、第4章で「それでも書いておく」と言った 3 行と同じです。ここではもっと効きます。
ページのルートはこの関数への入口の 1 つにすぎず、これから設定するガードは列挙したパスしか
守りません。`pw.Unauthorized()` を返しておけば、どこから来ても Resource は閉じたままです。

### 変更: Tool

アーカイブには専用のフォームを付けます。ページツリーのフォームは URL ではなく Tool を指名します。
`tools/memos/add.go` を作ります。

```go
// tools/memos/add.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// AddInput は保存するメモ。
type AddInput struct {
	// Body はメモの本文。必須で、200 文字まで。
	Body string `input:"body" check:"required,maxlen=200"`
}

// Added は保存したメモ。
type Added struct {
	Body string `json:"body"`
}

// AddOptions: メモの追加は何も失わず、アプリの外に触れない。
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add はメモを 1 件、サインインしたアカウントのものとして保存する。
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	user, ok := auth.User(ctx)
	if !ok {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	if _, err := queries.CreateMemo(ctx, user.AccountID, in.Body); err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{Structured: Added{Body: in.Body}, Text: "Added a memo."}, nil
}
```

`check` タグは第2章で `createMemoInput` に付けた規則と同じです。`payload` ではなく `input` と
書くのは、Tool がフォームのフィールドも MCP クライアントの引数も同じように読むからです。
2 つの `memos` パッケージは、名前が同じだけの別パッケージです。両方を import するものはありません。

ホームの登録型 `POST /memos` はそのまま残します。メモを書く道が 2 つあっても構いません。
別々のページだからです。エージェントからも呼べるのは Tool のほうです。

### 2つのツリーを生成に知らせる

どちらのツリーも、`popcornweb.toml` に名前が載るまで読まれません。`[generate]` に 2 行足します。

```toml
# popcornweb.toml — [generate] の中、pages の隣
resources = ["resources"]
tools = ["tools"]
```

用途に書けるのは存在するディレクトリだけです。だから 2 つのファイルを作ったあとに書きます。

### ページ

`pages/archive/page.pw.html` を作ります。

```html
// pages/archive/page.pw.html
package archive

import "memoapp/resources/memos"

load list = memos.List()

export component Page(): html {
  <h1 class="text-3xl font-bold">Archive</h1>
  <form server-action="memos.add" class="mt-6 space-y-2">
    <textarea name="body" rows="3" required maxlength="200"
      class="w-full rounded-lg border border-slate-300 p-3"></textarea>
    <button type="submit"
      class="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white">Add</button>
  </form>
  <ul class="mt-8 space-y-2">
  {for memo in list.Memos}
    <li class="rounded-lg border border-slate-200 p-3">{memo.Body}</li>
  {/for}
  </ul>
}
```

`load list = memos.List()` は、ページが 1 バイトも書く前に Resource を呼びます。以後 `list` は
`MemoList` です。フィールドは Go の名前で読むので `memo.body` ではなく `memo.Body` です。型は
テンプレートが宣言したものではなく、Resource 自身の Go の構造体だからです。このファイルに
`type Memo` が無いのも同じ理由です。

`server-action="memos.add"` は Tool をオペレーション ID で指名します。ID はパス
`tools/memos/add.go` から決まります。生成はフォームを `AddInput` と突き合わせます。Tool が
取らないフィールドや `body` の欠落は、最初の送信ではなく `pw generate` の時点で、フォームの位置で
失敗します。フォームは `/archive` 自身へ POST し、そのルートが `Add` を動かし、`/archive` へ
`303` を返します。戻った先で一覧がもう一度読み込まれます。

### 知らない人を入れない

Resource は匿名の呼び出しを拒みますが、拒否は `401` のページであってログインではありません。
匿名の読者をサインインへ送るのはガードの仕事で、第4章ですでに設定してあります。
`config.dev.toml` に新しいパスを足します。

```toml
# config.dev.toml — [auth] の中
protection.include = ["/", "/memos", "/archive"]
protection.unauthenticated = "redirect"
```

ページもその `POST` も `/archive` なので、両方がこれで守られます。

サインインした状態で `/archive` を開くと一覧が出ます。アーカイブのフォームからメモを足すと、
いちばん上に現れます。サインアウトしてもう一度開くと、IdP のログイン画面に着きます。ルートは
2 つになり、どちらにも自分の Go はありません。

### ページが自分の Go を持たない理由

このツリーのページは、テンプレートと、せいぜいその隣の純粋な Go のヘルパーです。ハンドラの
つもりで `func Load` を宣言した `page.go` を書くと、生成は止まり、その仕事それぞれの行き先を
告げます。

```
pages/archive/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with auth.protection.include
```

こう分けるのは、人にできることをエージェントにもできるようにするためです。アーカイブが見せる
ものはすべて `memos.list` で、アーカイブが起こす変更はすべて `memos.add` です。だから MCP で
つながったクライアントも同じコードを通して同じメモを読み書きし、そのコードの規則は両方に
かかります。同じ理由で、ページツリーの `external` は `context.Context` を取れません。取れば、
どの Resource も公開していない読み取りになってしまいます。唯一の例外が 6 節のライブのソースです。

### 下にあるものすべてに1つのレイアウト

`pages/layout.pw.html` はすでにあります。その下のページすべてを包みます。

```html
// pages/layout.pw.html
package pages

export component Layout(children: html): html {
  <div class="mx-auto max-w-2xl p-8"><slot required /></div>
}
```

レイアウトは `children: html` を宣言しなければなりません。生成されたチェインが呼ぶ
ラッパーを、コンパイラはその形にだけ出力するからです。ただし最も外側の枠ではありません。
doctype と `<head>` は `templates/document.pw.html` が持ったままで、それがレイアウトの
チェインを外側から包みます。

このレイアウトの連鎖が、部分更新で再利用する範囲を決めます。

## 4. 部分更新: レイアウトはもうそこにあった

ツリーの 2 つのページを互いにリンクします。

```html
// pages/about/page.pw.html — Page の中、段落の下
<a href="/archive" class="text-indigo-600 underline">Archive</a>
```

```html
// pages/archive/page.pw.html — Page の中、h1 の下
<a href="/about" class="text-indigo-600 underline">About</a>
```

Archive をクリックするとブラウザは `/archive` を取りに行き、すでに持っていた document shell と
レイアウトを捨て、全部を描き直します。2つのページはその外枠を共有していて、どちらも
変わっていないのに、です。

それを止めます。これはプロジェクトの設定ではなく実行時の設定なので、置き場所は
`config.dev.toml` です。`pw init` が `enabled = false` とコメントアウトした鍵の形で
すでに書いています。

```toml
# config.dev.toml
[html.update]
enabled = true
validator_key = "${HTML_UPDATE_VALIDATOR_KEY}"
```

```sh
export HTML_UPDATE_VALIDATOR_KEY=$(openssl rand -base64 32)
```

この環境変数は `pw dev` の前にも `pw migrate` の前にも必要です。設定されていない環境変数を
参照する設定ファイルは読み込みに失敗し、どちらのコマンドもこのファイルを読むからです。

同じ URL は、完全な文書を求めるものには完全な文書を返し続けます。初回訪問、リロード、
クローラー、`curl`。すでにレイアウトを持っているページに対してだけ、実際にマークアップが
変わった境界を返します。

見てください。ページの上には見るものが何もないからです。ブラウザのネットワークパネルを
開いて Archive のリンクを押します。`/archive` へのリクエストに `Pw-Render` と
`Pw-Manifest` が付いていて、後者がそのページのすでに持っている中身です。返ってくるのは
文書ではなく、数百バイト単位の差し替え指示です。同じ URL を `F5` でリロードすれば
完全な文書に戻ります。リロードには、説明すべきページが無いからです。

主張のもう半分は、コマンド1つで済みます。

```sh
curl -s http://localhost:8080/about | head -5
```

doctype、`<head>`、レイアウト、ページ。何も削られていません。更新ヘッダを送らない
クライアントは劣化したクライアントではなく、ブラウザがそう言うまでどの応答もたどる
経路がそれです。

Resource は変えていません。テンプレートも変えていません。描画されたチェインのレイアウトと
ページはどれも最初から境界なので、再利用のために書いたレイアウトのチェインが、そのまま
部分更新の欲しい形になっていた、というだけです。

アーカイブのフォームも同じものをただで手に入れます。ネットワークパネルを開いたままメモを
足してみてください。送信は相変わらず `303` を返し、戻った先のページは文書ではなく更新として届きます。

鍵は飾りではありません。境界は自分が描画したバイトのダイジェストで識別され、エントロピーの
低い内容の鍵なしダイジェストは推測で確認できてしまいます。だから起動時に、鍵のない
`enabled = true` は提供されるのではなく拒否されます。

普通のコンポーネント呼び出しは境界になりません。これは意図的で、そうでなければ500行の
リストが毎リクエストに500個の項目を載せることになります。レイアウトでない領域を境界に
したくなったときの話は[部分更新](/ja/guides/cross-layer/partial-updates/)にあります。

## 5. 非同期: データが届く前に描画する

アーカイブのページは、1 バイトも送る前に `memos.list` を待ちます。これは偶然ではなく約束です。
load はすべて最初のバイトより前に終わるので、失敗した load がまだステータスを選べ、読み取りが
1 つ欠けたままページが描画されることはありません。メモが 100 件なら誰も気づきません。1 年分の
レポートなら、読者は空のタブを眺めることになります。

非同期描画はその結合を切ります。ただし、描画を先へ進めながら遅い処理を始める誰かが要り、
ページツリーにはそれがいません。ページは自分の Go を持たず、そこでの async external は
データベースへ届くコンテキストを取れないからです。そこでこの節はホームのページに戻ります。
そのハンドラは、もう自分のものになっている Go です。

引数に `async` を付け、`await` ブロックの中で読みます。

```html
// handlers/home.pw.html
package handlers

type Memo {
  id: int
  body: string
}

// changed: memos は完成した値ではなく、保留中の値になった。
export component Home(displayName: string, memos: async Memo[]): html {
  <h1 class="text-3xl font-bold">{displayName}'s memos</h1>
  <a href="/archive" class="text-indigo-600 underline">Archive</a>
  <form method="post" action="/auth/logout"><button type="submit">Sign out</button></form>
  <form method="post" action="/memos" class="mt-6 space-y-2">
    <textarea name="body" rows="3" required maxlength="200"
      class="w-full rounded-lg border border-slate-300 p-3"></textarea>
    <button type="submit"
      class="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white">Add</button>
  </form>
  {await list = memos}
    <ul class="mt-8 space-y-2">
    {for memo in list}
      <li class="rounded-lg border border-slate-200 p-3">{memo.body}</li>
    {/for}
    </ul>
  {fallback}
    <p class="mt-8 text-slate-500">メモを読み込んでいます…</p>
  {/await}
}
```

アーカイブへのリンクも新しく足しました。ホームが行き止まりにならないようにするためです。

`home` はスライスの代わりにハンドルを渡します。

```go
// handlers/home_handler.go — home の末尾。ループと WriteHTML を置き換える
	pw.WriteHTML(w, r, Home(HomeParams{
		DisplayName: user.DisplayName,
		// new: ここで自分の goroutine の中で処理が始まり、描画はそれを待たずに進む。
		Memos: pw.Go(r.Context(), func(ctx context.Context) ([]Memo, error) {
			var list []Memo
			for row, err := range queries.ListMemos(ctx, user.AccountID) {
				if err != nil {
					return nil, err
				}
				list = append(list, Memo{Id: row.Id, Body: row.Body})
			}
			return list, nil
		}),
	}))
```

import に `"context"` を足し、`WriteHTML` の前にあったループは消します。

ストリーミングの API を呼ぶことも、ヘッダを立てることも、flush を仕込むこともありません。
`pw.WriteHTML` は組み上がった文書に await 境界があるかを尋ね、自分で経路を選びます。
境界のないページは今までどおりのバッファされたレスポンスのままです。レスポンスが
ストリームされるかどうかはテンプレートの性質であって、ハンドラごとに繰り返す判断ではありません。

`fallback` は必須で、そこがこの設計の正直なところです。値が存在する前に境界は何かを
描画しなければならず、フレームワークがそれを勝手に決めることはしません。

`/` をリロードしても、その fallback はまず見えません。SQLite から4行取るのは
ブラウザが描くより速いからです。遅い場合を一瞬だけ本物にしてみてください。`pw.Go` の
クロージャの先頭に `time.Sleep(2 * time.Second)` を置き、`"time"` を import して
リロードします。

見出しはすぐ出ます。その下に **メモを読み込んでいます…**。2秒後、リストがそれを置き換えます。
ネットワークパネルに2本目のリクエストは出ません。1本目がまだ開いたままだからです。
1つの応答が分割して届き、最初の一片が役に立った、ということです。

2秒は `html.async_timeout` の内側で、既定は3秒です。それを超えた境界が応答を
止めてしまうわけではありません。何が起きるかは
[非同期描画](/ja/guides/cross-layer/async-rendering/)にあります。

Sleep は戻してください。仕組みを見るための手段であって、置いたままにすると、
このページのリロードが以後ずっと何も示さない実演になります。

## 6. ライブ: 届き続ける領域

非同期は一度で確定します。通知の数、キューの深さ、チャットのログはその逆を求めます。
サーバーが新しいことを知ったとき、いま見られているページがそれを言うべきだ、という話です。

ライブのソースを宣言し、同じ `await` 節に束縛します。

```html
// pages/archive/page.pw.html — コンポーネントの上
external live MemoCount(): int
```

```html
// pages/archive/page.pw.html — Page の中、h1 の下
{await total = MemoCount()}
  <p class="text-slate-500">{total} 件</p>
{fallback}
  <p class="text-slate-500">数えています…</p>
{/await}
```

`{live}` 節はありません。値がどのくらいの頻度で届くかを言ったのは待ち受け側ではなく、
宣言のほうだからです。`async` から `live` に変わったソースは、それを呼ぶテンプレートを
1つも変えません。

Go の側は、終わらないシーケンスです。

```go
// pages/archive/live.go
package archive

import (
	"context"
	"iter"
	"time"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
)

// MemoCount はこのアカウントのメモ数を、5秒ごとに繰り返し報告する。
//
// ライブのソースにコンテキストは必須。終わらないシーケンスには、それ以外に
// 戻る理由がなく、購読より長生きする goroutine は上限のないリークになる。
// これはリクエストのコンテキストでもある。購読はページ自身のルートで応答されるので、
// 最初の描画でセッションを解決したミドルウェアが、これにも同じことをしている。
func MemoCount(ctx context.Context) iter.Seq2[int, error] {
	return func(yield func(int, error) bool) {
		user, ok := auth.User(ctx)
		if !ok {
			return
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				count := 0
				failed := false
				for _, err := range queries.ListMemos(ctx, user.AccountID) {
					if err != nil {
						// yield したエラーは配信であって終端ではない。境界は
						// recover の部分木を出し、次の正常な値がそれを本来の
						// 内容に戻す。
						if !yield(0, err) {
							return
						}
						failed = true
						break
					}
					count++
				}
				if failed {
					continue
				}
				if !yield(count, nil) {
					return
				}
			}
		}
	}
}
```

全行を読んで数えるのは、クエリとしては間違っていて、例としては正しい。第3章がすでに
与えたものだけで書けているからです。本物は `ListMemos` の隣に置く `count(*)` の
ステートメントです。

`/archive` を2つのタブで開き、片方でメモを足して、もう片方の数字が5秒以内に動くのを
見てください。Resource もレイアウトも、これが起きていることを知りません。ライブのソースは
生成されたコードが購読のコンテキストとともに呼ぶので、組み立てるハンドルも `Params` に
通すものもありません。

![ライブで更新される2件という件数と、保存された2行のメモを表示するアーカイブページ](../../../../assets/screenshots/tutorial-page-tree.png)

手を出す前に知っておく価値のある代償が1つ。配信は境界の部分木を丸ごと置き換えるので、
長いリストを包んだライブ領域は毎回そのリストの長さを払います。実際に変わる部分の周りに
境界を置いてください。上の件数を、リストに畳み込まずに独立した `await` ブロックにして
あるのはそのためです。

そしてこれは、読者1人につき接続が1本開く唯一のモデルです。それを守る境界と、5秒間隔の
ポーリングのほうが良い場面は[ライブ描画](/ja/guides/cross-layer/live-rendering/)にあります。

## 5章かけて作ったもの

最初の描画のあとにページが変わる3つの方法と、それぞれが存在する理由。

- **部分更新**は何の代償もありません。再利用のために書くレイアウトのチェインが、
  そのまま差分の欲しい形だからです。
- **非同期**は `fallback` と `pw.Go` を代償に、いちばん遅いクエリが答える前に
  使えるようになるページを買います。
- **ライブ**は接続1本と境界の抑制を代償に、読者が何もしなくても正しいままのページを買います。

3つは組み合わせられます。1つの `await` 節が確定する束縛とライブの束縛を同時に持てますし、
3つとも使うページは普通のページです。

そしてどれも、クライアント側のフレームワークではありません。読者が受け取ったのは最初の
バイトから最後のバイトまでサーバーが描画した HTML で、関わったブラウザのコードは、
出来上がったマークアップを所定の位置へ移す小さなモジュール1つだけです。

- [探索型ルーティング](/ja/guides/cross-layer/discovered-routing/) — アクション、
  動的セグメント、そしてページという形がどこで終わるか。
- [非同期描画](/ja/guides/cross-layer/async-rendering/) — 3つの節と、境界の待ち時間を
  何が縛るか。
- [テスト](/ja/productivity/testing/) — ハンドラのテスト。ログインの全工程を1リクエストで
  済ませるヘルパーもあります。
- [pw build](/ja/pw/project/build/) — デプロイするバイナリを作る。

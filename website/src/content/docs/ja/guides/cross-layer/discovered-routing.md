---
title: 探索型ルーティング
description: ディレクトリツリーからルートを生成します。ページテンプレートを置いたディレクトリが、そのまま配信ルートになります。
sidebar:
  order: 3
---

ウェブサイトの大半は `GET` のページであり、それを配信するコードの大半は同じ3行の
繰り返しです。パターンを登録し、URL を復号し、テンプレートを描画する。ディレクトリ
構成は既に URL 空間を表しているのに、ルータはそれを Go で言い直しているだけで、
どちらか片方だけをリネームした瞬間に両者はずれます。

探索型ルータはこの言い直しを取り除きます。ページテンプレートを入れたディレクトリを
作れば、そのディレクトリがルートです。

```
pages/
├── page.pw.html                → GET /
├── layout.pw.html
└── users/id_/page.pw.html      → GET /users/{id}
```

これらを登録するコードはどこにもありません。`pw generate` がツリーを歩いて登録を
書くので、ファイルシステムは真実の写しではなく真実そのものになります。

## コード生成

このツリー歩きは、プロジェクトの他の部分と同じ生成ステップです。ツリーの根に
`routes_pw_gen.go` を書き、あわせてページの描画関数とパラメータ構造体をそれぞれの
テンプレートの隣に書きます。どれもビルド出力で、Git は無視し、生成し直せば作り直されます。

走らせ方は 3 つあります。`pw dev` はプロジェクトのソースを監視していて、変わるたびに
生成し直し、リビルドして再起動します。ディレクトリを作るだけでルートが増えるのは
このためです。`pw build` はコンパイルの前に生成します。
[`pw generate`](/ja/pw/project/generate/) はその同じ作業をコンパイラの手前で止めた
もので、TinyGo や自分で書いた `go build` がコンパイルを持つ場合に使います。手で 1 回
走らせるときも同じコマンドです。

`popcornweb.toml` では、このツリーを `pages` の目的に挙げます。

```toml
[generate]
pages = ["pages"]
```

ツリーの根を挙げるのはここだけで、他の目的には書きません。ディレクトリ構造まるごとで
1 回の生成であって、独立したソースが並んだフォルダではないからです。中身が `.pw.html`
であるにもかかわらず `pw init` が `generate.templates` に入れないのは、そういう理由です。
両方のルータを持つプロジェクトなら、`generate.templates` がハンドラとテンプレートの
ディレクトリを、`generate.pages` がツリーを挙げることになります。目的の一覧は
[`pw generate`](/ja/pw/project/generate/)にあります。

## 2つのルータ、1つの mux

これはハンドラパッケージを置き換えるものではありません。両者は共存し、プロジェクトは
どちらか一方でも両方でも持てます。

| | 登録型ルータ | 探索型ルータ |
| --- | --- | --- |
| ルートの出どころ | Go で書いた登録 | `page.pw.html` を持つディレクトリ |
| メソッド | 任意 | ページは `GET`、アクションは `POST` |
| レスポンス | ハンドラが書いたもの | 常に描画されたページ |
| 入力 | パス、クエリ、ヘッダ、Cookie、ボディ、multipart | パスとクエリ |
| OpenAPI 生成 | 出る | 設計として出ない |
| 失敗する条件 | パターンがコンパイル時定数でない | ディレクトリ名が正当な Go パッケージ名でない |

違いは目的ではなく適用範囲です。登録型ルートから HTML を返すのはごく普通のことで
きちんとサポートされています。探索型はその汎用性を1つの形と引き換えにし、その形の
内側では登録を一切書きません。

大事なのは、その形の中に何があるかより、どこで終わるかです。ページはテンプレートを
描画する `GET` であり、そのアクションはレスポンスを自分で組み立てる `POST` です。
ファイルのダウンロード、Webhook、`PUT`、OpenAPI ドキュメントに載せたいエンドポイント
——どれもページではありませんが、どれも扱いにくくはなりません。それらは登録型ルート
であり、このルータが存在する前から本来そこが居場所だったからです。

だから2つは交渉せずに1つの mux を共有します。

```go
mux := handlers.Handlers()  // 登録型: 自分の API
pages.Register(mux)         // 探索型: ウェブサイト
```

登録順は関係ありません。生成された `GET /{$}` は手で登録したサブツリーを覆わず、
未マッチのパスは 404 のまま、`GET` しか無いページへの `POST` は 405 のままです。
現実に起きる衝突は1つだけで、同じメソッドとパスを2回登録すると標準ライブラリが起動時
に panic します。黙って上書きされるよりは大きな音を立てる失敗ですが、同時に、その
パターンを既に手で登録しているサーバーにページを1つ足すと壊れうる、ということでもあり
ます。

OpenAPI ドキュメントは公開された API 契約を記述するものです。HTML のページはそれでは
なく、ページのアクションエンドポイントはそのページの実装詳細なので、どちらも載りません。
この除外は設計から自動的に出てくるものではなく、意図的に維持されています。生成された
レジストリは登録の塊であり、それを読み返す実行はすべてのページを API ルートとして
文書化してしまうからです。

## ルートディレクトリの命名

ルートディレクトリは Go パッケージでもあり、それが動的セグメントの綴りを決めます。

```
pages/users/id_/page.pw.html      → GET /users/{id}
pages/files/rest__/page.pw.html   → GET /files/{rest...}
```

末尾のアンダースコア1つが動的セグメント、2つが catch-all です。

ファイルベースのルータを使ったことがあれば、`users/[id]/` を期待したはずです。そう
綴らない理由は趣味ではありません。Go のツールチェーンは、ビルド制約を評価するより
前、パッケージパターンの照合中に不正な import パス要素を拒否します。つまり
`pages/users/[id]/page.go` が1つあると、そのパッケージが壊れるのではなく、モジュール
全体の `go build ./...` が壊れます。`{id}` `$id` `@id` `:id` `(group)` `-id` も
同じように失敗し、探索はそれらを先に拒否して理由を述べます。

除外も同じ権威に従います。先頭が `_` や `.` のディレクトリ、そして `testdata` は
無視されます。Go のツールチェーンが既に無視しているからです。ツリー内のプライベート
なフォルダは、先頭のアンダースコア1文字で済みます。

1つだけ自明でない綴りがあります。ルートページは `GET /` ではなく `GET /{$}` で
登録されます。標準ライブラリでは裸の `/` は前方一致パターンであり、未マッチのパスを
404 にせず全部拾ってしまうためです。

## ページとは何か

ページはテンプレートです。リクエストと描画の間に、自分で書くものはありません。ハンドラが
担っていたはずの仕事には、それぞれ別の置き場所があります。

| 仕事 | 置き場所 |
| --- | --- |
| データを読む | プロジェクトの `resources/` ツリーにある関数を `load` で呼ぶ |
| データを変える | フォームの `server-action` が名指しする `tools/` のオペレーション |
| サインインを求める | `auth.protection.include` と `protection.unauthenticated` |
| 誰が読めるか・操作できるかの規則 | オペレーションの `pw.ResourceOptions` / `pw.ToolOptions` の `Authorize` |

データを取るページは `resources/` ツリーのパッケージを import して
[`load`](/ja/reference/template-syntax/#load--リソースを読む) を宣言します。読み込みは
ページ自身のソースに現れます。

```html
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string): html {
<h1>{user.Name}</h1>
}
```

`users.Get` は `func(ctx context.Context, in GetInput) (User, error)` の形の関数で、隣に
`GetURI` 定数を持ちます。MCP クライアントが Resource として読むのと同じ関数です。ページが
`load` からしか読まないので、人がページで見られるものはすべて MCP からも読めます。ページツリーの
`external` が `context.Context` を受け取れないのも同じ理由です。受け取れると、どの
Resource にも出ていないデータをテンプレートに読ませてしまいます。ページツリーの external
は、書式を整える純粋な補助関数のためのものです。例外は `external live` で、context を
受け取ったままです。値を送り続けるフィードは、`load` で置き換えられる一回きりの読み取り
ではないからです。

誰がサインインしているかも、ほかと同じデータです。それを表示するページは、
`auth.User(ctx)` を読む Resource を load します。ログインを持つ探索型だけのプロジェクトには、
`pw init` がちょうどその形を書きます。`resources/account/get.go` が `Viewer` を返し、
ルートのページが `load viewer = account.Get()` を宣言します。

テンプレートの隣の `page.go` は任意で、置くのはそうした補助関数とライブのソースだけです。
かつてページには、レスポンスを自分で組み立てる `func Load(w http.ResponseWriter,
r *http.Request)` という入口がありました。それは無くなり、まだ `Load` を宣言している
`page.go` は、上の表と同じ行き先を告げて生成が止まります。

```
pages/users/id_/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with auth.protection.include
```

本当にレスポンスを自分で持たなければならないもの、たとえばファイルを流す、Webhook に答える、
といったものは最初からページではありません。ルートとして登録してください。

### 入力

入力はコンポーネントに宣言します。先頭の引数はそのルートの動的セグメントでルート順、
それ以降は引数名をキーとするクエリパラメータです。

```html
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string, page: int?): html {
<h1>{user.Name}</h1>
<p>page {page}</p>
}
```

このリストはコンポーネントのものです。ページの入力とは URL が運ぶものであって、
それ以外に読む者はいません。

URL はオブジェクトを運ばないので、入力はスカラーです（ひとつだけ例外があり、後述します）。
末尾に疑問符を付けて宣言したクエリパラメータはポインタにバインドされ、それを補助関数が読みます。

```html
external PageNumber(page: int?): int

export component Page(id: string, page: int?): html {
<p>page {PageNumber(page)}</p>
}
```

```go
func PageNumber(page *int) int {
	if page == nil {
		return 1
	}
	return *page
}
```

### 同じキーが繰り返される場合

例外は配列です。繰り返しキーは URL がもともと運べるものだからです。チェックボックス群や
複数選択は、チェックされたコントロールごとに1組のペアを送ります（`?tag=boots&tag=hats`）。
配列として宣言した入力は、それを URL が書いた順に全部受け取ります。

```html
export component Page(tag: string[]): html {
<ul>{for t in tag}<li>{t}</li>{/for}</ul>
}
```

配列を宣言するのは、そのキーが実際に繰り返されうる場所だけにしてください。
`?tag=a&tag=b` を `tag: string` で受けると `a` だけが入り、警告は出ません。
配列宣言はまさにその状況を置き換えるためにあります。

繰り返しキーだけが読まれる綴りであることから、三つのことが決まります。

- キーが無い場合と、空値しか持たない場合は、どちらも空配列になります。空欄の
  フィルタは何も足しません。配列入力に `?` を付けないのはこのためです。
  空であること自体が「無い」を意味します。
- `?tag[]=boots` は何にもバインドされません。ブラケットは Go でもブラウザでも
  ただのキー文字なので、この URL は `tag[]` という名前のキーを指しています。
  どんな宣言でも綴れない名前です。ブラケット記法は PHP と Rack 系のものです。
- `?tag=boots,hats` はカンマを含む1要素です。`%2C` にエンコードしても変わりません。
  クエリは分割されうるより先にデコードされるからです。カンマ結合の綴りを
  まったく読まないのはこのためです。

パスセグメントは配列にできません。セグメントは1つの値しか運ばず、キャッチオールは
残り全体を1つの文字列として束縛します。

省略可能な形はこのためにあります。これがないと `?page` の未指定と明示的な `?page=0` が
同じ値になり、既定値は誰にも見えないデコーダの中に置くしかありません。あれば、`?page` の
既定値は探す人の目に入る補助関数の中に置けます。

### load が失敗したとき

ページの load は最初の1バイトを書く前にまとめて走るので、load のエラーはまだ
ステータスを選べます。リソースが `pw.ErrNotFound` を返せば `404`、リソースの入力が
拒む引数なら `400`、`pw.ToolFailure` なら `422`、それ以外は `500` です。
`pw.Forbidden` のような [problem コンストラクタ](/ja/guides/frontend/responses/#コンストラクタ)は
名乗ったステータスを保ちます。読み込みが1つ欠けたままページが半分だけ描画される
ことはありません。

```go
// resources/users/get.go
func Get(ctx context.Context, in GetInput) (User, error) {
	row, ok := store.User(in.ID)
	if !ok {
		return User{}, pw.ErrNotFound
	}
	return User{Name: row.Name}, nil
}
```

リダイレクトはリソースの答えではありません。同じリソースを読む MCP クライアントには
辿る先が無いからです。そしてページにはそれを書く自分の Go が無いので、リダイレクトには
ページ単位の置き場所がそもそもありません。ページがふつう欲しがるもの、つまり匿名の読み手を
サインインへ送るリダイレクトは `auth.protection` から来ます。パスを `protection.include` に
並べて `protection.unauthenticated = "redirect"` にすれば、ページやその load が動く前に
ガードがリダイレクトします。匿名の呼び出しに答えてはいけない Resource は、それでも
`pw.Unauthorized()` か `Authorize` の規則で自分でも拒みます。ガードが守るのは列挙したパス
だけだからです。

データではない理由で一部の訪問者を別の場所へ送りたいページ、たとえば初期設定を終えていない
人を案内するページは、`Authorize` がリダイレクトを返すリソースを `load` します。load は何も
書き出す前にそれで失敗するので、ページはそのリダイレクトで答えます。

```go
// resources/onboarding/status.go
var StatusOptions = pw.ResourceOptions{Authorize: onboarded}

func onboarded(ctx context.Context) error {
	if !setup.Done(ctx) { // 規則はアプリケーションのもの
		return pw.SeeOther("/welcome")
	}
	return nil
}
```

MCP クライアントにはこのリソースが拒否され、一覧にも出ません。そこではそれが正しい答えです。
リダイレクトは画面の都合だからです。これは、見ているのが誰かで決まる判断にだけ使ってください。
終了したオークションからロビーへ、のようにレコードで決まるリダイレクトは、やはりリソースの答えでは
ありません。終了した状態を見せてください。廃止したアドレスは、リダイレクトを書く登録型のルートです。
[リダイレクト](/ja/guides/frontend/responses/#リダイレクト)を参照してください。

## レイアウト

祖先の `layout.pw.html` が、その下の全ページを外側から順に包みます。

```html
package pages

export component Layout(children: html): html {
<div class="page"><slot required /></div>
}
```

レイアウトが取り得る形は2つの規則で縛られます。

**`children: html` を宣言しなければなりません。** テンプレートコンパイラがラッパー
バインダを出力するのはその形に対してだけなので、宣言がなければ生成されたチェーンが
呼ぶものが存在しません。探索は宣言の欠落を報告し、Go コンパイラには任せません。

**読めるのは自分のディレクトリ以上の動的セグメントだけです。** `pages/users/` の
レイアウトは `/users/{id}` の `id` を読めません。深いセグメントに依存するラッパーは
そのセグメントが変わったときに再利用できず、それこそが祖先レイアウトの価値そのもの
だからです。

ドキュメントシェルはフレームワークのものであり続けます。`templates/document.pw.html`
が doctype・`<head>`・`<body>` を所有し、ページはクラシックなハンドラのページと
まったく同じようにその内側で描画されます。だからページテンプレートはページの内容だけ
を持ちます。ツリーの中に置かれた `document.pw.html` は適用されません。

## ディレクトリコンテキスト

レイアウトが描くのは枠で、レイアウトを描くのはブラウザだけです。
[MCP Apps のホスト](/ja/guides/mcp/apps/)はページだけを、レイアウトなしで表示します。
ですから、URL が指す組織のように、あるディレクトリより下の全ページが必要とする状態は
レイアウトに置きません。`context.go` に置きます。こちらはブラウザでもホストでも
同じように動きます。

```go
// pages/orgs/org_/context.go
package org_

import (
	"context"

	"example.com/app/internal/store"
	"github.com/shibukawa/popcornweb/pw"
)

// Org は /orgs/{org} より下の全ページが context として読む値です。
type Org struct {
	Slug string
	Name string
}

func Context(ctx context.Context, route RouteParams) (Org, error) {
	org, err := store.Org(ctx, route.Org)
	if err != nil {
		return Org{}, pw.ErrNotFound
	}
	return Org{Slug: org.Slug, Name: org.Name}, nil
}
```

ディレクトリより下のテンプレートは、この値を `context` という名前で読みます。
load の引数からも読めるので、コンテキストからページのデータへ値を渡せます。

```html
load projects = projects.List(org: context.Slug)

export component Page(): html {
<h1>{context.Name}</h1>
<ul>{for p in projects.Items}<li>{p.Title}</li>{/for}</ul>
}
```

`RouteParams` はそのディレクトリ自身のルート引数です。ですからコンテキストが読めるのは、
レイアウトと同じく自分以上のセグメントだけです。自分のページを持たないディレクトリにも
`RouteParams` はあります。生成がそのディレクトリの `route_pw_gen.go` を書くからです。
コンテキストは外側から順に、どの load よりも先に、描画が始まる前に動きます。エラーは
load のエラーと同じくページを止め、`pw.ErrNotFound` なら `404` です。

コンテキストは小さく保ちます。1つの組織を読む2つのページがそれぞれ組織を load する
必要はありませんが、ページ固有のデータを置く場所ではありません。それは引き続き `load`
で読み、エージェントもリソースとして読めるようにしておきます。Go のパッケージの性質から
規則が2つあります。コンテキストの型は、そのディレクトリかツリーの外で宣言し、ツリー
最上位のパッケージには置きません。各ページのパッケージは、最上位のパッケージを import
できないからです。また、独自の `func Load` で応えるルートではコンテキストは動きません。

## 生成されるもの

```
pages/
├── layout.pw.html
├── layout_pw_gen.go     コンパイル済みレイアウトコンポーネント
├── page.pw.html
├── page_pw_gen.go       コンパイル済みページコンポーネント
├── route_pw_gen.go      そのルートの引数とデコーダ
├── routes_pw_gen.go     Register、RenderFragment、Routes、Actions
├── views_pw_gen.go      MCP Apps 向けに登録したツリーのページ
└── users/
    ├── context.go       任意。下の全ページが共有する状態
    └── id_/
        ├── page.pw.html
        ├── page.go      任意の純粋な補助関数
        ├── page_pw_gen.go
        └── route_pw_gen.go
```

レジストリはツリーのルートに置かれ、他のどこにも置かれません。自然な設計は各ページの
隣に composer を置くことですが、それは動きません。リーフは祖先レイアウトのためにルート
を import するので、ルートがリーフを import すると循環になります。したがって合成は
レジストリに置かれ、生成される import はすべてツリーの下向きになり、上向きの辺は
どこにも存在しません。

すべてのページはクラシックなハンドラと同じレスポンス経路で描画されます。ドキュメント
シェル、[非同期レンダリング](/ja/guides/cross-layer/async-rendering/)、クローラの扱い、圧縮、
プロジェクトのエラーページは、ページが何も要求しなくても効きます。

## サーバーアクション

ページは `GET` ですが、ウェブサイトはそうではありません。フォームはどこかで Go に
届かなければならず、ページツリーではその届け先がプロジェクトの `tools/` ツリーにある
ツールです。フォームはツールを操作 ID で名指しします。

```html
<form server-action="users.retire">
  <input type="hidden" name="id" value={id}/>
  <input type="text" name="reason" required/>
  <button type="submit">退会させる</button>
</form>
```

`users.retire` を公開するのは `tools/users/retire.go` で、その `Retire(ctx,
RetireInput)` は MCP クライアントが `tools/call` で呼ぶのと同じ関数です。生成は
`method="post"`、操作を名指しする hidden の `_action` フィールド、CSRF フィールドを
足し、`action` は書きません。だからフォームはページ自身の URL へ POST します。
生成はそのパスに `POST` を登録し、そのルートは `tools/call` と同じバインダで
ツールを走らせて、ページへの `303` を返します。

手書きの `action="/users/42/retire"` に対してこれが買うものはコンパイラです。生成は
フォームをツールの入力構造体と突き合わせます。ツールが受け取らないフィールド、
フォームがいつも送るとは限らない必須の入力、どのツールも宣言していない操作 ID、
`<form>` 以外に置いた `server-action` は、どれもテンプレートの位置で生成を落とします。

### 何が到達可能か

ページの `POST` ルートが届くのは、そのページ自身のフォームが名指しした操作だけです。
プロジェクトのすべてのツールへ振り分けるわけではないので、別のツールを名指しする
細工された `_action` は拒否されます。それでもルートは何の権限も与えません。誰でも
到達でき、呼び出し側が操作してよいかはツールが決めます。セッションでログインして
いる人はすべてのスコープを持ち、bearer トークンで呼ぶ側はツールの `Scope` に縛られます。

ルートパッケージは、export したハンドラをもう公開しません。ルートパッケージにある
`func(w http.ResponseWriter, r *http.Request)` の形の export された関数は生成エラーに
なり、ツールとして宣言するよう伝えます。失敗、スコープ、古いハンドラを `tools/` へ移す方法は
[サーバーアクション](/ja/guides/interactivity/server-actions/)を参照してください。

## ルートテーブル

レジストリはファイルシステムが知っていることを出力し、それ以上は意図的に出しません。

```go
var Routes = []RouteInfo{
	{Pattern: "GET /{$}", Path: "/", Dir: "", Params: nil},
	{Pattern: "GET /users/{id}", Path: "/users/{id}", Dir: "users/id_", Params: []string{"id"}},
}
```

`Routes` がサイトマップやルートインスペクタの接合部になります。パターン、メソッド、
どのセグメントが動的かはツリーから来ます。動的セグメントが実際に取る値はアプリケー
ションのデータなので、アプリケーションのもとに残ります。

## コマンド

```bash
pw init mysite --router=discovered
```

ルータの質問には3つの答えがあります。`registered` はハンドラパッケージを、
`discovered` はページツリーを、`both` は両方を1つの mux 上に書きます。これはモード
ではなく出発点で、`pw add discovered` と `pw add registered` が後からもう一方を
インストールします。

```bash
pw new page
```

URL を尋ね、ディレクトリに変換し（`/users/{id}` → `users/id_/`）、何かを書く前に
全セグメントを検証し、テンプレートの隣に純粋なローダー補助関数を持つ `page.go` を置くかを
尋ねます。ページは何も登録しないので、後から
配線する作業はありません。

ツリーのルートが `pages` なのは `pw init` がそう書くからであって、その名前に意味が
あるからではありません。生成が読むのは purpose のリストです。

```toml
[generate]
handlers = ["handlers"]
templates = ["templates"]
pages = ["pages"]
```

ディレクトリを移動してこのエントリを書き換えれば、生成・生成されるパッケージ名・
`pw new`・`pw dev` のリロードがすべて追随します。ツリーのルートを `templates` にも
列挙することはありません。ツリーの実行が既にそのページとレイアウトのテンプレートを
コンパイルしており、フラットな実行が同じ出力を別の内容で奪うことになるからです。

`pw dev` は追加設定なしで新しいルートを拾います。監視はイベントの購読ではなくファイル
の比較であり、ルートには必ずそれをルートたらしめるテンプレートが伴うからです。

## この router が従わない2つの慣習

- **URL セグメントを持たないルートグループ。** 他のフレームワークが使う括弧の綴りが、
  import パスとして不正な文字だからです。
- **catch-all のより豊かな型付け。** catch-all は文字列としてバインドされます。

この2つは同じ衝突を2度見ているにすぎません。Go の規則とルーティングの慣習が食い違う
とき、勝つのは Go の規則のほうです。

フォームはこのリストに入りません。`<form server-action>` は JavaScript 無しで
ページ自身のパスへ POST して `303` で戻ります。ランタイムが載っていれば送信を横取りし、
ページへ戻るナビゲーションをします。トークンもフォームの中と、ランタイムが発行する
全リクエストに載るので、手で配線するものは残っていません。
[サーバーアクション](/ja/guides/interactivity/server-actions/)を参照してください。

そこで残るのは欠落というより規則です。ページの描画も、リンクによる遷移も、フォームの
送信も JavaScript を必要としません。`server-action` は `<form>` にしか置けないので、
ページがうっかりこの規則から外れることもありません。

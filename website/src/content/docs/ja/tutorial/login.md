---
title: 3. ログインする
description: ログインを入れ、アカウントごとに自分の一覧を持たせ、OAuth を通して Claude Code にそのアカウントの代わりに動いてもらう。
sidebar:
  order: 3
---

テーブルは1つ、一覧も1つ。ページを開いた人も、接続したエージェントも、全員がそれを全部
見ています。人ごとにメモを分けるには、いまのアプリケーションには尋ねようのない質問への
答えが要ります。これは誰なのか。

答える相手は2種類います。人はブラウザからサインインし、セッションを持ちます。Claude Code の
ようなエージェントは人の*代わりに*動き、その人が許可したアクセストークンを持ちます。
Popcorn Web はログインのルートも OAuth の認可サーバーも自分で提供し、1つの `[auth]` セクションが
両方の呼び出し側を受け持ちます。アプリケーション側に残るのは、列を1つ、絞り込みを1つ、
そして何にサインイン済みの呼び出し側を要求するかの判断だけで、それがこの章です。
ウィザードを含めて40分ほど。

:::note[ここから始めるには]
2章の続きです。テーブルに入ったメモ、`ListMemos` と `CreateMemo` を持つ
`queries/memos.pw.sql`、Resource の `resources/memos/list.go`、Tool の
`tools/memos/add.go`、ページの `pages/page.pw.html`、そしてどのアプリケーションも `/mcp` で
配信する MCP エンドポイント。
:::

:::caution[この章の範囲]
扱うのは**セッションとログイン、そしてエージェントのアクセストークン**です。認証方式の選択、
パスワードの保管、パスキーは扱いません。それらは[認証の組み込み](/ja/guides/backend/authentication/)の
担当で、エージェント側の全体は[認可](/ja/guides/mcp/authorization/)にあります。
:::

## 1. 機能を追加する

`pw dev` を止めてから実行します。

```sh
pw add auth
```

ウィザードが訊くのは3つです。`auth` を選び、次に `OIDC`、OIDC プロバイダを訊かれたら
**local emulator** を選びます。書き込む前に、レビュー画面が書き込む内容を並べます。

```
  Review
    Capability     auth
    Login          OIDC
    OIDC provider  Local emulator

    create  devidp.toml
    create  handlers/accounts.go
    create  migrations/00003_init_popcornweb_session.sql
    create  migrations/00004_init_popcornweb_auth.sql
    append  config.dev.toml
    append  config.prod.toml
    append  popcornweb.toml
    edit    cmd/memoapp/main.go
    then    pw migrate up
```

`devidp.toml` は開発用ユーザーの名簿で、`Administrator` と `Member` が載っています。
`pw dev` はこれをローカルの OpenID Provider から提供し、パスワードは検証しません。
だからこそ開発以外では決して動きません。

### ログインが置くもの

ログインはサーバー側に2種類のものを置きます。

**セッションは、誰がサインインしているかを表します。** ブラウザが持つ中身のないトークンの
先にあるレコードで、だからサーバー側から失効させられます。`config.dev.toml` の
`session.backend` は `pw init` が書いたままの `dev-volatile` なので、開発中のレコードは
プロセスの中にあり、再起動するとサインアウトされます。`00003_init_popcornweb_session.sql` は、
`rdb` バックエンドに切り替えたときに使うテーブルを作ります。

**ceremony レコードは、進行中のログイン1回分です。** プロバイダへ送り出してから戻ってくるまでの
1往復を照合するためのもので、使うのは1回だけです。`00004_init_popcornweb_auth.sql` はその
テーブルと、auth プラグインが持つほかのテーブルを作ります。6節の認可サーバーが確かめる
失効の記録もその1つです。

![auth はサインイン時に一度だけ動いて外部 IdP と往復し、決めたアカウント ID を session に渡す。session はそれ以降の毎リクエストでユーザーの状態を運ぶ。auth の下に外部 IdP と authstate、session の下に sessionstore が並ぶ図](../../../../assets/diagrams/auth-and-session.svg)

**ストアを実際にバイナリへ入れるのは import の方**で、設定キーではありません。
ストレージがオプトインだというのはこのことで、アプリケーションがリンクするのは設定した
バックエンドだけです。`edit cmd/memoapp/main.go` の行がそれです。承認すると、ファイルは
この形になります。

```go
// cmd/memoapp/main.go
package main

import (
	"context"
	"log"

	"github.com/shibukawa/popcornweb/pw"

	"memoapp/handlers" // 追加: RegisterAccounts の置き場所
	"memoapp/pages"

	// 設定した DSN が名指すエンジンを登録する。
	_ "github.com/shibukawa/popcornweb/database/sqlite"
	// session.backend = "rdb" を提供するのはこの import。ストレージはオプトイン。
	_ "github.com/shibukawa/popcornweb/sessionstore/sqlite"

	// 追加: 単発のログインレコードを置く先
	_ "github.com/shibukawa/popcornweb/authstate/sqlite"
)

func main() {
	// 追加: Run より前に入れる。ログインを処理する途中で
	// フレームワークがこれを呼ぶ。
	handlers.RegisterAccounts()
	// server.openapi_path で配る API ドキュメントと、/docs のリファレンス UI に
	// 名前を付ける。無ければどちらも "Application API" になる。
	if err := pw.SetOpenAPIInfo(pw.OpenAPIInfo{Title: "memoapp", Version: "0.1.0"}); err != nil {
		log.Fatal(err)
	}

	mux := pw.NewServeMux()
	pages.Register(mux)
	if err := pw.Run(context.Background(), mux); err != nil {
		log.Fatal(err)
	}
}
```

`main.go` はアプリケーションの持ち物なので、コマンドが黙って書き換えるべきではありません。
書き込む前にレビュー画面がこのファイルを名指しし、編集はパーサーが見つけた位置に差し込む
だけです。ファイルの残りはそのまま写されます。

`RegisterAccounts` は、いまウィザードが書いた `handlers/accounts.go` にあります。
中身は `auth.SetAccountResolver(resolveAccount)` の1行です。フレームワークはプロバイダで
身元を検証したあと、それがどのローカルアカウントなのかを `resolveAccount` に尋ねます。
初期版は身元そのものからアカウントを導出するので、アカウントのテーブルを持つ前から
ログインできます。ここでの `handlers/` はルートを1つも持ちません。アカウントの継ぎ目を
置くためのパッケージで、ページを提供するものは何も入っていません。

## 2. 何にサインインを要求するかを決める

`pw add auth` が `config.dev.toml` に足した `[auth]` は、何も保護していません。

```toml
protection.include = []
```

これは空のままにしておきます。このリストは手書きのハンドラのためのもので、ハンドラには
セッションが要ると言える場所がほかにないからです。ページは、誰のために描くかを自分の
`page.go` に `Access` という変数で宣言します。答えは3つです。誰にでも同じに描く
(既定で、宣言は要りません)、サインインしていてもいなくても描く (`pw.SignInOptional`)、
サインインした人にだけ描く (`pw.SignInRequired`)。

メモのページはトップページ `/` で、トップページにはサインインを必須にできません。
アカウントがなければ何もできないサービスでも、訪れた人には何のサービスでどう入るのかを
示すページが要ります。だから `pw generate` は `SignInRequired` と宣言した `/` を拒否します。
ホームページは両方のために描く、ということです。テンプレートの隣に `pages/page.go` を
作ってください。

```go
// pages/page.go
package pages

import "github.com/shibukawa/popcornweb/pw"

// Access: the home page is drawn for everyone. A signed-out visitor sees a
// way to sign in where the memos would be.
var Access = pw.PageAccess{SignIn: pw.SignInOptional}
```

ページの見た目はまだ変わりません。ページが読むもののうち、アカウントが要るものがまだ
ないからです。4節で一覧に持ち主ができ、アカウントのない訪問者に何を見せるかを
ページが知ることになります。

この宣言が覆うのは**ページだけ**です。エージェントは `/` を開きません。`memos.list` へは
`/mcp` から届きますし、`GET /_r/memos` と `POST /_tool/memos.add` も同じです。4節で規則を
Resource と Tool にも書くのはそのためです。

`popcornweb.toml` の方は、`pw add auth` が書いた内容がすでに望みどおりです。

```toml
[dev.idp]
enabled = true
config = "devidp.toml"
```

固定する `port` はありません。プロバイダは空いているループバックポートで待ち受けますが、
アプリケーションが自分のオリジンの `/_pw/idp` でそれを配信し、その URL が issuer になります。
これが効いてくるのは、issuer がアカウントを識別する要素の半分だからです。`resolveAccount` は
アカウント ID を `issuer + "|" + subject` から作ります。issuer がポートと一緒に動けば、
再起動のたびに同じ人に新しいアカウントが渡り、メモの一覧も空になります。

### コードを書く前にログインする

ループをもう一度起動してください。

```sh
pw dev
```

新しい2本のマイグレーションが適用され、いつもの出力に混じって、起動したプロバイダが
報告されます。

```
devidp: development identity provider on http://localhost:8080/_pw/idp; no password is checked
pw dev: identity provider http://localhost:8080/_pw/idp
pw dev:   login screen http://localhost:8080/_pw/idp/login
pw dev:   client pw-dev-xCD4SA98_as (secret injected as AUTH_OIDC_CLIENT_SECRET)
pw dev:   users admin, member
```

issuer とクライアント資格情報は環境変数としてアプリケーションに渡ります。
プロバイダに関する何も、コミットされるファイルには書かれません。

開発中の `server.origin` の既定である origin で、<http://localhost:8080/auth/login?next=/>
を開いてください。`127.0.0.1` ではなくこのホストを使います。ある origin で始めたログインが
別の origin の cookie に戻ってきたら、コールバックは照合するものを持たないまま届き、
拒否されます。

ログインはプロバイダのログイン画面へ進み、そこに2人のユーザーが待っています。
**Member** を選んでください。

![パスワードを検証しないと警告しつつ Administrator と Member を提示する開発用 ID プロバイダ](../../../../assets/screenshots/tutorial-login.png)

ブラウザが戻る先は、2章のままのメモページです。誰が書いたものも全部並んでいます。
セッションはもうあり、アプリケーションはまだ、それが誰のものかを尋ねていません。

その間に起きたことを、このプロジェクトは実装していません。プロバイダへのリダイレクト、
コールバック、検証、アカウントの照合、セッションレコード、cookie。3つのルート
`/auth/login`、`/auth/callback`、`/auth/logout` は機能と一緒に来たもので、あなたの
どのファイルもそれらに言及しません。

## 3. メモに持ち主を持たせる

テーブルは持ち主という概念より前に作られています。適用済みのマイグレーションを編集するのではなく、
列の追加を別のマイグレーションにします。`migrations/00005_add_memo_author.sql` を作ります。

```sql
-- migrations/00005_add_memo_author.sql
-- +goose Up
ALTER TABLE memos ADD COLUMN author TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE memos DROP COLUMN author;
```

既定値が効いています。2章で書いた行に持ち主はいませんし、行のあるテーブルに既定値なしの
`NOT NULL` 列は足せません。古いメモは空文字列の持ち主になります。空文字列であるアカウントは
存在しないので、テーブルには残ったまま、どこにも出てこなくなります。

`queries/memos.pw.sql` の2つのステートメントが持ち主を取るようになります。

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
```

ステートメントのパラメータを変えると生成される関数のシグネチャが変わるので、新しい引数を
渡すまで呼び出し側はコンパイルできません。両方保存すると、`pw dev` はそこで止まります。
生成はページが読み込むパッケージを型検査し、報告される失敗はこの2つです。

```
resources/memos/list.go:30:42: not enough arguments in call to queries.ListMemos
	have (context.Context)
	want (context.Context, string)
tools/memos/add.go:27:39: not enough arguments in call to queries.CreateMemo
	have (context.Context, string)
	want (context.Context, string, string)
```

この2つのエラーが、この章に残ったコードのすべてです。テーブルに列を足すのは
どのコンパイラにも見えないスキーマの変更ですが、*ステートメント*に列を足すのは、
すべての呼び出し側が答えなければならないシグネチャの変更です。呼び出し側はページではなく
Resource と Tool です。ページは一度もデータベースに触れていないからです。

## 4. 呼び出し側を読む

どの操作が走るよりも先に、フレームワークはリクエストを認証しています。ブラウザなら
セッションの cookie、エージェントなら bearer トークンです。`pw.RequestAuthenticationContext` は
どちらの結果も同じ形で答え、その `Subject` がアカウント ID です。

```go
// resources/memos/list.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: the list is always the caller's own.
type ListInput struct{}

// MemoList is the signed-in account's memos, newest first.
type MemoList struct {
	Memos []Memo `json:"memos"`
}

// Memo is one memo.
type Memo struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// ListURI is the resource's address. It is not a page URL.
const ListURI = "memos"

// ListOptions: new. Only a signed-in caller has a list.
var ListOptions = pw.ResourceOptions{Authorize: signedIn}

// signedIn refuses a caller with no account with 401, which signing in lifts.
func signedIn(ctx context.Context) error {
	if !pw.RequestAuthenticationContext(ctx).Authenticated {
		return pw.Unauthorized()
	}
	return nil
}

// List returns the signed-in account's memos, newest first.
func List(ctx context.Context, in ListInput) (MemoList, error) {
	// 追加: これが走る前に、フレームワークがセッションかトークンを解決している。
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return MemoList{}, pw.Unauthorized()
	}
	list := MemoList{Memos: []Memo{}}
	// 変更: 作者が引数に増えた。
	for row, err := range queries.ListMemos(ctx, caller.Subject) {
		if err != nil {
			return MemoList{}, err
		}
		list.Memos = append(list.Memos, Memo{ID: row.Id, Body: row.Body})
	}
	return list, nil
}
```

```go
// tools/memos/add.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the memo to store.
type AddInput struct {
	// Body is the memo text. It is required and capped at 200 characters.
	Body string `input:"body" check:"required,maxlen=200"`
}

// Added is the memo that was stored.
type Added struct {
	Body string `json:"body"`
}

// AddOptions: adding a memo loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add stores one memo as the signed-in account's own.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	// 追加: 誰のメモかを決めるのがこの数行。
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	// 変更: 作者が引数に増えた。
	if _, err := queries.CreateMemo(ctx, caller.Subject, in.Body); err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{Structured: Added{Body: in.Body}, Text: "Added a memo."}, nil
}
```

`pw.RequestAuthenticationContext` は、ブラウザでログインした人についても、アクセストークンを
持つエージェントについても、フレームワークが同じように記録するもので、`Subject` はどちらでも
アカウント ID です。そのため、同じ関数が両方に応えられます。`plugin/auth` の `auth.User(ctx)` も
両方に答え、表示名とメールも返します。この章で要るのはアカウントだけなので、軽い方を読みます。

ページが読むのは `ListOptions` の方です。`Authorize` はすべての入口で `List` より先に走り、
アカウントのない呼び出し側にそれが返す `401` は、サインインすれば解ける拒否です。
`SignInOptional` と宣言したページでは、この拒否でページは失敗しません。`?` を付けて書いた
load が、代わりに「無い」ことになります。生成もこれを守らせます。`memos.list` が
`Authorize` を宣言した以上、`?` なしでそれを読む `SignInOptional` のページはビルドできず、
宣言のないページはそもそもビルドできません。

それでも `List` の中の確認は残します。関数は、どこから呼ばれたかに依存すべきではないからです。
4章ではレジストリを通らないライブソースからクエリを呼びます。`Add` には `Authorize` が
ないので、匿名の `POST /_tool/memos.add` を拒むのは関数の中の確認だけです。これが無ければ
`caller.Subject` は空文字列になり、その文字列はこの章より前に書かれたすべてのメモの持ち主です。

ページは一覧を optional として読み、サインインしていない訪問者には入口を見せます。

```html
// pages/page.pw.html
package pages

import "memoapp/resources/memos"

load list? = memos.List()

export component Page(): html {
  <h1 class="text-3xl font-bold">Memos</h1>
  {if list}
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
  <form method="post" action="/auth/logout" class="mt-8"><button type="submit">Sign out</button></form>
  {else}
  <p class="mt-4">Memos keeps a list of short notes for each account.
    <a href="/auth/login?next=/" class="text-indigo-600 underline">Sign in</a> to see yours.</p>
  {/if}
}
```

`{if list}` の中では値があって読めます。`{else}` が、アカウントのない訪問者に見えるものです。
フォームも分岐の中に置きます。サインインしていない訪問者が送っても、拒否されるだけだからです。
「先にサインインを」以外の失敗、たとえばデータベースのエラーや `403` は、これまでどおり
ページを失敗させます。

サインアウトがリンクではなくフォームなのは、エンドポイントが `POST` しか受け付けないからです。
セッションを終わらせるリンクは、ブラウザの先読みや他人のページの画像タグから叩けてしまうので、
`GET /auth/logout` は `405` を返します。`server-action` ではなく素のフォームなのは、
サインアウトがエージェントに呼ばせるべき操作ではないからです。

### 規則を一度だけ宣言する

2つの関数は同じ3行を繰り返しています。どちらにしてもアカウントを読む必要があるので、
ここでの繰り返しは安いものです。「サインインしている」「管理者だけ」のように呼び出し側だけで
決まる規則は、`ListOptions` がそうしているように、オプションにも置きます。
たとえば自前の `adminsOnly` 関数を使うならこうです。

```go
var AddOptions = pw.ToolOptions{Title: "Add a memo", Authorize: adminsOnly}
```

`Authorize` は引数を束縛する前に、すべての入口で走ります。ページの `load` やフォーム、
`tools/call`、`/_r/`、`/_tool/`。これが拒否する MCP クライアントには、その操作が見えさえ
しません。「メモの作者だけが削除できる」のようなレコードについての規則は関数の中に置いて
ください。そのレコードを持っているのは関数だけです。
[認可](/ja/guides/mcp/authorization/#すべての入口での-authorize)を参照してください。

## 5. 片方のアカウント、そしてもう片方

保存します。ビルドが通り、アプリケーションが再起動し、セッションが `dev-volatile` なので
サインアウトされます。<http://localhost:8080/> を開くとページがそう告げていて、メモが
あった場所に **Sign in** のリンクがあります。それをたどって、もう一度 **Member** で
サインインしてください。2章のメモはページから
消えています。テーブルには残っていて、持ち主が空文字列で、`Member` は空文字列ではない
というだけです。

メモを1件書いてください。**Sign out** して **Administrator** で入り直すと、一覧は
空です。このアプリケーションが一度も見たことのないアカウントが、同じテーブルを
見ている状態です。こちらでも1件書いてください。**Member** に戻ると、Member のメモが
あって、Administrator のメモはありません。

同じ事実を絞り込みなしで見せるのが **data** ペインです。`memos` テーブルは1つ、`author` 列に
異なる値が2つ、そしてどの行も、コンソールを開ける人には全部見えています。アカウント間の
分離は WHERE 句であって、保存先の性質ではありません。それでも書いてくださいと言った
分岐に意味があるのはそのためです。

## 6. エージェントをサインインさせる

いま Claude Code にメモを尋ねても、何も返ってきません。`memos.list` には匿名の呼び出し側が
見えて `401` を返し、エンドポイントはクライアントに誰かになる手段を与えていないからです。
設定を2つ足すと、その手段ができます。

1つ目は、このデプロイを OAuth の認可サーバーにします。`config.dev.toml` の末尾に足します。

```toml
# config.dev.toml
[auth.server]
enabled = true
issuer = "http://localhost:8080"
resources = ["http://localhost:8080/mcp"]
```

2つ目は、MCP エンドポイントのトークンをこのサーバーが発行することを伝えます。
`[server]` に足します。

```toml
# config.dev.toml, in [server]
mcp_authorization_servers = ["http://localhost:8080"]
```

`issuer` はデプロイの origin で、`resources` はエンドポイントの完全な URL、つまりすべての
トークンの発行先となる audience です。ほかのサービス向けのトークンは、それ以外の点で
有効でもここでは拒否されます。素の `http` が通るのは開発中の `localhost` だけです。
開発以外ではどちらも `https` でなければならず、署名鍵は `AUTH_SERVER_SIGNING_KEY` から来ます。
`pw dev` の下ではプロセスごとに鍵が生成されるので、再起動するとすべてのトークンが無効になり、
クライアントはサインインし直します。

保存すると、アプリケーションが再起動します。認証なしで `/mcp` を呼ぶと `401` になり、その
`WWW-Authenticate` ヘッダが `/.well-known/oauth-protected-resource/mcp` を指し、その文書が
`http://localhost:8080` を認可サーバーとして名指しします。MCP の認可仕様に従うクライアントには、
これ以上何も要りません。

Claude Code で `/mcp` を実行し、`memoapp` を選んでください。サーバーが認証を必要としていると
報告されます。認証を選ぶと、Claude Code が `/oauth/authorize` でブラウザを開きます。
サインインしていなければ、まず開発用プロバイダへ行くので **Member** を選びます。同意画面が
アクセスを求めているクライアントを名指しし、承認するとブラウザはコードを持って Claude Code に
戻り、Claude Code はそれをトークンに交換します。クライアント ID は1つも設定していません。
クライアントは自分のメタデータ文書の URL で名乗り、サーバーがそれを取りに行くからです。

Claude Code にメモを尋ねてください。答えは Member の一覧で、それ以外は含まれません。1件
追加を頼めば、Member としてサインインしているページにそれが現れます。エージェントは新しい
種類のユーザーではありません。トークンを通して動く Member であり、`caller.Subject` は
セッションが運ぶのと同じアカウント ID です。

トークンは人より狭くできます。どう狭くなるかを決める規則はこうです。

- **ブラウザのセッションはすべてのスコープを持ちます。** 誰も何も委任していないので、
  自分のブラウザにいる本人は、エージェントに許可する範囲には縛られません。
- **トークンは許可されたスコープだけを持ちます。** `AddOptions` が
  `Scope: "memos:write"` を宣言していても、ブラウザのフォームはそのまま動きます。Claude Code は
  認可のときにそのスコープを求め、それを持たずに発行されたトークンは `memos.add` を
  `403 insufficient_scope` で拒否されます。
- **匿名の呼び出し側は何も持ちません。**

規則は `/mcp` でも、`/_r/` と `/_tool/` でも、ページ自身のフォームでも同じなので、
ほかより弱い入口はありません。

作業中に `curl` で手でエンドポイントを呼びたいときのために、`pw dev` は自分が発行していない
トークンをループバックからに限って受け入れます。
[`pw dev` での検証しないトークン](/ja/guides/mcp/authorization/#pw-dev-での検証しないトークン)を
参照してください。

## あえて足りていないもの

開発用プロバイダは代役です。このアプリケーションをデプロイするなら、実在の OpenID Provider を
指定し、`AUTH_OIDC_ISSUER`、`AUTH_OIDC_CLIENT_ID`、`AUTH_OIDC_CLIENT_SECRET`、
`SESSION_SECRET`、そして `AUTH_SERVER_SIGNING_KEY` を環境から与えることになります。これらが
なければアプリケーションは起動を拒否します。安全でない何かにフォールバックするのではなく。

初期のリゾルバは、アカウントを保存せずに検証済みの身元から導出します。実際のアプリケーションは
アカウントのテーブルを持ち、issuer と識別クレームに紐づけ、見たことのない身元をどう扱うかを
決めます。それは[認証の組み込み](/ja/guides/backend/authentication/)の担当で、リポジトリの
`examples/oidclogin` がその動く実装です。

そして認証が答えるのは*誰か*であって、*何をしてよいか*ではありません。それはアプリケーションに
残ります。呼び出し側についての規則なら `Authorize` に、レコードについての規則なら関数の中に。
この章が書いた WHERE 句も後者です。

## ここまでで手元にあるもの

- プロトコルの仕事をフレームワークが済ませるログイン。ブラウザにもエージェントにも。
- アカウントごとのメモ一覧。どの入口からも必ず通る2つの関数が強制している。
- 本人が承認したトークンで、その1人として動く Claude Code。

ここまでは、1枚より多くのページを必要としませんでした。[4章](/ja/tutorial/page-tree/)で
ページを増やし、すでに開いているページが変わり続ける仕組みを見せます。

- [4. 自分で更新するページ](/ja/tutorial/page-tree/) — 次の章。
- [認可](/ja/guides/mcp/authorization/) — スコープの規則、`Authorize`、認可サーバーの全体。
- [認証の組み込み](/ja/guides/backend/authentication/) — ログイン方式とアカウントのテーブル。

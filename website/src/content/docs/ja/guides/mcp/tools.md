---
title: Tool
description: 変更を tools/ ツリーの Go の関数一つとして書き、そのリスクを正直に宣言します。モデルが払えるツール一覧になるよう、操作はフレームワークが束ねます。
sidebar:
  order: 3
---

アプリケーションが許す変更は、どれも Tool です。`tools/` ツリーのファイルに置いた
Go の関数一つです。ページのフォームが名指しし、MCP クライアントが呼び、スクリプトが
送ることができ、三つとも同じバインダと同じ検査を通って同じ関数を走らせます。todo の
例の `add` はこうです。

```go
// tools/todos/add.go
package todos

import (
	"context"
	"strconv"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput は追加する項目。
type AddInput struct {
	// 新しい項目の文面。
	Title string `input:"title" check:"required,maxlen=200"`
}

// Todo は変更の後にツールが返す項目一つ。
type Todo struct {
	// ID は項目の識別子。
	ID int `json:"id"`
	// Title は項目の文面。
	Title string `json:"title"`
	// Done は項目を終えると true になる。
	Done bool `json:"done"`
}

// AddOptions: 追加は何も失わず、アプリの外には触れない。
var AddOptions = pw.ToolOptions{Title: "Add a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add は未完了の項目を todo リストに一つ足し、それを返す。
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Todo], error) {
	row, err := queries.CreateTodo(ctx, in.Title)
	if err != nil {
		return pw.ToolResult[Todo]{}, err
	}
	return pw.ToolResult[Todo]{
		Structured: Todo{ID: row.Id, Title: row.Title, Done: row.Done},
		Text:       "Added todo " + strconv.Itoa(row.Id) + ".",
	}, nil
}
```

`check` の規則はすべての入口で走るので、送ったのが人でもモデルでも、`Add` が空の
タイトルを見ることはありません。`resources/` ツリーと同じく、doc コメントがツールの
説明とスキーマの説明になります。読むのはモデルなので、モデルに向けて書きます。

## 操作 ID はパスから決まる

ツリーの規則は [Resource の規則](/ja/guides/mcp/resources/#ツリーの規則)と同じです。
ファイルはファイル名に合わせた関数を一つだけエクスポートし、形は
`func(ctx context.Context, in In) (Out, error)` で、`In` と `Out` はそのパッケージで
宣言した構造体です。操作 ID は、ツリーの根からのファイルのパスをドットでつないだ
ものです。`tools/todos/add.go` は `todos.add`、`tools/users/list_teams.go` は
`ListTeams` を宣言して `users.list_teams`、`tools/admin/users/retire.go` は
`admin.users.retire` です。この ID は MCP のツール名であり、フォームの
`server-action` の値であり、`POST /_tool/` のパスの一部でもあります。どこでも、
この一つの名前で操作を指します。

ディレクトリは、操作が何に作用するかで分けます。ディレクトリは束ねるときの
グループにもなるからです ([後述](#リスクの段階と束ね方))。`add`、`toggle`、
`delete` を持つ `tools/todos/` が、真似るべき形です。

## 結果と失敗

ツールは出力の型をそのまま返してもかまいません。その場合、モデルに見えるのは
構造化された結果だけです。`pw.ToolResult[T]` を返せば、モデル向けの要約も書けます。
`Structured` はツールの出力スキーマに沿ってエンコードされ、モデルのクライアントに
`structuredContent` として届きます。`Text` はモデル向けの短い一文で、たとえば
`Todo 1 is done.` です。`Text` が空なら、`Structured` の JSON がそのまま文面に
なります。JSON より一文の方が多くを語るときに `Text` を書き、一行に収めます。
ツールが呼ばれるたびに、コンテキストを消費するからです。

呼び出し元が読んで対応すべき結果は、`pw.ToolFailure` にします。

```go
if row == nil {
	return pw.ToolResult[Todo]{}, pw.ToolFailure("there is no todo item " + strconv.Itoa(in.ID))
}
```

MCP では、これはあなたのメッセージを載せた `isError` のツールの結果になり、モデルは
それを見て動けます。ページのフォームと `POST /_tool/` では、あなたのメッセージを
持つ `422` です。それ以外のエラーは原因とともにログに残し、決まった文面
「the tool failed; the cause has been logged」に置き換えます。エラーの文面には
テーブル名やパスや秘密が含まれるかもしれないからです。引数がバインドできなかった
ときも `isError` の結果で、`invalid arguments:` で始まります。モデルは何を間違えたか
を見て、やり直せます。フォームでは `400` です。

## オプション

`<Func>Options` は省略できる `pw.ToolOptions` のリテラルです。`pw generate` が
ソースから読むので、値はリテラル、真偽値、`Effect` の定数でなければなりません。
関数である `Authorize` だけは例外です。

何も宣言しないツールは、プロトコル自身の既定と同じくらい慎重に扱われます。
破壊的で、冪等ではなく、開いた世界に触れ、モデルに見えます。各フィールドはその
一つを緩めるもので、どれもホストが頼りにする表明です。本当のことだけを宣言します。

`Effect` は、ゼロ値の `pw.EffectDestructive` か `pw.EffectAdditive` です。ホストは
破壊的な呼び出しの前に人に確認します。追加的なツールは、レコードの作成やメモの
追記のように、失うことなく足すか更新するだけです。削除は、`todos.delete` のように
既定のままにしておきます。エージェントが何かを消す前に、人に確認が入るように
するためです。`Idempotent: true` は、同じ呼び出しを二度しても一度目がしなかった
ことは何も起きない、という表明です。`todos.delete` はそうで、`todos.toggle` は
違います。二度目のトグルは一度目を取り消すからです。`ClosedWorld: true` は、この
アプリケーションの外には何も触れないという表明です。メールを送る、他のサービスを
呼ぶ、カードに課金するツールは開いた世界に触れていて、既定がすでにそう言って
います。

`AppOnly: true` はツールをモデルから隠します。呼ぶのは MCP Apps のビュー、ページの
フォーム、ブラウザだけで、モデルのツールの予算を消費しません。並べ替えや下書きの
保存のような、画面のための細かい操作に使います。

`Approval: true` は、ツールを実行する前に、その Title と引数を見せて人に確認します。関数の
最初で `pw.Confirm` を呼ぶのと同じ意味で、人への届き方は次の節で説明します。Personal Agent
Protocol のエージェントには、代わりにその Operations の流れで承認を求めます。こちらは
[個人のエージェント](/ja/guides/mcp/personal-agents/#人に承認を求める)で説明します。

`Page` は、ツールの結果を見せるサイトのページを `"/rooms/{roomId}"` のように指定します。
MCP Apps に対応したホストは、呼び出した人のためにサーバーで描画したそのページを、回答の横に
表示します。パターンの埋まり方と、どのツールに指定するべきかは
[MCP App でページを見せる](/ja/guides/mcp/apps/)で説明します。

`Title` はクライアントが出す短い名前です。誰が呼べるかは `Scope` と `Authorize` で
決まり、[認可](/ja/guides/mcp/authorization/)で説明します。Resource と同じく、
`Authorize` は呼び出し元についての規則 (「サインインしている」「管理者である」) に
使い、記録についての規則 (「部屋を閉じられるのは主催者だけ」) は関数の中に残します。

```go
// tools/rooms/close.go (examples/auction からの抜粋)
var CloseOptions = pw.ToolOptions{Title: "Close an auction room", ClosedWorld: true, Authorize: viewer.SignedIn}

func Close(ctx context.Context, in CloseInput) (pw.ToolResult[Changed], error) {
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if !room.ViewerIsCreator {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("only the host of auction room " + strconv.Itoa(in.RoomID) + " can close it")
	}
	// …次の節のとおり主催者に確認してから、user として部屋を閉じ、結果を返す…
}
```

## 変更の前に人に確認する

破壊的というアノテーションは、ホストに「人に確かめてほしい」と伝えるだけで、確かめさせる
仕組みはありません。確かめないホストもあります。オークションを終わらせる、お金を使う、
取り消せない、といった理由で黙って実行されては困るツールは、`pw.Confirm` で自分から人に
尋ねます。尋ね方は一つ書くだけで、呼び出し元に合わせて届けるのはフレームワークです。
ただし、ほとんどのツールは尋ねるべきではありません。問いのたびに人は手を止めるので、人が
止めたいと思う操作だけに使います。

オークションの `rooms.close` の続きです。呼び出しを断りうる検査を先に全部済ませるので、
どうせ失敗する操作に主催者が同意を求められることはありません。

```go
	outcome := "There are no bids, so nobody wins."
	if room.HasWinningBid {
		outcome = room.WinningBidderName + " wins at " + formatCents(room.CurrentAmount) + "."
	}
	if err := pw.Confirm(ctx, pw.Confirmation{
		Summary: "Close auction room " + strconv.Itoa(in.RoomID) + ", " + room.Title,
		Detail:  outcome + " No further bids or comments are accepted.",
	}); err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	result, err := queries.CloseAuctionRoom(ctx, in.RoomID, user.AccountID)
```

人が同意すると、`Confirm` は nil を返します。そうでなければ、ツールはそのエラーをそのまま
返し、フレームワークが呼び出し元の答えられる形に変えます。2026-07-28 で form の
elicitation を宣言した MCP クライアントには問いを送り、その場で答えてもらいます。尋ねられない
クライアント (2025 系の接続はすべてこちら) には、`/_inquiry/<id>` の確認のページを書いた
エラーを返します。人がサイトにサインインしたままそのページを開いて答え、エージェントは同じ
呼び出しを繰り返します。ページのフォームは、ブラウザをそのページへ送ります。そこでの答えが
呼び出しを実行し、フォームのあったページへ戻します。直接の `POST /_tool/` には、ページの
URL を入れた `428 confirmation_required` を返します。断られたときは、そう書いた `isError`
の結果になり、エラーは `pw.ErrDeclined` を包んでいます。

届け方がなければ実行しません。答える人がサインインしていない呼び出しは、先にサインインする
よう伝えて断ります。問いと答えを置く状態の保存先がない配備では、尋ねるツールはすべて
断られます。

`Confirm` と `Approval: true` のどちらを使うかは、ツールが何を検査するかで決めます。呼び出しが
まだ断られうるなら、`rooms.close` のように検査の後で `Confirm` を自分で呼びます。
`Approval` は関数より前に尋ねるので、参加していない部屋への入札についても人に尋ねてしまう
からです。先に検査することがなければ、`Approval: true` で足ります。

お金と取り消せない操作には、確認に `InBrowser: true` を付けます。elicitation に答えたのが
人か、クライアントが代わりに答えたのかを、サイトは確かめられません。そのため、この問いは
サイト自身のページでの答えしか受けません。オークションの `rooms.bid` はこれを使います。
入札は、落札すれば払うお金だからです。

尋ねるときに間違えやすいことが三つあります。

- 答えが来ると、関数は最初からもう一度動きます。だから `Confirm` より前では何も変えません。
  読むのは構いませんが、問いより上の書き込みは二度起こります。
- 確認が効くのは、その引数のままの呼び出し一回だけで、期限は 10 分です。次の入札は、
  同じ金額でも、もう一度尋ねます。
- `pw generate` は、ツール自身のファイルにある `pw.Confirm` を見つけて、そのツールを束に
  入れません。別のファイルの補助関数からではなく、そこで呼びます。Resource は尋ねられ
  ません。読むだけで何も変えないからで、`Confirm` を呼ぶ Resource は `pw generate` が
  断ります。

## リスクの段階と束ね方

クライアントは、つないだすべてのサーバーで一つのツールの上限を共有します。しかも
ツールの定義は、使われても使われなくても、モデルのコンテキストに居座ります。
だから、一つのサーバーがモデルに見せるツールは全部で **30 程度**にします。
`pw generate` はモデルに見えるツールを数え、この予算を超えると警告します。

書く側は、これまでどおりファイル一つに操作一つです。モデルに何が見えるかは
`server.mcp_bundle` が決め、既定は `tier` です。操作にはそれぞれリスクの段階が
あります。Resource の対のツールは `read`、追加的なツールは `write`、破壊的な
ツールは `danger` です。同じグループ (操作 ID から最後の部分を除いたもの) で同じ
段階の操作は、`<group>.<tier>` という名前のツール一つを共有します。引数の
`action` が操作を選び、`args` がその操作の引数を運びます。段階に操作が一つしか
なければ、その操作は自分の名前とスキーマのまま残ります。一つだけを束ねても、
呼び出しが書きにくくなるだけだからです。

todo の例には三つの場合が全部あります。`todos.list` は `read` に一つだけなので名前の
まま。`todos.add` と `todos.toggle` はどちらも `write` なので `todos.write` になります。
`todos.delete` は `danger` に一つだけなので名前のままです。モデルは項目をこう足します。

```json
{"name": "todos.write", "arguments": {"action": "add", "args": {"title": "buy milk"}}}
```

共有を安全にしているのは段階です。ホストは人に先に確認するかをツールごとに決める
ので、破壊的な操作が安全な操作と束ねられることはありません。ツールごとに決まるものは
ほかに二つあり、これも束を分けます。エージェントはスコープを与えられるので、操作が
ツールを共有するのは同じスコープを要るときだけです。同じグループで同じ段階の操作が
別々のスコープを要るなら、スコープごとに束ができ、名前の段階の後ろにスコープが付き
ます (`rooms:bid` なら `rooms.write.rooms_bid`)。また `Approval: true` の操作と `pw.Confirm`
を呼ぶ操作は、必ず単独のツールになります。人がツールごとに承認するエージェントでは、束を一度承認すると
どのメンバーの呼び出しも尋ねずに通ってしまうからです。束ねたツールの他の
ヒントは、いちばん慎重なメンバーに合わせます。冪等なのは全員が冪等なときだけで、
一人でも開いた世界に触れれば開いた世界です。束ねたツールの説明には、各 action が
doc コメントの一行目とともに並びます。`args` がバインドできない呼び出しには、その
action のスキーマを添えたエラーを返すので、モデルは直せます。

`tier` のままにしておきます。すべての操作をそれぞれ別のツールとして見せる
`server.mcp_bundle = "none"` は、一覧がどうせ短い小さなサーバーにだけ使います。
予算を超えたときに動かせるのは、ディレクトリと `AppOnly` です。同じディレクトリの
操作はツールを共有し、app 専用の操作はモデルに何も負担させません。MCP Apps の
ホストには、束ねた操作もそれぞれ自分の名前で、app 専用として見せます。ビューが
`todos.add` を直接呼べるようにするためです。

## フォームと `POST /_tool/`

ページのフォームは `server-action="todos.add"` でツールを名指しし、生成はフォームを
ツールの入力と照らし合わせます。これは[サーバーアクション](/ja/guides/interactivity/server-actions/)
で扱っています。

フォームが成功すると、ページは自分自身へリダイレクトします。ただし、ツールが次の行き先を
示したときはそちらへ移ります。何かを作るツールは、結果の `Next` に `Next: "/rooms/12"` の
ようなこのサイトのパスを設定します。サイト内のパスでない `Next` は、外へリダイレクトせずに
リクエストを失敗させます。MCP クライアントには見えません。

`POST /_tool/<操作 ID>` は、束ねた名前ではなく操作自身の ID でツールを呼びます。
本文は引数の JSON オブジェクトかフォームで、応答は構造化された結果の JSON です。

```sh
curl -X POST http://127.0.0.1:8082/_tool/todos.add \
  -H 'Content-Type: application/json' \
  -d '{"title":"from a script"}'
```

この入口は MCP エンドポイントの規則 (Origin、スコープ、サインイン、`Authorize`) に
従い、失敗は `application/problem+json` で答えます。`/mcp` と違って CSRF の検査は
残ります。ページのスクリプトがセッションの Cookie 付きで呼ぶからです。
`Authorization: Bearer` を付けたリクエストは CSRF を通ります。他のサイトのページには
そのヘッダを付けられないからです。どのアプリケーションも、MCP エンドポイントの横で
これを配信します。

## 落とし穴

**既定のままの追加的なツール。** `Effect: pw.EffectAdditive` がないと `todos.add` は
破壊的になり、ホストは呼ぶたびに人に確認し、ツールは `danger` の束に入ります。
既定はわざと慎重にしてあります。効果を宣言します。

**束ねた名前と同じ名前のツール。** `tools/users/write.go` は `users.write` になり、
これは `users` の追加的なツールを束ねた名前でもあります。サーバーは両方を名指しして
起動を拒みます。ファイルの名前を変えます。

**フィールドごとのツール。** `users.set_name` と `users.set_email` は予算を二倍
使います。省略したフィールドは変えない、省略できるフィールドを持つ
`users.update` を一つ書き、冪等と宣言します。

**フォームが送ったから ID を信じる。** hidden のフィールドは、ブラウザが送るもので、
誰でも書き換えられます。レコード一つに作用するツールは、この呼び出し元がその
レコードに触れてよいかを、関数の中で確かめます。

Webhook、OAuth のコールバック、大きなアップロード、公開 REST API にツールは
向いていません。理由は[概要](/ja/guides/mcp/overview/#使わない方がよい場面)にあります。
`[generate]` のキーは[ビルドツールの設定](/ja/reference/build-configuration/#generate)、
`server.mcp_bundle` は [`[server]` のリファレンス](/ja/reference/configuration/#server)
にあります。

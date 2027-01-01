---
title: 4. 自分で更新するページ
description: 同じ Resource と Tool を使い回すページをツリーに足し、描画後のページが変わる方法を学びます。
sidebar:
  order: 4
---

3 章を終えた `memoapp` には、ページが 1 つ、Resource が 1 つ、Tool が 1 つ、そしてブラウザからも
エージェントからも通るログインがあります。この章ではページを足しますが、オペレーションは
1 つも足しません。メモを並べる 2 つ目のページも、同じ `memos.list` を読み、同じ `memos.add` へ
POST します。そのあと、描画済みのページにできることを見ます。ページ遷移時に一部だけを
更新することと、開いている間も更新を続けることです。

30分ほど。コードを多く触るのは 2 節だけです。

:::note[ここから始めます]
第3章の状態から。`author` 列を持つメモのテーブル、`ListMemos` と `CreateMemo` を持つ
`queries/memos.pw.sql`、呼び出し元を `pw.RequestAuthenticationContext` で読む Resource
`memos.list` と Tool `memos.add`、ページ `pages/page.pw.html`、そしてそれを
`pw.SignInOptional` と宣言する `pages/page.go`。
:::

## 1. ディレクトリがルートになる

ファイルを 1 つだけ置いたディレクトリを作ります。

```html
// pages/about/page.pw.html
package about

export component Page(): html {
  <h1 class="text-3xl font-bold">About memoapp</h1>
  <p class="mt-4 text-slate-600">A memo application built by following the Popcorn Web tutorial.</p>
}
```

`/about` を開いてください。これでルートは全部です。登録も Go もありません。`pw generate` が
`pages/` を歩き、ページテンプレートを持つディレクトリを見つけ、登録を
`pages/routes_pw_gen.go` に書きました。

ディレクトリの名前を変えれば URL も変わります。ファイルシステムが正本であって、ずれていく
写しではないからです。パッケージ名もディレクトリに従います。Go のほかの場所とまったく同じです。

About ページは何も読まないので、Resource は要りません。データを見せるページには必ず要ります。
それが次の節です。

## 2. 同じオペレーションの上の 2 つ目のページ

アーカイブはメモ一覧の別の見せ方で、専用のフォームを持ちます。`pages/archive/page.pw.html` を
作ります。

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

新しいものは何もありません。`load list = memos.List()` はホームのページと同じ呼び出しで、
`server-action="memos.add"` はホームのフォームと同じ Tool を指名しています。フォームは
`/archive` 自身へ POST し、そのルートが `Add` を動かし、`/archive` へ `303` を返します。戻った先で
一覧がもう一度読み込まれます。ページは 2 つ、読み取りは 1 つ、変更も 1 つ。MCP でつながった
エージェントに見えるのは、相変わらずその 2 つのオペレーションだけです。

### 知らない人を入れない

ホームページは誰にでも描かれ、サインインしていない訪問者にはリンクを見せます。アーカイブは
読む人自身のメモでしかないので、アカウントのない人に見せるものがありません。一部だけを
隠しても、周りの部分が語ることが漏れるだけです。`pages/archive/page.go` に宣言します。

```go
// pages/archive/page.go
package archive

import "github.com/shibukawa/popcornweb/pw"

// Access: the archive is only the reader's own memos.
var Access = pw.PageAccess{
	SignIn:      pw.SignInRequired,
	Title:       "Your memo archive",
	Description: "Every memo you wrote, with a count that keeps itself current.",
}
```

ページもその `POST` も `/archive` なので、両方がこれで守られます。確認はページの何かを
読み込むより前に行われます。

サインインした状態で `/archive` を開くと一覧が出ます。アーカイブのフォームからメモを足すと、
両方のページのいちばん上に現れます。サインアウトしてもう一度開くと、返ってくるのは
リダイレクトではなく `401` です。`pw init` が書いた `templates/401.pw.html` が、宣言の
タイトルと説明、そしてあとで `/archive` に戻ってくる **Sign in to continue** のリンクを
表示します。JSON を求めるクライアントには、同じ拒否が `"code": "sign_in_required"` と
`sign_in_url` を持つ problem document として届きます。エージェントも、どこかへ送られる前に、
自分がどこにいてなぜサインインが要るのかを知ることができます。

`Title` は書いてください。`SignInRequired` のページに `Title` がないと `pw check` が警告します。
`401` のページは、ページをその名前で呼ぶからです。

### ページが自分の Go を持たない理由

このツリーのページは、テンプレートと、せいぜいその隣の純粋な Go のヘルパーと `Access` の
宣言です。ハンドラの
つもりで `func Load` を宣言した `page.go` を書くと、生成は止まり、その仕事それぞれの行き先を
告げます。

```
pages/archive/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with var Access = pw.PageAccess{SignIn: pw.SignInRequired}
```

こう分けるのは、人にできることをエージェントにもできるようにするためです。アーカイブが見せる
ものはすべて `memos.list` で、アーカイブが起こす変更はすべて `memos.add` です。だから MCP で
つながったクライアントも同じコードを通して同じメモを読み書きし、そのコードの規則は両方に
かかります。同じ理由で、ページツリーの `external` は `context.Context` を取れません。取れば、
どの Resource も公開していない読み取りになってしまいます。唯一の例外が 5 節のライブのソースです。

### 下にあるものすべてに1つのレイアウト

`pages/layout.pw.html` は雛形に入っていました。その下のページすべてを包みます。

```html
// pages/layout.pw.html
package pages

export component Layout(children: html): html {
  <div class="page"><slot required/></div>
}
```

レイアウトは `children: html` を宣言しなければなりません。生成されたチェインが呼ぶ
ラッパーを、コンパイラはその形にだけ出力するからです。ただし最も外側の枠ではありません。
doctype と `<head>` は `templates/document.pw.html` が持ったままで、それがレイアウトの
チェインを外側から包みます。

このレイアウトのチェインを覚えておいてください。次の節はその話です。

## 3. 部分更新: レイアウトはもうそこにあった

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

## 4. ここで非同期を使わない理由

ページの load はすべて、最初のバイトが送られる前に終わります。これは偶然ではなく約束です。
失敗した load がまだステータスを選べ、読み取りが 1 つ欠けたままページが描画されることは
ありません。メモが 100 件なら誰も気づきません。1 年分のレポートなら、読者は空のタブを
眺めることになります。

[非同期描画](/ja/guides/cross-layer/async-rendering/)はその結合を切ります。`async` と宣言した
テンプレートの引数は fallback を描画し、値は同じレスポンスの後半でそれを置き換えます。ただし、
描画を先へ進めながら遅い処理を始める誰かが要ります。それはリクエストを持つ Go の中の
`pw.Go` の呼び出しで、つまり登録型のハンドラです。このツリーのページにはそういう Go がなく、
Resource もまた、エージェントに答える前に終わっていなければならない読み取りです。

だからこのチュートリアルでの正直な答えは、アーカイブは同期のまま、です。ページの一部が
本当に遅いなら、Resource として十分速くするか、その部分を専用のページに移すか、そのページを
`pw.Go` で処理を始める登録型ハンドラから提供してください。ガイドにはハンドラ版が載っています。

## 5. ライブ: 届き続ける領域

load した値は一度で確定します。通知の数、キューの深さ、チャットのログはその逆を求めます。
サーバーが新しいことを知ったとき、いま見られているページがそれを言うべきだ、という話です。

ライブのソースを宣言し、同じ `await` 節に束縛します。

```html
// pages/archive/page.pw.html — コンポーネントの上
external live MemoCount(): int
```

```html
// pages/archive/page.pw.html — Page の中、h1 の下
{await total = MemoCount()}
  <p class="text-slate-500">{total} memos</p>
{fallback}
  <p class="text-slate-500">counting…</p>
{/await}
```

`{live}` 節はありません。値がどのくらいの頻度で届くかを言ったのは待ち受け側ではなく、
宣言のほうだからです。`async` から `live` に変わったソースは、それを呼ぶテンプレートを
1つも変えません。

これは、ページツリーで `context.Context` を取る唯一の `external` です。値を送り続けるフィードは、
`load` で置き換えられる一度きりの読み取りではないので、リクエストのコンテキストを持つことが
許されています。

Go の側は、終わらないシーケンスです。

```go
// pages/archive/live.go
package archive

import (
	"context"
	"iter"
	"time"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// MemoCount はこのアカウントのメモ数を、5秒ごとに繰り返し報告する。
//
// ライブのソースにコンテキストは必須。終わらないシーケンスには、それ以外に
// 戻る理由がなく、購読より長生きする goroutine は上限のないリークになる。
// これはリクエストのコンテキストでもある。購読はページ自身のルートで応答されるので、
// 最初の描画でセッションを解決したミドルウェアが、これにも同じことをしている。
func MemoCount(ctx context.Context) iter.Seq2[int, error] {
	return func(yield func(int, error) bool) {
		caller := pw.RequestAuthenticationContext(ctx)
		if !caller.Authenticated {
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
				for _, err := range queries.ListMemos(ctx, caller.Subject) {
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

呼び出し元は Resource と同じく `pw.RequestAuthenticationContext` で読みます。全行を読んで
数えるのは、クエリとしては間違っていて、例としては正しい。第3章がすでに与えたものだけで
書けているからです。本物は `queries/memos.pw.sql` の `ListMemos` の隣に置く `count(*)` の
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

## 作ったもの

1 つの Resource と 1 つの Tool の上に 3 つのページ。そして最初の描画のあとにページが変わる
2 つの方法です。

- **ページを足してもオペレーションは増えません。** アーカイブは `memos.list` を読んで
  `memos.add` へ POST するので、エージェントから見たアプリケーションは大きくなっていません。
- **部分更新**は何の代償もありません。再利用のために書くレイアウトのチェインが、
  そのまま差分の欲しい形だからです。
- **ライブ**は接続1本と境界の抑制を代償に、読者が何もしなくても正しいままのページを買います。

3 つ目の非同期は登録型ハンドラのもので、その理由は 4 節にあります。

そしてどれも、クライアント側のフレームワークではありません。読者が受け取ったのは最初の
バイトから最後のバイトまでサーバーが描画した HTML で、関わったブラウザのコードは、
出来上がったマークアップを所定の位置へ移す小さなモジュール1つだけです。

- [5. フォームとバリデーション](/ja/tutorial/forms/) — 次の章。
- [探索型ルーティング](/ja/guides/cross-layer/discovered-routing/) — 動的セグメント、load、
  そしてページという形がどこで終わるか。
- [ライブ描画](/ja/guides/cross-layer/live-rendering/)と
  [非同期描画](/ja/guides/cross-layer/async-rendering/) — 2 つのストリーミングのモデルの全体。
- [Resource と Tool のテスト](/ja/guides/mcp/testing/) — エージェントと同じオペレーションを
  テストから動かす。

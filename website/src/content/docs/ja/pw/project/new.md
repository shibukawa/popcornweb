---
title: pw new
description: ページツリーにページを 1 つ、または登録型のハンドラをルートとテンプレートごと 1 つ作る。
sidebar:
  order: 3
---

```sh
pw new [page|handler]
```

`pw new` は、プロジェクトにすでにあるルートの隣へルートを 1 つ足します。kind は
2 つです。`page` はページツリーにディレクトリを書きます。Resource を読み Tool へ
フォームを送る画面を足すときの方法です。`handler` は登録型のハンドラを書きます。
こちらは操作ではないもののためです。Webhook、契約を公開する API、バイナリの
ダウンロード、フラグメントのエンドポイント。kind を省くとウィザードが訊きます。

[`pw add`](/ja/pw/project/add/) と同じく、既存プロジェクトの中で動き、ウィザードで
質問し、レビュー画面を承認してから書き込みます。

Resource と Tool には `pw new` の kind がありません。どちらも `resources/` か
`tools/` のファイル 1 つで、ファイル名と同じ名前の関数を 1 つ公開します。その関数を
書くことが仕事のすべてです。[Resource](/ja/guides/mcp/resources/) と
[Tool](/ja/guides/mcp/tools/) を参照してください。

## `pw new page`

| ステップ | 答えるもの |
| --- | --- |
| Page tree | どの `generate.pages` のルートか。2 つ以上あるときだけ訊く |
| Path | URL。`/about`, `/users/{id}`, `/files/{rest...}` |
| Go beside the page | **None**（テンプレートだけ）か、**Own loader**（テンプレートが束縛する純粋な補助関数を持つ `page.go`） |
| Layout | ツリーの `layout.pw.html` を書くか。ツリーにまだないときだけ訊く |

**None** を選んでください。ページがデータを見せるときは、テンプレートの中で
`resources/` の関数を `load` すればよく、隣に Go は要りません。**Own loader** が書く
`page.go` の補助関数は `context.Context` を取りません。ページツリーは context を取る
external を拒むからです。用途はルートの入力の整形で、データの読み込みではありません。

パスはディレクトリになります。`{name}` のセグメントは `name_` というディレクトリで、
ページテンプレートのコンポーネントはそれを先頭の引数として宣言します。

```
  create  pages/users/id_/page.pw.html
```

```html
package id_

export component Page(id: string): html {
  <h1>new page</h1>
  <p>id: {id}</p>
}
```

ルートを手で登録するものはありません。あとで [`pw generate`](/ja/pw/project/generate/)
が走り、ツリーの残りと一緒に登録を書きます。

## `pw new handler`

| ステップ | 答えるもの |
| --- | --- |
| Package | ハンドラの置き場所。`generate.handlers` のディレクトリだけが並ぶ |
| Method | `GET`, `POST`, `PUT`, `PATCH`, `DELETE` |
| Path | Go 1.22 のパターン。`/tasks`, `/tasks/{id}`, サブツリーなら `/assets/` |
| Name | 関数名とファイル名の語幹。空ならルートから導出したものを使う |
| Response | HTML ページか、`pw.WriteAPI` による JSON か |
| Request input | 型付き入力と、それを埋める `pw.Parse` 呼び出しを作るか |

ハンドラには、互いに一致していなければならないものが 3 つあります。リテラルの
ルートパターン、パッケージ mux への登録、そして HTML を返す場合はハンドラが描画する
コンポーネント名と揃ったテンプレートです。この kind はこれらをまとめて書きます。

**Package の既定はカレントディレクトリ**です（ハンドラの用途の中にある場合）。
そこに既にいるからです。`generate.handlers` の外は候補に出しません。そこのルートは
何にも解析されず、生成される OpenAPI から抜け落ちるためです。HTML を返す場合は
さらに `generate.templates` の中である必要があります。ページテンプレートは別の用途が
読むからです。[`pw generate`](/ja/pw/project/generate/#読み込む対象) を参照してください。

```
  create  handlers/getTasks_handler.go
  create  handlers/getTasks.pw.html
```

ハンドラは `init()` でルートを登録します。これがルート探索の読む形です。

```go
func init() { mux.HandleFunc("GET /tasks", getTasks) }

func getTasks(w http.ResponseWriter, r *http.Request) {
	pw.WriteHTML(w, r, GetTasks(GetTasksParams{Name: "World"}))
}
```

mux をまだ持たないパッケージには `index.go` も作ります。そのパッケージを `main.go`
にマウントするのはアプリケーション側の判断なので、注入せず手作業のステップとして
表示します。

書き込みのあとに [`pw generate`](/ja/pw/project/generate/) が走るので、次のビルドの
前に `_pw_gen.go` が揃います。

## 拒否する場合

ページツリーのないプロジェクトで `pw new page` を実行すると、ウィザードの前に
止まります。

```
pw: new: this project serves no page tree; run pw add discovered, or list a tree root in generate.pages
```

すでにあるルートは、何も書く前に検出します。ページなら `page.pw.html` を持つ
ディレクトリが既にあること、ハンドラなら対象パッケージが既に登録しているリテラル
パターンです。

```
pw: GET /tasks is already registered in handlers/tasks_handler.go
```

既存の出力先ファイルは衝突であり、上書きしません。既存のハンドラソース、ページ、
`main.go`、ドキュメントシェルを編集することもありません。

生成ステップだけが失敗した場合、書いたソースは残します。あなたが所有して直す、
手書きの Go と `.pw.html` だからです。

## 終了ステータス

| 状況 | 終了コード |
| --- | --- |
| ページかハンドラを書いた | 0 |
| ウィザードをキャンセルした | 0、何も書かない |
| 端末がない | 非ゼロ、usage を表示 |
| ページツリーがない・ルート重複・衝突・不正なパターン | 非ゼロ、パスと理由を表示 |

---
title: スキル
description: アプリケーションを使うエージェントへの手引きを skills/ ツリーに置きます。MCP Skills 拡張で配信され、ホストが有効にするまでモデルに負担をかけません。
sidebar:
  order: 7
---

ツールの説明がモデルに伝えるのは、一つの操作が何をするかです。どの操作をどの順で
呼ぶか、なぜそうするかを書くには向いていません。説明は使われても使われなくても毎回
モデルのコンテキストに居座り、束ねたツールの説明はすでに action の一覧です。
「入札の前に部屋を読む。金額はセントではなくドルで書く」といった手順の知識は、
**スキル**に書きます。ホストはスキルの名前と説明を読み、関係があると判断したときだけ
残りを読み込みます。だからスキルは、それまでモデルに何の負担もかけません。

アプリケーションは `skills/` ツリーでスキルを配り、MCP エンドポイントはそれを MCP
Skills 拡張 (`io.modelcontextprotocol/skills`) で配信します。

```toml
# popcornweb.toml
[generate]
resources = ["resources"]
tools = ["tools"]
pages = ["pages"]
skills = ["skills"]
```

```markdown
<!-- skills/todo-triage/SKILL.md -->
---
name: todo-triage
description: Use when the person asks to clean up, review or prioritise their todo list.
---

# Triage a todo list

1. Read `todos.list` first. It returns every item with its `id` and `done` flag.
2. For each finished item, call `todos.write` with `action: "toggle"` only if
   `done` is still false. Toggling twice reopens the item.
3. Ask the person before calling `todos.delete`. It cannot be undone.

Report what changed in one sentence per item.
```

これで完全なスキルです。スキルは一つのディレクトリで、YAML の frontmatter で始まる
`SKILL.md` と、その横の補助ファイルを持ちます。補助ファイルは、手順が参照する
`references/` ディレクトリなどです。例のスキルを英語で書いているのは、読むのが
モデルで、ツールの説明も英語だからです。日本語で書いてもかまいません。

## 生成が確かめること

`pw generate` は、どのスキルもホストと同じように検査します。ホストが拒むスキルが
出荷されることはありません。frontmatter には `name` と `description` が要ります。
名前はスキルのディレクトリと一致しなければなりません。ホストは名前を URI から読む
からです。名前は小文字、数字、単独のハイフンで、64 文字までです。説明は、ホストが
モデルに見せてスキルを使うかを決めさせるものなので、いつ使うかを 1024 文字以内で
書きます。スキルが持てるのは 512 ファイル、16 MiB までで、他のスキルのディレクトリ
の中の `SKILL.md` は拒否されます。スキルの中のスキルには意味がないからです。

名前が `.` か `_` で始まるファイルは、`go:embed` と同じく外します。それ以外はすべて
バイナリに埋め込み、起動時に各ファイルの SHA-256 を計算します。だからホストが読む
マニフェストは、常に配信しているものをそのとおりに表します。パッケージは
アプリケーションに自動でリンクされ、import するものはありません。

## ホストがどう読むか

アプリケーションにスキルが一つでもあれば、`server/discover` が Skills 拡張を宣言し、
エンドポイントは `skills/list` と `skills/get` に答えます。スキルの URI はツリーの
根からのパスです。`skills/todo-triage/` は `skill://todo-triage/SKILL.md` で、入れ子の
`skills/billing/refunds/` は `skill://billing/refunds/SKILL.md`、その名前は `refunds`
でなければなりません。一覧には各スキルの frontmatter と、すべてのファイルの URI、
ダイジェスト、大きさが載るので、ホストはキャッシュして、変わったときに気づけます。

ホストは、ファイルを `skill://` の URI への普通の `resources/read` で読みます。
テキストはテキストのまま、それ以外は base64 で届きます。`SKILL.md` を読んでも
スキルは有効になりません。それを決めるのは、あくまでホストです。

スキルは誰が呼んでも同じなので、一覧は公開キャッシュしてよいものとして返します。
保護されたエンドポイントでは、届くにはサインインが要りますが、エンドポイントに
届いた呼び出し元には、すべてのスキルが見えます。

## 役に立つスキルを書く

ツールの説明は短く事実だけにし、手順はスキルに書きます。いちばん効くのは束ねた
ツールです。`todos.write` は `add` と `toggle` を一行ずつ並べるだけで、どちらをいつ
使い、先に何を確かめるかを言うのはスキルです。操作は ID で、束ねたものはツール名で、
`tools/list` に出るとおりに書きます。モデルが手順をツールに対応付けられるように
するためです。

人に確かめることも書きます。破壊的な呼び出しの前にはホストがどのみち確認しますが、
スキルなら、モデルが計画を立てる前に、その一歩が取り消せないことを伝えられます。

## 使わない方がよい場面

スキルは助言で、関門ではありません。Skills 拡張を実装していないクライアントには
見えず、モデルが無視することもあります。「部屋を閉じられるのは主催者だけ」のように
必ず守るべきことは、どの呼び出し元にも効くツール自身のコードに書きます。どのツールも
説明だけで使えるようにしておき、スキルはそれをうまく使ってもらうために使います。

スキルはエンドポイントのどの呼び出し元にも公開されるので、秘密や特定の人に固有の
ことは書きません。

このツリーは、`pw init` が作ることのある `.claude/skills/` や `.agents/skills/` とも
別物です。あちらはコーディングエージェントに Popcorn Web のアプリケーションの
**書き方**を教えます。`skills/` ツリーが教えるのは、このアプリケーションを**使う**
エージェントです。

キーそのものは[ビルドツールの設定](/ja/reference/build-configuration/#generate)に
あります。

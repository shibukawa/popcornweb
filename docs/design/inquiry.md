# 設計: 操作の中から人に尋ねる (pw.Confirm / pw.Choose / pw.Ask / pw.Visit)

Status: Accepted (2027-01-02。§5 の確認のページと §6 の `ConfirmInBrowser` は推奨のとおりに決めた)。§9 の 1 を実装した。実装で変えたところは各節に書いた (置き場所は `/_inquiry/`、状態はサーバーの記録、`InBrowser` は `Confirmation` のフィールド)
関連: [設計 §4 (A)](./mcp-first-architecture.md)、[仕様の基準線 §1.4・§1.6](./mcp-spec-baseline.md)、[ページのサインイン要否](./page-access.md)、[ガイド: Personal Agents](../../website/src/content/docs/guides/mcp/personal-agents.md)

## 1. きっかけ

- オークションの `rooms.close` は `Approval: true` を宣言している。それでも、claude.ai からも Muse からも、確認なしで部屋が閉じた。今の `Approval` が効くのは、Poppy の Operations 拡張を使うエージェントだけだからである (`pwruntime.RunWithApproval`)。ブラウザのフォームも、MCP のホストも、直接の `POST /_tool/…` も、確認なしで実行する。
- Muse の接続は 2025 系のプロトコルだった (tools/list が 9287 バイトだったことから分かる)。設計 §4 (A) は、2025 系の互換の層では elicitation をせず、確認を「ホストがアノテーションを見て出す確認」に任せている。しかし、ホストが確認を出す保証はない。実際に出なかった。
- 確認のほかにも、操作の途中で人に尋ねたいことがある。いくつかの選択肢から選ばせる、二つ三つの値を入れてもらう、支払いや外部の連携のためにページを開いてもらう、などである。
- 設計 §4 (A) にある `pw.Ask` (MRTR) は、まだ実装していない。コードにあるのは `ResultInputRequired` の定数だけである。

## 2. 方針

- **操作を書く人は、尋ね方を一つだけ書く**。誰が呼んでいるか (ブラウザ、MCP のホスト、Poppy のエージェント、スクリプト) に合わせて届け方を選ぶのは、フレームワークの仕事である。
- **尋ねる種類は四つに絞る**。どれも MCP の elicitation (form と url) にそのまま対応し、HTML のフォームにも描ける。
  - `pw.Confirm`: はい・いいえ。同意が要る操作の確認。
  - `pw.Choose`: 決まった選択肢から一つ。
  - `pw.Ask[T]`: 平らな構造体の値をいくつか。文字列、数値、真偽値、列挙だけ。elicitation の form の制限と同じである。
  - `pw.Visit`: サイトのページを開いてもらう。パスワード、API キー、支払い、外部サービスとの連携のように、エージェントに渡してはいけないものに使う。elicitation の url に当たる。
- **`Approval: true` は `pw.Confirm` の略記にする**。関数の最初で、ツールの Title と引数を見せて確認するのと同じ意味になる。宣言のまま残すのは、`tools/list` に載せられ、`pw check` が静的に読めるからである。
  - 略記の確認は関数より前に出るので、断られるはずの呼び出し (参加していない部屋への入札など) にも先に確認を求めてしまう。検査を先に済ませたい操作は、`Approval` を使わず、検査の後で `pw.Confirm` を呼ぶ。オークションの `rooms.bid` と `rooms.close` はそうした。
  - Poppy の Operations 拡張のエージェントには、今のところ今までの Operations の流れを使う (§9 の 4 でまとめる)。
- **確認が人に届かない呼び出し元には、実行しない (fail closed)**。届け方がなければ、実行せずに理由を返す。黙って実行するのが、今回の不具合そのものだからである。
- **状態はサーバーの記録に持つ** (実装で変えた)。初めは、途中の答えをサーバーの鍵で封をしてクライアントに持たせるつもりだった (MRTR の `requestState` と同じ考え方)。しかし §4 のとおり、`pw.Confirm` には一度だけの記録がどのみち要り、確認のページで人が答えた分はクライアントに持たせようがない。そこで、問いと答えを承認の置き場 (`openApprovals` の共有ストア) に一つの記録として置き、クライアントにはその ID だけを `requestState` として渡す。

## 3. 実行のしかた: 答えが来たら、最初からやり直す

- 操作の関数は、答えが足りないところで止まる。フレームワークは、それまでに集まった答えと次の問いを返す。呼び出し元が答えを付けて同じ呼び出しを繰り返すと、関数は**最初から**もう一度動く。すでに答えのある問いは、その答えをすぐ返す。
- そのため、**最初の問いより前に副作用を書いてはならない**。これは Resource と同じ規則で、ガイドに書く。問いの後ろなら、何を書いてもよい。
- 答えは、問いの順番と中身に結び付ける。順番、種類、問いの文面と選択肢のハッシュが一致したときだけ使う。引数が変わって問いが変われば、前の答えは捨てて尋ね直す。
- 記録 (以下「問い合わせの状態」) に入れるもの: ツール名、引数の正規化した JSON のハッシュ、サインインしているアカウント、問いごとのハッシュと答えとその経路、戻り先 (ブラウザのとき)、期限 (10 分)。ID は推測できない乱数である。
- 同じアカウントが同じツールを同じ引数で呼び直すと、`requestState` がなくても同じ記録を引く。(アカウント、ツール、引数のハッシュ) からの索引を別に置いている。確認のページで答えたあと、エージェントが「同じ呼び出しを繰り返す」だけで済むのは、この索引のおかげである。
- 記録のツール、引数、アカウントのどれかが呼び出しと合わなければ、その記録は使わない。

## 4. `pw.Confirm` を二度使わせない

- 同じ `requestState` を送り直せば、同じ操作がもう一度実行できてしまう。入札や支払いでは困る。
- そこで、受け入れた確認を使うとき、その記録を置き場から取り出して消す (`Take`)。取り出せるのは一度だけなので、二度目の呼び出しは `ErrInquiryUsed` で断られる。同じ引数でもう一度呼べば、新しい確認になる。Poppy の Operations とは違い、最初の結果は返さない。
- 置き場がない配備 (ストアのないサーバーレス) では、確認を含む操作を実行しない。起動時と `pw check` でそう伝える。

## 5. 呼び出し元ごとの届け方

| 呼び出し元 | Confirm / Choose / Ask | Visit |
| --- | --- | --- |
| MCP 2026-07-28 で、`elicitation.form` を宣言したクライアント | `resultType: "input_required"` に、elicitation の form の要求を入れる。再試行の `inputResponses` で答えを受け、`requestState` に問い合わせの状態を入れる | `elicitation.url` を宣言していれば url の要求。なければ下の「確認のページ」 |
| MCP で elicitation を宣言しないクライアント (2025 系の互換の層を含む) | 下の「確認のページ」 | 下の「確認のページ」 |
| Poppy のエージェント (Operations 拡張あり) | Confirm は今の Operations の流れ。Choose / Ask は「確認のページ」 | 「確認のページ」 |
| ブラウザのフォーム (ページからの POST) | 確認のページへ 303 で送る。そこでの答えが、同じセッションで記録した呼び出しを実行し、元のページ (またはツールの `Next`) へ 303 で戻す。フォームの値を隠しフィールドで持ち回らないのは、記録に引数があるからである | そのページへのリンクを描く |
| MCP Apps のホストの中のページ | `popcornweb.page.submit` は MCP の呼び出しなので、上の MCP の行と同じになる (未確認。アプリの中で問いのページを描くかは後で決める) | 同じ |
| 直接の `POST /_tool/…` (スクリプト) | 428 `confirmation_required` と、確認のページの URL を入れた problem を返す。人がページで答えたあと、同じ呼び出しを繰り返す | 同じ |

**確認のページ**: elicitation を持たないクライアントのための代わりの道である。

- フレームワークが `/_inquiry/<id>` に、問いを描くページを置く。`/_pw/` は認証より前に閉じているので、直接の入口 `/_r/` と `/_tool/` の隣に置いた。ツールの結果は、エラーとして「この URL を人に開いてもらってください」と返す。URL はテキストと `structuredContent.inquiry.url` の両方に入れる。エージェントはリンクを人に見せる。
- サインインしていない呼び出しは、確認のページに送らない。答える人がいないからである。「サインインしてから呼び直してください」と断る。
- 人は、ブラウザで同じアカウントにサインインしたまま答える。答えは `id` に結び付けて記録し、エージェントが同じ呼び出しを繰り返したときに使う。
- 別のアカウントで開いたとき、期限が切れたとき、サインインしていないときは、答えを受けない。サインインしていなければ、サインインへ案内する (page-access の 401 のページと同じ形)。
- このページは人が読む。エージェントの代わりに答えさせてはいけないので、答えの POST はサイトの Origin からのものしか受けない。

**AG-UI** は届け方に入れない。AG-UI は、エージェントとそのエージェントの画面の間の約束で、このサイトとエージェントの間ではない。AG-UI を使うエージェントは、このサイトから MCP の `input_required` を受け取り、それを自分の画面に出す。サイトがすることは変わらない。

**Tasks** (長い操作) は後回しにする。同じ `pw.Confirm` が、タスクの `input_required` と `tasks/update` の `inputResponses` になる (設計 §4 (D)) が、今はタスクを実装していない。

## 6. 誰が答えたか

- elicitation の答えが本当に人から来たのか、ホストが自分で答えたのかは、サイトには確かめられない。仕様はホストに人へ見せることを求めているが、守らないホストもありうる。
- だから、確認の強さを二つに分ける。届け方は、操作が求める強さを満たすものだけを使う。
  - 既定: elicitation、Poppy の Operations、確認のページ、ブラウザのどれでもよい。
  - `pw.Confirmation{InBrowser: true}`: 人がサイトのページで答えることを求める。elicitation は使わず、確認のページに送る。お金や、取り消せない操作に使う。名前の案は `ConfirmInBrowser` だったが、別の関数にせずフィールドにした。オークションの入札はこれを使う。
- 答えた経路 (`elicitation`、`page`) は、問い合わせの状態に残す。`InBrowser` の問いには、`page` 以外の答えを使わない。ログに出すのはまだである。

## 7. 書き方 (案)

```go
// Close closes the room after the host confirms.
func Close(ctx context.Context, in CloseInput) (pw.ToolResult[Changed], error) {
	room, err := loadRoomForHost(ctx, in.RoomID) // 読むだけ。副作用はない
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if err := pw.Confirm(ctx, pw.Confirmation{
		Summary: "Close auction room " + room.Title,
		Detail:  "Bidding ends, and the highest bid of " + formatCents(room.CurrentAmount) + " wins.",
	}); err != nil {
		return pw.ToolResult[Changed]{}, err // 答え待ち、断られた、期限切れはフレームワークが描く
	}
	// ここから副作用
}

choice, err := pw.Choose(ctx, pw.Choice{Prompt: "Which card?", Options: []pw.Option{{Value: "visa", Label: "Visa •••• 4242"}}})

type Shipping struct {
	Name    string `input:"name" check:"required"`
	Express bool   `input:"express"`
}
shipping, err := pw.Ask[Shipping](ctx, pw.Question{Prompt: "Where should it go?"})

err := pw.Visit(ctx, pw.Destination{URL: connectURL, Reason: "Connect your calendar"})
```

- 答え待ちは、専用のエラー (`pw.ErrInquiryPending` を包んだもの) で返る。関数はそれをそのまま返せばよい。フレームワークは、このエラーを届け方ごとの形に変える。
- 断られたら `pw.ErrDeclined` を包んだエラーになり、ツールの失敗 (`isError: true`) として理由付きで返る。期限の切れた記録は無いものとして扱い、もう一度尋ねる (`ErrInquiryExpired` は作らなかった)。

## 8. 宣言と検査

- 生成のとき (`pw generate`):
  - Resource の中で問い合わせの関数を呼ぶと、エラーにする。Resource は副作用のない読み取りで、キャッシュもされるからである。仕様では `resources/read` も `input_required` を返せるが、今は許さない。
  - Tool が問い合わせの関数を呼ぶなら、その種類を Capability に記録する。`tools/list` の `_meta` に載せ、エージェントが前もって分かるようにする。
  - 実装したところ: ツールのファイルが `pw.Confirm` を呼ぶと (import の名前を変えていても) `Tool.Asks` を立て、`Approval` と同じくまとめ (bundle) に入れない。まとめを一度承認すると、中の確認が全部通ってしまうからである。OpenAPI にも注記を出す。Resource での呼び出しはエラーにした。別のファイルの補助関数から呼ぶ場合は見つけられない。`_meta` にはまだ載せていない。
- `pw check`:
  - `Approval: true` か `pw.Confirm` を使うのに、§4 の記録の置き場がない配備はエラーにする。
  - `Destructive` で、`Approval` も `pw.Confirm` もない Tool は注記にする。
- 起動時: 2025 系のクライアントや elicitation のないクライアントが、確認を含む Tool を呼んだら、確認のページに送ったことをログに出す。

## 9. 進め方

1. 中心の部分: 問い合わせの状態 (記録と期限と一度だけの使用)、`pw.Confirm`、`Approval: true` の置き換え。届け方は、MCP の form、ブラウザの問いのページ、直接の 428、確認のページ。オークションの `rooms.close` で通す。**済み** (`rooms.bid` も)。
2. `pw.Choose` と `pw.Ask[T]`。
3. `pw.Visit` と elicitation の url。
4. Poppy の Operations を、問い合わせの状態と同じ記録にまとめる。
5. ドキュメント: 書き方のガイド (副作用は最初の問いの後ろ、強さの選び方、使わない方がよい場合)。

## 10. 決めていないこと

- claude.ai、ChatGPT、Claude Code が、2026-07-28 で `elicitation.form` と `url` を宣言するか。実際につないで確かめる。宣言しないなら、しばらくは確認のページが主な道になる。
- 確認のページの URL を、エージェントがどう人に見せるか。テキストと `structuredContent` の両方に入れた。実際のクライアントでリンクとして見えるかは確かめていない。
- `CallToolRequestParams` の `inputResponses` と `requestState` の置き場所。今は `params` の直下で読んでいる (`InputResponseRequestParams` の形)。
- JavaScript で送るフォーム (`data-tb-action`) が 428 を受けたときの扱い。
- 一つの操作で尋ねてよい回数の上限。多すぎる問いは、エージェントにも人にも負担である。
- ブラウザの問いのページを、アプリが `templates/` で差し替えられるようにするか (401 のページと同じ形)。
- `ConfirmInBrowser` を既定にする操作の種類 (`Destructive` と `OpenWorld` の組み合わせなど) を決めるか。

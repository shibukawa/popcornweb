---
title: 5. Forms and validation
description: Hold a server-action form to its tool, see one rule reject bad input on every entry, and send the person on to what the tool created.
sidebar:
  order: 5
---

Every form in `memoapp` already posts to a tool. This chapter is about what
happens around that post: what checks the input, what a person sees when it is
rejected, and where the browser goes once the tool has done its work. An agent
sends the same tool the same arguments with no form at all, so each answer has
to hold for that caller too.

About half an hour, most of it in section 3.

:::note[Where this starts]
From chapter 4: the Resource `memos.list` and the Tool `memos.add`, the pages
`/`, `/about` and `/archive`, a login, `/` declared `pw.SignInOptional`, and
`/archive` declared `pw.SignInRequired`.
:::

## 1. The form is held to the tool

The textarea on the home page is named `body`, because `AddInput` declares
`input:"body"`. Rename it and save:

```html
<!-- pages/page.pw.html, a mistake on purpose -->
<textarea name="text" rows="3" required maxlength="200"
  class="w-full rounded-lg border border-slate-300 p-3"></textarea>
```

`pw dev` stops at generation:

```
pw: pages: page /, component Page, line 10: memos.add requires "body", which the form does not always send
page /, component Page, line 10: the form sends "text", which memos.add does not take
```

A `server-action` form is checked against the tool's input struct while it
compiles. A field the tool does not take, or a required field the form does not
send, is a build error at the form, not a submission that fails later. Change
the name back to `body`.

Generation also holds `server-action` to `<form>` elements. A button or a link
that changes data is a form with one button.

## 2. When it is rejected

`required` and `maxlength="200"` on the textarea are the form telling the
browser what it will accept. Press **Add** with the box empty and **nothing is
sent**. The browser refuses to submit and shows its own message, and pasting
more than two hundred characters stops at the two hundredth.

What the form stops is submissions from the form. The tool has other callers.
`check:"required,maxlen=200"` on `AddInput` runs before `Add` on every one of
them, so try each.

As a browser that ignored the attributes, from a signed-in session:

```
HTTP/1.1 400 Bad Request
Content-Type: text/html; charset=utf-8
```

The page is `templates/400.pw.html`, which `pw init` wrote. It takes the status,
the title, the detail, and the code as parameters, and the environment decides
how much of the problem fills them. In `dev` the reader is the developer who
caused it, so it shows everything. Anywhere else it shows the status, the title,
and the request ID, so the same page served to the public says what went wrong
and not why.

As a script posting JSON to `POST /_tool/memos.add`, the same failure is a
problem document:

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "detail": "Validation failed",
  "code": "invalid_arguments"
}
```

And from Claude Code, ask it to add an empty memo. The tool call comes back as an
error result, `invalid arguments: Validation failed`, and the model can read it
and try again.

**Delete `required` from the form and none of these answers change.** Neither
check was redundant. The form helps a person who mistyped, and `check` guards
the tool against every caller. You wrote the rule once, in Go, and generation
compiled it into the binder every entry shares and into the JSON Schema an agent
reads. The attributes on the textarea are the one copy you keep by hand, for the
browser's sake.

A rule that needs the database, such as "this memo already exists", cannot be a
`check` tag. Return `pw.ToolFailure("a memo with that text already exists")`
from the tool instead. The message is written for the caller: a person sees it
on a `422` page, and a model reads it as the error. Any other error a tool
returns is logged and replaced by a fixed message, because its text may name a
table or a secret.

## 3. Where the form goes next

After a successful submit, the route answers `303` back to the page that sent
the form. That is right for a list, and wrong for a form that creates something
the person wants to look at. Give each memo a page, then send the person there.

First, a query for one memo, added to `queries/memos.pw.sql`:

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

// new: one memo, and only the caller's own.
export statement GetMemo(author: string, id: int): sql.one<Memo> {
SELECT id, body FROM memos WHERE author = {author} AND id = {id}
}
```

`sql.one<Memo>` returns a `Memo`, and `sql.ErrNoRows` when no row matches.

Then a second Resource beside `list.go`. It is its own file, because each file
in the tree exports one function:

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

// GetInput names one memo.
type GetInput struct {
	// ID is the memo's id, as memos.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// GetURI is the resource's address: memos/3 is the memo with id 3.
const GetURI = "memos/{id}"

// Get returns one of the signed-in account's memos.
func Get(ctx context.Context, in GetInput) (Memo, error) {
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return Memo{}, pw.Unauthorized()
	}
	row, err := queries.GetMemo(ctx, caller.Subject, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		// Someone else's memo is not found either: its existence is not
		// this caller's business.
		return Memo{}, pw.ErrNotFound
	}
	if err != nil {
		return Memo{}, err
	}
	return Memo{ID: row.Id, Body: row.Body}, nil
}
```

`GetURI` has a `{id}` in it, so this is a URI template. An MCP client reads
`memos/3`, and `GET /_r/memos/3` answers the same JSON. `pw.ErrNotFound` is a
not-found error on MCP and a `404` on HTTP. `Memo` is the type `list.go`
already declares, since both files are one package.

The page for it is a directory with a dynamic segment. A trailing underscore
makes `id_` the segment `{id}`:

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

The component's parameter is the segment, and the load passes it to the
Resource. A memo is only ever its author's, so the page requires sign-in the way
the archive does:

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

Now the tool. It needs the new memo's ID, which the INSERT's result carries, and
it says where a person goes afterwards with `Next`:

```go
// tools/memos/add.go
package memos

import (
	"context"
	"strconv"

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
	// ID is the new memo's id, which memos.get reads.
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// AddOptions: adding a memo loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add stores one memo as the signed-in account's own.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	result, err := queries.CreateMemo(ctx, caller.Subject, in.Body)
	if err != nil {
		return pw.ToolResult[Added]{}, err
	}
	// new: the id the INSERT assigned.
	id, err := result.LastInsertId()
	if err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{
		Structured: Added{ID: int(id), Body: in.Body},
		Text:       "Added memo " + strconv.Itoa(int(id)) + ".",
		// new: a person who submitted the form goes on to the memo.
		Next: "/memos/" + strconv.Itoa(int(id)),
	}, nil
}
```

Save, and add a memo from the home page. The submit answers
`303 /memos/7`, and the browser shows the memo you just wrote. The archive's
form goes there too, because it posts to the same tool.

`Next` is for the browser only. An MCP client does not see it, because a model
has no page to go to. It reads the structured result instead, which now carries
`id`, so Claude Code can follow up by reading `memos/7` itself. `Next` must be a
path on this site. A tool that names an absolute URL or another host fails the
request rather than redirect off the site, so a value that came from the input
cannot turn the form into an open redirect.

`LastInsertId` is what SQLite and MySQL offer. On PostgreSQL, declare the
statement `sql.one` with `RETURNING id` instead.

## 4. When a form is not a tool

A form belongs to a tool when it changes data an agent could change too, and
that is most forms. Some are not operations at all. Uploading a file to object
storage, downloading an export, or accepting a callback from a payment provider
sends or returns bytes that are not a JSON result, and no agent should call it
as a tool. Those are registered handlers: a route of your own, with
`pw.Parse` to bind the form and a `303` you write yourself.
[Handlers](/guides/frontend/handlers/#when-a-handler-is-the-right-tool) covers
that case. Keep it the exception. A handler that only reads or writes rows is a
Resource or a Tool that nobody can reach over MCP.

## What you have now

- Forms that cannot drift from their tool, because generation checks them
  against its input.
- One validation rule, applied to a person's form, a script's JSON, and an
  agent's call alike.
- A tool that sends a person on to what it created, and tells an agent the same
  thing in data.

That is the tutorial. `memoapp` is one Go program that serves people in a
browser and agents over MCP, through the same functions and the same rules.

- [Server actions](/guides/interactivity/server-actions/), for what a
  `server-action` form does with and without the browser runtime.
- [Tools](/guides/mcp/tools/), for results, failures, options, and risk tiers.
- [Request binding](/reference/request-binding/), for every `check` rule.
- [pw build](/pw/project/build/), for producing the binary you deploy.

---
title: Tools
description: Write a change as one Go function in a tools/ tree, declare its risk honestly, and let the framework bundle operations into a tool list a model can afford.
sidebar:
  order: 3
---

Every change the application allows is a Tool: one Go function in a file of a
`tools/` tree. A page's form names it, an MCP client calls it, and a script can
post to it, and all three run the same function through the same binder and the
same checks. This is the todo example's `add`:

```go
// tools/todos/add.go
package todos

import (
	"context"
	"strconv"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the item to add.
type AddInput struct {
	// The text of the new item.
	Title string `input:"title" check:"required,maxlen=200"`
}

// Todo is one item as a tool reports it after the change.
type Todo struct {
	// ID identifies the item.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

// AddOptions: adding loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add appends a new, open item to the todo list and returns it.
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

The `check` rules run on every entry, so `Add` never sees an empty title whether
a person or a model sent it. As in a `resources/` tree, the doc comments are the
tool's description and its schema descriptions, written for the model that
reads them.

## Operation IDs come from the path

The rules of the tree are the [Resource rules](/guides/mcp/resources/#the-rules-of-the-tree):
a file exports one function named after the file, with the shape
`func(ctx context.Context, in In) (Out, error)`, and `In` and `Out` are structs
declared in the package. The operation ID is the file's path below the tree
root, dot-separated. `tools/todos/add.go` is `todos.add`, `tools/users/list_teams.go`
declares `ListTeams` as `users.list_teams`, and `tools/admin/users/retire.go`
is `admin.users.retire`. The ID is the MCP tool name, the value of a form's
`server-action`, and the path segment of `POST /_tool/`, so it is the one name
for the operation everywhere.

Choose directories by what the operations act on, because the directory is also
the bundling group (see [below](#risk-tiers-and-bundling)). `tools/todos/` holding
`add`, `toggle` and `delete` is the shape to copy.

## Results and failures

A tool may return its output type directly, and then the structured result is
all a model sees. Returning `pw.ToolResult[T]` lets you write the model's summary
as well. `Structured` is encoded against the tool's output schema and goes to
the model's client as `structuredContent`. `Text` is a short sentence for the
model, such as `Todo 1 is done.` When `Text` is empty, the JSON of `Structured`
is the text. Write `Text` when a sentence says more than the JSON does, and keep
it to one line; it costs context every time the tool is called.

An outcome the caller should read and react to is a `pw.ToolFailure`:

```go
if row == nil {
	return pw.ToolResult[Todo]{}, pw.ToolFailure("there is no todo item " + strconv.Itoa(in.ID))
}
```

Over MCP that is a tool result marked `isError` carrying your message, which a
model can act on. On a page's form and on `POST /_tool/` it is a `422` whose
message is yours. Every other error is logged with its cause and replaced by a
fixed message, "the tool failed; the cause has been logged", because its text
may name a table, a path or a secret. Arguments that fail to bind are an
`isError` result too, starting with `invalid arguments:`, so the model sees what
it got wrong and can retry; on a form they are a `400`.

## Options

`<Func>Options` is an optional `pw.ToolOptions` literal, read by `pw generate`
from source, so its values must be literals, booleans and the `Effect`
constants. `Authorize` is the one exception, because it is a function.

A tool that declares nothing is treated as cautiously as the protocol's own
defaults: destructive, not idempotent, open-world, and visible to the model.
Each field relaxes one of those, and each is a statement a host relies on, so
declare only what is true.

`Effect` is `pw.EffectDestructive`, the zero value, or `pw.EffectAdditive`. A
host asks a person before a destructive call. An additive tool only adds or
updates without loss, such as creating a record or appending a note. Leave a
delete at the default, as `todos.delete` does, so a person is asked before an
agent removes anything. `Idempotent: true` says a second identical call does
nothing the first did not. `todos.delete` is, `todos.toggle` is not, since a
second toggle undoes the first. `ClosedWorld: true` says the tool touches nothing
outside this application. A tool that sends mail, calls another service or
charges a card is open-world, and the default already says so.

`AppOnly: true` hides the tool from the model. Only an MCP Apps view, a page's
form or the browser calls it, and it costs nothing from the model's tool budget.
Use it for fine-grained UI operations such as reordering or saving a draft.

`Approval: true` asks the person before the tool runs, showing its title and
arguments, as if the function began with `pw.Confirm`; the next section covers
how that reaches them. A Personal Agent Protocol agent is asked through its own
Operations flow instead, which
[Personal agents](/guides/mcp/personal-agents/#asking-the-person-to-approve)
covers.

`Page` names the page of the site that shows the tool's result, such as
`"/rooms/{roomId}"`. A host that supports MCP Apps then shows that page beside
the answer, drawn on the server for the caller.
[Pages in an MCP App](/guides/mcp/apps/) covers how the pattern is filled and
which tools should have one.

`Title` is the short name a client shows. `Scope` and `Authorize` decide who may
call the tool, as [Authorization](/guides/mcp/authorization/) explains. As with
Resources, `Authorize` is for a rule about the caller ("signed in", "an
administrator"), and a rule about the record ("only the room's host may close
it") stays in the function:

```go
// tools/rooms/close.go (excerpt, from examples/auction)
var CloseOptions = pw.ToolOptions{Title: "Close an auction room", ClosedWorld: true, Authorize: viewer.SignedIn}

func Close(ctx context.Context, in CloseInput) (pw.ToolResult[Changed], error) {
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if !room.ViewerIsCreator {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("only the host of auction room " + strconv.Itoa(in.RoomID) + " can close it")
	}
	// …ask the host to confirm, as the next section shows, then close the
	// room as user and report it…
}
```

## Asking the person before a change

A destructive annotation asks a host to check with the person, and nothing
makes it do so. Some hosts never ask. A tool that must not run unasked, because
it ends an auction, spends money or cannot be undone, asks the person itself
with `pw.Confirm`, and the framework delivers the question to whoever is
calling. Most tools should not ask: every question is a stop the person has to
deal with, so keep it for what a person would want to stop.

This is the rest of the auction's `rooms.close`. It checks everything that can
refuse the call first, so the host is never asked to agree to something that
would fail anyway:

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

`Confirm` returns nil once the person has agreed. Otherwise the tool returns its
error unchanged and the framework turns it into what the caller can answer. An
MCP client that declared form elicitation under 2026-07-28 is sent the question
and answers it inline. A client that cannot ask, which includes every 2025
connection, gets an error naming a confirmation page at `/_inquiry/<id>`. The
person opens it while signed in to the site and answers, and the agent then
repeats the same call. A page's form sends the browser to that page, and its
answer performs the call and returns to the page the form was on. A direct
`POST /_tool/` is answered `428 confirmation_required` with the page's URL. A
declined question is an `isError` result saying so, wrapping `pw.ErrDeclined`.

The framework fails closed. A call with nobody signed in to answer is refused
and asked to sign in first. A deployment without a state store, which is where
questions and answers are kept, refuses every tool that asks.

Choose between `Confirm` and `Approval: true` by what the tool checks. Call
`Confirm` yourself after the checks, as `rooms.close` does, when the call can
still be refused: `Approval` asks before the function runs, so it would ask the
person about a bid in a room they never joined. `Approval: true` is enough when
there is nothing to check first.

Set `InBrowser: true` on the confirmation for money and for what cannot be
undone. The site cannot tell whether a person answered an elicitation or the
client answered it for them, so this question is only taken on the site's own
page. The auction's `rooms.bid` uses it, since a bid is money the bidder owes if
they win.

Three things about asking are easy to get wrong:

- An answered call runs the function again from the start, so change nothing
  before `Confirm`. Reading is fine. A write above the question would happen
  twice.
- A confirmation is good for one call with those exact arguments, for ten
  minutes. Another bid, even a second identical one, asks again.
- `pw generate` finds `pw.Confirm` in the tool's own file and keeps the tool out
  of every bundle, so call it there rather than from a helper in another file.
  A Resource cannot ask at all, because reading changes nothing, and
  `pw generate` refuses one that calls `Confirm`.

## Risk tiers and bundling

A client shares one tool limit across every server it connects to, and every
tool's definition sits in the model's context whether it is used or not. So a
server should show a model about **30 tools** in total. `pw generate` counts what
a model would see and warns when the count is over that budget.

Authors still write one operation per file. What a model sees is decided by
`server.mcp_bundle`, whose default is `tier`. Each operation has a risk tier: a
Resource's twin is `read`, an additive tool is `write`, and a destructive one is
`danger`. Operations in the same group, which is the operation ID without its
last segment, and of the same tier share one tool named `<group>.<tier>`. Its
`action` argument picks the operation and `args` carries that operation's
arguments. A tier with a single operation keeps that operation's own name and
schema, because a bundle of one would only make the call harder to write.

The todo example shows all three cases. `todos.list` is alone in `read` and
keeps its name. `todos.add` and `todos.toggle` are both `write`, so they become
`todos.write`. `todos.delete` is alone in `danger` and keeps its name. A model
adds an item with:

```json
{"name": "todos.write", "arguments": {"action": "add", "args": {"title": "buy milk"}}}
```

The tier is what makes sharing safe. A host decides per tool whether to ask a
person first, so a destructive operation is never bundled with a safe one. A
Two more things are decided per tool, so they split a bundle as well. An agent
is granted scopes, so operations share a tool only when they need the same
scope. When a group's operations of one tier need different scopes, each scope
gets its own bundle, named with the scope after the tier (`rooms.write.rooms_bid`
for `rooms:bid`). And an operation with `Approval: true`, or one that calls `pw.Confirm`, is
always its own tool:
an agent that lets the person approve per tool would otherwise approve a bundle
once and make every member's call unasked. A
bundle's other hints are its most cautious member's: it is idempotent only if
every member is, and open-world if any member is. The
bundle's description lists each action with the first line of its doc comment,
and a call whose `args` do not bind gets an error carrying that action's schema,
so the model can correct it.

Keep `tier`. Set `server.mcp_bundle = "none"`, which shows every operation as
its own tool, only for a server small enough that its list is short anyway.
When the count is over budget, the levers are the directory and `AppOnly`:
operations in one directory share tools, and app-only operations cost the model
nothing. An MCP Apps host is also shown every bundled operation under its own
name, marked app-only, so a view can call `todos.add` directly.

## Forms and `POST /_tool/`

A page's form names a tool with `server-action="todos.add"`, and generation
checks the form against the tool's input. That is covered in
[Server actions](/guides/interactivity/server-actions/).

After a form succeeds the page redirects back to itself, unless the tool says
where the person goes next. A tool that creates something sets `Next` on its
result to a path on this site, such as `Next: "/rooms/12"`. A `Next` that is
not a local path fails the request instead of redirecting off the site, and an
MCP client never sees it.

`POST /_tool/<operation ID>` calls a tool by its own ID, never by a bundle name,
with a JSON object of its arguments or a form body, and answers the structured
result as JSON:

```sh
curl -X POST http://127.0.0.1:8082/_tool/todos.add \
  -H 'Content-Type: application/json' \
  -d '{"title":"from a script"}'
```

It follows the MCP endpoint's rules (Origin, scope, sign-in, `Authorize`), and
answers a failure as `application/problem+json`. Unlike `/mcp`, it keeps the
CSRF check, because a page's script calls it with the session cookie. A request
carrying `Authorization: Bearer` passes CSRF, since a page on another site
cannot add that header. Every application serves it, beside the MCP endpoint.

## Pitfalls

**An additive tool left at the default.** Without `Effect: pw.EffectAdditive`,
`todos.add` is destructive, so a host asks a person before every call and the
tool lands in the `danger` bundle. The default is cautious on purpose; declare
the effect.

**A tool named like a bundle.** `tools/users/write.go` would be `users.write`,
which is also the name of the bundle of `users`' additive tools. The server
refuses to start and names both. Rename the file.

**One tool per field.** `users.set_name` and `users.set_email` spend the budget
twice. Write one `users.update` with optional fields that leave a field alone
when it is omitted, and mark it idempotent.

**Trusting an ID because a form sent it.** A hidden field is something the
browser sends and anyone can edit. A tool that acts on one record checks that
this caller may touch that record, inside the function.

A tool is not the right place for a webhook, an OAuth callback, a large upload
or a public REST API; [the overview](/guides/mcp/overview/#when-not-to-use-it) says
why. For the `[generate]` keys, see
[Build Tool Configuration](/reference/build-configuration/#generate), and for
`server.mcp_bundle`, the [`[server]` reference](/reference/configuration/#server).

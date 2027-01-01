---
title: Server actions
description: Point a page's form at a tool from the project's tools/ tree, so a person submitting the form and an agent calling the tool over MCP run the same code.
sidebar:
  order: 8
---

A form that changes something has to run Go somewhere. If that Go sits in the
page, a person can do something an agent connected over MCP cannot, and you end
up writing and securing the same rule twice. So a page owns no mutations. The
change is a tool in the project's `tools/` tree, and the form names the tool by
its operation ID:

```go
// tools/users/retire.go
package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// RetireInput is what Retire takes. The input tags are the names a form's
// fields and an MCP client's arguments both use.
type RetireInput struct {
	ID     string `input:"id" check:"required"`
	Reason string `input:"reason" check:"required"`
}

// Retired reports the retirement.
type Retired struct {
	ID string `json:"id"`
}

// Retire marks a user as retired.
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[Retired], error) {
	if in.ID == "busy" {
		return pw.ToolResult[Retired]{}, pw.ToolFailure("this user cannot be retired right now")
	}
	// …store the change…
	return pw.ToolResult[Retired]{Structured: Retired{ID: in.ID}, Text: "retired " + in.ID}, nil
}
```

```html
<!-- pages/users/id_/page.pw.html -->
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string): html {
  <h1>{user.Name}</h1>
  <form server-action="users.retire">
    <input type="hidden" name="id" value={id}/>
    <label>Reason <input type="text" name="reason" required/></label>
    <button type="submit">retire</button>
  </form>
}
```

`tools/users/retire.go` publishes `users.retire`. That one function is what an
MCP `tools/call` runs, and it is also what this form runs. The page reads the
user through [`load`](/reference/template-syntax/#load--reading-a-resource), and
it changes the user through the tool. The page holds no Go of its own.

:::note[Before you start]
This is a [page tree](/guides/cross-layer/discovered-routing/) feature. The
tool's directory has to be listed under
[`generate.tools`](/reference/build-configuration/#generate), and the form
needs `security.csrf` configured. `pw init` writes the CSRF setting for you. See
[When the check is off](#when-the-check-is-off) for what happens without it.
:::

## What the form becomes

Generation writes `method="post"`, a hidden `_action` field carrying
`users.retire`, and the `_csrf` token. It deliberately writes **no** `action`.
A form without one posts to the document's own URL, so the page's own `POST`
route receives it, and generation registers that route beside the `GET`.

That route runs the tool exactly as `tools/call` does. The same binder reads the
fields into `RetireInput`, so `check:"required"` and every other rule apply
whether a person or an agent sent the input. When the tool succeeds, the route
answers `303` back to the page. A reload then does not resubmit, and the page
renders again from its loads, which is how the reader sees what changed.

A tool that creates something can send the person on to it instead, by setting
`Next` on its result:

```go
return pw.ToolResult[Changed]{
	Structured: Changed{RoomID: room.ID},
	Text:       "Opened auction room " + strconv.Itoa(room.ID) + ".",
	Next:       "/rooms/" + strconv.Itoa(room.ID),
}, nil
```

`Next` must be a path on this site, and a tool naming anything else fails
rather than redirect off it. An MCP client does not see it, because a model has
no page to go to; it reads the structured result.

The same markup works in two ways and nothing configures which one. With no
JavaScript, the browser posts natively and follows the redirect. With the
runtime loaded, the runtime intercepts the submit, posts it with `fetch`, and is
told to navigate back to the page. The runtime makes the round trip smoother.
It does not make it possible.

## What generation checks

Generation reads the tool's input struct and holds each form to it. If a form
sends a field the tool does not take, or does not always send an input marked
`check:"required"`, `pw generate` fails at the form. It also fails on an
operation ID that no tool declares, and on `server-action` placed on anything
other than a `<form>`. A field inside an `{if}` counts as not always sent, which
is why the hidden `id` above is unconditional.

That hidden field is required because the tool never sees the URL. `id` is a
path parameter of the page, and a tool takes only its input. The page has to
pass the ID along as a field, just as an agent passes it as an argument.

## Choosing the shape

**One form, one operation** is the default, and it covers most pages: a form
holds the fields one tool takes and names that tool.

**Several operations on one page** means several forms, each naming its own
tool. The hidden `_action` field selects between them, and the page's `POST`
route accepts only the operations its own forms name. A crafted request naming
any other tool is refused, even if the tool exists.

**When the reader needs to see a result**, make the result readable rather than
returned. The redirect drops what the tool returned. The page shows the change
because its loads read the new state, so anything the reader should see after
the submit belongs in a resource the page loads. An agent can then read the
same thing.

## Who may submit

The address grants nothing. The `POST` route is publicly reachable like any
other, so the tool decides whether its caller may act. A person signed in with
a session holds every scope, so a tool's `Scope` does not stop them. A caller
using a bearer token is held to the tool's `Scope` and gets a `403` without it.

The scope only covers the operation as a whole. The hidden `id` is something
the browser sends and anyone can edit, so a tool that acts on one record has to
check that this caller may touch that record. A form is not a reason to trust an
ID more than an MCP argument.

A rule about who the caller is, rather than about the record, belongs on the
operation as a declaration, so no entry can forget it:

```go
// tools/users/promote.go
var PromoteOptions = pw.ToolOptions{Authorize: onlyAdmins}

func onlyAdmins(ctx context.Context) error {
	user, ok := auth.User(ctx)
	if !ok || !accounts.IsAdmin(ctx, user.AccountID) { // your application's own role rule
		return pw.Forbidden()
	}
	return nil
}
```

`Authorize` runs before the arguments are bound, on every entry that reaches the
tool: this form, `tools/call`, and `POST /_tool/`. Its error is the answer, so
`pw.Forbidden()` is a `403` here and `pw.NotFound()` hides the operation
entirely. An MCP client it refuses is not shown the tool at all. `ResourceOptions`
takes the same field, for every read: `resources/read`, the twin tool,
`GET /_r/`, and a page's `load`, which stops the page with the refusal before
anything is written.

## When it fails

A failed submission does not redirect. Missing or invalid input is a `400`,
`pw.ErrNotFound` from the tool is a `404`, and a `pw.ToolFailure` is a `422`
whose message is the one you wrote, meant for the person who submitted. Each
comes back as a [problem response](/guides/frontend/responses/#errors).

A native submit shows that response as the browser's next page. With the runtime
loaded, the page stays as it is and the runtime reports the failure: it logs an
error in the console with the status, and sends a `failed` event to whatever
listens through `window.popcornweb.subscribe`.

```js
window.popcornweb.subscribe((kind, detail) => {
  if (kind === "failed") showToast("That did not go through.");
});
```

That listener is where an application tells the person in its own words.
Without one, the control just leaves its busy state, which looks like a button
that did nothing. Mark inputs `required` in the markup as well, as above, so the
browser catches the common mistake before anything is posted.

## If generation names a server function

Earlier versions let a route package export a handler such as
`func Rename(w http.ResponseWriter, r *http.Request)` and reach it at
`/_action/<hash>/Rename`. That model is gone, and so is `pw.ServerAction`.
`pw generate` now fails on an exported handler-shaped function in a route
package and says to declare it as a tool. Move the logic into a file under
`tools/` with the `func(ctx, In) (pw.ToolResult[T], error)` shape, then put the
operation ID in the form's `server-action`. A page package's own
`func Load(w, r)` is refused the same way, because pages no longer have one:
its reads become a [`load`](/reference/template-syntax/#load--reading-a-resource)
of a `resources/` function, its changes a tool, and its sign-in check
a `var Access = pw.PageAccess{SignIn: pw.SignInRequired}` declaration in the
same `page.go`; see
[Who a page is drawn for](/guides/cross-layer/discovered-routing/#who-a-page-is-drawn-for).

## When the check is off

A generated form carries a CSRF token, which comes from `security.csrf`.

With the check on, the token is issued to every visitor, signed in or not: the
secret rides a sealed cookie while the session is anonymous, so a crawler that
merely loads the page writes no server record. What it does need is
`session.enabled`, since the secret is a session slot.

With `security.csrf.enabled = false`, the form still renders, but its token
field is empty and nothing verifies the submission. That is what turning the
check off means. Adding a server action is the moment a project gains an
unsafe form it did not have before.

## One page, one POST

A template declaring a form action makes generation register `POST` on the
page's own path, beside its `GET`.

If your application already hand-registers a `POST` at that same path, startup
panics on the duplicate. Go's router names both registration sites, and one of
them will be the generated registry. Remove yours, or move the mutation into a
tool.

## When not to use it

If the interaction changes nothing on the server, it is not an action. A
disclosure widget is `<details>`, a dialog is `<dialog>`, and a search form that
refines the page it is on is an ordinary `GET` form the runtime already
intercepts.

If it runs in the browser, it is a client handler rather than a server one. It
is named the same way, from the component's own script block. See
[Component scripts](/guides/interactivity/component-scripts/#handlers-the-markup-can-name).

If the submit has to be gated, for example by a confirmation or a check only
the browser can make, keep the form and its `server-action`. Put a client
handler on the submit button that calls `event.preventDefault()`, then call
`form.requestSubmit()` once it has decided. The runtime intercepts that submit
like any other. A script cannot currently call an operation by name without a
form.

If the change has nothing to do with a page tree, a tool on its own is still
available to MCP clients. For a plain HTTP API, write an ordinary route.

## Reference

[`server-action` in a page tree](/reference/template-syntax/#server-action-in-a-page-tree)
has the attribute's exact lowering, and
[Build Tool Configuration](/reference/build-configuration/#generate) has how
the `tools/` tree is declared and how a file names its operation.

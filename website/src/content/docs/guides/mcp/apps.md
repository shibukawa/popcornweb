---
title: Pages in an MCP App
description: Show the page a tool's result belongs to inside Claude, ChatGPT and other MCP Apps hosts, drawn on the server from the same page tree the browser uses.
sidebar:
  order: 4
---

An agent that opens an auction room answers in a sentence: "Opened auction room
1 at $5.00." The person reading the chat would rather see the room. Hosts that
support [MCP Apps](https://modelcontextprotocol.io/extensions/apps), such as
Claude and ChatGPT, can show it: a tool names a view, and the host renders that
view in an iframe beside the answer.

In Popcorn Web the view is a page you already have. You name it on the tool. The
page is drawn on the server, for the caller, from the same page tree the browser
uses, and handed to the host with the result. There is no second UI to build and
no client-side template to keep in step with the page.

:::note[Before you start]
This page assumes you know [Tools](/guides/mcp/tools/) and the
[page tree](/guides/cross-layer/discovered-routing/). The running example is
`examples/auction`, whose room page is shown in a host.
:::

## Naming a page

`Page` is a path pattern of the page tree, written on the tool's options:

```go
// tools/rooms/create.go (excerpt, from examples/auction)
var CreateOptions = pw.ToolOptions{
	Title:       "Open an auction room",
	Effect:      pw.EffectAdditive,
	ClosedWorld: true,
	Authorize:   viewer.SignedIn,
	Page:        "/rooms/{roomId}",
}
```

Each `{name}` is filled from the argument of that name, or else from the
structured result's field of that name. `rooms.create` returns
`Changed{RoomID}`, whose JSON field is `roomId`, so a call that opened room 1
shows `/rooms/1`. When the result sets [`Next`](/guides/mcp/tools/#forms-and-post-_tool),
the page it names is shown instead, so a tool that already says where a person
goes after its form needs nothing more.

A Resource usually needs no `Page` at all. Its twin tool shows the page that reads
it: the one page whose template `load`s the Resource, as long as the page's path
parameters are all among the Resource's inputs. In the auction,
`pages/rooms/id_/page.pw.html` loads `rooms.Get`, whose input is `id`, so
`rooms.get` shows `/rooms/{id}` without being told. A Resource that two pages load,
or one whose page needs a value its inputs do not have, shows none until its
options name a `Page`, because a guess there would show the wrong page.

The page's own query inputs are filled the same way. If `pages/rooms/id_/page.pw.html`
takes `tab: string?`, a call with an argument or result field named `tab` shows
`/rooms/1?tab=…`, the address a browser would use for the same page.

That is the whole change. Nothing else in the application knows about hosts.

## What a host sees

A client that declares the MCP Apps extension is told, on every tool with a page,
that its view is `ui://<server>/view/<tool>`. That is a small bootstrap, the same
HTML for every tool, named after the tool so the view always knows whose result
it shows. When the model calls the tool, the result carries the page in `_meta`:
the whole document a browser would get for that path, its path, and the status
the site answered with. The host gives `_meta` to the view and keeps it from the
model, so the model still reads only the structured result and the summary, and
the page costs it no tokens.

The document is drawn through the application's own routes, under the caller's
context, so the page goes through the same layouts, `context.go`, error pages
and redirects a browser's request does. A redirect to a path on this site is
followed, and the page that answers is the one shown.

The model calls `rooms.join` and `rooms.message` through one bundle,
`rooms.write`, because [bundling](/guides/mcp/tools/#risk-tiers-and-bundling)
groups operations of one risk tier and one scope. `rooms.create` needs
`rooms:host` instead, so it stays a tool of its own. A bundle names a view when every member names a page, and a call
through it carries the page of the member that ran. If one member shows nothing,
the bundle names no view, because a host that opened an empty iframe would only
be in the way. Give the whole directory pages, or move the odd operation out.

A client that is not a host is shown none of this. Its tools and results are what
they were.

## One design for both

The view shows the same document as the browser, with the same stylesheet, so a
design checked in the browser is the design the chat shows. Two things are added
to the document for the view. Its `<html>` element carries `data-surface="app"`,
and a `<base>` element points its relative URLs at the page's own address on the
site, because the iframe's address is the host's sandbox. The view's CSP admits
the site's origin for those stylesheets, scripts and images.

What a chat does not need, such as the site's navigation, is hidden with CSS
keyed on that attribute, the way a narrow screen hides it. With Tailwind, declare
a variant once:

```css
/* assets/app.css */
@import "tailwindcss";
@custom-variant app (&:where([data-surface="app"], [data-surface="app"] *));
```

```html
<!-- pages/layout.pw.html -->
<nav class="app:hidden">…</nav>
<div class="mx-auto max-w-5xl px-6 app:px-3"><slot required /></div>
```

Without Tailwind, `[data-surface="app"] nav { display: none; }` does the same.
Prefer this to a second layout: one set of templates stays the only one, and the
browser's render is unchanged, because the attribute is added only to the view's
copy. State that every page of a directory reads, such as the organization in
`/orgs/{org}/…`, still belongs in a
[`context.go`](/guides/cross-layer/discovered-routing/#directory-contexts), so
that both draw it.

## Links, forms and history in the view

The view swaps each page in and keeps it working. A link to this site draws the
page it names, through the app-only tool `popcornweb.page.render`. A `GET` form
does the same with its fields as the query. Any other link goes to the host,
which opens it outside the chat.

A form that names an operation with `server-action` runs it through
`popcornweb.page.submit`, with the same checks as the browser's post:

- only operations the page's own forms name are reachable;
- the operation's scope applies;
- the fields bind against the operation's input as they do in a browser.

Then the page that follows is drawn, which is the operation's `Next` or the same
page again. A field the operation refused is shown beside its input.

The browser's history belongs to the host's tab: a view that pushed entries onto
it would be broken by the person pressing Back in the host. So the view keeps the
history itself, and answers the page's own `history.pushState`, `back`, `length`
and the rest from it. Moving between entries of one page fires `popstate`, as in a
browser; moving back to another page draws that page again. The history is saved
as the view's state where the host supports it, so a reload of the chat comes
back to the page the person had reached.

The view also tells the model which page the person is on, each time it changes,
through the host's model context: the page's title, its path, and its URL on the
site. A person who moved from the room the tool showed to another one and asks the
agent to bid "here" is understood. A link with `target="_blank"` is opened outside
the chat, in the browser, as it would open in a new tab, so a page offers "open in
the browser" with an ordinary link:

```html
<a href="{room.path}" target="_blank" class="hidden app:inline">Open in the browser</a>
```

Both tools are app-only and are listed only to hosts, so they cost the model
nothing.

## Who the page is drawn for

The page is drawn under the caller's identity, and its loads are checked the way
every read is: a Resource's `Authorize` runs, and its scope must be one the
caller's token holds. A person in a browser holds every scope, so a page they can
open may be refused to an agent whose token was granted less. A refused load
stops the page as it does in a browser, and the view shows the site's own error
page. That is the point: the view shows what the caller may read, not what the
page's author could.

## Limits

A module script runs once per view, as a browser runs a module once per page, so
a script that has to run again on every page it is part of will not. Partial
updates and live regions do not connect from the view, because the view reaches
the site only through tool calls. Keep what a person needs in the markup and in
forms. A page whose use depends on script is a page to open in the browser.

A form that posts to a Go handler, rather than naming an operation, cannot be
sent from the view, for the same reason. Hide such a form there with `app:hidden`.

## When not to use it

Name a page only where a person wants to look at the result. A tool whose answer
is a sentence, such as "the item was deleted", gains nothing from a frame, and
an iframe for every call makes a chat harder to read. The auction names the room
for the tools that act inside a room, and nothing for `me.get`.

## Testing

`pwtest.Agent.AsHost()` is a host. Its tools report their `View`, and a call's
result its `Page` and `PageHTML`, the whole document, so a test can check the page
a host would show:

```go
host := pwtest.NewAgent(t, exchange, "/mcp").AsHost()
created := host.Call("rooms.create", `{"title":"Lamp","subject":"Lamp","starting_amount":"5"}`)
if created.Page != "/rooms/1" || !strings.Contains(created.PageHTML, "Lamp") {
	t.Fatalf("%+v", created)
}
```

`examples/auction/cmd/auction/app_test.go` has the full test, a form sent from
the view included. What a real host does with the view, how it sizes the frame
or which links it opens, is the host's, and is checked by trying it there.

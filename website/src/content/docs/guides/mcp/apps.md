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
goes after its form needs nothing more. A Resource takes the same option, and its
twin tool then shows the page: `rooms.get` names `Page: "/rooms/{id}"`.

That is the whole change. Nothing else in the application knows about hosts.

## What a host sees

A client that declares the MCP Apps extension is told, on every tool with a page,
that its view is `ui://<server>/shell`. That is one small HTML resource for the
whole site, served by `resources/read`. When the model calls the tool, the result
carries the page in `_meta`, as an HTML fragment and its path. The host gives
`_meta` to the view and keeps it from the model, so the model still reads only the
structured result and the summary, and the page costs it no tokens.

The model usually calls a bundle, `rooms.write`, rather than `rooms.create`,
because [bundling](/guides/mcp/tools/#risk-tiers-and-bundling) groups operations
by risk tier. A bundle names the view when every member names a page, and a call
through it carries the page of the member that ran. If one member shows nothing,
the bundle names no view, because a host that opened an empty iframe would only
be in the way. Give the whole directory pages, or move the odd operation out.

A client that is not a host is shown none of this. Its tools and results are what
they were.

## Layouts and contexts

The page is drawn alone: no layout, no document shell. A layout is a browser's
chrome, its navigation and its footer, and inside a chat it would only repeat
what the host already frames. So anything that every page of a directory *reads*,
such as the organization in `/orgs/{org}/…`, belongs in a
[`context.go`](/guides/cross-layer/discovered-routing/#directory-contexts), not
in a layout. Contexts run for both, and layouts only for the browser.

## Links and forms in the view

The shell injects the page and keeps it working. A link to this site draws the
page it names, through the app-only tool `popcornweb.page.render`. Any other link
goes to the host, which opens it outside the chat.

A form that names an operation with `server-action` runs it through
`popcornweb.page.submit`, with the same checks as the browser's post:

- only operations the page's own forms name are reachable;
- the operation's scope applies;
- the fields bind against the operation's input as they do in a browser.

Then the page that follows is drawn, which is the operation's `Next` or the same
page again. A field the operation refused is shown beside its input.

Both tools are app-only and are listed only to hosts, so they cost the model
nothing.

## Who the page is drawn for

The page is drawn under the caller's identity, and its loads are checked the way
every read is: a Resource's `Authorize` runs, and its scope must be one the
caller's token holds. A person in a browser holds every scope, so a page they can
open may be refused to an agent whose token was granted less. A load that is
refused stops the page, as it does in a browser, and the host is shown no page
rather than part of one. That is the point: the view shows what the caller may
read, not what the page's author could.

## Limits

The view is the page's markup, not its behaviour. Component scripts are not run
inside it, so a handler bound with `on-click` does nothing there. The site's
stylesheet is not included either: the document shell that links it is a
browser's, so the view is drawn with the host's defaults. Keep what a person
needs in the markup and in forms. A page whose use depends on script is a page to
open in the browser.

A form that posts to a Go handler, rather than naming an operation, cannot be
sent from the view, because the view reaches the application only through tools.

## When not to use it

Name a page only where a person wants to look at the result. A tool whose answer
is a sentence, such as "the item was deleted", gains nothing from a frame, and
an iframe for every call makes a chat harder to read. The auction names the room
for the tools that act inside a room, and nothing for `me.get`.

## Testing

`pwtest.Agent.AsHost()` is a host. Its tools report their `View`, and a call's
result its `Page` and `PageHTML`, so a test can check the page a host would show:

```go
host := pwtest.NewAgent(t, exchange, "/mcp").AsHost()
created := host.Call("rooms.write", `{"action":"create","args":{"title":"Lamp","subject":"Lamp","starting_amount":"5"}}`)
if created.Page != "/rooms/1" || !strings.Contains(created.PageHTML, "Lamp") {
	t.Fatalf("%+v", created)
}
```

`examples/auction/cmd/auction/app_test.go` has the full test. What a real host
does with the shell, how it sizes the frame or which links it opens, is the
host's, and is checked by trying it there.

---
title: Why Popcorn Web
description: Why one Go application serves people and AI agents as equals, on every kind of client, from the same Resources and Tools, and what standard Go gives that design underneath.
sidebar:
  order: 0
---

An application used to have one kind of user. Now it has two: a person, and an
AI agent working for that person or for someone else. The usual answer is a
second front door. The pages come first, an API or an MCP server is written
beside them, and every feature after that is built twice, secured twice, and
drifts. The agent cannot see the field the page added last month. The page
enforces a rule the agent's path forgot.

Popcorn Web treats both as first-class users of one application. They look at
the same information and act through the same operations, so a decision made by
a person, by an agent, or by the two together rests on the same facts and the
same rules.

## People and AI, both first-class

Whatever the client, the application underneath is two kinds of operation,
which are the two building blocks MCP itself is made of. A read is a
**Resource** and a change is a **Tool**, each one Go function in its own file.
Every client is a different way of reaching them:

![Four clients — a browser, an MCP Apps host, an MCP agent, and a future WebMCP browser — each reach one Popcorn Web application, which is built on Resources (reads) and Tools (changes)](../../../assets/diagrams/four-clients.svg)

**A browser** shows a person rich pages. A page reads Resources through `load`
and posts its forms to Tools.

**An MCP Apps host**, such as Claude or ChatGPT, shows the same pages inside the
chat. The model calls a Tool, and the host shows the page that the result
belongs to, drawn on the server for whoever is asking.
[Pages in an MCP App](/guides/mcp/apps/) covers it.

**An MCP agent**, such as Claude Code, a background job, or a client that
renders nothing, uses the Resources and Tools directly, with no screen at all.

**A WebMCP browser** is the fourth, and it is still to come. WebMCP is a
proposed browser API (`navigator.modelContext`) through which a page offers its
operations to an agent in the browser's side panel, so the person and the agent
work on the same open page. Chrome is running it as an experiment. In our trials
it is not yet practical, so Popcorn Web does not target it yet. When it is, it
needs nothing new from an application, because the page's operations are
already Tools.

The first three are what Popcorn Web serves today, from one server and one set of
functions. Nothing a person can see is out of an agent's reach, which the
design calls the completeness principle. `pw generate` enforces it: a page's
data comes only from `load` of a Resource, and a form's change only from a
`server-action` naming a Tool, so a page cannot quietly show something that no
agent can read.

### How it differs from REST and RPC

REST, GraphQL, gRPC and JSON-RPC each leave the shape of an interface to its
designer. A REST API chooses its resources, verbs and status codes. An RPC API
chooses any procedure with any arguments. GraphQL lets the client choose the
query. That freedom is why two APIs in one style can look nothing alike, and why
a client, human or AI, has to read each one's documentation before it can use it
well.

Popcorn Web gives that freedom up on purpose. An operation is either a read or a
change, nothing else, and each declares what a client needs to decide without
reading anything else:

| | Resource | Tool |
| --- | --- | --- |
| What it does | Reads; changes nothing | Changes something |
| Address | A URI template, such as `rooms/{id}` | An ID from its path, such as `rooms.close` |
| Input and output | JSON Schemas generated from Go types | The same |
| Risk | None; safe to repeat and cache | Destructive unless declared additive, idempotent or closed-world |
| Who may call it | A scope and an `Authorize` rule | The same |

The narrower shape is what makes the whole surface visible at once. An agent
lists every operation with its schema, its risk and its scope, and it knows from
the list alone which calls it can make freely and which a person should approve.
The cost is design freedom. A design that needs a streaming RPC or a client-chosen
query does not fit, and [When Popcorn Web is not the right choice](#when-popcorn-web-is-not-the-right-choice)
says what to use then.

## What differs by client

The operations are the same everywhere. The technology each client runs on is
not, and a rich screen inside an AI chat lives by different rules from a page in
a browser tab.

### Addresses, history and state

A browser page has a URL, the history API, and a whole window. An MCP Apps view
has none of these. The host reads a `ui://` resource, puts its HTML in a
sandboxed iframe, and from then on talks to the view only through `postMessage`.
This is the life of one view:

![A sequence between the AI chat host, the view in an iframe, and Popcorn Web: the host reads the ui:// resource for the view's HTML, the model calls a tool, the result carries structuredContent for the model and the page in _meta for the view, and a link followed in the view becomes a tools/call that the host relays with its own token](../../../assets/diagrams/mcp-app-lifecycle.svg)

The differences that shape an application follow from that:

| | Browser | MCP Apps view |
| --- | --- | --- |
| Where the HTML comes from | A `GET` of a URL | A `ui://` resource, then each tool result |
| Address | The URL | None; the view keeps the current path itself |
| History | The history API and the Back button | Not usable (see below) |
| State across a reload | The URL, cookies, `sessionStorage` | The host's view state (`ui/set-view-state`), saved per view and never sent to the server |
| Reaching the server | `fetch`, same origin, with the session cookie | A `tools/call` through the host, with the host's token |
| Data of one response | In the HTML | `structuredContent`, which the model reads, and `_meta`, which only the view gets |
| Other origins | Anything the page loads | Only origins the resource declares in `_meta.ui.csp` |
| Screen | A window | A small frame, with the host's theme |

History is the one to remember. In the reference host, a view that calls
`history.pushState` adds entries to the host's own tab history, and a person who
then presses Back in the host sends the iframe somewhere the sandbox refuses,
which breaks the view. A view therefore keeps its history in memory and treats
the tool result as its starting point.

Swapping pages inside a view does work. Popcorn Web's view follows a link by
calling a page tool and puts the page it gets back in place, so a person moves
through the application inside the chat much as they would in a browser. Each
move is a round trip through the host, and the model does not see it unless the
view tells it.

### Authentication and authorization

Each client proves who is asking in its own way. The rule that decides what they
may do is the same:

| Client | Who is asking | Proven by | Scopes held |
| --- | --- | --- | --- |
| Browser | The person | The session cookie, and a CSRF token on forms | All |
| MCP Apps view | The person, through the host | The host's OAuth bearer token | Those granted |
| MCP agent | The agent, for a person | An OAuth bearer token | Those granted |
| WebMCP browser (future) | The person, with an agent beside them | The page's own session | All |

The MCP endpoint is an OAuth protected resource as the
[MCP authorization spec](https://modelcontextprotocol.io/specification/latest/basic/authorization)
describes, and the application can run the authorization server itself. One
`[auth]` configuration serves the browser and every agent, so a person who signs
in once reaches the same operations everywhere. Below every entry, an operation's
scope and its `Authorize` rule run the same way: on `tools/call`, on a form, on
`POST /_tool/`, and on a page's `load`. A page drawn for an MCP Apps view is
therefore held to the token's scopes, and shows only what the caller may read.
[Authorization](/guides/mcp/authorization/) covers the rule in full.

## When Popcorn Web is the right choice

Popcorn Web fits an application where people and agents act on the same records:
a back office, a booking or auction system, an internal tool, a service with an
AI assistant beside its pages. In such an application each feature is a few reads
and a few changes, the pages are server-rendered HTML, and the agent's surface
should never fall behind the pages.

### When Popcorn Web is not the right choice

**A large tool surface.** Every tool's definition sits in the model's context
whether it is used or not, and a client shares one limit across every server it
connects to. VS Code allows at most 128 tools in one chat request, across all of
its servers. `pw generate` warns when one application shows a model more than
about 30, and tier bundling and app-only tools help. An application that needs
hundreds of operations is better split into several small servers, each a focused
set of tools, than built as one large one. Popcorn Web is designed for that
smaller shape.

**An application whose value lives in the browser**, such as an offline-first
editor, a canvas, or a client that holds a lot of state between round trips. Use a
client framework. Popcorn Web renders on the server, and its interactivity is HTML
that the server sends.

**An existing system that only needs an MCP server in front of it.** The
[MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) is a smaller step.
Popcorn Web earns its place when the pages and the agent's surface are built
together.

**A public REST API for other systems, or a static site.** The Resource and Tool
trees buy little there. A plain `net/http` service or a static site generator is
the simpler choice.

The framework is also before 1.0, and a release may still break an application
written against the one before it. [Road to 1.0](/appendix/road-to-v1/) keeps the
record of what moved.

## Performance and the Go underneath

### Standard Go, and TinyGo

None of this asks the application to leave ordinary Go. An operation is a
function, `func(context.Context, In) (Out, error)`, which a test calls directly
and which does not know whether a page, an agent or a script asked. The server is
`net/http`. `pw.ServeMux` is a type alias for `http.ServeMux`, so routes are Go
1.22 patterns, and anything that is not an operation stays an
`http.HandlerFunc` behind ordinary `func(http.Handler) http.Handler` middleware.

Because nothing depends on reflection, the same code also compiles with TinyGo,
which gives a much smaller binary, and `pw build --target` packages it for
serverless hosts such as AWS Lambda and Cloudflare Workers.
[Supported platforms](/guides/architecture/supported-platforms/) says what each
target covers.

### Reflection-free and type-safe

What the framework adds, it adds ahead of the build. `pw generate` compiles
[`.pw.html`](/guides/frontend/templates/) templates, a typed template language,
and [`.pw.sql`](/guides/storage/queries/) queries, a typed query language, into
Go. It writes the input binders, the JSON Schemas an agent reads, and the
operation registry. A renamed field, a form that no longer matches its tool, or a
`SELECT` whose columns no longer fit its result type stops generation or
compilation, not a user or an agent.

That is also why the obvious implementation is the fast one. The same inventory
table rendered twice, once with `html/template` parsed at startup and once as a
generated component, produced the same bytes. Medians of fifteen runs on Go
1.27.0, Apple M3:

| Rows | `html/template` | Generated |
| --- | --- | --- |
| 1 | 1.70 µs · 760 B · 30 allocs | 289 ns · 168 B · 4 allocs |
| 50 | 77.3 µs · 25.8 KiB · 1264 allocs | 6.05 µs · 168 B · 4 allocs |
| 500 | 785 µs · 259 KiB · 12 888 allocs | 58.4 µs · 168 B · 4 allocs |

The memory column is the one that compounds: a five-hundred-row page costs the
same 168 bytes as a one-row page. [Performance](/guides/architecture/performance/)
has the request-level numbers. Security headers, CSRF, sessions, passkeys,
compression and OpenTelemetry traces are switches in configuration, and on the
wire the application speaks what the specifications say;
[Web Standards](/appendix/web-standards/) lists each one.

## Where to go next

[Thinking in operations](/tutorial/thinking/) shows how to design an
application this way before writing it: the operations first, who may call
them, the kind of application, and how large one server should grow.
[Getting started](/tutorial/getting-started/) builds a small application that a
person uses in the browser and Claude Code uses over MCP, in about twenty
minutes. [One app, two audiences](/guides/mcp/overview/) is the guide to the
design this page argues for, and [Pages in an MCP App](/guides/mcp/apps/) shows
the same pages inside an AI chat.

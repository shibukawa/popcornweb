---
title: Why Popcorn Web
description: Why one Go application serves people in a browser and AI agents over MCP from the same functions, and what standard Go gives that design underneath.
sidebar:
  order: 0
---

An application used to have one kind of user. Now there are two: the person in
a browser, and the AI agent working for that person, or for someone else, that
reaches the application over MCP. The usual answer is a second front door. The
pages come first, an API or an MCP server is written beside them, and every
feature after that is built twice, secured twice, and drifts. The agent cannot
see the field the page added last month. The page enforces a rule the agent's
path forgot.

Popcorn Web is one Go application with one set of operations behind both doors.
A read is a **Resource** and a change is a **Tool**, each one Go function in its
own file. The page reads Resources and posts its forms to Tools. The MCP
endpoint at `/mcp` serves the same functions to agents, and plain HTTP serves
them to scripts at `GET /_r/…` and `POST /_tool/…`. There is no second
implementation to keep in step, so what a person sees is what an agent can
read.

The rest of this page gives the reasons for each of the choices that follow
from that, and then the standard Go underneath them.

## Why reads and changes are split

An agent's host treats a read and a change differently, and it is right to. A
read can be done without asking anyone, cached, and handed to a model as
context. A change may need a person's approval first, and the host decides
whether to ask by what the server says the change does. MCP builds this into
the protocol: Resources are context, Tools are actions, and a tool carries hints
saying whether it is read-only, whether it destroys anything, and whether
repeating it is safe.

If the application does not keep that split in its own code, the hints are
guesses written by hand. Here the split is the directory layout. A function in
`resources/` is a read, so it is offered read-only and answers `GET`. A function
in `tools/` is a change, so it answers `POST`. It counts as destructive until
its options declare otherwise, and a host asks a person before an agent runs a
destructive tool. The browser gets the same rule from HTTP: a page reads with
`load`, and only a form can change anything. One distinction, stated once,
gives the right behaviour to the page, the agent and the script.

## The completeness principle

The property the design protects above every other is this: **everything a
person can see in the browser is readable as a Resource, and every change a
person can make is a Tool.** An agent with no screen at all, such as a CLI, a
background job or a client that renders nothing, can then use the whole
application, not the subset somebody remembered to expose.

A principle that depends on discipline erodes the first week a deadline
arrives, so this one is enforced by `pw generate`. A page's data comes only from
`load`, and a `load` calls a function of a `resources/` tree. A form's change
comes only from a `server-action` naming a function of a `tools/` tree, and its
fields must match that tool's input or generation stops. A file in either tree
exports exactly one function, named after the file, so each operation has
exactly one name, and the name comes from the path. Making a page show something
an agent cannot read takes deliberate work against the tooling.

The principle covers the data, not every path to it. A webhook, an OAuth
callback or a file download can still be an ordinary
[registered handler](/guides/frontend/handlers/), as long as the data it
returns is also reachable through a Resource.

## Why pages hold no data of their own

A page could have its own loader, as most frameworks give it: a function beside
the template that queries the database and passes the result in. Each such
loader would be a read only the browser can reach. The completeness principle
would then depend on someone writing the matching Resource every time, and
nobody would notice the day it was skipped.

So a page holds no data of its own. It has no `Load`, and a page template's
`external` functions take no `context.Context`, so they can format or compute
but cannot reach a database. The one exception is `external live`, which streams
updates into a page that is already open. Everything a page shows, it got from a
Resource. That makes the page one reader of the Resources among several. It is
not a different view of the data with rules of its own, and an agent reading
`todos.list` gets exactly the rows the page rendered from.

## Why one authorization for browser and agent

Two front doors usually means two security models: sessions and CSRF for the
page, API keys or a hand-rolled token check for the agent. They disagree at the
edges, and the edges are where the incidents happen.

Popcorn Web authorizes the operation, not the door. The MCP endpoint is an
OAuth protected resource as the
[MCP authorization spec](https://modelcontextprotocol.io/specification/latest/basic/authorization)
describes, with RFC 9728 metadata a client can discover. The application can
also run the authorization server itself, issuing tokens to the people who sign
in through its own login methods. One `[auth]` configuration serves both
doors. A person signs in once, in the browser or through an agent's OAuth flow,
and the same account reaches the same operations.

Below every entry, one rule applies. An operation may declare an OAuth scope
and an `Authorize` function. A bearer token holds only the scopes the person
granted, a person's own session holds every scope, and an anonymous caller holds
none. `Authorize` then runs on `tools/call`, on the page's form, on
`POST /_tool/` and on `load` alike. No entry is weaker than another, because
none of them has a check of its own. [Authorization](/guides/mcp/authorization/)
covers the rule in full.

## Standard Go underneath

None of this asks the application to leave ordinary Go. An operation is a
function, `func(context.Context, In) (Out, error)`. A test calls it directly,
and nothing about it knows whether a page, an agent or a script asked. The
server is `net/http`. `pw.ServeMux` is a type alias for `http.ServeMux`, so
routes are Go 1.22 patterns. Handlers for what is not an operation stay
`http.HandlerFunc`, wrapped by the `func(http.Handler) http.Handler` middleware
any Go codebase already has, and tested with `httptest`. A team reading the code
reads Go, not a private request model.

What the framework adds, it adds ahead of the build. `pw generate` compiles
[`.pw.html`](/guides/frontend/templates/) templates, a typed template language,
and [`.pw.sql`](/guides/storage/queries/) queries, a typed query language, into
Go. It writes the input binders, the JSON Schemas an agent reads, and the
operation registry. A renamed field, a form that no longer matches its tool, or
a `SELECT` whose columns no longer fit its result type stops generation or
compilation, rather than failing in front of a user or an agent. Nothing is
rediscovered by reflection at request time.

That is also why the obvious implementation is the fast one. The same inventory
table rendered twice, once as an `html/template` parsed at startup and once as a
generated component, produced the same bytes. Medians of fifteen runs on Go
1.27.0, Apple M3:

| Rows | `html/template` | Generated |
| --- | --- | --- |
| 1 | 1.70 µs · 760 B · 30 allocs | 289 ns · 168 B · 4 allocs |
| 50 | 77.3 µs · 25.8 KiB · 1264 allocs | 6.05 µs · 168 B · 4 allocs |
| 500 | 785 µs · 259 KiB · 12 888 allocs | 58.4 µs · 168 B · 4 allocs |

The memory column is the one that compounds: a five-hundred-row page costs the
same 168 bytes as a one-row page. [Performance](/guides/architecture/performance/)
has the request-level numbers.

The obvious implementation is meant to be the safe one as well. Security
headers, CSRF, sessions, passkeys, compression and OpenTelemetry traces down to
each SQL statement are switches in configuration, not a stack to assemble later.
On the wire the application speaks what the specifications say: errors are
[RFC 9457 problem documents](/guides/frontend/responses/#errors), traces are W3C
Trace Context, and the API describes itself as OpenAPI 3.1.
[Web Standards](/appendix/web-standards/) lists each one.

The frontend is written in Go too. Components with typed parameters, scoped
styles, streamed and live regions, and partial updates are all server-rendered
HTML. The only browser code is one small module that moves finished markup into
place, so the frontend does not have to move to the JavaScript ecosystem at the
JSON boundary.

One more consequence follows from having no reflection: the same code can
compile with TinyGo, which gives a much smaller binary. The same source is also
packaged by `pw build --target` for serverless hosts such as AWS Lambda and
Cloudflare Workers. [Supported platforms](/guides/architecture/supported-platforms/)
says what each target covers.

## When Popcorn Web is not the right choice

If the application's value lives in the browser, such as an offline-first
editor, a canvas, or a client holding a large amount of state between server
round trips, use a client framework. Popcorn Web renders on the server, and its
interactivity is HTML that the server sends.

If you already have a system and only want an MCP server in front of it, the
[MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) is a smaller step.
Popcorn Web earns its place when the pages and the agent's surface are built
together, so that neither can fall behind the other.

If the application is mostly a public REST API for other systems, described by
OpenAPI, or a static site with no data behind it, the Resource and Tool trees buy
little. Popcorn Web can still serve the API through registered handlers, but a
plain `net/http` service or a static site generator is the simpler choice.

The framework is also before 1.0, and a release may still break an
application written against the one before it. [Road to 1.0](/appendix/road-to-v1/)
keeps the record of what moved.

## Where to go next

[Getting started](/tutorial/getting-started/) builds a small application that a
person uses in the browser and Claude Code uses over MCP, in about twenty
minutes. [One app, two audiences](/guides/mcp/overview/) is the guide to the
design this page argues for.

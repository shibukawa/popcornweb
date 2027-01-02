---
title: 0. Thinking in operations
description: How a Popcorn Web application is designed before any code is written, from its reads and changes, who may call them, the kind of application, and how large one server should grow.
sidebar:
  order: 0
---

The chapters after this one build an application step by step. This one has
nothing to type. It is about the order in which a Popcorn Web application is
designed, because that order is not the one most web frameworks teach, and a
project started in the usual order fights the framework from its first page.

If you would rather build first and read later, go straight to
[1. Getting started](/tutorial/getting-started/) and come back here when the
application starts to grow. [Why Popcorn Web](/start/why-popcorn-web/) compares
the framework with REST, RPC and the rest; this chapter assumes you have decided
to use it and asks how.

## Start from the operations, not the screens

A typical web framework starts from a screen. You add a route, write a handler
that fetches what the screen needs, and render a template. An API comes later,
if at all, and it is a second set of handlers written against the same data.
When an AI agent needs to use the application, an MCP server becomes the third.

Popcorn Web starts one step earlier, with the operations. Before drawing any
page, write down what the application lets someone read and what it lets them
change. Each read becomes a **Resource** and each change a **Tool**, one Go
function in one file. Pages come after, and they are views: a page reads
Resources through `load` and posts its forms to Tools, and it has no data of its
own. A person in a browser, an MCP Apps view in an AI chat, and an agent with no
screen all reach the same functions.

For the memo application the tutorial builds, the list is short:

| Kind | Operation | What it does |
| --- | --- | --- |
| Resource | `memos.list` | The signed-in person's memos |
| Resource | `memos.get` | One memo |
| Tool | `memos.add` | Add a memo |

The ID comes from where the file sits, `resources/memos/list.go` is
`memos.list`, so the list above is also the directory layout. That is the point
of writing it first: the names you choose here are the names an agent reads, and
they are hard to change once an agent relies on them.

The same ideas land in different places than you may be used to:

| In a typical framework | In Popcorn Web |
| --- | --- |
| A route handler fetches a screen's data | The page's `load` reads a Resource |
| A form posts to a controller action | A form names a Tool in `server-action` |
| Validation in each handler | Tags on the Tool's input struct, checked on every entry |
| An API or MCP server beside the pages | The same Resources and Tools, over MCP and `GET /_r/` |
| Sign-in required by path, in middleware | Declared on each operation and each page |

The table says *where*; the reason is one rule. Nothing a person can see is out
of an agent's reach. `pw generate` holds you to it: a page whose data did not
come from a Resource, or whose form does not name a Tool, does not build.

Two more things belong to the operation rather than to its callers, so decide
them while you write the list. A Tool says what it does to the world with its
`Effect`: additive, idempotent, or destructive, which is the default. An AI host
reads that to decide whether to ask the person first. A Tool that commits the
person to something that cannot be taken back, such as a payment or a bid, also
asks the person every time, whoever is calling: with `Approval: true`, or with
[`pw.Confirm`](/guides/mcp/tools/#asking-the-person-before-a-change) after the
checks that could refuse it.

## Who is asking

A caller is one of three things. **Anonymous**: nothing is known about them.
**Pseudonymous**: they have a stable identity but no account, such as a
personal agent's session before the person signs in. **Signed in**: a person's
browser session or an OAuth token an agent holds for them. Only the last one
counts as an account.

The default shape of an application is: **anyone reads, an account changes**.
Start there and move away from it only for data that belongs to one person.

Access is declared where the operation is, never by a list of paths. An
operation names the **scope** a caller's token must hold and, when the rule is
about the record rather than the caller, an `Authorize` function such as "only
the room's host". Both run the same way on every entry, whether the call came
from a form, from MCP or from `POST /_tool/`.

A page declares who it is drawn for in its `page.go`. There are three answers.
A page with no declaration is drawn the same for everyone and may read nothing
that needs an account. A page that is `pw.SignInOptional` is drawn for both,
and reads what needs an account with an optional load, `load viewer? = ...`,
which is simply absent for a visitor who has not signed in. A page that is
`pw.SignInRequired` is not drawn without an account. It answers 401, says what
it is and links to the sign-in, so a person and an agent both learn why before
they are sent anywhere.

The top page is never `SignInRequired`, and generation refuses it. Even a
service that always needs an account shows what it is and a way in.

Scopes deserve a minute of their own, because they are what a person grants an
agent. Cut them where a person would want to say yes to one and no to the
other. The auction example grants `rooms:bid` and `rooms:host` separately: an
agent allowed to bid for you is not thereby allowed to open and close rooms in
your name.

## Designs by kind of application

What the application mostly does decides most of the rest. Three shapes cover
the common cases.

### Mostly writing: information sharing at work

A wiki, a ticket tracker, an approval flow. Nearly everyone is signed in, and
what they do all day is change records. The top page is `SignInOptional` and
explains the service; almost every other page is `SignInRequired`, because the
data is the organization's and guarding whole pages leaks less than hiding
parts of them.

The weight falls on the Tools. Write an `Authorize` for each rule about a
record, "the author or an editor", "an approver of this department", because a
scope only says what the caller's grant covers, not which rows are theirs.
Declare `Effect` honestly, so an additive Tool is not made to look dangerous and
a destructive one never looks safe, and put `Approval: true` on the step that
decides something: approving, publishing, paying. Cut scopes by area of work
(`tickets:write`, `wiki:write`) so an assistant can be given one without the
other.

### Mostly reading: social, media, catalogs

A social feed, a news site, a product catalog. Most visitors never sign in, and
some of them are crawlers. Pages are `SignInOptional`, and a visitor sees
everything public with a sign-in link where the buttons would be.

The weight falls on the Resources, and on one decision about each: does what it
answers depend on who asks? A Resource that answers everyone the same, such as a
post, a profile or a product, is marked `Public`, which lets anyone read it
without signing in and lets shared caches keep it. A Resource that marks things
for the caller ("you liked this", "your room") must not be `Public`, because a
shared cache would hand one person's marks to the next. So keep the two apart: a
public `posts.get`, and a small `me.get` or `posts.mine` that only answers the
caller, read with an optional load. The Tools are few and mostly additive:
post, like, follow.

### Both at once: transactions in real time

An auction, a booking system, a marketplace. Anyone may watch, and an account
acts. The pages are `SignInOptional`, and the screens change while they are
open, so the lists and the current state are read by
[live rendering](/guides/cross-layer/live-rendering/) that redraw when a Tool reports a
change. Every Tool that commits the person, a bid or a booking, asks them to
confirm it on the site's own page (`pw.Confirm` with `InBrowser: true`). The [auction example](https://github.com/shibukawa/popcornweb/tree/main/examples/auction)
is this shape end to end.

If your application fits none of these, pick the closest one for the pages and
decide each operation on its own terms. The rule "anyone reads, an account
changes" still holds.

## How large one application should grow

Every Tool's definition sits in the model's context whether it is used or not,
and a client shares one limit across every server it connects to; VS Code
allows 128 tools in one request, across all of them. So one Popcorn Web server
should show a model about **30 tools**, and `pw generate` warns when it counts
more.

That is fewer operations than it sounds like a limit on, because operations are
bundled. Operations in one directory, of the same risk, needing the same scope,
share one tool, and an operation a screen uses but a model never needs can be
`AppOnly` and cost the model nothing. [Risk tiers and bundling](/guides/mcp/tools/#risk-tiers-and-bundling)
has the rules. In practice a server with a handful of directories, each with a
few reads and a few changes, stays well inside the budget.

That is the size Popcorn Web is designed for: small to medium. When the count is
still over budget after bundling, the application is doing more than one job,
and the answer is to split it rather than to raise the limit.

## Splitting a large service

Split along the people who use it and the records that change together. An
online shop is a storefront for customers, a back office for sellers, and an
admin console for staff. Each part is a Popcorn Web application of its own, with
its own origin, its own MCP endpoint and scopes, and its own pages. An agent
that helps a customer connects to the storefront alone, so the seller's and the
admin's tools never reach its context.

Three things hold the parts together. **Sign-in** comes from one identity
provider that every part trusts, so a person signs in once. **Links** between
parts are ordinary URLs: the storefront's order page links to the seller's
dashboard, and each part's pages stay its own. **Data** has one owner. Each
part owns its tables, and another part reads them through the owner's
Resources rather than by querying them, so the rules about a record are written
once. If two parts must share a database, keep every write to a table in the
part that owns it.

Do not split early. A second application is a second deployment, a second set
of scopes to explain, and links that cross a boundary. Split when the tool
budget or the teams force it, and until then keep one application with its
directories cut along the same lines you would split it on later.

## Where to go next

[1. Getting started](/tutorial/getting-started/) builds the first application
in about twenty minutes. [One app, two audiences](/guides/mcp/overview/) goes
deeper into the operation model, and [Authorization](/guides/mcp/authorization/)
into scopes and `Authorize`.

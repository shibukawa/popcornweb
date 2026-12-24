---
title: Discovered Routing
description: Serve a website from a directory tree, where a directory holding a page template is a route and the registration is generated.
sidebar:
  order: 3
---

A website is mostly `GET` pages, and the code that serves them is mostly the
same three lines repeated: register a pattern, decode the URL, render a
template. The directory layout already describes the URL space — the router only
restates it in Go, and the two drift apart the first time someone renames one
without the other.

The discovered router removes the restatement. Create a directory with a page
template in it, and that directory is a route.

```
pages/
├── page.pw.html                → GET /
├── layout.pw.html
└── users/id_/page.pw.html      → GET /users/{id}
```

Nothing registers those. `pw generate` walks the tree and writes the
registrations, so the filesystem is the source of truth rather than a copy of it.

## Code generation

That walk is the same generation step the rest of the project uses. It writes
`routes_pw_gen.go` at the tree root, plus the page renderers and parameter
structs beside their templates, and all of it is build output that Git ignores
and regeneration recreates.

Three commands run it. `pw dev` watches the project's sources and regenerates
whenever one changes, then rebuilds and restarts — which is why creating a
directory is enough to make a route appear. `pw build` generates before it
compiles, and [`pw generate`](/pw/project/generate/) is that same work stopping
short of the compiler, for a build that TinyGo or your own `go build` drives — or
for running it once by hand.

`popcornweb.toml` names the tree under the `pages` purpose:

```toml
[generate]
pages = ["pages"]
```

A tree root is listed there and nowhere else. It is one generation run over a
whole directory structure rather than a folder of independent sources, which is
why `pw init` leaves it out of `generate.templates` even though the pages in it
are `.pw.html`. In a project carrying both routers, `generate.templates` names
the handler and template directories and `generate.pages` names the tree.
[`pw generate`](/pw/project/generate/) lists every purpose.

## Two routers, one mux

This does not replace the handler package. The two coexist, and a project can
carry either or both.

| | Registered router | Discovered router |
| --- | --- | --- |
| Where a route comes from | a registration you wrote in Go | a directory holding `page.pw.html` |
| Methods | any | `GET` for pages, `POST` for actions |
| Response | whatever the handler writes | the rendered page, always |
| Inputs | path, query, headers, cookies, body, multipart | path and query |
| Generated OpenAPI | yes | no, by design |
| Fails when | a pattern is not a compile-time constant | a directory name is not a legal Go package name |

The difference is reach, not purpose. Returning HTML from a registered route
stays ordinary and supported; the discovered router trades that generality for
one shape, and inside that shape you write no registrations at all.

Knowing where the shape ends matters more than knowing what is in it. A page is
a `GET` that renders a template, and its actions are `POST` endpoints that own
their responses. A file download, a webhook, a `PUT`, an endpoint that has to
appear in your OpenAPI document: none of those are pages, and none of them are
awkward. They are registered routes, which is where they belonged before this
router existed.

So the two share one mux without negotiating:

```go
mux := handlers.Handlers()  // registered: your API
pages.Register(mux)         // discovered: the website
```

Registration order does not matter. A generated `GET /{$}` does not shadow a
hand-registered subtree, an unmatched path still answers 404, and a `POST` to a
page still answers 405. One collision is real: register the same method and path
twice and the standard library panics at startup. That is the loud failure
rather than the silent one, but it does mean adding a page can break a server
that already registers that pattern by hand.

An OpenAPI document describes a published API contract. An HTML page is not one,
and a page's action endpoint is that page's implementation detail, so neither
appears there. That exclusion is maintained deliberately rather than falling out
of the design: the generated registry is full of registrations, and a run that
read it back would document every page as an API route.

## Naming a route directory

A route directory is also a Go package, which decides how a dynamic segment is
spelled.

```
pages/users/id_/page.pw.html      → GET /users/{id}
pages/files/rest__/page.pw.html   → GET /files/{rest...}
```

One trailing underscore is a dynamic segment, two are a catch-all.

If you have used a file-based router before, you expected `users/[id]/`. Taste
is not the reason it is spelled otherwise. The Go toolchain rejects an illegal
import path element while it is still matching package patterns, before it
evaluates any build constraint. So one `pages/users/[id]/page.go` does not break its own
package — it breaks `go build ./...` for the whole module. `{id}`, `$id`, `@id`,
`:id`, `(group)`, and `-id` fail the same way, and discovery rejects them first
with the reason.

Exclusion follows the same authority: a directory starting with `_` or `.`, and
`testdata`, are ignored because the toolchain already ignores them. A private
folder inside the tree costs nothing but a leading underscore.

The root page registers `GET /{$}` rather than `GET /`. In the standard library
a bare `/` is a prefix pattern: it would swallow every unmatched path, and a
site with one page would answer 200 everywhere.

## What a page is

A page is a template, and nothing between the request and the render is yours
to write. Each job a handler would have done has its own place:

| The job | Where it goes |
| --- | --- |
| reading data | a `load` of a function in the project's `resources/` tree |
| changing data | a `tools/` operation named by a form's `server-action` |
| requiring sign-in | `auth.protection.include`, with `protection.unauthenticated` |
| a rule about who may read or act | `Authorize` in the operation's `pw.ResourceOptions` or `pw.ToolOptions` |

A page that fetches imports a package from the `resources/` tree and declares a
[`load`](/reference/template-syntax/#load--reading-a-resource), so the read sits
in the page's own source:

```html
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string): html {
<h1>{user.Name}</h1>
}
```

`users.Get` is a function of the shape `func(ctx context.Context, in GetInput)
(User, error)` with a `GetURI` constant beside it, the same function an MCP
client reads as a Resource. Because a page reads only through `load`, everything
a person can see on it is also readable over MCP. That is also why an `external`
in a page tree may not take a `context.Context`: it would let a template read
data that no Resource exposes. Externals in a page tree are for pure formatting
helpers. The exception is `external live`, which keeps its context, because a
feed that keeps pushing values is not a one-shot read that `load` could replace.

Who is signed in is data like any other, so a page that shows it loads a
resource that reads `auth.User(ctx)`. `pw init` scaffolds exactly that for a
discovered-only project with a login: `resources/account/get.go` returns a
`Viewer`, and the root page declares `load viewer = account.Get()`.

`page.go` beside a template is optional and holds those helpers and live
sources, nothing else. Pages used to have a `func Load(w http.ResponseWriter,
r *http.Request)` entry point that owned the response. It is gone, and a
`page.go` that still declares `Load` fails generation, naming where each of its jobs went:

```
pages/users/id_/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with auth.protection.include
```

A page that genuinely has to own its response, such as one that streams a file
or answers a webhook, was never a page. Register it as a route.

### Inputs

A page declares its inputs on the component — no struct, no binding tags. The
leading ones are the route's dynamic segments, in route order; the rest are
query parameters keyed by parameter name.

```html
package id_

import "example.com/app/resources/users"

load user = users.Get(id: id)

export component Page(id: string, page: int?): html {
<h1>{user.Name}</h1>
<p>page {page}</p>
}
```

That list is the component's — a page's inputs are what the URL carries, and
nothing else reads them.

A URL carries no objects, so inputs are scalars — with one exception below. That
leaves one thing a plain scalar cannot express: an absent `?page` and an
explicit `?page=0` would arrive as the same zero. A trailing question mark keeps
them apart by binding a pointer, which a helper then reads:

```html
external PageNumber(page: int?): int

export component Page(id: string, page: int?): html {
<p>page {PageNumber(page)}</p>
}
```

### A key the URL repeats

An array is the exception, because a repeated key is something a URL does carry
natively. A checkbox group or a multi-select submits one pair per checked
control — `?tag=boots&tag=hats` — so an input declared as an array collects them
all, in the order the URL wrote them:

```html
export component Page(tag: string[]): html {
<ul>{for t in tag}<li>{t}</li>{/for}</ul>
}
```

Declare the array only where a key really may repeat. A page reading `?tag=a&tag=b`
through a plain `tag: string` still gets `a` and no warning, which is the case the
array declaration exists to replace.

Three things follow from the repeated key being the only spelling read:

- An absent key and a key carrying only empty values both arrive as an empty
  array, so a blank filter control contributes nothing. That is why an array
  input takes no `?` — it is already absent when it is empty.
- `?tag[]=boots` binds nothing. Brackets are ordinary key characters in Go and
  in the browser alike, so that URL names a key called `tag[]`, which no
  declaration can spell. The bracket convention belongs to PHP and Rack.
- `?tag=boots,hats` is one element holding a comma. Percent-encoding it as
  `%2C` changes nothing, because the query is decoded before anything could
  split it — which is why the comma-joined spelling is not read at all.

A path segment cannot be an array: a segment carries one value, and a catch-all
binds its whole remainder as one string.

```go
func PageNumber(page *int) int {
	if page == nil {
		return 1
	}
	return *page
}
```

The default for an absent `?page` lives in that function, where a reader
looking for it will find it, rather than inside a decoder nobody wrote.

### When a load fails

The loads of a page run together before the first byte is written, so a load's
error still picks the status. `pw.ErrNotFound` from the resource answers `404`,
an argument the resource's input rejects answers `400`, a `pw.ToolFailure`
answers `422`, and anything else is a `500`. A
[problem constructor](/guides/frontend/responses/#constructors) such as
`pw.Forbidden` keeps the status it names. The page never renders half of itself
with one read missing:

```go
// resources/users/get.go
func Get(ctx context.Context, in GetInput) (User, error) {
	row, ok := store.User(in.ID)
	if !ok {
		return User{}, pw.ErrNotFound
	}
	return User{Name: row.Name}, nil
}
```

A redirect is not a resource's answer, because an MCP client reading the same
resource has nowhere to follow it. And a page has no Go of its own to write one,
so a redirect has no page-level place at all. The one a page usually wants,
sending an anonymous reader to sign in, comes from `auth.protection`: list the
path in `protection.include` and set `protection.unauthenticated = "redirect"`,
and the guard redirects before the page or its loads run. A resource that must
not answer anonymous callers still refuses them itself, with
`pw.Unauthorized()` or an `Authorize` rule, because the guard covers only the
paths it lists.

A page that must send some visitors elsewhere for a reason that is not about the
data, such as a person who has not finished setting up, loads a resource whose
`Authorize` returns the redirect. The load fails with it before anything is
written, so the page answers the redirect instead:

```go
// resources/onboarding/status.go
var StatusOptions = pw.ResourceOptions{Authorize: onboarded}

func onboarded(ctx context.Context) error {
	if !setup.Done(ctx) { // your application's own rule
		return pw.SeeOther("/welcome")
	}
	return nil
}
```

An MCP client is refused that resource and not shown it, which is the right
answer there: the redirect is a screen's concern. Use this only for a decision
about who is looking. A redirect that depends on the record, such as from a
closed auction to the lobby, is still not a resource's answer; show the closed
state instead. A retired address is a registered route that writes the
redirect; see [Redirects](/guides/frontend/responses/#redirects).

## Layouts

An ancestor `layout.pw.html` wraps every page below it, outermost first.

```html
package pages

export component Layout(children: html): html {
<div class="page"><slot required /></div>
}
```

A layout is an ordinary component and can hold anything a component holds. Two
rules bound it.

**It must declare `children: html`.** The template compiler emits the wrapper
binder only for that shape, so without the declaration there is nothing for the
generated chain to call. Discovery reports the missing declaration rather than
leaving it to the Go compiler.

**It may only read dynamic segments at or above its own directory.** A layout in
`pages/users/` cannot read the `id` of `/users/{id}`. A wrapper that depends on a
deeper segment cannot be reused when that segment changes, and being reused
across the segments below it is the entire value of an ancestor layout.

The outermost frame is not the layout's, though. `templates/document.pw.html`
still owns the doctype, `<head>`, and `<body>`, and it wraps the layout chain
from outside, exactly as it wraps a classic handler's page. So a layout holds
site chrome, a page holds page content, and neither repeats the shell. A
`document.pw.html` placed inside the tree is not applied.

## Directory contexts

A layout draws chrome, and only a browser draws layouts. An
[MCP Apps host](/guides/mcp/apps/) shows the page alone, without them. So state
that every page below a directory needs, such as the organization a URL names,
does not belong in a layout. It belongs in a `context.go`, which runs for the
browser and for a host alike:

```go
// pages/orgs/org_/context.go
package org_

import (
	"context"

	"example.com/app/internal/store"
	"github.com/shibukawa/popcornweb/pw"
)

// Org is what every page below /orgs/{org} reads as context.
type Org struct {
	Slug string
	Name string
}

func Context(ctx context.Context, route RouteParams) (Org, error) {
	org, err := store.Org(ctx, route.Org)
	if err != nil {
		return Org{}, pw.ErrNotFound
	}
	return Org{Slug: org.Slug, Name: org.Name}, nil
}
```

A template below the directory reads the value as `context`, and a load's
arguments may read it, which is how a context feeds the page's data:

```html
load projects = projects.List(org: context.Slug)

export component Page(): html {
<h1>{context.Name}</h1>
<ul>{for p in projects.Items}<li>{p.Title}</li>{/for}</ul>
}
```

`RouteParams` is the directory's own route parameters, so a context reads only
the segments at or above it, like a layout. A directory with no page of its own
still has one, because generation writes its `route_pw_gen.go`. Contexts run
outermost first, before any load and before anything renders, and an error
stops the page the way a load's error does. `pw.ErrNotFound` is a `404`.

Keep a context small. Two pages reading one organization should not each load
it, but a context is not where a page's own data goes. That is still a `load`,
which an agent can read as a Resource. Two rules come from Go's packages. Declare
the context's type in its own directory or outside the tree, never in the tree
root's package, because route packages cannot import the root. And a route served
by its own `func Load` runs no context.

## What is generated

```
pages/
├── layout.pw.html
├── layout_pw_gen.go     compiled layout component
├── page.pw.html
├── page_pw_gen.go       compiled page component
├── route_pw_gen.go      the route's parameters and decoder
├── routes_pw_gen.go     Register, RenderFragment, Routes, and Actions
├── views_pw_gen.go      the tree's pages, registered for MCP Apps
└── users/
    ├── context.go       optional state every page below shares
    └── id_/
        ├── page.pw.html
        ├── page.go      optional pure helpers
        ├── page_pw_gen.go
        └── route_pw_gen.go
```

The registry lives in the tree root and nowhere else. The natural design puts a
composer beside each page, and it does not work: a leaf imports the root for its
ancestor layouts, so the root importing the leaf is a cycle. Composition
therefore lives in the registry, every generated import points down the tree, and
no upward edge exists.

Every page renders through the same response path a classic handler uses, so the
document shell, [async rendering](/guides/cross-layer/async-rendering/), crawler handling,
compression, and the project's error pages all apply without a page asking for
them.

## Server actions

Pages are `GET`; websites are not. A form has to reach Go somewhere, and in a
page tree that somewhere is a tool in the project's `tools/` tree. The form
names the tool by its operation ID:

```html
<form server-action="users.retire">
  <input type="hidden" name="id" value={id}/>
  <input type="text" name="reason" required/>
  <button type="submit">retire</button>
</form>
```

`users.retire` is published by `tools/users/retire.go`, whose `Retire(ctx,
RetireInput)` is the same function an MCP client calls with `tools/call`.
Generation adds `method="post"`, a hidden `_action` field naming the operation,
and the CSRF field, and writes no `action`, so the form posts to the page's own
URL. Generation registers `POST` on that path. The route runs the tool through
the same binder `tools/call` uses and answers `303` back to the page.

What this buys over a handwritten `action="/users/42/retire"` is the compiler.
Generation holds the form to the tool's input struct. A field the tool does not
take, a required input the form does not always send, an operation ID no tool
declares, and `server-action` on anything but a `<form>` all fail generation at
the template.

### What is reachable

A page's `POST` route reaches only the operations its own forms name. It does
not dispatch to every tool in the project, so a crafted `_action` naming some
other tool is refused. The route still grants nothing: it is publicly
reachable, and the tool decides whether its caller may act. A person signed in
with a session holds every scope, and a bearer-token caller is held to the
tool's `Scope`.

A route package no longer publishes its exported handlers. An exported function
shaped like `func(w http.ResponseWriter, r *http.Request)` in a route package is
a generation error that tells you to declare it as a tool instead. See
[Server actions](/guides/interactivity/server-actions/) for failures, scopes,
and moving an old handler into `tools/`.

## The route table

The registry publishes what the filesystem knows, and deliberately nothing else.

```go
var Routes = []RouteInfo{
	{Pattern: "GET /{$}", Path: "/", Dir: "", Params: nil},
	{Pattern: "GET /users/{id}", Path: "/users/{id}", Dir: "users/id_", Params: []string{"id"}},
}
```

A sitemap or a route inspector is built from `Routes`. The pattern, the method,
and which segments are dynamic all come from the tree. Which values a dynamic
segment actually takes does not: that is application data, and the framework has
no way to know it, so a sitemap over `/users/{id}` is yours to expand.

## Commands

Which routers a project starts with is a bootstrap answer, not a permanent one:

```bash
pw init mysite --router=discovered
```

`registered` writes the handler package, `discovered` writes the page tree, and
`both` writes both onto one mux. Choosing wrong costs a command rather than a
rewrite, because `pw add discovered` and `pw add registered` install the other
one into an existing project.

Adding a route to a tree you already have is `pw new page`. It asks for the URL,
converts it to directories (`/users/{id}` → `users/id_/`), validates every
segment before writing anything, and asks whether the page gets a `page.go`
with a pure loader helper beside the template. Then it stops.
There is nothing to wire up, because nothing registers a page.

One name in all of this is arbitrary. The tree root is `pages` because that is
what `pw init` writes; generation reads the purpose list instead:

```toml
[generate]
handlers = ["handlers"]
templates = ["templates"]
pages = ["pages"]
```

Rename the directory, edit the entry, and everything follows — generation, the
generated package names, `pw new`, and the `pw dev` reload. A tree root is never
also listed under `templates`: the tree run already compiles its page and layout
templates, and the flat run would claim the same output with different content.

`pw dev` picks up a new route with no extra configuration. Its walk compares
files rather than subscribing to events, and a route always arrives with the
template that makes it one.

## Two conventions this router does not follow

- **Route groups without a URL segment.** The bracket spelling other frameworks
  use is not a legal import path element.
- **Richer catch-all typing.** A catch-all binds as a string.

These are the same collision twice: where Go's rules and routing convention
disagree, Go's rules win.

Forms are not on that list. A `<form server-action>` posts to the page's own
path and answers `303` with no JavaScript at all. With the runtime loaded, the
submit is intercepted and the runtime navigates back to the page. The token is
in the form and on every request the runtime issues, so nothing is left to wire
by hand. See [Server actions](/guides/interactivity/server-actions/).

What that leaves is not a gap so much as a rule: a page renders, a link
navigates, and a form submits with no JavaScript. `server-action` is accepted
only on a `<form>`, so a page cannot opt out of that by accident.

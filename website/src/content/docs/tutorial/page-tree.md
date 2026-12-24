---
title: 5. Pages that update themselves
description: Serve a route from a directory, then meet the three ways a Popcorn Web page changes after it is first rendered.
sidebar:
  order: 5
---

After four chapters, `memoapp` is still a conventional server-rendered
application. Its next route exposes the features that need more than a rendered
string: updating one region during navigation, completing a slow section after
the response starts, and continuing to update while the page remains open.

You will add that route by creating a directory in the discovered page tree,
then apply the rendering modes to it, with one detour back to the home page that
section 5 explains. Applications that need only
ordinary request-and-response pages can stay with the registered router used in
the earlier chapters.

Thirty minutes. Section 3 is the only one that touches much code.

:::note[Where this starts]
From chapter 4: memos in a table with an `author` column, `queries/memos.pw.sql`
with `ListMemos` and `CreateMemo`, a login through the development identity
provider, and `handlers/home_handler.go` serving `GET /{$}` and `POST /memos`.
:::

## 1. Install the router

```sh
pw add discovered
```

The wizard has one question and the review screen lists what it will write:
`pages/layout.pw.html`, `pages/page.pw.html`, and the `generate.pages` entry
that makes anything read them.

Nothing you built disappears. The two routers share one mux — the memo form
stays a registered `POST /memos`, and the page you are about to write is a
`GET` the filesystem describes. That is the supported shape rather than a
migration path.

Delete `pages/page.pw.html` after the command runs. It serves `GET /{$}`, which
your home handler already serves, and two registrations of one pattern make the
standard library panic at startup. Keep `pages/layout.pw.html`.

## 2. A directory is a route

Make a directory with one file in it:

```html
// pages/about/page.pw.html
package about

export component Page(): html {
  <h1 class="text-3xl font-bold">About memoapp</h1>
  <p class="mt-4 text-slate-600">A memo application built by following the Popcorn Web tutorial.</p>
}
```

Run `pw dev` and visit `/about`. That is the whole route: no registration, no
handler, no Go at all. `pw generate` walked `pages/`, found a directory holding
a page template, and wrote the registration into `pages/routes_pw_gen.go`.

Rename the directory and the URL follows, because the filesystem is the source
of truth rather than a copy of it that drifts. The package name follows the
directory too, exactly as it does anywhere else in Go.

## 3. A page that needs the database

An about page has nothing to look up. The memo list does, and in a page tree the
page still does not get a handler. What the page shows comes from a resource,
what it changes goes through a tool, and who may see it is configuration. The
page itself is only a template.

### The read: a resource

Create `resources/memos/list.go`. A file in a `resources/` tree exports one
function, named after the file, and it is a read:

```go
// resources/memos/list.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: the list is always the caller's own.
type ListInput struct{}

// MemoList is the signed-in account's memos, newest first.
type MemoList struct {
	Memos []Memo `json:"memos"`
}

// Memo is one memo.
type Memo struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// ListURI is the resource's address. It is not a page URL.
const ListURI = "memos"

// List returns the signed-in account's memos, newest first.
func List(ctx context.Context, in ListInput) (MemoList, error) {
	// The framework resolved the session before this ran.
	user, ok := auth.User(ctx)
	if !ok {
		return MemoList{}, pw.Unauthorized()
	}
	list := MemoList{Memos: []Memo{}}
	for row, err := range queries.ListMemos(ctx, user.AccountID) {
		if err != nil {
			return MemoList{}, err
		}
		list.Memos = append(list.Memos, Memo{ID: row.Id, Body: row.Body})
	}
	return list, nil
}
```

This is the loop chapter 4 wrote in `home`, moved behind the shape
`func(ctx, In) (Out, error)`. Both `In` and `Out` are structs declared in this
file, because generation writes their codecs and schemas from the source. The
doc comments are not decoration either: they are what a model connected over
MCP reads as the resource's description, since this one function is also what
an MCP client reads as the resource `memos.list`.

The `!ok` branch is the same three lines chapter 4 told you to write anyway, and
here it matters more. A page route is one way into this function, but it is not
the only one, and the guard you are about to configure covers only the paths
you list. Answering `pw.Unauthorized()` keeps the resource closed whichever way it is
reached.

### The change: a tool

The archive gets its own form, and a form in a page tree names a tool rather
than a URL. Create `tools/memos/add.go`:

```go
// tools/memos/add.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the memo to store.
type AddInput struct {
	// Body is the memo text. It is required and capped at 200 characters.
	Body string `input:"body" check:"required,maxlen=200"`
}

// Added is the memo that was stored.
type Added struct {
	Body string `json:"body"`
}

// AddOptions: adding a memo loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add stores one memo as the signed-in account's own.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	user, ok := auth.User(ctx)
	if !ok {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	if _, err := queries.CreateMemo(ctx, user.AccountID, in.Body); err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{Structured: Added{Body: in.Body}, Text: "Added a memo."}, nil
}
```

The `check` tag is the rule chapter 2 put on `createMemoInput`, spelled with
`input` instead of `payload` because a tool reads its fields from a form and an
MCP client's arguments alike. The two `memos` packages are different packages
that happen to share a name; nothing imports both.

The home page keeps its registered `POST /memos`. Two ways to write a memo is
fine here, because they are two different pages. The tool is the one an agent
can call too.

### Tell generation about both trees

Neither tree is read until `popcornweb.toml` names it. Add two entries to the
`[generate]` section:

```toml
# popcornweb.toml — in [generate], beside pages
resources = ["resources"]
tools = ["tools"]
```

A purpose may name only directories that exist, which is why this comes after
the two files.

### The page

Create `pages/archive/page.pw.html`:

```html
// pages/archive/page.pw.html
package archive

import "memoapp/resources/memos"

load list = memos.List()

export component Page(): html {
  <h1 class="text-3xl font-bold">Archive</h1>
  <form server-action="memos.add" class="mt-6 space-y-2">
    <textarea name="body" rows="3" required maxlength="200"
      class="w-full rounded-lg border border-slate-300 p-3"></textarea>
    <button type="submit"
      class="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white">Add</button>
  </form>
  <ul class="mt-8 space-y-2">
  {for memo in list.Memos}
    <li class="rounded-lg border border-slate-200 p-3">{memo.Body}</li>
  {/for}
  </ul>
}
```

`load list = memos.List()` calls the resource before the page writes a byte, and
`list` is then a `MemoList`. Fields are read with their Go names, `memo.Body`
rather than `memo.body`, because the type is the resource's own Go struct and
not one the template declared. That is also why there is no `type Memo` in this
file.

`server-action="memos.add"` names the tool by its operation ID, which comes
from the path `tools/memos/add.go`. Generation holds the form to `AddInput`: a
field the tool does not take, or a missing `body`, fails `pw generate` at the
form rather than at the first submit. The form posts to `/archive` itself, the
route runs `Add`, and it answers `303` back to `/archive`, which loads the list
again.

### Keep strangers out

The resource refuses an anonymous caller, but a refusal is a `401` page, not a
login. Sending an anonymous reader to sign in is the guard's job, and chapter 4
already configured it. Add the new path in `config.dev.toml`:

```toml
# config.dev.toml — in the [auth] section
protection.include = ["/", "/memos", "/archive"]
protection.unauthenticated = "redirect"
```

That covers the page and its `POST` alike, because both are `/archive`.

Visit `/archive` signed in, and the list is there. Add a memo from the archive
form and it appears at the top. Sign out and visit again, and you land on the
provider's login screen. Two routes now, and neither of them has Go of its own.

### Why the page has no Go of its own

A page in this tree is a template and, at most, pure Go helpers beside it. If
you write a `page.go` that declares `func Load`, the way a handler would,
generation stops and says where each of its jobs went:

```
pages/archive/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with auth.protection.include
```

The point of the split is that an agent can do what a person can. Everything the
archive shows is `memos.list`, and every change it makes is `memos.add`, so a
client connected over MCP reads and writes the same memos through the same
code, and the rules in that code apply to both. For the same reason, an
`external` in a page tree may not take a `context.Context`. It would be a read
that no resource exposes. The one exception is the live source in section 6.

### One layout for everything below

`pages/layout.pw.html` already exists. It wraps every page under it:

```html
// pages/layout.pw.html
package pages

export component Layout(children: html): html {
  <div class="mx-auto max-w-2xl p-8"><slot required /></div>
}
```

A layout must declare `children: html` — that shape is what makes the compiler
emit the wrapper the generated chain calls. It is not the outermost frame,
though: `templates/document.pw.html` still owns the doctype and the `<head>`,
and it wraps the layout chain from outside.

Remember the layout chain. The next section is about it.

## 4. Partial updates: the layout was already there

Link the two pages of the tree to each other:

```html
// pages/about/page.pw.html — inside Page, under the paragraph
<a href="/archive" class="text-indigo-600 underline">Archive</a>
```

```html
// pages/archive/page.pw.html — inside Page, under the h1
<a href="/about" class="text-indigo-600 underline">About</a>
```

Click Archive and the browser fetches `/archive`, throws away the document
shell and the layout it already had, and paints the whole thing again. Both
pages share that chrome and neither of them changed.

Turn that off. This one is runtime configuration rather than a project setting,
so it goes in `config.dev.toml` — `pw init` already wrote the block with
`enabled = false` and the key commented out:

```toml
# config.dev.toml
[html.update]
enabled = true
validator_key = "${HTML_UPDATE_VALIDATOR_KEY}"
```

```sh
export HTML_UPDATE_VALIDATOR_KEY=$(openssl rand -base64 32)
```

Set that variable before `pw dev` and before `pw migrate`: a configuration
naming an environment variable that is not set fails to load, and both commands
read this file.

The same URL still answers a complete document to anything that asks for one —
a first visit, a refresh, a crawler, `curl`. To a page that already holds the
layout, it answers only the boundaries whose markup actually changed.

Watch it, because there is nothing on the page to see. Open the browser's
network panel, then click the Archive link. The request for `/archive` now
carries `Pw-Render` and `Pw-Manifest` — the second of those is what the page
already holds — and what comes back is a set of replacement instructions
measured in hundreds of bytes rather than a document. Reload the same URL with
`F5` and the full document is back, because a reload has no page to describe.

The other half of the claim takes one command:

```sh
curl -s http://localhost:8080/about | head -5
```

Doctype, `<head>`, layout, page. Nothing negotiated it away. A client that sends
no update headers is not a degraded client; it is the path every response takes
until a browser says otherwise.

Nothing in the resource changed. Nothing in the template changed. Every layout
and page of a rendered chain is a boundary already, so the layout chain you
wrote for reuse turned out to be the shape a partial update wanted.

The archive form gains the same thing for free. Add a memo with the network
panel open: the submit still answers `303`, and the page it leads back to comes
as an update rather than a document.

The key is not decoration. A boundary is identified by a digest of its own
rendered bytes, and an unkeyed digest of low-entropy content can be confirmed by
guessing — so startup refuses `enabled = true` without a key rather than serving
one.

An ordinary component call is not a boundary, which is deliberate: a
five-hundred-row list would otherwise put five hundred entries in every request.
[Partial updates](/guides/cross-layer/partial-updates/) covers what to do when
you want a region that is not a layout to be one.

## 5. Async: rendering before the data arrives

The archive page waits for `memos.list` before it sends a byte. That is a
promise rather than an accident: every load finishes before the first byte, so
a failing one can still choose the status, and the page never renders with one
read missing. With a hundred memos nobody notices. With a report over a year of
them, the reader watches a blank tab.

Async rendering breaks that coupling, but something has to start the slow work
while the render goes ahead, and in a page tree nothing does. A page has no Go
of its own, and an async external there may not take the context that reaches
the database. So this section goes back to the home page, whose handler is Go
you already own.

Declare the parameter `async` and read it inside an `await` block:

```html
// handlers/home.pw.html
package handlers

type Memo {
  id: int
  body: string
}

// changed: memos is now pending rather than finished.
export component Home(displayName: string, memos: async Memo[]): html {
  <h1 class="text-3xl font-bold">{displayName}'s memos</h1>
  <a href="/archive" class="text-indigo-600 underline">Archive</a>
  <form method="post" action="/auth/logout"><button type="submit">Sign out</button></form>
  <form method="post" action="/memos" class="mt-6 space-y-2">
    <textarea name="body" rows="3" required maxlength="200"
      class="w-full rounded-lg border border-slate-300 p-3"></textarea>
    <button type="submit"
      class="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white">Add</button>
  </form>
  {await list = memos}
    <ul class="mt-8 space-y-2">
    {for memo in list}
      <li class="rounded-lg border border-slate-200 p-3">{memo.body}</li>
    {/for}
    </ul>
  {fallback}
    <p class="mt-8 text-slate-500">Loading memos…</p>
  {/await}
}
```

The link to the archive is new as well, so the home page is not a dead end.

`home` passes a handle instead of a slice:

```go
// handlers/home_handler.go — the tail of home, replacing the loop and WriteHTML
	pw.WriteHTML(w, r, Home(HomeParams{
		DisplayName: user.DisplayName,
		// new: the work starts here, in its own goroutine, and the render
		// continues without it.
		Memos: pw.Go(r.Context(), func(ctx context.Context) ([]Memo, error) {
			var list []Memo
			for row, err := range queries.ListMemos(ctx, user.AccountID) {
				if err != nil {
					return nil, err
				}
				list = append(list, Memo{Id: row.Id, Body: row.Body})
			}
			return list, nil
		}),
	}))
```

Add `"context"` to the imports, and delete the loop that used to run before
`WriteHTML`.

There is no streaming API here, no header, and no flush. `pw.WriteHTML` asks the
composed document whether it holds an await boundary and picks its own path; a
page without one keeps the ordinary buffered response. Whether a response
streams is a property of the templates, not a decision every handler repeats.

The `fallback` is required, and that is the honest part of the design: a
boundary has to render something before the value exists, and the framework will
not invent it.

Reload `/` and you will almost certainly not see the fallback. Four rows
out of SQLite settle faster than the browser paints. Make the slow case real for
a moment — `time.Sleep(2 * time.Second)` as the first line inside the `pw.Go`
closure, with `"time"` imported — and reload:

The heading appears immediately. Under it, **Loading memos…**. Two seconds later
the list replaces it, and the network panel shows no second request: the first
one was still open. One response delivered in pieces, and the first piece was
useful.

Two seconds is under `html.async_timeout`, which defaults to three. A boundary
that outlasts it does not hang the response — see
[Async rendering](/guides/cross-layer/async-rendering/) for what it does
instead.

Take the sleep out again. It was a way to see the mechanism, and leaving it in
would make every later reload of this page a demonstration of nothing.

## 6. Live: a region that keeps arriving

Async settles once. A notification count, a queue depth, a chat log all want the
opposite — the server learns something new, and a page somebody is already
looking at should say so.

Declare a live source and bind it in the same `await` clause:

```html
// pages/archive/page.pw.html — above the component
external live MemoCount(): int
```

```html
// pages/archive/page.pw.html — inside Page, under the h1
{await total = MemoCount()}
  <p class="text-slate-500">{total} memos</p>
{fallback}
  <p class="text-slate-500">counting…</p>
{/await}
```

There is no `{live}` clause, because the wait site never said how often a value
arrives — the declaration did. A source that changes from `async` to `live`
changes no template that calls it.

The Go side is a sequence that does not end:

```go
// pages/archive/live.go
package archive

import (
	"context"
	"iter"
	"time"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
)

// MemoCount reports how many memos this account has, again every five seconds.
//
// The context is mandatory for a live source. A sequence that never ends has
// nothing else to make it return, and a goroutine outliving its subscription
// is a leak with no upper bound. It is also the request's context: the
// subscription is answered on the page's own route, so the middleware that
// resolved the session for the first render resolved it for this too.
func MemoCount(ctx context.Context) iter.Seq2[int, error] {
	return func(yield func(int, error) bool) {
		user, ok := auth.User(ctx)
		if !ok {
			return
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				count := 0
				failed := false
				for _, err := range queries.ListMemos(ctx, user.AccountID) {
					if err != nil {
						// A yielded error is a delivery, not the end: the
						// boundary shows its recover subtree, and the next good
						// value replaces it with primary content again.
						if !yield(0, err) {
							return
						}
						failed = true
						break
					}
					count++
				}
				if failed {
					continue
				}
				if !yield(count, nil) {
					return
				}
			}
		}
	}
}
```

Counting by reading every row is the wrong query and the right example: it uses
only what chapter 3 already gave you. A real one is a `count(*)` statement
beside `ListMemos` in `queries/memos.pw.sql`.

Open `/archive` in two tabs, add a memo in one, and watch the count move in the
other within five seconds. Neither the resource nor the layout knows this is
happening: a live source is called by generated code with the subscription's
context, so there is no handle to build and nothing to pass through `Params`.

![the archive page with a live count of two memos and the two persisted memo rows below it](../../../assets/screenshots/tutorial-page-tree.png)

One cost is worth knowing before you reach for this. A delivery replaces the
whole boundary subtree, so a live region wrapping a long list pays that list's
length on every tick. Keep the boundary around the part that actually changes —
which is why the count above is its own `await` block rather than being folded
into the list.

And this is the one model with a connection open per reader.
[Live rendering](/guides/cross-layer/live-rendering/) covers the bounds that
protects, and when a five-second poll is the better answer.

## What you built

Three ways a page changes after the first render, and the reason each exists:

- **Partial updates** cost you nothing, because the layout chain you write for
  reuse is already the shape a delta wants.
- **Async** costs a `fallback` and a `pw.Go`, and buys a page that becomes
  useful before its slowest query answers.
- **Live** costs a connection and a bounded region, and buys a page that stays
  true without the reader doing anything.

They compose. One `await` clause may hold a settled binding and a live one, and
a page using all three is ordinary.

What none of them is, is a client-side framework. The reader received
server-rendered HTML from the first byte to the last, and the only browser code
involved was one small module that moved finished markup into place.

- [Discovered routing](/guides/cross-layer/discovered-routing/) — actions,
  dynamic segments, and where the page shape ends.
- [Async rendering](/guides/cross-layer/async-rendering/) — the three clauses,
  and what bounds a boundary's wait.
- [Testing](/productivity/testing/) — handler tests, including a helper that
  completes the whole login flow in one request.
- [pw build](/pw/project/build/) — producing the binary you deploy.

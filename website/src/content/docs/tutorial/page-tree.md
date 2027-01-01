---
title: 4. Pages that update themselves
description: Add pages to the tree that reuse the same Resource and Tool, then meet the ways a Popcorn Web page changes after it is first rendered.
sidebar:
  order: 4
---

After three chapters, `memoapp` has one page, one Resource, one Tool, and a
login that works for a browser and for an agent. This chapter adds more pages,
and none of them adds an operation: a second page that lists memos reads the
same `memos.list` and posts to the same `memos.add`. Then it covers what a page
can do after it has been rendered: update one region during navigation, and
keep updating while the reader looks at it.

Thirty minutes. Section 2 is the only one that touches much code.

:::note[Where this starts]
From chapter 3: memos in a table with an `author` column, `queries/memos.pw.sql`
with `ListMemos` and `CreateMemo`, the Resource `memos.list` and the Tool
`memos.add` reading the caller with `pw.RequestAuthenticationContext`, the page
`pages/page.pw.html` with `pages/page.go` declaring it `pw.SignInOptional`.
:::

## 1. A directory is a route

Make a directory with one file in it:

```html
// pages/about/page.pw.html
package about

export component Page(): html {
  <h1 class="text-3xl font-bold">About memoapp</h1>
  <p class="mt-4 text-slate-600">A memo application built by following the Popcorn Web tutorial.</p>
}
```

Visit `/about`. That is the whole route: no registration and no Go.
`pw generate` walked `pages/`, found a directory holding a page template, and
wrote the registration into `pages/routes_pw_gen.go`.

Rename the directory and the URL follows, because the filesystem is the source
of truth rather than a copy of it that drifts. The package name follows the
directory too, as it does anywhere else in Go.

The about page reads nothing, so it needs no Resource. A page that shows data
always does, which is the next section.

## 2. A second page on the same operations

The archive is another view of the memo list, with its own form. Create
`pages/archive/page.pw.html`:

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

Nothing else is new. `load list = memos.List()` is the call the home page makes,
and `server-action="memos.add"` names the tool the home page's form names. The
form posts to `/archive` itself, the route runs `Add`, and it answers `303` back
to `/archive`, which loads the list again. Two pages, one read, one change, and
an agent connected over MCP still sees exactly those two operations.

### Keep strangers out

The home page is drawn for everyone and shows a signed-out visitor a link. The
archive is nothing but the reader's own memos, so there is nothing to show
someone with no account, and hiding parts of it would only leak what the parts
around them say. Declare it in `pages/archive/page.go`:

```go
// pages/archive/page.go
package archive

import "github.com/shibukawa/popcornweb/pw"

// Access: the archive is only the reader's own memos.
var Access = pw.PageAccess{
	SignIn:      pw.SignInRequired,
	Title:       "Your memo archive",
	Description: "Every memo you wrote, with a count that keeps itself current.",
}
```

That covers the page and its `POST` alike, because both are `/archive`, and it
is checked before anything on the page is loaded.

Visit `/archive` signed in, and the list is there. Add a memo from the archive
form and it appears at the top of both pages. Sign out and visit again, and the
answer is a `401` rather than a redirect: `templates/401.pw.html`, which
`pw init` wrote, showing the declaration's title and description and a **Sign
in to continue** link that returns to `/archive` afterwards. A client that asks
for JSON gets the same refusal as a problem document with
`"code": "sign_in_required"` and a `sign_in_url`, so an agent learns where it
is and why before it is sent anywhere.

Write the `Title`. `pw check` warns about a `SignInRequired` page without one,
because the `401` page names the page by it.

### Why a page has no Go of its own

A page in this tree is a template and, at most, pure Go helpers and its
`Access` declaration beside it. If you write a `page.go` that declares
`func Load`, the way a handler would, generation stops and says where each of
its jobs went:

```
pages/archive/page.go declares Load, which pages no longer have: read data with a load of a resources/ function, change it with a tools/ operation named in server-action, and require sign-in with var Access = pw.PageAccess{SignIn: pw.SignInRequired}
```

The point of the split is that an agent can do what a person can. Everything the
archive shows is `memos.list`, and every change it makes is `memos.add`, so a
client connected over MCP reads and writes the same memos through the same code,
and the rules in that code apply to both. For the same reason, an `external` in
a page tree may not take a `context.Context`. It would be a read that no
Resource exposes. The one exception is the live source in section 5.

### One layout for everything below

`pages/layout.pw.html` came with the scaffold. It wraps every page under it:

```html
// pages/layout.pw.html
package pages

export component Layout(children: html): html {
  <div class="page"><slot required/></div>
}
```

A layout must declare `children: html`. That shape is what makes the compiler
emit the wrapper the generated chain calls. It is not the outermost frame,
though: `templates/document.pw.html` still owns the doctype and the `<head>`,
and it wraps the layout chain from outside.

Remember the layout chain. The next section is about it.

## 3. Partial updates: the layout was already there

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

The archive form gets the same thing for free. Add a memo with the network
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

## 4. Why there is no async here

Every load of a page finishes before the first byte is sent. That is a promise
rather than an accident: a failing load can still choose the status, and the
page never renders with one read missing. With a hundred memos nobody notices.
With a report over a year of them, the reader watches a blank tab.

[Async rendering](/guides/cross-layer/async-rendering/) breaks that coupling. A
template parameter declared `async` renders a fallback, and the value replaces
it later in the same response. Something has to start the slow work while the
render goes ahead, though, and that is a call to `pw.Go` in Go that owns the
request: a registered handler. A page in this tree has no such Go, and a
Resource is a read that has to finish before it can answer an agent either.

So the honest answer for this tutorial is that the archive stays synchronous.
When one section of a page really is slow, make it fast enough as a Resource,
move it to a page of its own, or serve that page from a registered handler that
starts the work with `pw.Go`. The guide shows the handler version.

## 5. Live: a region that keeps arriving

A loaded value settles once. A notification count, a queue depth, a chat log all
want the opposite: the server learns something new, and a page somebody is
already looking at should say so.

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

There is no `{live}` clause, because the wait site never says how often a value
arrives. The declaration does. A source that changes from `async` to `live`
changes no template that calls it.

This is the one `external` in a page tree that takes a `context.Context`. A feed
that keeps pushing values is not a one-shot read that `load` could replace, so
it is allowed the request's context.

The Go side is a sequence that does not end:

```go
// pages/archive/live.go
package archive

import (
	"context"
	"iter"
	"time"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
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
		caller := pw.RequestAuthenticationContext(ctx)
		if !caller.Authenticated {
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
				for _, err := range queries.ListMemos(ctx, caller.Subject) {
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

It reads the caller the way the Resource does, with
`pw.RequestAuthenticationContext`. Counting by reading every row is the wrong
query and the right example: it uses only what chapter 3 already gave you. A real one is a `count(*)` statement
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

Three pages over one Resource and one Tool, and two ways a page changes after
the first render:

- **More pages add no operations.** The archive reads `memos.list` and posts to
  `memos.add`, so an agent's view of the application did not grow.
- **Partial updates** cost you nothing, because the layout chain you write for
  reuse is already the shape a delta wants.
- **Live** costs a connection and a bounded region, and buys a page that stays
  true without the reader doing anything.

The third, async, belongs to registered handlers, and section 4 says why.

What none of them is, is a client-side framework. The reader received
server-rendered HTML from the first byte to the last, and the only browser code
involved was one small module that moved finished markup into place.

- [5. Forms and validation](/tutorial/forms/), the next chapter.
- [Discovered routing](/guides/cross-layer/discovered-routing/), for dynamic
  segments, loads, and where the page shape ends.
- [Live rendering](/guides/cross-layer/live-rendering/) and
  [Async rendering](/guides/cross-layer/async-rendering/), for the two
  streaming models in full.
- [Testing agents](/guides/mcp/testing/), for driving the same
  operations from a test as an agent would.

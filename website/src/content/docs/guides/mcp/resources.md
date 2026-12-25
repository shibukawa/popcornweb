---
title: Resources
description: Write a read as one Go function in a resources/ tree, and it becomes an MCP Resource, a read-only tool, a page's load and a JSON URL at once.
sidebar:
  order: 2
---

A read the application offers is written once, as a Go function in a file of a
`resources/` tree. From that one declaration, `pw generate` publishes it four
ways: as an MCP Resource under a URI template, as a read-only tool of the same
name for models that only call tools, as a function a page's `load` can call,
and as JSON at `GET /_r/<uri>`. This is the todo example's whole list:

```go
// resources/todos/list.go
package todos

import (
	"context"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: List always returns the whole list.
type ListInput struct{}

// TodoList is every item, and how many there are.
type TodoList struct {
	// Todos is every item, oldest first.
	Todos []Todo `json:"todos"`
	// Count is the number of items.
	Count int `json:"count"`
}

// Todo is one item of the list.
type Todo struct {
	// ID identifies the item to todos.toggle and todos.delete.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

// ListURI is the Resource's address, relative to <mcp_origin>/_r/.
const ListURI = "todos"

// ListOptions names the Resource for a client's picker.
var ListOptions = pw.ResourceOptions{Title: "Todo list"}

// List returns every todo item, oldest first, with whether each is done.
func List(ctx context.Context, in ListInput) (TodoList, error) {
	list := TodoList{Todos: make([]Todo, 0, 32)}
	for row, err := range queries.ListTodos(ctx) {
		if err != nil {
			return TodoList{}, err
		}
		list.Todos = append(list.Todos, Todo{ID: row.Id, Title: row.Title, Done: row.Done})
	}
	list.Count = len(list.Todos)
	return list, nil
}
```

The doc comments are not decoration. A function's doc comment is the
Resource's description, and each type's and field's comment becomes its schema
description, which is what a model reads to decide whether to call it. A note
meant only for maintainers belongs in a comment that is not attached to a
declaration.

## The rules of the tree

**A file exports one function, named after the file.** `list.go` declares
`List`, and `list_teams.go` declares `ListTeams`. The operation ID comes from the
path below the tree root, so `resources/todos/list.go` is `todos.list`. Any other
exported function in the directory is a generation error, not a helper, because
anything exported there would be one rename away from being offered to every
agent that connects. Types, unexported helpers and files that export no function
are fine.

**The function has one shape:** `func(ctx context.Context, in In) (Out, error)`.
`In` and `Out` must be struct types declared in the same package, not aliases
and not another package's types. Generation writes a reflection-free decoder,
encoder and JSON Schema for each, which is what keeps this working under TinyGo,
and it can only do that for types in the package it is generating. When the
type you want lives elsewhere, as `queries.Todo` does here, declare the
published shape in the tree and copy into it. That copy is also the seam where a
column that changed shape stops the build instead of changing what agents read.

**`<Func>URI` is required**, a string constant giving the URI template relative
to the resource base. Generation tells you the constant it expected when it is
missing.

## URI templates and inputs

A URI template is RFC 6570, restricted to the two forms that can be matched back
from a URI without ambiguity: a simple path variable, `{id}`, which never
contains `/`, and one form-style query block at the end, `{?q,limit,cursor}`.
The auction example reads one room this way:

```go
// resources/rooms/get.go (excerpt)

// GetInput names one room.
type GetInput struct {
	// The room's id, as rooms.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// GetURI is the Resource's address, not a page URL.
const GetURI = "rooms/{id}"
```

Every variable in the template must be a field of the input, named by its
`input` tag, and must be a scalar or an array of scalars. The value from the URI
is converted to the field's type, so `rooms/7` arrives as `ID: 7` and `rooms/x`
is refused before `Get` runs. The `check` rules are the
[request binding](/reference/request-binding/) rules, and they apply to every
caller: an MCP client, a page's `load`, and `GET /_r/`. When two templates could
match one URI, the one with more literal text wins, so `users/me` is tried
before `users/{id}`.

A template without path variables, such as `todos`, is listed by
`resources/list` as a concrete URI. A template with one is listed by
`resources/templates/list`. The absolute URI is `server.mcp_origin` + `/_r/` +
the template, so the list above is `http://127.0.0.1:8082/_r/todos` in
development.

## Options

`<Func>Options` is an optional `pw.ResourceOptions` literal. Generation reads it
from source, so every value except `Authorize` must be a literal.

```go
var GetOptions = pw.ResourceOptions{
	Title:     "Auction room",
	Authorize: viewer.SignedIn,
}
```

`Title` is the short name a client shows in its picker. `Scope` is the OAuth
scope a caller needs, which [Authorization](/guides/mcp/authorization/)
explains. `Public: true` lets anyone read the Resource without signing in and
marks its reads publicly cacheable. Leave it off for anything that varies by
who asks. `Authorize` is a `func(context.Context) error` that decides whether
the caller may read the Resource at all. It runs on every entry that reads it,
a page's `load` included, and a caller it refuses is not even shown the
Resource in a listing.

Use `Authorize` for a rule about who the caller is, such as "signed in" or "an
administrator". A rule that depends on the record, such as "only the room's
host sees its draft", belongs inside the function, which has the record.

## Not found, and the twin tool

When the URI names nothing, return `pw.ErrNotFound`, wrapped or not:

```go
if row == nil {
	return Room{}, pw.ErrNotFound
}
```

Each surface then answers it the way its protocol expects. `resources/read`
returns a not-found error, `GET /_r/` returns `404` as
`application/problem+json`, and a page whose `load` gets it answers `404` before
writing anything. Any other error is logged and reported as an internal error
with no detail, because its text may name a table or a secret.

Every Resource is also offered as a **read-only tool** with the same name,
`todos.list` or `rooms.get`, taking the input as its arguments. A model calls
tools and never reads Resources itself; the host decides what to put into its
context. Without the twin, nothing a model chose to do could reach the
application's data. The twin is annotated read-only, idempotent and closed-world,
and `pw.ErrNotFound` from it is a tool result the model reads ("nothing was
found for these arguments") rather than an error it cannot. You write nothing
for this. It also means a Resource and a Tool cannot share a name. An
application where they do refuses to start and names both.

## A page's load

A page reads a Resource by calling its function:

```html
package id_

import "auction/resources/me"
import "auction/resources/rooms"

load viewer = me.Get()
load room = rooms.Get(id: id)
```

`load` names the input fields by their `input` tags. The call is a direct Go
call, not a request to `/_r/`, so a page pays nothing for the Resource being
public to agents. The Resource's `Authorize` still runs first, so a page cannot
show a person something the same person could not read over MCP. A `load`'s
`pw.ErrNotFound` answers `404`, a refused `check` `400`, and a refusal from
`Authorize` keeps the status it chose. The full syntax is in the
[template reference](/reference/template-syntax/#load--reading-a-resource).

## JSON at `/_r/`

The URI an MCP client is given is also a URL. `GET /_r/todos` answers the
Resource's JSON, and so does any template: `GET /_r/rooms/7`, or
`GET /_r/users?q=ann&limit=10` for a query block. The entry follows the
endpoint's rules: the browser `Origin` must be the deployment's own, the
Resource's scope applies, and with an authorization server configured the
caller must be signed in, unless the Resource is `Public`. The answer is
`Cache-Control: private, no-cache`, or `no-cache` for a public Resource.

This is the entry for a script on the page, or a crawler, that wants the same
data an agent reads. It needs `server.mcp` set, because the endpoint is what
serves it.

## Pitfalls

**A type from another package.** Returning `queries.Todo` directly is refused,
because generation cannot write a schema for a type outside the tree. Declare
the shape in the tree.

**A helper that happens to be exported.** `func FormatName` in `resources/users/`
is a generation error. Unexport it or move it out of the tree. The error is the
point: an exported function in a tree is a published operation.

**A non-literal option.** `Title: titlePrefix + "list"` is refused, because the
options are read from source and the value has to be what runs.

**An unbounded list.** A Resource's result goes into a model's context. Give a
list `limit` and `cursor` inputs before it grows large, in a query block such as
`users{?q,limit,cursor}`.

For how `resources` is declared in `popcornweb.toml`, see
[Build Tool Configuration](/reference/build-configuration/#generate).

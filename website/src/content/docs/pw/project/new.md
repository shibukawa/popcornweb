---
title: pw new
description: Scaffold one more page in a page tree, or one more registered handler with its route and template.
sidebar:
  order: 3
---

```sh
pw new [page|handler]
```

`pw new` adds one route beside the ones a project already has. It has two kinds.
`page` writes a directory in a page tree, which is how a project adds a screen
that reads Resources and posts to Tools. `handler` writes a registered handler,
for what is not an operation: a webhook, a public API with a published contract,
a binary download, a fragment endpoint. Omit the kind and the wizard asks.

Like [`pw add`](/pw/project/add/), it runs inside an existing project, asks in a
wizard, and writes only after the review screen is accepted.

Resources and Tools have no `pw new` kind. Each is one file in `resources/` or
`tools/` exporting one function named after the file, and writing that function
is the whole job. See [Resources](/guides/mcp/resources/) and
[Tools](/guides/mcp/tools/).

## `pw new page`

| Step | Answer |
| --- | --- |
| Page tree | which `generate.pages` root; asked only when there is more than one |
| Path | the URL: `/about`, `/users/{id}`, or `/files/{rest...}` |
| Go beside the page | **None**, the template alone, or **Own loader**, a `page.go` with a pure helper the template binds |
| Layout | whether to write the tree's `layout.pw.html`; asked only when the tree has none |

Take **None**. A page shows data by declaring a `load` of a `resources/`
function in its template, which needs no Go beside it. **Own loader** writes a
`page.go` with a helper that takes no `context.Context`, because a page tree
refuses an external that does. It is for formatting the route's inputs, not
for reading data.

The path becomes directories. A `{name}` segment is the directory `name_`, and
the page template's component declares it as its leading parameter:

```
  create  pages/users/id_/page.pw.html
```

```html
package id_

export component Page(id: string): html {
  <h1>new page</h1>
  <p>id: {id}</p>
}
```

Nothing registers the route by hand. [`pw generate`](/pw/project/generate/)
runs afterwards and writes the registration with the rest of the tree.

## `pw new handler`

| Step | Answer |
| --- | --- |
| Package | where the handler goes; only `generate.handlers` directories are offered |
| Method | `GET`, `POST`, `PUT`, `PATCH`, or `DELETE` |
| Path | a Go 1.22 pattern: `/tasks`, `/tasks/{id}`, or `/assets/` for a subtree |
| Name | the function and file stem; blank keeps the one derived from the route |
| Response | an HTML page, or a JSON answer through `pw.WriteAPI` |
| Request input | whether to scaffold a typed input and the `pw.Parse` call that fills it |

A handler needs three things that have to agree with each other: a literal route
pattern, a registration on the package mux, and, for an HTML response, a
template whose component name matches what the handler renders. This kind
writes them together.

**The package defaults to your working directory** when it lies inside the
handler purpose, because that is where you already are. A directory outside
`generate.handlers` is never offered: a route there is analyzed by nothing, so
it would be missing from the generated OpenAPI. An HTML response additionally
requires the directory to be under `generate.templates`, since the page template
is read by a different purpose. See
[`pw generate`](/pw/project/generate/#what-it-reads).

```
  create  handlers/getTasks_handler.go
  create  handlers/getTasks.pw.html
```

The handler registers its route in `init()`, which is what route discovery
reads:

```go
func init() { mux.HandleFunc("GET /tasks", getTasks) }

func getTasks(w http.ResponseWriter, r *http.Request) {
	pw.WriteHTML(w, r, GetTasks(GetTasksParams{Name: "World"}))
}
```

A package that has no mux yet also gets its `index.go`. Mounting that package in
`main.go` is the application's call, so it is printed as a manual step rather
than injected.

[`pw generate`](/pw/project/generate/) runs afterwards, so the `_pw_gen.go`
artifacts exist before the next build.

## Refusals

`pw new page` in a project with no page tree stops before the wizard:

```
pw: new: this project serves no page tree; run pw add discovered, or list a tree root in generate.pages
```

A route that already exists is caught before anything is written. For a page,
that is a directory already holding `page.pw.html`. For a handler, it is a
literal pattern the target package already registers:

```
pw: GET /tasks is already registered in handlers/tasks_handler.go
```

An existing destination file is a conflict, never an overwrite. Existing handler
sources, pages, `main.go`, and the document shell are never edited.

If only the generation step fails, the written sources stay: they are
handwritten Go and `.pw.html` that you own and fix.

## Exit status

| Situation | Exit |
| --- | --- |
| page or handler written | 0 |
| wizard canceled | 0, nothing written |
| no terminal | non-zero with usage |
| no page tree, duplicate route, conflict, or invalid pattern | non-zero with the path and the reason |

---
title: 1. Getting started
description: Build a todo list that a person uses in the browser and Claude Code uses over MCP, from one Resource, two Tools and one page.
sidebar:
  order: 1
---

This chapter builds `todoapp`, a todo list with two kinds of user. A person
opens it in a browser, adds items and ticks them off. An agent, here Claude
Code, connects to the same running process over MCP and does the same things.
Neither gets a separate implementation. Both call the same three Go functions,
so an item the agent adds is on the page the next time it renders.

Twenty minutes, about. Most of it goes on five short files.

:::note[Before you start]
Go 1.27 or later and the `pw` command (see [Installation](/start/installation/)).
[Claude Code](https://docs.anthropic.com/en/docs/claude-code) for section 7. If
you do not use it, section 7 also shows the same calls with `curl`. Devbox is
optional; everything below runs with Go on `PATH`.
:::

## 1. Create the project

```sh
pw init todoapp --yes --router=discovered --no-database --no-redis
cd todoapp
```

`--yes` takes the defaults for every question the flags do not answer, so no
wizard opens. Leave the flag off and the same questions appear one screen at a
time, ending on a review of every answer before anything is written.

The flags choose what this chapter needs and nothing more. `--router=discovered`
gives a page tree under `pages/`, where a directory holding a `page.pw.html` is
a route. The todo list lives in memory, so `--no-database` and `--no-redis`
leave out the SQL engine and Valkey. Tailwind and a login are off by default.
Any of them can be added later with [`pw add`](/pw/project/add/).

`pw init` then runs `go mod tidy` and `pw generate`, so the project already
compiles. Three things in it matter for this chapter. `pages/page.pw.html` is
the page at `/`. `popcornweb.toml` says which directories each generation step
reads. `config.dev.toml` is the runtime configuration for `APP_ENV=dev`.

It also wrote `.claude/skills/popcornweb/`, a skill that teaches a coding agent
this framework's rules. Claude Code reads it when it works in this directory, so
an agent that helps you edit the project knows what `pw generate` will refuse.

## 2. Name the two trees

A read is a **Resource** and a change is a **Tool**. Each is one Go function in
its own file, in a `resources/` or a `tools/` tree. `pw generate` reads a tree
only when `popcornweb.toml` lists it. Fill in the two empty entries under
`[generate]`:

```toml
# popcornweb.toml
[generate]
pages = ["pages"]
resources = ["resources"]
tools = ["tools"]
```

The other keys in that section stay as `pw init` wrote them.

## 3. Somewhere to keep the list

Both trees need the same list, so it lives in an ordinary package of its own.
Nothing in `store/` is published to anyone. It is plain Go that the Resource and
the Tools call.

```go
// store/todos.go
package store

import "sync"

// Todo is one item of the list.
type Todo struct {
	ID    int
	Title string
	Done  bool
}

var (
	mu     sync.Mutex
	todos  []Todo
	nextID = 1
)

// All returns a copy of every item, oldest first.
func All() []Todo {
	mu.Lock()
	defer mu.Unlock()
	return append([]Todo(nil), todos...)
}

// Add appends an open item and returns it.
func Add(title string) Todo {
	mu.Lock()
	defer mu.Unlock()
	todo := Todo{ID: nextID, Title: title}
	nextID++
	todos = append(todos, todo)
	return todo
}

// Toggle flips one item and returns it, or reports false when there is none.
func Toggle(id int) (Todo, bool) {
	mu.Lock()
	defer mu.Unlock()
	for i := range todos {
		if todos[i].ID == id {
			todos[i].Done = !todos[i].Done
			return todos[i], true
		}
	}
	return Todo{}, false
}
```

The list is lost when the process restarts. A real application would keep it
in a database, and [chapter 2](/tutorial/database/) shows how. The Resource and
the Tools below would not change, because they call this package and nothing
else.

## 4. A Resource

```go
// resources/todos/list.go
package todos

import (
	"context"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: List always returns the whole list.
type ListInput struct{}

// TodoList is every item, and how many are still open.
type TodoList struct {
	// Todos is every item, oldest first.
	Todos []Todo `json:"todos"`
	// Open is the number of items not yet done.
	Open int `json:"open"`
}

// Todo is one item of the list.
type Todo struct {
	// ID identifies the item to todos.toggle.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

// ListURI is the Resource's address, which an MCP client reads as todos.
const ListURI = "todos"

// ListOptions names the Resource for a client's picker.
var ListOptions = pw.ResourceOptions{Title: "Todo list"}

// List returns every todo item, oldest first, with whether each is done.
func List(ctx context.Context, in ListInput) (TodoList, error) {
	list := TodoList{Todos: []Todo{}}
	for _, t := range store.All() {
		list.Todos = append(list.Todos, Todo{ID: t.ID, Title: t.Title, Done: t.Done})
		if !t.Done {
			list.Open++
		}
	}
	return list, nil
}
```

The file is `resources/todos/list.go` and the function is `List`, so the
operation is `todos.list`. The path names it. That is why a file in this tree
exports exactly one function, named after the file. A second exported function
here would be a second operation without a name, and `pw generate` refuses it.

The doc comments are not decoration. They are what a model reads: the comment
on `List` becomes the Resource's description, and the comments on the types and
fields become the descriptions in its JSON Schema. `ListURI` and `ListOptions`
are optional companions, found by their names. They give the Resource its
address and the title a client shows.

## 5. Two Tools

The tools package gets one file that publishes nothing, for what the two tools
share:

```go
// tools/todos/todo.go
package todos

import "todoapp/store"

// Todo is one item as a tool reports it after the change.
type Todo struct {
	// ID identifies the item.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

func fromStore(t store.Todo) Todo {
	return Todo{ID: t.ID, Title: t.Title, Done: t.Done}
}
```

It exports a type but no function, so it is not an operation. Then one file per
change:

```go
// tools/todos/add.go
package todos

import (
	"context"
	"strconv"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the item to add.
type AddInput struct {
	// The text of the new item.
	Title string `input:"title" check:"required,maxlen=200"`
}

// AddOptions: adding loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add appends a new, open item to the todo list and returns it.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Todo], error) {
	todo := store.Add(in.Title)
	return pw.ToolResult[Todo]{Structured: fromStore(todo), Text: "Added todo " + strconv.Itoa(todo.ID) + "."}, nil
}
```

```go
// tools/todos/toggle.go
package todos

import (
	"context"
	"strconv"

	"todoapp/store"

	"github.com/shibukawa/popcornweb/pw"
)

// ToggleInput names the item to flip.
type ToggleInput struct {
	// The item's id, as todos.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// ToggleOptions: a second toggle undoes the first, so nothing is destroyed.
var ToggleOptions = pw.ToolOptions{Title: "Toggle a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Toggle flips one todo item between open and done, and returns it.
func Toggle(ctx context.Context, in ToggleInput) (pw.ToolResult[Todo], error) {
	todo, ok := store.Toggle(in.ID)
	if !ok {
		return pw.ToolResult[Todo]{}, pw.ToolFailure("there is no todo item " + strconv.Itoa(in.ID))
	}
	return pw.ToolResult[Todo]{Structured: fromStore(todo), Text: "Todo " + strconv.Itoa(todo.ID) + " toggled."}, nil
}
```

These are `todos.add` and `todos.toggle`. The `input` tag names the field a form
sends and the argument an agent passes, so one name serves both. The `check`
tag is enforced by generated code before the function runs, on every entry, so
`Add` never sees an empty title from either side.

A tool returns two things. `Structured` is the changed item, for a program to
read. `Text` is one sentence for a model. `pw.ToolFailure` reports a mistake the
caller can fix, such as an id that does not exist. The agent reads it as an
ordinary tool error, and a person sees it on the page.

`Effect: pw.EffectAdditive` declares that neither tool destroys anything. Leave
`Effect` out and a tool counts as destructive, and an MCP host then asks a
person before an agent runs it. That default is the safe one, so state the
effect only when it is true.

## 6. The page

Replace the scaffolded `pages/page.pw.html` with this:

```html
// pages/page.pw.html
package pages

import "todoapp/resources/todos"

load list = todos.List()

export component Page(): html {
  <h1>Todo</h1>
  <form server-action="todos.add">
    <input name="title" autocomplete="off" required>
    <button type="submit">Add</button>
  </form>
  <ul>
    {for todo in list.Todos}
    <li class="{todo.Done ? 'done' : 'open'}">
      {todo.Title}
      <form server-action="todos.toggle">
        <input type="hidden" name="id" value={todo.ID}>
        <button type="submit">{todo.Done ? 'reopen' : 'done'}</button>
      </form>
    </li>
    {/for}
  </ul>
  <p>{list.Open} open</p>
}
```

`.pw.html` is a typed template language. `pw generate` compiles this file into
Go, so `list.Todos` and `todo.Done` are checked against the Resource's types
before anything runs. [Templates](/guides/frontend/templates/) covers the
language.

Two lines connect the page to the operations. `load list = todos.List()` calls
the Resource in process when the page renders. That is the only way a page gets
data: a page has no handler and no loader of its own. `server-action="todos.add"`
makes the form post to this page's own URL with the tool's name in a hidden
field. The page runs the tool and answers `303` back to `/`, so the next render
loads the list again. No JavaScript is involved, and the forms work with
scripts turned off.

## 7. Run it, and connect an agent

There is nothing to configure first. Every Popcorn Web application serves the
MCP endpoint at `/mcp`, because people and agents are both its users. The
address clients reach it at is `server.origin`, and in development it defaults
to `http://localhost:<server.port>`, here `http://localhost:8080`. Resource URIs
are built from that origin, and it is the only browser origin the endpoint
accepts, which guards against DNS rebinding. Open the application at
`localhost`, not `127.0.0.1`, which is a different origin. If you reach it at
some other address, set `origin` under `[server]` in `config.dev.toml` to that
address.

Start the loop:

```sh
pw dev
```

[`pw dev`](/pw/project/dev/) generates, builds and runs the application, and
restarts it whenever a watched file changes. Its startup report ends with the
two addresses you need:

```
listening on http://localhost:8080
MCP endpoint http://localhost:8080/mcp
  connect: claude mcp add --transport http todoapp http://localhost:8080/mcp
```

Open <http://localhost:8080/>, add two items and mark one done. Then open
another terminal in the `todoapp` directory and run the command the report
printed. Claude Code records the server for that directory:

```sh
claude mcp add --transport http todoapp http://127.0.0.1:8080/mcp
```

Start `claude` in the same directory and ask it to *add "write the release notes" to my todo list*.
It calls a tool on `todoapp` and replies with the sentence `Add` returned.
Reload the browser tab, and the item is in the list.

The agent saw two tools, not three. `todos.list` is the Resource, offered as a
read-only tool as well, for clients that do not read Resources. `todos.write`
bundles `add` and `toggle`, because both are additive, and an `action` argument
picks one. Bundling keeps the tool list short, since a client shares one tool
budget across all its servers. A destructive tool is never bundled with safe
ones, so a host can still ask a person before running it.
[The MCP endpoint](/guides/mcp/endpoint/) covers the setting that controls this.

Without Claude Code, the same entries answer plain HTTP. The Resource is JSON at
`/_r/` followed by its URI:

```sh
curl http://127.0.0.1:8080/_r/todos
```

```
{"todos":[{"id":1,"title":"Buy milk","done":true},{"id":2,"title":"Water the plants","done":false},{"id":3,"title":"write the release notes","done":false}],"open":2}
```

That is the data the page rendered from, because the page called the same
`List`.

The endpoint is anonymous here, like the page, because nothing in this project
signs anyone in. Once an application has a login, the same `[auth]`
configuration protects the page and the endpoint, and an MCP client signs in
with OAuth as the MCP authorization spec describes.
[Authorization](/guides/mcp/authorization/) shows how.

## 8. Break it on purpose

The page's forms and the tools' inputs are two files that have to agree. Rename
the text field in `pages/page.pw.html`:

```html
    <input name="text" autocomplete="off" required>
```

Save. `pw dev` tries to regenerate, and stops before it builds anything:

```
pw dev: pages: page /, component Page, line 10: the form sends "text", which todos.add does not take
page /, component Page, line 10: todos.add requires "title", which the form does not always send
```

The form and the tool disagreed about a name. The disagreement surfaced before
the program ran, at the line that has to change. Without the check, a person
would see "title is required" after every submit while the agent's calls went
through. Put `name="title"` back, and `pw dev` generates, builds and restarts
as before.

## When it does not start

| What you see | What to do |
| --- | --- |
| `listen tcp :8080: bind: address already in use` | another process holds the port, perhaps an earlier `pw dev`. Stop it, or change `server.port`. In development the origin follows the port, unless you set `server.origin`, which then has to change with it |
| the page's requests to `/_r/` are refused with `403` | the page was opened at an origin the endpoint does not accept, such as `127.0.0.1` against the default `localhost`. Open <http://localhost:8080/>, or set `server.origin` to the address you use |
| a `resources/` or `tools/` file is refused by `pw generate` | the file exports a function not named after the file, or more than one. Make the helpers unexported, or move them to a file that exports no function |
| Claude Code lists no tools from `todoapp` | the application was not running when the client connected. Start `pw dev` first, then restart `claude` |

## What you have now

`todoapp` is one Go program with one list, one Resource and two Tools. A page
reads the Resource and posts to the Tools, and an agent reads and calls the same
functions over MCP. The build fails when the page and a tool disagree.

The next four chapters build a second project, `memoapp`, from a fresh
`pw init memoapp`. They cover what this chapter skipped: a database with typed
SQL, a login that agents authorize through too, pages that update themselves,
and form validation shown to a person. Chapter 2 starts from the scaffold, so
nothing from `todoapp` carries over.

- [2. Storing the memos](/tutorial/database/), the next chapter.
- [One app, two audiences](/guides/mcp/overview/), the design behind what you
  just built.
- [Resources](/guides/mcp/resources/) and [Tools](/guides/mcp/tools/), the rules
  for each tree in full.

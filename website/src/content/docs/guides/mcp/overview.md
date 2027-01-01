---
title: One app, two audiences
description: How one Popcorn Web application serves people in a browser and AI agents over MCP from the same Go functions, with reads as Resources and changes as Tools.
sidebar:
  order: 1
---

Most web applications grow a second front door. The pages come first, and when
somebody wants an agent to use the application, an API or an MCP server is
written beside them. From then on every feature is built twice, secured twice,
and the two drift: the agent cannot see the field the page added last month, and
the page enforces a rule the agent's path forgot.

Popcorn Web removes the second door by making the operation the unit of the
application. A read is a **Resource** and a change is a **Tool**. Each is one Go
function in its own file. The page reads Resources through `load` and posts its
forms to Tools. The MCP endpoint offers the same functions to agents, and two
plain HTTP entries, `GET /_r/<uri>` and `POST /_tool/<id>`, offer them to
scripts. There is no third implementation to keep in step, because there is no
second one.

:::note[Before you start]
These pages assume you know the [page tree](/guides/cross-layer/discovered-routing/)
and how a page posts a form with
[`server-action`](/guides/interactivity/server-actions/). The running example
is `examples/todo/popcornweb` in the repository: one page, one Resource, three
Tools.
:::

## The completeness principle

The property the design protects above all others is this one: **everything a
person can see in the browser is readable as a Resource, and every change a
person can make is a Tool.** An agent that has no screen at all, such as a CLI,
a background job, or a client that does not render MCP Apps, can then use the
whole application, not a subset somebody remembered to expose.

The framework enforces it with generation, not convention. A page's data comes
only from `load`, and a `load` calls a function of a `resources/` tree. A page's
change comes only from a form whose `server-action` names a tool from a `tools/`
tree. A route package that exports a handler-shaped function is refused by
`pw generate` with a message telling you to declare it as a tool. So a page
cannot show something that has no Resource behind it, and a person cannot do
something an agent cannot.

The principle covers the data, not the path to it. A page may still have a
registered `GET` handler for a fragment of a list or a download, as long as the
data it returns is also reachable through a Resource.

## The tree layout

An application declares its operations by where it puts files. Four trees carry
the whole surface, each listed under `[generate]` in `popcornweb.toml`:

```toml
[generate]
resources = ["resources"]
tools = ["tools"]
pages = ["pages"]
skills = ["skills"]
```

| Tree | What a file there is | What an agent sees | What a person sees |
| --- | --- | --- | --- |
| `resources/` | one read, `resources/todos/list.go` is `todos.list` | a Resource, plus a read-only tool of the same name | the data a page loads |
| `tools/` | one change, `tools/todos/add.go` is `todos.add` | a Tool | what a form does |
| `pages/` | a route, as in any page tree | nothing | the HTML |
| `skills/` | one directory per skill, holding `SKILL.md` | a skill through the MCP Skills extension | nothing |

Pages are the one tree an agent never sees. A page returns HTML and a Resource
returns structured data, so the page is a reader of Resources rather than one of
them. What an agent reads is the Resource the page was reading.

The rules for each tree are on their own pages: [Resources](/guides/mcp/resources/),
[Tools](/guides/mcp/tools/) and [Skills](/guides/mcp/skills/).

## How a request flows

Follow one change through the todo example from each side.

A person opens `/`. The page template says `load list = todos.List()`, so the
page calls the Go function `todos.List` directly, in process, with no HTTP in
between. Before it does, the Resource's `Authorize`, if it declares one, runs
against the person's session. The page renders from the result. The person
types a title and submits the form, whose `server-action="todos.add"` became a
hidden `_action` field. The page's own `POST` route binds the fields into
`AddInput` with the generated binder, applies the scope rule and `Authorize`,
calls `todos.Add`, and answers `303` back to `/`. The page renders again from a
fresh `load`, which is how the person sees the new item.

An agent connects to `/mcp`. Its `tools/list` shows `todos.list`, the read tool
twinned with the Resource, `todos.write`, which bundles `add` and `toggle`
because both are additive, and `todos.delete`, which stays alone because it is
destructive. The agent calls `todos.write` with
`{"action":"add","args":{"title":"from an agent"}}`. The same binder reads
`args` into `AddInput`, the same scope rule and `Authorize` run, and the same
`todos.Add` executes. The agent receives the structured `Todo` and the summary
`Added todo 1.` that the function wrote for it. If it then reads
`http://127.0.0.1:8082/_r/todos`, it gets the same JSON the page rendered from.

A script needs neither protocol. `GET /_r/todos` answers the Resource as JSON,
and `POST /_tool/todos.add` with `{"title":"…"}` runs the tool. Both pass the
same Origin check, scope rule and `Authorize` as `/mcp`, so a direct call can do
nothing an MCP call could not.

The person and the agent then see each other's work, because there is only one
list. `TestAgentOverMCP` in the example checks exactly that: the agent changes
the list over MCP, and the page shows the change.

## When not to use it

Some entries are not operations an agent should choose to call, and they stay
[registered](/guides/frontend/handlers/) handlers. A webhook from a payment
provider or a Git host is one: its signature and retry rules are set by the
sender, not by a tool schema. OAuth and OIDC callbacks are another, and the
framework already serves its own. A large file upload does not belong in a tool
argument, where it would be base64 in a model's context. Let a tool issue a
signed upload URL and send the bytes to storage directly. A public REST API for
other systems, described by OpenAPI, is also a registered router's job.

If an application is mostly such an API, or is a static site with no data
behind it, the Resource and Tool trees buy little. Write registered handlers,
or use a static site generator. The MCP endpoint is still served, with nothing
in it but what the trees declare.

## Where to go next

[The MCP endpoint](/guides/mcp/endpoint/) covers the origin a deployment sets
and connects a client. [Authorization](/guides/mcp/authorization/) decides who may call what,
and [Testing agents](/guides/mcp/testing/) shows how to assert what an agent
sees, beside the tests that assert what a person sees.

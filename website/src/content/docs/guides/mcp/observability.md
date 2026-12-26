---
title: Observing agents
description: Read the spans the MCP endpoint records under the OpenTelemetry MCP conventions, follow an agent's own trace through a tool call, and find the calls a model got wrong.
sidebar:
  order: 9
---

When a person reports a problem, you open the trace of their page request. When
an agent misbehaves, there is no page: there is a sequence of `tools/call`
requests a model chose, and the question is which one it chose, with what
outcome, and what the call did underneath. The MCP endpoint records one span per
request under the OpenTelemetry semantic conventions for MCP, so those questions
are answered in the same tracing backend as everything else, with attribute
names other tools already know.

:::note[Before you start]
Spans are recorded only when tracing is on. [Telemetry](/guides/architecture/telemetry/)
covers turning it on, where traces go in development, and how sampling decides
which are kept.
:::

## What one request records

Every request to `/mcp` becomes a server span named after its method. A tool call
adds the tool's name, so a model adding a todo item appears as
`tools/call todos.write`. A resource read is just `resources/read`: naming it by
its URI would make as many span names as there are rows, so the matched template
is an attribute instead.

| Attribute | Value |
| --- | --- |
| `mcp.method.name` | the method, `tools/call` |
| `mcp.protocol.version` | the revision the client spoke, `2026-07-28` |
| `jsonrpc.request.id` | the request's id |
| `network.transport`, `network.protocol.name` | `tcp` and `http` |
| `gen_ai.operation.name` | `execute_tool`, on a tool call |
| `gen_ai.tool.name` | the tool the model named, `todos.write` |
| `pw.operation.id` | the operation that ran, `todos.add` |
| `pw.resource.id` | the Resource a read matched, `todos.list` |
| `pw.surface` | `mcp` |
| `error.type` | a JSON-RPC error code, or `_OTHER` |

The last three attributes are the framework's own. `pw.operation.id` matters
most when bundling is on, because `gen_ai.tool.name` is what the model called
and that may be a bundle. The operation ID says which member ran, so you can
group calls by what actually happened rather than by the bundle's name.

Beneath the span is whatever the operation did: its SQL, its outgoing requests,
the spans its own code opens. The tool call is the parent of all of them.

## Following an agent's trace

An agent framework that traces its own work can put a W3C `traceparent` in the
request's `params._meta`. When it does, the endpoint makes that the span's
parent. The agent's trace then runs on through the tool call, its SQL, and
whatever the tool calls next, so a single trace shows the model's reasoning step
and the database query it caused.

The HTTP request that carried the call has its own trace context, from the
`traceparent` header or from the framework's HTTP span. The conventions ask for
a span link to it, and this tracer has no span links, so the endpoint records it
as `pw.transport.trace_id` and `pw.transport.span_id` instead. Search by those to
get from a slow HTTP request in a proxy's log to the MCP span it carried. When
the client sends no `_meta.traceparent`, the MCP span is simply a child of the
HTTP span, and the two attributes are absent.

## Failures a model caused

The conventions separate a failed request from a failed call, and so does the
endpoint. A protocol error, such as an unknown tool or malformed params, sets
`error.type` to the JSON-RPC code and marks the span as an error. A tool that
ran and returned an `isError` result, which is what a `pw.ToolFailure` and a
binding failure both become, sets `error.type` to the convention's generic
`_OTHER` and marks the span with the message the model was given.

So `error.type = "_OTHER"` grouped by `pw.operation.id` is the list of
operations models most often call wrongly. Arguments that fail to bind usually
mean a description or a field comment is unclear, which is a fix in the doc
comment rather than in the code.

## What is not recorded

A tool's arguments and its result are never put on a span. They are the
person's data, a model's prompt may have put anything into them, and a trace
backend is rarely held to the same access rules as the database. The bearer
token is never recorded either. If you need the content of a call to debug it,
reproduce it in a [test](/guides/mcp/testing/) rather than widening what
production traces carry.

`GET /_r/` and `POST /_tool/` are plain HTTP requests and are traced as such,
with the framework's ordinary HTTP span; the MCP attributes above belong to
`/mcp` only.

The OpenTelemetry MCP conventions are still marked Development, so an attribute
name may change in a later release when the conventions do. The framework keeps
the names in one place for that reason. Write dashboards against these names,
and check them when you upgrade.

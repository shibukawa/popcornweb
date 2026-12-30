---
title: The MCP endpoint
description: Turn on the MCP endpoint with server.mcp and server.mcp_origin, understand the Origin check it enforces, and connect Claude Code, ChatGPT or VS Code to it.
sidebar:
  order: 5
---

The `resources/` and `tools/` trees are compiled into every build, and a page
uses them whether or not any agent is connected. What makes them reachable by
agents is the MCP endpoint, and it is off until two keys name it:

```toml
# config.dev.toml
[server]
port = 8082
mcp = "/mcp"
mcp_origin = "http://127.0.0.1:8082"
```

`server.mcp` is the path the endpoint answers on. `server.mcp_origin` is the
absolute origin the deployment is reached at, scheme and host with no path. With
both set, `pw dev` prints the endpoint and the command to connect Claude Code
to it, right under the listening address:

```text
listening on http://127.0.0.1:8082
MCP endpoint http://127.0.0.1:8082/mcp
  connect: claude mcp add --transport http popcornweb http://127.0.0.1:8082/mcp
```

The name in that command is the executable's name, which is also what the
server reports as its `serverInfo`.

Leave it off for an application no agent should use, by leaving `server.mcp`
unset. Pages keep
working without it, because a page's `load` calls the Resource's function
directly and a page's form posts to the page's own route. What disappears with
the endpoint is `/mcp` and the two plain HTTP entries beside it, `GET /_r/` and
`POST /_tool/`.

## What the endpoint speaks

The endpoint implements MCP revision 2026-07-28 over Streamable HTTP. That
revision has no session and no handshake: every request is one `POST` that
carries its own protocol version and client capabilities, so the endpoint keeps
no per-client state and runs unchanged behind a load balancer or on a
serverless platform. A client's first request is usually `server/discover`,
which answers the server's name and version and what it offers: tools,
resources, and, when the application has a `skills/` tree, the
[Skills extension](/guides/mcp/skills/).

Clients of the 2025 revisions (2025-11-25, 2025-06-18 and 2025-03-26), which most
hosts in use still speak, are answered on the same endpoint. They open with an
`initialize` handshake and declare their capabilities once, there, instead of on
every request. The endpoint stays stateless all the same: it writes what the
client declared, such as support for [MCP Apps](/guides/mcp/apps/), into the
`Mcp-Session-Id` it returns, and reads it back from each later request, so any
instance of the application answers that client alike. The session ID grants
nothing. It is the client's own declaration, and a client that alters it only
changes what it is shown. Nothing needs configuring for either kind of client.

From there the endpoint answers `tools/list` and `tools/call`,
`resources/list`, `resources/templates/list` and `resources/read`. Every listing
is filtered by who is asking, so it is marked private to that caller with a TTL
of zero. The one exception is a `Public` Resource's read, which is marked public.
How operations become the tools in `tools/list` is `server.mcp_bundle`, covered
under [Tools](/guides/mcp/tools/#risk-tiers-and-bundling).

## Why the origin is required

`server.mcp_origin` cannot be left unset once `server.mcp` is, and the
framework never guesses it from the request. It does two jobs.

Resource URIs are built from it. A Resource's URI is
`<mcp_origin>/_r/<template>`, such as `http://127.0.0.1:8082/_r/todos`, and an
MCP resource URI is only meaningful as an absolute one. Because the same URI is
also a URL that `GET` answers, `https://` in a resource URI keeps its promise
that the client can fetch it directly. With `server.openapi` set, the OpenAPI
document describes these entries too, every Resource under `GET /_r/` and every
Tool a model may call under `POST /_tool/`, beside the handlers.

It is also the one browser `Origin` the endpoint admits. A request whose
`Origin` header names any other origin is refused with `403` before the protocol
sees it. The protocol requires this, as the defense against DNS rebinding:
without it, a page on any site could make a visitor's browser call tools on a
server running on the visitor's own machine. A request with no `Origin` at all,
which is what a CLI or a host calling from its own servers sends, is passed on,
since who may call what is the job of [authorization](/guides/mcp/authorization/),
not of this check. An origin taken from the request's own `Host` header would
admit exactly the caller the check exists to refuse, which is why you have to
write it down.

The origin must be `https`, except for `localhost` and loopback addresses during
development. The endpoint is excluded from the CSRF check automatically,
because an MCP client holds no session cookie to bind a token to.

## Connecting a client

**Claude Code** takes the command `pw dev` printed:

```sh
claude mcp add --transport http todo http://127.0.0.1:8082/mcp
```

The first argument is the name the tools appear under in Claude Code, and it can
be anything. Claude Code runs on your machine, so it reaches a loopback address,
and the endpoint is ready to use as soon as `pw dev` is.

**ChatGPT** connects to remote MCP servers from OpenAI's side, not from your
machine, so it cannot reach `127.0.0.1`. Give it a deployment, or a tunnel that
puts your development server behind a public `https` address, and set
`server.mcp_origin` to that public origin so the Origin check and the resource
URIs agree with what ChatGPT uses. Add the endpoint's URL where ChatGPT's
settings let you add a connector or an MCP server. The exact screens change, so
follow OpenAI's current instructions for that step.

**VS Code** adds MCP servers through its MCP configuration. Add one whose
transport is HTTP and whose URL is the endpoint's, `http://127.0.0.1:8082/mcp`
in development. VS Code runs locally, so a loopback address works. It enforces
a limit on the tools it sends with one request across every server it has
connected, which is one more reason to keep the default bundling.

A client that needs to sign in follows the 401 the endpoint sends once an
authorization server is configured. Nothing about connecting changes; the
client opens a browser for the person to sign in and consent. See
[Authorization](/guides/mcp/authorization/).

## Pitfalls

**`localhost` against `127.0.0.1`.** They are different origins. If the
configuration says `http://127.0.0.1:8082` and a page's script fetches
`/_r/todos` from `http://localhost:8082`, its `Origin` does not match and it
gets `403`. Open the site at the origin you configured.

**A proxy in front.** Behind a reverse proxy or a tunnel, `server.mcp_origin`
is the origin clients use, not the address the process listens on.

**A path inside `/_r/`.** `server.mcp` may not sit inside `/_r/`, the
framework's Resource namespace, and startup refuses it.

All four `server.mcp*` keys are listed in the
[`[server]` reference](/reference/configuration/#server).

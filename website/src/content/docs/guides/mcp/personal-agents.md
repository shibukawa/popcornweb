---
title: Personal agents
description: Publish the Personal Agent Protocol's discovery document, so an agent working for one person can find the site's APIs, its sign-in, and what each OAuth scope lets it do.
sidebar:
  order: 10
---

An agent that works for one person, such as an assistant that books and buys on
their behalf, meets many sites it has never seen. Before it can do anything it
has to learn who the site is, which APIs it offers, where the person signs in,
and what each permission it might ask for would allow. The
[Personal Agent Protocol](https://personalagentprotocol.org/docs/1.0/spec)
("Poppy") is how a site tells it: one document at
`/.well-known/poppy.json`.

Poppy defines no API of its own. It points the agent at the APIs the site
already has, an MCP server and an OpenAPI document, so a Popcorn Web application
supports it by describing what it is. One setting does that.

:::note[Before you start]
This page assumes the [MCP endpoint](/guides/mcp/endpoint/) is on, which needs
`server.mcp_origin`, and that you know
[Authorization](/guides/mcp/authorization/) if the site signs people in.
:::

## Publishing the document

```toml
# config.prod.toml
[server]
mcp = "/mcp"
mcp_origin = "https://shop.example.com"
openapi = "/openapi.json"
poppy = true
poppy_name = "Example Shop"
poppy_logo_uri = "https://shop.example.com/logo.png"
```

`https://shop.example.com/.well-known/poppy.json` then answers with the
organization and its domain, taken from `mcp_origin`, the MCP endpoint and the
OpenAPI document as the site's APIs, and, when the site signs people in, the
authorization server and every OAuth scope its operations declare. The document
is public and served above any guard, because an agent reads it before it holds
a credential.

## What each scope is said to allow

For every scope, Poppy wants a description and two hints an agent shows a person
before asking for it: whether the scope `changes` anything (`none`,
`reversible` or `irreversible`), and whether it reaches `personal_data`. These
are derived from the operations, not written by hand, so they cannot drift from
what the code does:

- a scope that only Resources and read-only Tools need changes `none`;
- a scope a destructive Tool needs is `irreversible`, which is the default
  `Effect`, so a tool that deletes or charges is reported as such;
- any other scope is `reversible`.

The description names the scope's operations by their titles: "Lets an agent
read your orders; track an order." Personal data is the one thing the framework
cannot see, so an operation says it with `PersonalData`:

```go
// resources/orders/list.go (excerpt)
var ListOptions = pw.ResourceOptions{Title: "Your orders", Scope: "orders:read", PersonalData: true}
```

A scope is reported as reaching personal data when any operation in it says so.
Mark every operation that shows or changes a person's own account, contact
details, orders or messages. An agent tells the person what they are about to
grant from this, and a missing mark understates it.

## Sign-in

When `server.mcp_authorization_servers` names an issuer, the document names it,
and `/.well-known/oauth-protected-resource` describes the domain itself as a
protected resource with that issuer, which is where an agent looks first. The MCP
endpoint keeps its own metadata beneath that path. With the built-in
[authorization server](/guides/mcp/authorization/), the issuer's metadata lists
the site's origin and its MCP endpoint in `protected_resources`, which Poppy
checks before it trusts the document.

Without an issuer the document offers no sign-in, and the domain's metadata
answers 404, which Poppy reads as exactly that. Signed-out operations are still
described.

## What is not covered yet

The document is the first part of Poppy. A Popcorn Web application does not yet
verify Poppy's signed session header, which identifies an agent's signed-out
activity, nor offer its approval flow, its shared browser sessions or
conversations with a site's own agent. The built-in authorization server already
offers what Poppy's sign-in needs: PKCE, Client ID Metadata Documents, client
assertions signed with ES256 or PS384, the `iss` parameter, revocation, and the
device grant for an agent the person is not in front of.

## When not to use it

Leave `poppy` off for a site that no person's agent should act on, such as an
internal tool behind a VPN, and for one whose API is meant only for your own
clients. The document advertises the APIs to any agent that asks. Their
authorization still applies, but a site that does not want to be found by agents
has no reason to publish it.

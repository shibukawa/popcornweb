---
title: Personal agents
description: Every application publishes the Personal Agent Protocol's discovery document, so an agent working for one person can find the site's MCP endpoint, its sign-in, and what each OAuth scope lets it do.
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

Poppy defines no API of its own. It points the agent at the API the site
already has, and every Popcorn Web application already has one: the
[MCP endpoint](/guides/mcp/endpoint/), which is always served. People and agents
are both first-class users, so the document is always published too, and what is
left to you is saying who the site is.

:::note[Before you start]
This page assumes you know the [MCP endpoint](/guides/mcp/endpoint/) and its
`server.origin`, and [Authorization](/guides/mcp/authorization/) if the site
signs people in.
:::

## Publishing the document

```toml
# config.prod.toml
[server]
origin = "https://shop.example.com"

[poppy]
name = "Example Shop"
logo_uri = "https://shop.example.com/logo.png"
```

`https://shop.example.com/.well-known/poppy.json` answers with the
organization and its domain, taken from `server.origin`, the MCP endpoint as the
site's API, and, when the site signs people in, the authorization server and
every OAuth scope its operations declare. The document is public and served
above any guard, because an agent reads it before it holds a credential.

`poppy.name` is what an agent shows the person as the organization. Left empty,
the application's name is used, and `pw check` notes it as
[PW0441](/appendix/diagnostics/#pw0441-poppyname-is-unset-so-agents-are-shown-the-applications-name). `poppy.logo_uri` must be an https URL.

The document lists the MCP endpoint, and only that, under `apis`. The
application is built from Resources and Tools, and the MCP endpoint describes
every one of them, so it is the one description an agent needs.
`server.openapi` still publishes an OpenAPI document of the handlers,
`GET /_r/` and `POST /_tool/` for other clients, but agents are not pointed at
it: an agent that read both would spend its context on the same operations
twice.

The domain must be https. When `server.origin` is plain http on a host other
than localhost, or on localhost outside development, the document is not
published and the startup log says so; the application still starts. The MCP
endpoint already refuses such an origin outside localhost, so in practice this
only affects development.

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

An operation that needs sign-in and names no scope is in none of these
descriptions, yet any token for the site may call it, whatever scopes the person
granted. The consent page says so in a line of its own, the startup log lists
such operations when sign-in is on, and `pw check` reports
them as [PW0439](/appendix/diagnostics/#pw0439-operations-that-need-sign-in-name-no-scope).
Give every operation that names an `Authorize` a `Scope`, so what an agent is
granted is what the person was shown. An operation with neither is open to
anyone by design — a Resource read without signing in that is not `Public` only
because its answer differs per caller, say — and is not reported.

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

## Signed-out sessions

An agent sends a `Poppy-Session` header with every request to the site's APIs: a
JWT, signed for that one request, naming the agent, a session and a user ID the
agent assigned for this site. The authentication plugin verifies it: the delegation against the keys the agent publishes in its client
metadata, the JWT against the key it delegates, and the claims against the site
and the request. A header that does not verify is answered `400` with
`invalid_session`, or `version_unsupported` for a missing or incompatible
`Poppy-Version`. The agent is told only that, and the log records why, with the
`Poppy-Version` and `Poppy-Extensions` it sent: a wrong `aud`, an `htu` that is
not this URL, a delegation the agent's keys do not verify. That record is where
to start when an agent cannot connect.

A request that carries `Poppy-Session` is not checked for a CSRF token. The
header is one a page cannot make a browser send to another site, and the session
inside it is signed for that one request, so it does the job the token does for a
form.

A verified session identifies the agent's user without signing anyone in. The
caller is pseudonymous: `pwruntime.IdentityOf(ctx)` is
`pwruntime.IdentityPseudonymous`, it holds no scope, and anything that needs
sign-in still asks for it. What the session gives is a stable key,
`pwruntime.RequestAuthentication(ctx).Pseudonym`, so state such as a cart or a
draft can follow the agent's user before they sign in:

```go
// tools/cart/add.go (excerpt)
func Add(ctx context.Context, in AddInput) (Cart, error) {
	owner := pwruntime.RequestAuthentication(ctx).Pseudonym
	if owner == "" {
		return Cart{}, pw.ToolFailure("a cart needs a signed-out session or an account")
	}
	return carts.Add(ctx, owner, in.ItemID)
}
```

Keep the pseudonym to signed-out state. It is the agent's choice of identifier,
scoped to that agent, so two agents working for one person have two of them,
and nothing about the person can be read from it.

## Asking the person to approve

An agent may act while the person is elsewhere. For an operation that should
not happen without them, such as a refund or a cancellation, mark the tool:

```go
// tools/orders/cancel.go (excerpt)
var CancelOptions = pw.ToolOptions{Title: "Cancel an order", Approval: true}
```

An agent that calls it through a Personal Agent Protocol session is refused, the
first time, with what the call would do: an operation with the tool's title as
its summary, the exact arguments as its terms, and ten minutes to approve it. The
agent shows the person, and calls again with their approval, in `_meta` on MCP or
in the `Poppy-Approval` header on `POST /_tool/`. The site checks that the
approval is for those arguments, from the same agent and user, and still valid,
and then runs the tool at most once. A repeat gets the first outcome, and a call
that is not what was approved is refused with a new revision, never run. The
operations are kept in the authentication plugin's state backend, so an approval
may come back to any instance.

`poppy.json` declares the Operations extension when any tool asks for approval,
and an agent that does not declare it in `Poppy-Extensions` is refused with
`extension_required`. Every other caller is asked too, by the site rather than
by the agent: a browser of the person's own is shown the site's confirmation
page, and an MCP client is sent the question or the page, as
[Tools](/guides/mcp/tools/#asking-the-person-before-a-change) describes. A
browser the agent joined to its Session is asked through the agent, as the next
sections describe. A tool that asks with `pw.Confirm` instead of declaring
`Approval` is asked of a Personal Agent Protocol agent the same way as of any
other caller, not through the Operations extension.

## Sharing the person's browser

Some things are easier in the site's own pages than through its API, and an
agent may open them in a browser it controls. When the
authentication plugin keeps sessions, the agent can join that browser to its
Session, so the website treats it as the agent's user rather than as a stranger.
`poppy.json` then names `web.browser_session_endpoint`, which is
`/_poppy/browser-session`, and the join takes three requests: the browser loads
that page, which carries a one-time code and sets a one-minute cookie; the agent
authorizes the code from its own side; the browser submits the page's form. The
code must match the cookie, have been authorized, and not have been used, so a
code read off the page is no use in another browser.

A join without an access token leaves the browser signed out, with the Session's
pseudonym, and keeps whatever login the browser already had. A join with a token
signs the browser in to the token's account, which needs the
`poppy:browser-sign-in` scope. The built-in authorization server offers that
scope wherever the website joins browsers. A website session holds every scope, so a
browser signed in this way can do anything the person can there. The document
says so with `web.unscoped`, and the consent page says it in words.

Nothing in your pages has to change. A joined browser's requests carry the
Session as `pwruntime.RequestAuthentication(ctx).Poppy`, with `Browser` set, and
its pseudonym as for the agent's own requests. The join lasts at most as long as
the delegation behind the Session, and ends with the browser's session, for
example when the person signs out.

## Approving on the website

A form in a joined browser that posts to a tool marked `Approval` is asked for
approval too, but the approval never passes through the browser. The post is
answered `403` with a `Poppy-Operation` header naming the Session and a
reference, and your error page shows the message that the action is waiting in
the person's agent. The agent sends the reference to the operations endpoint,
`/_poppy/operations`, gets the operation, shows it to the person, and sends
their approval back. It then has the browser submit the same form again, and
the site performs the action once, as it would for the agent's own call.

The site recognizes the repeat by what it asks for: the same tool, the same
arguments, from the same agent and user. A form submitted with other values is
a new operation. Mark the controls that perform such a step with
`data-poppy-user-step="interaction"`, or the form with `"submission"`, and the
agent leaves activating them to the person (the browser-control extension,
which `poppy.json` declares). The marks are advice to the agent; the approval is
what the site enforces.

## What is not covered yet

A Popcorn Web application does not yet offer conversations with a site's own
agent, and it does not end a joined browser when the person disconnects the
agent elsewhere; the browser leaves the Session when its delegation ends or its
session does. The built-in authorization server already offers what Poppy's
sign-in needs: PKCE, Client ID Metadata Documents, client assertions signed with
ES256 or PS384, the `iss` parameter, revocation, and the device grant for an
agent the person is not in front of.

## When not to rely on it

There is no setting that withdraws the document, and it is not the thing to
reach for when agents should not act on a site. Every site is reachable by
agents the same way it is reachable by people: an internal tool behind a VPN is
as closed to an outside agent as it is to an outside browser, and a site whose
pages anyone may read is as readable through MCP. What an agent may do is
governed by what governs a person: which operations need sign-in, the scopes
they name, and the approval a tool marked `Approval` asks for. Set those, and the
document only describes them.

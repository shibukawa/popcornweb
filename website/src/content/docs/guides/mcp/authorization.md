---
title: Authorization
description: Decide who may call what on every entry with one scope rule and Authorize, make the MCP endpoint an OAuth protected resource, and run the built-in authorization server.
sidebar:
  order: 6
---

An agent acting for a person needs two answers before it touches anything: who
it is acting for, and how much of that person's power it was given. Popcorn Web
answers both once, below every surface. The same rule decides a `tools/call`, a
`resources/read`, a `GET /_r/`, a `POST /_tool/`, a page's form and a page's
`load`, so no entry is weaker than the others.

:::note[Before you start]
People sign in to the deployment through `[auth]`, as described in
[Authentication](/guides/backend/authentication/). An MCP client acts as one of
those people, so the login has to exist before an agent can borrow it.
:::

## The one scope rule

An operation may declare a `Scope` in its options. Whether a caller holds that
scope depends only on how the caller is authenticated:

- **A bearer token holds exactly the scopes it was granted.** Scopes are how a
  person limits what an agent acting for them may do.
- **A person's own session holds every scope**, because nobody delegated
  anything. A person clicking a button in their own browser is not limited by
  what they would grant an agent.
- **An anonymous caller holds none**, so an operation with a scope is never
  reachable without signing in.

An operation with no scope is not limited by this rule. The rule is the same on
an endpoint with no authorization server configured, where it still keeps
scoped operations away from anonymous callers.

A scope is therefore a statement about delegation, not a role. `Scope:
"users:write"` says an agent needs the person's permission to retire users; it
does not say the person is allowed to. That is what `Authorize` is for.

### Why a refusal says what would lift it

Every entry also tells a refused caller what to do next, and it decides that by
one rule. A caller with no account who is refused, because the operation needs a
scope or because its `Authorize` returned `pw.Unauthorized()`, is asked to sign
in: a page answers with the site's `401` page, and `GET /_r/` and `POST /_tool/`
answer `401`. A page that is nothing without an account declares
`pw.SignInRequired` and answers the same `401` with its own title and a sign-in
link before it loads anything; a page that must send some people elsewhere
does it with an `Authorize` that returns `pw.SeeOther`.
A signed-in caller whose token lacks the scope gets `403 insufficient_scope`,
which names the scope to ask for. Any other refusal is final, and answers with
what `Authorize` returned. A caller with no account counts the same whether
nothing is known about them or they carry a session that names no account, such
as a Personal Agent Protocol session: neither holds a scope.

## `Authorize` on every entry

`Authorize` is a `func(context.Context) error` in a Tool's or a Resource's
options. It runs before the arguments are bound, on every entry that reaches the
operation: for a Tool, `tools/call`, a page's form and `POST /_tool/`; for a
Resource, `resources/read`, its twin tool, `GET /_r/` and a page's `load`. The
auction example makes every operation require a signed-in account:

```go
// internal/viewer/viewer.go
package viewer

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// SignedIn refuses an anonymous caller with 401.
func SignedIn(ctx context.Context) error {
	_, err := Account(ctx)
	return err
}

// Account returns the account ID of the request's caller, or 401. It is
// read from the recorded authentication rather than from the session, so
// it answers for a person signed in through the browser and for an agent
// holding a token alike.
func Account(ctx context.Context) (string, error) {
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated || caller.Subject == "" {
		return "", pw.Unauthorized()
	}
	return caller.Subject, nil
}
```

```go
// resources/rooms/get.go
var GetOptions = pw.ResourceOptions{Title: "Auction room", Authorize: viewer.SignedIn}
```

On HTTP entries the error is the answer: `pw.Unauthorized()` is a `401`,
`pw.Forbidden()` a `403`, and any other error a `403`. An MCP caller it refuses
is not shown the operation in any listing, and calling it by name anyway is
answered without revealing more.

Why the declaration on the operation rather than on the page: a page's
[`Access`](/guides/cross-layer/discovered-routing/#who-a-page-is-drawn-for)
decides who the page is drawn for, and `[auth] protection.include` guards the
paths of hand-written handlers, but both cover only what a browser opens. MCP,
`/_r/` and `/_tool/` reach the same functions without opening any page, so a
rule written only on the page or the path is a rule those entries skip. The two
meet on a page declared `pw.SignInOptional`: a load written `load viewer? = ...`
of a Resource whose `Authorize` answers `401` to a caller with no account is
absent there rather than a failure, so the page draws its signed-out version.

Keep `Authorize` for rules about the caller: signed in, an administrator, a
member of the organization. **A rule about the record stays inside the
function**, which is the only place that has the record. "Only the room's host
may close it" is `rooms.close` reading the room and returning a
`pw.ToolFailure` when the caller is not its host. An ID from a form or from a
model's arguments is something the caller chose, so it earns no trust either
way.

## Making the endpoint a protected resource

Without `server.mcp_authorization_servers`, the endpoint takes whatever the
deployment's authentication recorded, which is usually the browser session, and
otherwise serves the caller anonymously. That suits an open site and local
development.
Naming an authorization server makes it an OAuth 2.1 protected resource, as the
MCP authorization spec describes:

```toml
[server]
origin = "https://app.example.com"
mcp_authorization_servers = ["https://app.example.com"]
```

Then a request with no authentication, `tools/list` included, gets `401` with a
`WWW-Authenticate` challenge pointing at the endpoint's RFC 9728 metadata and
listing every scope the operations declare, so a client can ask for all of them
at once. The metadata is served at
`/.well-known/oauth-protected-resource/mcp`, above any guard, because a client
reads it before it holds a credential. It names the authorization servers, and
the client goes there to sign the person in. An authenticated call to an
operation whose scope the token lacks gets `403 insufficient_scope` naming that
scope, which is the spec's step-up: the client asks the person for that scope
and retries.

A token must be issued for this endpoint. Its audience must be the endpoint's
URL, `https://app.example.com/mcp`, and the endpoint checks that itself, beside
whatever verifies the token, so a token a client obtained for another service is
refused even if a setting is wrong. Issuers must be `https`, with plain `http`
to loopback allowed only in development.

The issuer can be an external one, whose tokens `[auth.jwt]` verifies, or the
deployment itself, with the built-in server below. Choose the built-in server
when people already sign in to this deployment, because the person who connects
an agent is then the same account as the person in the browser, with no other
system to run. Choose an external issuer when the organization's identity
provider already issues tokens for this resource.

### Signing in only when it is needed

A protected endpoint asks for sign-in before the first request. For a site whose
browsing is open, that is more than it asks of a person in a browser, who reads
first and signs in when they want to act. `server.mcp_anonymous` gives agents the
same arrangement:

```toml
[server]
mcp_authorization_servers = ["https://app.example.com"]
mcp_anonymous = true
```

An agent then connects and lists tools without signing in. What needs no sign-in
runs for it: an operation with no scope whose `Authorize` admits it, and a
`Public` Resource. What signing in would allow is still listed, with a
`securitySchemes` hint of `oauth2` and its scope, so the model can call it, and
calling it is answered `401` with the challenge for that one scope. The host
signs the person in then, and repeats the call. A page shown in an
[MCP App](/guides/mcp/apps/) that needs a signed-in person asks the same way, rather
than showing the site's login inside the chat. Anything signing in would not
allow stays unlisted and answers as not found, as before.

Leave it off when nothing on the site is meant for someone who has not signed in,
because then an earlier challenge costs nothing and says so up front.

## The built-in authorization server

`[auth.server]` makes the deployment its own authorization server. It issues
access tokens to MCP clients for the people who sign in through the
deployment's login methods, and verifies them with its own key beside the
browser sessions:

```toml
[auth]
enabled = true
mode = "oidc_only"

[auth.server]
enabled = true
issuer = "https://app.example.com"
resources = ["https://app.example.com/mcp"]
# signing_key comes from AUTH_SERVER_SIGNING_KEY outside development.
```

With `server.mcp_authorization_servers = ["https://app.example.com"]` the
endpoint points clients here. A person connecting an agent signs in as usual,
sees a consent page naming the client's host, and the client receives tokens.
The flow is the one MCP specifies, and the server's choices are the strict ones.

**Clients register by URL.** A client's ID is the `https` URL of its Client ID
Metadata Document, which names it and its redirect URIs. Nothing is registered
ahead of time. Fetching a URL a caller chose is a server-side request forgery
risk, so the fetch refuses private, loopback and link-local addresses, checks
the address at dial time so DNS rebinding cannot swap it, follows no redirect,
and bounds the time and size. The consent page shows the client ID's host rather
than a name the client chose for itself.

**A host that cannot publish one may register itself, if you allow it.** Some
MCP hosts still expect Dynamic Client Registration (RFC 7591), posting their
metadata to the server and receiving a client ID. `auth.server.dynamic_registration = true`
opens `/oauth/register` for them and names it in the metadata. Turn it on when a
host you need refuses to connect without it, and leave it off otherwise, because
anyone may register and a registered client proves nothing about itself. Only
public clients register, and PKCE protects their codes. The consent page names
the host the client returns the person to, says that its name is not verified,
and shows the name only as the client's claim. A registration lives a day until
a person approves the client, then a year, so registrations nobody uses do not
accumulate, and registrations from every address together are limited per minute.

**PKCE with S256 is required** on every authorization request. A client that
authenticates with `private_key_jwt` may sign its assertion with RS256, ES256 or
PS384.

**A client with no browser uses the device grant.** An agent running on a
server, or anywhere the person is not, asks `/oauth/device_authorization` for a
code, shows it to the person, and polls the token endpoint. The person opens
`/oauth/device`, signs in if they have not, enters the code and approves the same
consent they would see in a browser flow. The code works once, for ten minutes.

**Tokens are short and refresh rotates.** Access tokens are RS256 JWTs of type
`at+jwt`, ten minutes by default and at most an hour. A refresh token is rotated
on every use, and presenting a rotated one again revokes the whole chain, its
access tokens included, because only a stolen copy would be replayed.
`/oauth/revoke` ends a grant when given a refresh token, or one access token
when given that.

**Key rotation takes three deployments**, so no token and no cached JWKS is left
without its key. Publish the new key in `verification_keys` and wait for clients
to refetch the JWKS. Make it `signing_key` and move the old one to
`verification_keys`, as its public half. Remove the old key once
`access_token_ttl` has passed.

**The server limits itself.** Its endpoints are answered before the
deployment's own rate limiter sees them, so it counts for itself:
`requests_per_minute` per address across authorize, token and revoke, and a
fixed ceiling on uncached client-metadata fetches for the whole process. The
limit has no off position, because every anonymous `/oauth/authorize` makes the
server fetch a URL the caller chose.

A client whose metadata declares `token_endpoint_auth_method = "private_key_jwt"`
and publishes its keys signs a client assertion at the token endpoint instead of
sending only its ID, and is held to that for every grant.

### Enterprise-managed authorization

`[auth.server.id_jag]` lets the server redeem an identity assertion (ID-JAG)
from the organization's identity provider for an access token, with no consent
page. The person signed in to the IdP, and the client asked the IdP for an
assertion naming this server, so connecting an agent is governed by the
organization's policy rather than by one click per server.

```toml
[auth.server.id_jag]
issuer = "https://idp.example.com"
tenant = "example-org"
admission = "existing"
```

The client must authenticate with `private_key_jwt`, because an assertion alone
is a bearer credential anyone who saw it could redeem. Set `tenant` for a
multi-tenant IdP, or every other organization on it is trusted too. `admission`
maps the IdP's people to accounts exactly as a login does. No refresh token is
issued; the client presents a fresh assertion instead.

## Unverified tokens under `pw dev`

Walking the whole flow to test one tool with `curl` is slow. Under `pw dev`, from
a loopback address, the built-in server admits a bearer token without verifying
its signature, issuer, type or times, and logs a warning each time it does. Four
locks hold this to a developer's machine: the binary must be a `pw dev` build,
the environment must be development, the request must come from loopback, and
`auth.server.dev.verify_tokens` must be left `false`. A binary built any other
way verifies always.

Only verification is skipped. The token's audience must still be one of
`auth.server.resources`, and the account gate still runs, so a hand-written
token is shaped like a real one and a suspended account is still refused. Set
`auth.server.dev.verify_tokens = true` when you want development to behave as
production does.

## When not to use it

Leave `server.mcp_authorization_servers` unset when every operation is safe for
whoever reaches it: a public catalogue whose Resources are all `Public`, or a
development server only you can reach. Declare no `Scope` on an operation an
agent never needs a person's permission for, because a scope nobody grants is a
tool nobody can call.

Every key, with its default, is in the configuration reference under
[`[server]`](/reference/configuration/#server),
[`[auth.server]`](/reference/configuration/#authserver) and
[`[auth.server.id_jag]`](/reference/configuration/#authserverid_jag).

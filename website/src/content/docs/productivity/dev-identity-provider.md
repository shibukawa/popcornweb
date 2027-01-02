---
title: Development Identity Provider
description: Sign in through a real OIDC flow before a real provider exists, with a roster of users you pick from.
sidebar:
  order: 3
---

[`pw dev`](/pw/project/dev/) can run a local OpenID Provider so an OIDC login
works before any real identity provider exists. It signs you in by letting you
pick a user from a list — no password is checked, which is why it never runs
outside development.

![the development identity provider offering Administrator and Member accounts and warning that no password is checked](../../../assets/screenshots/tutorial-login.png)

```toml
[dev.idp]
enabled = true
# config = "devidp.toml"   # roster file, relative to the project
# port = 0                 # 0 reserves an available loopback port
```

The provider listens on that loopback port, but browsers never go there. The
application serves it on its own origin at `/_pw/idp`, so the issuer is
`http://localhost:<server.port>/_pw/idp` — or `server.origin` plus `/_pw/idp`
when the origin is set — and a login stays on one host and one port.

The roster lists the selectable users and the claims each one receives:

```toml
[users.admin]
display_name = "Administrator"
extra_scopes = ["admin"]
[users.admin.claims]
email = "admin@example.com"
role = "admin"

[users.guest]
display_name = "Guest User"
[users.guest.claims]
email = "guest@example.com"
```

No client registration or issuer copying is needed. `pw dev` creates an
ephemeral client for the run and passes the application

- `AUTH_OIDC_ISSUER`, the same-origin issuer above
- `AUTH_OIDC_CLIENT_ID`
- `AUTH_OIDC_CLIENT_SECRET`
- `PW_DEV_IDP_UPSTREAM`, the loopback listener

as environment variables. Only the build `pw dev` runs, and only in a
development environment, forwards `/_pw/idp/*` to `PW_DEV_IDP_UPSTREAM`; the
forwarding sits in front of CSRF and sessions, and the application's own
discovery, token, and JWKS calls go straight to the listener rather than out
and back in. Because environment values outrank TOML, no provider
credential needs to enter a committed config file. Values you exported yourself
are preserved, while the generated client secret changes per run and is never
printed.

Editing the roster reloads it in place: the issuer and the credentials the
running application already holds stay valid, so no restart is needed.

## Signing in through a tunnel

A browser on another machine — an AI agent's cloud browser is the usual case,
and it can often reach nothing but port 443 — signs in through the same tunnel
that serves the application. Set `server.origin` to the tunnel URL and forward
only the application's port:

```toml
[server]
origin = "https://dev.example.ts.net"
```

With Tailscale Funnel or cloudflared pointed at `server.port`, the issuer becomes
`https://dev.example.ts.net/_pw/idp`. The ephemeral client accepts callbacks on
loopback and on the application's origin, so `devidp.toml` needs no extra fixed
client for this, and the account ID built from issuer and subject does not
change with the provider's port.

The provider still checks no password. Anyone who can reach the tunnel URL can
sign in as any user on the roster, so open the tunnel for the session that needs
it and close it when you are done. For sharing with people rather than an agent
you are driving, use a staging deployment with a real provider instead.

The provider implements Authorization Code with mandatory S256 PKCE and RFC
8628 Device Authorization, as well as discovery, JWKS, RS256 ID Tokens,
UserInfo, and RP-initiated logout. A device-only public client can be added to
the same roster without embedding a client secret:

```toml
[clients.sensor]
grants = ["device_code"]
valid_scopes = ["telemetry"]
```

The device receives a user code and verification URI, then polls while the
developer approves or denies the request in a browser and selects a roster
user. Refresh tokens, the Client Credentials Grant, and consent screens are
deliberately absent. Client Credentials is for a client acting on its own
behalf, without an end-user, so it is not a substitute for Device Authorization.
`pw build` refuses to build an application that imports the provider. See
[`contrib/devidp`](https://github.com/shibukawa/popcornweb/tree/main/contrib/devidp).

For tests, `testutil.WithIdentityProvider` starts the same provider and
`WithLoginUser` pre-selects the subject, so a login completes without a browser.
See [Testing](/productivity/testing/).

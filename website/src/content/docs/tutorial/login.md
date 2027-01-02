---
title: 3. Signing in
description: Add a login, give every account a list of its own, and let Claude Code act for one of those accounts through OAuth.
sidebar:
  order: 3
---

One table and one list, and everyone sees all of it: every person who opens the
page and every agent that connects. Giving each person their own memos needs an
answer to a question the application cannot ask yet: who is this?

There are two kinds of caller to answer it for. A person signs in through a
browser and carries a session. An agent such as Claude Code acts *for* a person,
and carries an access token that person granted it. Popcorn Web serves the login
routes and the OAuth authorization server itself, and one `[auth]` section
covers both callers. What is left for the application is a column, a filter,
and a decision about what requires a signed-in caller. That is this chapter,
which takes about forty minutes including the wizard.

:::note[Where this starts]
From chapter 2: memos in a table, `queries/memos.pw.sql` with `ListMemos` and
`CreateMemo`, the Resource `resources/memos/list.go`, the Tool
`tools/memos/add.go`, the page `pages/page.pw.html`, and the MCP endpoint every
application serves at `/mcp`.
:::

:::caution[Scope]
This chapter covers **sessions, login, and an agent's access token**. It does
not cover choosing an authentication method, password storage, or passkeys.
Those belong to [Authentication](/guides/backend/authentication/), and the
agent side in full to [Authorization](/guides/mcp/authorization/).
:::

## 1. Install the capability

Stop `pw dev`, then run:

```sh
pw add auth
```

The wizard asks three things. Choose `auth`, then `OIDC`, then the **local
emulator** when it asks for the OIDC provider. The review screen lists what will
be written before anything is:

```
  Review
    Capability     auth
    Login          OIDC
    OIDC provider  Local emulator

    create  devidp.toml
    create  handlers/accounts.go
    create  migrations/00003_init_popcornweb_session.sql
    create  migrations/00004_init_popcornweb_auth.sql
    append  config.dev.toml
    append  config.prod.toml
    append  popcornweb.toml
    edit    cmd/memoapp/main.go
    then    pw migrate up
```

`devidp.toml` lists the development users, `Administrator` and `Member`.
`pw dev` serves them from a local OpenID Provider that checks no password, which
is why it never runs outside development.

### What the login stores

A login puts two different things on the server.

**A session says who is signed in.** It is the record behind the opaque token
the browser carries, which is what makes it revocable from the server.
`session.backend` in `config.dev.toml` is still `dev-volatile`, as `pw init`
wrote it, so in development the records live in the process and a restart signs
you out. `00003_init_popcornweb_session.sql` creates the table that the `rdb`
backend uses once you switch to it.

**A ceremony record covers one login in progress.** It correlates the round trip
out to the provider and back, and it is used once. `00004_init_popcornweb_auth.sql`
creates its table and the other tables the auth plugin owns, including the
revocation records the authorization server in section 6 checks.

![auth runs once at sign-in, takes the browser out to an external IdP and back, and hands session an account ID; session carries it on every request after that. Below auth sit the external IdP and authstate; below session sits sessionstore](../../../assets/diagrams/auth-and-session.svg)

**What puts a store into the binary is the import**, not the configuration
key. That is what "storage is opt-in" means: an application links the backend it
configured and no other. That is the `edit cmd/memoapp/main.go` line. Accept the
screen and the file becomes this:

```go
// cmd/memoapp/main.go
package main

import (
	"context"
	"log"

	"github.com/shibukawa/popcornweb/pw"

	"memoapp/handlers" // new: where RegisterAccounts lives
	"memoapp/pages"

	// Registers the engine the configured DSN names.
	_ "github.com/shibukawa/popcornweb/database/sqlite"
	// session.backend = "rdb" is served by this import; storage is opt-in.
	_ "github.com/shibukawa/popcornweb/sessionstore/sqlite"

	// new: holds the single-use login records
	_ "github.com/shibukawa/popcornweb/authstate/sqlite"
)

func main() {
	// new: installed before Run, because the framework calls it while it
	// serves a login.
	handlers.RegisterAccounts()
	// Names the API document served at server.openapi_path and shown by the
	// reference UI at /docs. Without it both fall back to "Application API".
	if err := pw.SetOpenAPIInfo(pw.OpenAPIInfo{Title: "memoapp", Version: "0.1.0"}); err != nil {
		log.Fatal(err)
	}

	mux := pw.NewServeMux()
	pages.Register(mux)
	if err := pw.Run(context.Background(), mux); err != nil {
		log.Fatal(err)
	}
}
```

`main.go` belongs to the application, so a command should not edit it quietly.
The review screen names the file before anything is written, and the edit is
spliced in at a position the parser found. The rest of the file is copied
through unchanged.

`RegisterAccounts` lives in the `handlers/accounts.go` the wizard just wrote. It
is one line, `auth.SetAccountResolver(resolveAccount)`. The framework verifies
an identity with the provider and then asks `resolveAccount` which local account
it belongs to. The starter version derives one from the identity itself, so the
project can log in before it owns an account table. `handlers/` holds no route
here. It is a package for the account seam, and nothing in it serves a page.

## 2. Decide what needs a signed-in caller

`pw add auth` appended an `[auth]` section to `config.dev.toml` with nothing
protected:

```toml
protection.include = []
```

Leave it empty. That list is for hand-written handlers, which have nowhere else
to say they need a session. A page says who it is drawn for in its own
`page.go`, as a variable named `Access`, and there are three answers: drawn the
same for everyone (the default, with no declaration), drawn for both the
signed-in and the signed-out (`pw.SignInOptional`), or drawn only for the
signed-in (`pw.SignInRequired`).

The memo page is the top page, `/`, and the top page may never require sign-in.
Even a service that is nothing without an account owes a visitor a page that
says what it is and how to get in, so `pw generate` refuses a `/` declared
`SignInRequired`. The home page is drawn for both, then. Create `pages/page.go`
beside the template:

```go
// pages/page.go
package pages

import "github.com/shibukawa/popcornweb/pw"

// Access: the home page is drawn for everyone. A signed-out visitor sees a
// way to sign in where the memos would be.
var Access = pw.PageAccess{SignIn: pw.SignInOptional}
```

Nothing changes on the page yet, because nothing it reads needs an account yet.
Section 4 gives the list an owner, and the page learns what to show a visitor
who has none.

The declaration covers **the page only**. An agent does not open `/`. It reaches
`memos.list` through `/mcp`, and so do `GET /_r/memos` and
`POST /_tool/memos.add`. That is why section 4 puts the rule in the Resource and
the Tool as well.

In `popcornweb.toml`, what `pw add auth` wrote is already what you want:

```toml
[dev.idp]
enabled = true
config = "devidp.toml"
```

There is no `port` to pin. The provider listens on a free loopback port, but the
application serves it on its own origin at `/_pw/idp`, and that URL is the
issuer. This matters because the issuer is half of what identifies an account:
`resolveAccount` builds an account ID out of `issuer + "|" + subject`. An issuer
that moved with the port would give the same person a new account after every
restart, and with it an empty memo list.

### Sign in before writing any code

Start the loop again:

```sh
pw dev
```

It applies the two new migrations, and alongside the usual output it reports the
provider it started:

```
devidp: development identity provider on http://localhost:8080/_pw/idp; no password is checked
pw dev: identity provider http://localhost:8080/_pw/idp
pw dev:   login screen http://localhost:8080/_pw/idp/login
pw dev:   client pw-dev-xCD4SA98_as (secret injected as AUTH_OIDC_CLIENT_SECRET)
pw dev:   users admin, member
```

The issuer and the client credentials reach the application as environment
variables, so nothing about the provider is written into a committed file.

Open <http://localhost:8080/auth/login?next=/>, on the origin `server.origin`
defaults to in development. Use that host and not `127.0.0.1`. A login that
starts at one origin returns to another origin's cookies, so the callback would
arrive with nothing to check and be refused.

The login sends you to the provider's login screen, where two users are
waiting. Pick **Member**.

![the development identity provider offering Administrator and Member accounts and warning that no password is checked](../../../assets/screenshots/tutorial-login.png)

The browser comes back to the memo page from chapter 2, unchanged. It still
lists everything anyone wrote. There is a session now, but the application has
not yet asked whose it is.

What happened in between was not implemented in this project: the redirect to
the provider, the callback, the verification, the account lookup, the session
record, and the cookie. Three routes came with the capability, `/auth/login`,
`/auth/callback`, and `/auth/logout`, and no file of yours mentions them.

## 3. Give a memo an owner

The table predates the idea of an owner, so add the column in its own migration
rather than editing one that has already been applied. Create
`migrations/00005_add_memo_author.sql`:

```sql
-- migrations/00005_add_memo_author.sql
-- +goose Up
ALTER TABLE memos ADD COLUMN author TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE memos DROP COLUMN author;
```

The default matters. Rows written in chapter 2 have no owner, and `NOT NULL`
without a default cannot be added to a table that already has rows. Those older
memos end up owned by the empty string, which is no account. They stay in the
table and stop appearing anywhere.

Both statements in `queries/memos.pw.sql` now take the owner:

```sql
// queries/memos.pw.sql
package queries

type Memo {
  id: int
  body: string
}

export statement ListMemos(author: string): sql.many<Memo> {
SELECT id, body FROM memos WHERE author = {author} ORDER BY id DESC
}

export statement CreateMemo(author: string, body: string): sql.exec {
INSERT INTO memos (author, body) VALUES ({author}, {body})
}
```

Changing a statement's parameters changes the generated function's signature,
so every caller stops compiling until it passes the new argument. Save both
files and `pw dev` stops. Generation type-checks the package the page loads
from, and the two failures it reports are these:

```
resources/memos/list.go:30:42: not enough arguments in call to queries.ListMemos
	have (context.Context)
	want (context.Context, string)
tools/memos/add.go:27:39: not enough arguments in call to queries.CreateMemo
	have (context.Context, string)
	want (context.Context, string, string)
```

Those two errors are the rest of this chapter's code. A column added to a table
is a schema change no compiler can see. A column added to a *statement* is a
signature change every caller has to answer. The callers are the Resource and
the Tool, not the page, because the page never touched the database.

## 4. Read the caller

The framework authenticates the request before any operation runs: the session
cookie for a browser, the bearer token for an agent.
`pw.RequestAuthenticationContext` reports the result for either one, and its
`Subject` is the account ID:

```go
// resources/memos/list.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// ListInput takes nothing: the list is always the caller's own.
type ListInput struct{}

// MemoList is the signed-in account's memos, newest first.
type MemoList struct {
	Memos []Memo `json:"memos"`
}

// Memo is one memo.
type Memo struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

// ListURI is the resource's address. It is not a page URL.
const ListURI = "memos"

// ListOptions: new. Only a signed-in caller has a list.
var ListOptions = pw.ResourceOptions{Authorize: signedIn}

// signedIn refuses a caller with no account with 401, which signing in lifts.
func signedIn(ctx context.Context) error {
	if !pw.RequestAuthenticationContext(ctx).Authenticated {
		return pw.Unauthorized()
	}
	return nil
}

// List returns the signed-in account's memos, newest first.
func List(ctx context.Context, in ListInput) (MemoList, error) {
	// new: the framework resolved the session, or the token, before this ran.
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return MemoList{}, pw.Unauthorized()
	}
	list := MemoList{Memos: []Memo{}}
	// changed: the author is a new argument.
	for row, err := range queries.ListMemos(ctx, caller.Subject) {
		if err != nil {
			return MemoList{}, err
		}
		list.Memos = append(list.Memos, Memo{ID: row.Id, Body: row.Body})
	}
	return list, nil
}
```

```go
// tools/memos/add.go
package memos

import (
	"context"

	"memoapp/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// AddInput is the memo to store.
type AddInput struct {
	// Body is the memo text. It is required and capped at 200 characters.
	Body string `input:"body" check:"required,maxlen=200"`
}

// Added is the memo that was stored.
type Added struct {
	Body string `json:"body"`
}

// AddOptions: adding a memo loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a memo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add stores one memo as the signed-in account's own.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Added], error) {
	// new: these lines decide whose memo this is.
	caller := pw.RequestAuthenticationContext(ctx)
	if !caller.Authenticated {
		return pw.ToolResult[Added]{}, pw.Unauthorized()
	}
	// changed: the author is a new argument.
	if _, err := queries.CreateMemo(ctx, caller.Subject, in.Body); err != nil {
		return pw.ToolResult[Added]{}, err
	}
	return pw.ToolResult[Added]{Structured: Added{Body: in.Body}, Text: "Added a memo."}, nil
}
```

`pw.RequestAuthenticationContext` is what the framework records for a person
signed in through the browser and for an agent holding an access token alike,
and its `Subject` is the account ID either way, so the same function serves
both. `auth.User(ctx)` from `plugin/auth` answers for both too, and adds the
display name and email; this chapter needs only the account, so it reads the
lighter of the two.

`ListOptions` is the part the page reads. `Authorize` runs before `List` on
every entry, and a `401` from it, for a caller with no account, is a refusal
that signing in would lift. On a page declared `SignInOptional` that refusal
does not fail the page: a load written with a `?` is absent instead. Generation
holds you to it, too. Once `memos.list` declares an `Authorize`, a
`SignInOptional` page that loads it without the `?` does not build, and a page
with no declaration does not build at all.

The check inside `List` stays anyway, because the function should not depend on
how it was reached: chapter 4 calls a query from a live source that never goes
through the registry. `Add` has no `Authorize`, so its check is the only thing
that refuses an anonymous `POST /_tool/memos.add`. Without it, `caller.Subject`
would be the empty string, and that string owns every memo written before this
chapter.

The page reads the list as optional, and shows a signed-out visitor the way in:

```html
// pages/page.pw.html
package pages

import "memoapp/resources/memos"

load list? = memos.List()

export component Page(): html {
  <h1 class="text-3xl font-bold">Memos</h1>
  {if list}
  <form server-action="memos.add" class="mt-6 space-y-2">
    <textarea name="body" rows="3" required maxlength="200"
      class="w-full rounded-lg border border-slate-300 p-3"></textarea>
    <button type="submit"
      class="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white">Add</button>
  </form>
  <ul class="mt-8 space-y-2">
  {for memo in list.Memos}
    <li class="rounded-lg border border-slate-200 p-3">{memo.Body}</li>
  {/for}
  </ul>
  <form method="post" action="/auth/logout" class="mt-8"><button type="submit">Sign out</button></form>
  {else}
  <p class="mt-4">Memos keeps a list of short notes for each account.
    <a href="/auth/login?next=/" class="text-indigo-600 underline">Sign in</a> to see yours.</p>
  {/if}
}
```

Inside `{if list}` the value is there and readable, and the `{else}` is what a
visitor with no account sees. The form sits inside the branch as well, because a
signed-out visitor who submitted it would only be refused. Any failure other
than "sign in first", a database error or a `403`, still fails the page.

Sign-out is a form rather than a link because the endpoint accepts `POST` only.
A link that ends a session can be triggered by a browser prefetch or by an image
tag on someone else's page, so `GET /auth/logout` answers `405`. It is a plain
form, not a `server-action`, because signing out is not an operation an agent
should call.

### One rule, declared once

Both functions repeat the same three lines. They have to read the account
anyway, so here the repetition costs little. A rule that is only about the
caller, such as "signed in" or "administrators only", belongs in the options
as well, the way `ListOptions` declares it. For example, with an `adminsOnly`
function of your own:

```go
var AddOptions = pw.ToolOptions{Title: "Add a memo", Authorize: adminsOnly}
```

`Authorize` runs before the arguments are bound, on every entry: a page's
`load` or form, `tools/call`, `/_r/`, `/_tool/`. An MCP client it refuses is not
even shown the operation. Keep rules about a record, such as "only the memo's
author may delete it", inside the function, which is the only place that has the
record. See [Authorization](/guides/mcp/authorization/#authorize-on-every-entry).

## 5. One account, then the other

Save. The build succeeds, the application restarts, and because sessions are
`dev-volatile`, you are signed out. Open <http://localhost:8080/> and the page
says so, with a **Sign in** link where the memos were. Follow it and sign in as
**Member** again. The memos from chapter 2 are gone from the page. They are still in the table, owned by the
empty string, and `Member` is not the empty string.

Write a memo. Then **Sign out**, sign in as **Administrator**, and the list is
empty: an account this application has never seen, looking at the same table.
Write one of its own. Sign back in as **Member**, and Member's memo is there and
Administrator's is not.

The **data** pane shows the same fact without the filter: one `memos` table, an
`author` column with two distinct values, and every row visible to anyone who can
open the console. Separation between accounts is a WHERE clause, not a property
of the storage, which is why the branch you were told to write anyway matters.

## 6. Let an agent sign in

Ask Claude Code for your memos now and it gets nothing. `memos.list` sees an
anonymous caller and answers `401`, and the endpoint gives the client no way to
become anyone. Two settings give it one.

The first makes the deployment an OAuth authorization server. Add it at the end
of `config.dev.toml`:

```toml
# config.dev.toml
[auth.server]
enabled = true
issuer = "http://localhost:8080"
resources = ["http://localhost:8080/mcp"]
```

The second tells the MCP endpoint that this server issues its tokens. Add it to
`[server]`:

```toml
# config.dev.toml, in [server]
mcp_authorization_servers = ["http://localhost:8080"]
```

`issuer` is the deployment's origin, and `resources` is the endpoint's full URL,
the audience every token is issued for. A token for some other service is
refused here even if it is otherwise valid. Plain `http` is accepted only on
`localhost` during development. Outside development both must be `https`, and
the signing key comes from `AUTH_SERVER_SIGNING_KEY`. Under `pw dev` a key is
generated for each process, so a restart invalidates every token and the client
signs in again.

Save, and the application restarts. An unauthenticated call to `/mcp` is now a
`401` whose `WWW-Authenticate` header points at
`/.well-known/oauth-protected-resource/mcp`, and that document names
`http://localhost:8080` as the authorization server. A client that follows the
MCP authorization spec needs nothing else.

In Claude Code, run `/mcp` and select `memoapp`. It reports that the server
needs authentication. Choose to authenticate, and Claude Code opens a browser
at `/oauth/authorize`. If you are not signed in, you go to the development
provider first. Pick **Member**. A consent page names the client asking for
access, and approving it sends the browser back to Claude Code with a code that
it exchanges for tokens. You configured no client ID: a client identifies
itself by the URL of its metadata document, and the server fetches that.

Ask Claude Code for your memos. The answer is Member's list and nothing else.
Ask it to add one, and it appears on the page you are signed in to as Member.
The agent is not a new kind of user. It is Member, acting through a token, and
`caller.Subject` is the same account ID the session carries.

The token can be narrower than the person, and this is the rule that decides how:

- **A browser session holds every scope.** Nobody delegated anything, so a
  person in their own browser is not limited by what they would grant an agent.
- **A token holds exactly the scopes it was granted.** If `AddOptions` declared
  `Scope: "memos:write"`, the browser form would still work. Claude Code would
  ask for that scope when it authorized, and a token issued without it would be
  refused `memos.add` with `403 insufficient_scope`.
- **An anonymous caller holds none.**

The rule is the same on `/mcp`, on `/_r/` and `/_tool/`, and on the page's own
form, so no entry is weaker than another.

To call the endpoint by hand with `curl` while you work, `pw dev` admits a token
it did not issue, from loopback only. See
[Unverified tokens under `pw dev`](/guides/mcp/authorization/#unverified-tokens-under-pw-dev).

## What is deliberately missing

The development provider is a stand-in. Deploying this application means naming
a real OpenID Provider and supplying `AUTH_OIDC_ISSUER`, `AUTH_OIDC_CLIENT_ID`,
`AUTH_OIDC_CLIENT_SECRET`, `SESSION_SECRET`, and `AUTH_SERVER_SIGNING_KEY`
through the environment. The application refuses to start without them rather
than fall back to something insecure.

The starter resolver derives an account from the verified identity instead of
storing one. A real application owns an accounts table, links it to the issuer
and the identity claim, and decides what to do with an identity it has never
seen. [Authentication](/guides/backend/authentication/) covers that, and
`examples/oidclogin` in the repository is a working version of it.

And authentication answers *who*, never *what they may do*. That stays in the
application: in `Authorize` for rules about the caller, and in the function for
rules about the record, like the WHERE clause this chapter wrote.

## What you have now

- A login whose protocol work happens in the framework, for the browser and for
  the agent.
- A memo list per account, enforced in the two functions every entry reaches.
- Claude Code acting as one person, with a token that person approved.

Nothing so far has needed more than one page. [Chapter 4](/tutorial/page-tree/)
adds more of them, and shows how a page that is already open keeps changing.

- [4. Pages that update themselves](/tutorial/page-tree/), the next chapter.
- [Authorization](/guides/mcp/authorization/), for the scope rule, `Authorize`,
  and the authorization server in full.
- [Authentication](/guides/backend/authentication/), for login methods and
  account tables.

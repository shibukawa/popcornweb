---
title: Application Configuration Keys
description: Every runtime configuration key of a running application, its default, and the TOML, environment, and command-line names it answers to.
sidebar:
  order: 1
---

These are the keys a *running application* reads: ports, pools, cookies,
severities. The file `pw` itself reads to build that application is a different
file with a different schema — see
[Build Tool Configuration](/reference/build-configuration/).

One struct field becomes three inputs. `ServerConfig.ReadHeaderTimeout` is
`server.read_header_timeout` in TOML, `SERVER_READ_HEADER_TIMEOUT` in the
environment, and `--server-read_header_timeout` on the command line — and the
last two are derived from the first by rule, not by a table someone maintains.
So the listings below name each key once, and you can compute the other two
forms yourself.

Rules have exceptions, and this one has a handful worth knowing before the
tables. For how configuration is *used* — declaring your own settings, reading
them in a handler, generating a scaffold — see
[Application Configuration](/guides/architecture/configuration/).

## Deriving the other two names

Take the TOML key, replace each `.` with `-`, and prefix `--`:
`observability.query.slow_threshold` becomes
`--observability-query-slow_threshold`. Underscores inside a key survive; only
the dots that separate nesting levels change.

Take that option name, drop the dashes, and upcase:
`OBSERVABILITY_QUERY_SLOW_THRESHOLD`.

Seven keys break the rule on purpose, because a conventional name already exists
and an application should not have to translate:

| Key | Environment variable |
| --- | --- |
| `server.port` | `PORT` (option is `--port`) |
| `observability.service_name` | `OTEL_SERVICE_NAME` |
| `observability.otel.endpoint` | `OTEL_EXPORTER_OTLP_ENDPOINT` |
| `observability.otel.headers` | `OTEL_EXPORTER_OTLP_HEADERS` |
| `observability.trace.sampler` | `OTEL_TRACES_SAMPLER` |
| `observability.trace.sampler_arg` | `OTEL_TRACES_SAMPLER_ARG` |
| `auth.oidc.issuer`, `client_id`, `client_secret`, `redirect_url` | `AUTH_OIDC_*`; deployed redirects are fixed, while loopback development may derive one from the request |

Three keys have no environment binding at all:
`security.headers.content_security_policy`, its `_report_only` twin, and
`security.headers.permissions_policy`. Set them in TOML.

The `[[middleware.rdb.connections]]` array is TOML-only as well. An array of
tables has no flat name to bind, which is why a deployment's DSN goes in as a
`${DATABASE_URL}` reference: the file layer expands it, and an undefined name is
a load error rather than an empty DSN.

## Where values come from

`APP_ENV` selects the environment and therefore the project-local filename.
Popcorn Web reads, in order:

1. `./config.{APP_ENV}.toml`
2. `./config/config.{APP_ENV}.toml`
3. the user and system configuration directories, where the file is the
   environment-neutral `config.toml`

A bare `config.toml` in the project tree is never read. Later sources override
earlier ones, and environment variables and flags override every file.

The environment itself is composed from the working directory's dotenv files
under the process environment: `./.env`, `./.env.local`, `./.env.{APP_ENV}`,
`./.env.{APP_ENV}.local`, then one variable per file under `/run/secrets`, then
the process, a later source winning on the same name. The `.local` files are
the ones `.gitignore` excludes, and a value from them or from the mount is
masked wherever it is shown. `APP_ENV` is read
from the process and then from `.env` and `.env.local`; in the two
`.env.{APP_ENV}` files it is ignored with a warning. A load whose caller supplied
the environment — a Cloudflare Workers build — reads no file. See [Secrets and dotenv files](/guides/architecture/configuration/#secrets-and-dotenv-files).

Durations are Go duration strings: `5s`, `200ms`, `2m`, `24h`. Sizes are plain
integers of bytes. A list is a TOML array, or a comma-separated value in an
environment variable.

## `[server]`

| Key | Default | Meaning |
| --- | --- | --- |
| `port` | `8080` | HTTP listen port |
| `read_header_timeout` | `"5s"` | request header read timeout |
| `read_timeout` | `"30s"` | request read timeout |
| `write_timeout` | `"0s"` | response write timeout; zero permits long-lived streams |
| `idle_timeout` | `"2m"` | keep-alive idle timeout |
| `shutdown_timeout` | `"10s"` | graceful shutdown timeout |
| `max_request_body` | `10485760` | maximum request body in bytes |
| `cbor_max_body` | `0` | maximum [CBOR request body](/guides/backend/cbor/) in bytes; `0` keeps the 1 MiB default |
| `trusted_proxies` | `[]` | trusted proxy IP or CIDR |
| `health` | *(empty)* | liveness endpoint path, e.g. `/healthz` |
| `readiness` | *(empty)* | readiness endpoint path, e.g. `/readyz` |
| `openapi` | *(empty)* | OpenAPI document path, e.g. `/openapi.json` |
| `api_doc` | *(empty)* | API documentation UI: `scalar`, `swagger`, or empty |
| `api_doc_path` | `"/docs"` | where that UI is mounted |
| `api_catalog` | `false` | answer `/.well-known/api-catalog` with an [RFC 9727 catalog](/appendix/web-standards/#api-discovery) |
| `api_catalog_origin` | *(empty)* | absolute origin the catalog's links are built from; empty writes them relative |
| `origin` | *(empty)* | absolute origin this deployment is reached at, e.g. `https://app.example.com`; empty is `http://localhost:<port>` in dev, required elsewhere |
| `mcp` | `"/mcp"` | path of the Model Context Protocol endpoint, which is always served; empty also means `/mcp` |
| `mcp_bundle` | `"tier"` | how operations become model-facing tools: `tier` or `none` |
| `mcp_authorization_servers` | `[]` | issuers of the endpoint's access tokens; naming any requires authentication |
| `mcp_anonymous` | `false` | let callers that have not signed in use what needs no sign-in, and ask for sign-in only when an operation needs it |
| `public.enabled` | `true` | serve the embedded static assets |
| `public.mount` | `"/public"` | where they are mounted |
| `public.read_local` | `false` | read from disk instead of the embedded tree |

The three operational endpoints carry no default path, and that is deliberate:
an application answering on `/healthz` should say so where an operator reading
its configuration will see it. A default would leave three endpoints running
that no file mentions.

An application route colliding with an enabled operational endpoint fails
startup, before either can shadow the other. `api_doc` additionally requires
`openapi` — a UI over a document nobody serves has nothing to render. See
[API Documentation](/productivity/api-documentation/).

`api_catalog` is a switch rather than a path because RFC 9727 fixes the
location, and it is the one framework address an operator cannot read off this
file. It requires `openapi` or `api_doc` for the reason `api_doc` requires
`openapi`: a catalog whose only links point at a probe and at itself describes
no API, and startup refuses it rather than serving it.

`api_catalog_origin` is optional. Unset, the catalog's links are relative and
resolve against the URL the client fetched it from, which is correct for anything
following the catalog. Name it once something *stores* your catalog instead —
RFC 9264 asks for references that are not relative so a stored link set still
resolves. The framework never infers the origin from the request's `Host`,
because a guess taken from a header the caller chose is durable and may name a
host you do not own. `pw doctor` reports the unset key outside development as
PW0429, a note.

The MCP endpoint has no switch. People and agents are both first-class users of
every application, so `mcp` only chooses where the endpoint answers, and there
is no value that turns it off.

`origin`, unlike `api_catalog_origin`, cannot be left unset outside development.
In development (`APP_ENV` unset or `dev`) an empty value means
`http://localhost:<port>`; in any other environment the application refuses to
start without it, and `pw check` reports that ahead of time as
[PW0440](/appendix/diagnostics/#pw0440-serverorigin-is-unset-outside-dev).
MCP resource URIs and the Personal Agent Protocol's domain are built from it.
MCP resource URIs are absolute, and the endpoint refuses any browser `Origin`
other than this one with a 403, which is the protocol's defense against a page
on another site driving a visitor's browser at the server. An origin guessed
from the request's own `Host` would admit exactly the caller it is meant to
refuse. It must be `https`, except for `http://localhost` and loopback
addresses. The endpoint is excluded from the
[CSRF check](#security) automatically, because an MCP client holds no
session to bind a token to. The endpoint answers `server/discover` today, and
lists the resources and tools generation registers from the
[`resources/` and `tools/` trees](/reference/build-configuration/). Every
resource is also offered as a read-only tool of the same name, because a model
calls tools and never reads resources itself.

The same operations have two plain HTTP entries beside the endpoint. A
resource's URI, `<origin>/_r/users/42`, is also a URL: `GET` answers the
resource's JSON, so a script or a crawler fetches exactly what an MCP client
reads. `POST /_tool/<operation ID>` calls a tool with a JSON object of its
arguments (or a form) and answers its structured result. Both follow the
endpoint's rules: the browser `Origin` check; the operation's scope, which a
bearer token must hold, a person's own session always holds, and an anonymous
caller never holds; and, with `mcp_authorization_servers`, sign-in (a resource
marked `Public` excepted) and a token issued for this endpoint. The scope rule
is the same on `/mcp` and on a page's forms. A failure answers
`application/problem+json`. Unlike the endpoint, `/_tool/` keeps the CSRF
check, because a page's script calls it with the session cookie. A request
carrying `Authorization: Bearer` passes the CSRF check anywhere, since a page on
another site cannot add that header.

`mcp_bundle` keeps the tool list short. A client shares its tool limit across
every server it connects to, so under `tier` the operations of one directory
that share a risk tier (read, additive write, destructive) are offered as one
tool, `users.write` for example, whose `action` argument picks the operation.
A tier with a single operation keeps that operation's own name. Destructive
operations are never bundled with safer ones, because a host decides per tool
whether to ask a person first. `none` offers every operation as its own tool,
which suits a server small enough that the list is short anyway.

`mcp_authorization_servers` makes the endpoint an OAuth protected resource, as
the MCP authorization spec describes. A call with no authentication gets a 401
whose `WWW-Authenticate` points at the endpoint's RFC 9728 metadata, served at
`/.well-known/oauth-protected-resource/mcp` above any guard, with every scope
the operations declare. A client can therefore find where to sign in, and ask
for everything at once. An operation the caller holds no scope for gets a 403
`insufficient_scope` that names the scope. Tokens are verified by
[`[auth.jwt]`](#authjwt), whose audience must list the endpoint's URL, for
example `https://app.example.com/mcp`. The endpoint checks that audience
itself as well, so a token issued for another service is refused even if that
setting is wrong.

The Personal Agent Protocol's discovery documents are always published above
any guard: `/.well-known/poppy.json`, and, when `mcp_authorization_servers`
names an issuer, the domain's own RFC 9728 metadata at
`/.well-known/oauth-protected-resource`. Their domain is `origin`'s, and
`poppy.json` is not published (a warning is logged instead) when that origin is
plain http anywhere but localhost in development. The organization they
describe is configured under [`[poppy]`](#poppy).

## `[poppy]`

| Key | Default | Meaning |
| --- | --- | --- |
| `name` | *(empty)* | organization name a person's agent shows them; empty uses the application's name |
| `logo_uri` | *(empty)* | HTTPS URL of the organization's logo |

These describe who the site is in `/.well-known/poppy.json`. An empty `name`
falls back to the application's name, which `pw check` notes as
[PW0441](/appendix/diagnostics/#pw0441-poppyname-is-unset-so-agents-are-shown-the-applications-name)
because an executable's name is rarely what a person knows the organization by.
The document lists only the MCP endpoint under `apis`: the application is built
from Resources and Tools, and the endpoint describes every one of them, so
`server.openapi` is not offered to agents.
[Personal agents](/guides/mcp/personal-agents/) describes what the documents say.

## `[middleware]`

| Key | Default | Meaning |
| --- | --- | --- |
| `recovery` | `true` | recover a panicking handler into a 500 |
| `request_id` | `true` | assign and propagate a request correlation ID |
| `access_log` | `true` | one record per request |
| `compression` | `false` | encode rendered HTML and JSON for clients that accept it |
| `compression_codings` | `["zstd", "gzip"]` | codings to offer, best first; one left out is not offered at all |
| `request_timeout` | `"0s"` | per-request deadline; zero leaves none |
| `rdb.enabled` | `false` | open the framework-owned database pool |
| `rdb.default_group` | *(empty)* | connection group for statements that pin none |
| `rdb.write_group` | *(empty)* | connection group for framework-owned writes |
| `rdb.migration_group` | *(empty)* | connection group for migrations and seeds |

With `compression` enabled, `Vary: Accept-Encoding` is set either way — a cache
that saw one representation must not serve it to a client that asked for
another.

`compression_codings` is the order the server prefers, not the client's
`q`-values, which only say what can be read. An unknown name is a startup error;
a known one whose encoder a build tag removed is skipped, and named in the
startup log. Turn compression off with `compression = false` rather than an
empty list. The encoder levels are deliberately not configurable — see
[Response Compression](/guides/backend/compression/).

Every database is configured with the connection set below, one table per pool:
a single database is one table, and a reader-writer topology is several. The
section itself carries no DSN, so there is one place to look for one.

Earlier versions also took a `rdb.dsn` key with the pool keys beside it. That
form is gone. Move the DSN and its pool bounds into one
`[[middleware.rdb.connections]]` table; an enabled database with no table fails
at startup and names the replacement.

### `[[middleware.rdb.connections]]`

| Key | Default | Meaning |
| --- | --- | --- |
| `group` | *(empty)* | the name this connection is addressed by |
| `dsn` | *(empty)* | data source name; only its credential is masked where it is reported |
| `readonly` | `false` | open read-only transactions and serve no framework write |
| `connect_timeout` | `"5s"` | as above, per connection |
| `max_open_conns` | `0` | |
| `max_idle_conns` | `0` | |
| `conn_max_lifetime` | `"0s"` | |
| `conn_max_idle_time` | `"0s"` | |

A `readonly` connection can never be selected by `pw.SelectWriteDB`, which is
what lets a caller that must write stay ignorant of the topology. See
[Relational databases](/guides/storage/rdb/).

### `[middleware.firestore]`

These keys exist only when `database/firestore` is imported. The database must
use Datastore mode.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | open the client and install it into request contexts |
| `project_id` | *(empty)* | Google Cloud project; falls back to `GOOGLE_CLOUD_PROJECT`, then `DATASTORE_PROJECT_ID` |
| `database` | *(empty)* | named database; empty selects the default database |
| `namespace` | *(empty)* | namespace applied to every key the process reads and writes |
| `endpoint` | *(empty)* | service or emulator endpoint; falls back to `DATASTORE_EMULATOR_HOST` |
| `credentials` | `"service_account"` | `service_account`, `metadata`, `oauth2`, or `static` |
| `credentials_file` | *(empty)* | service-account key; falls back to `GOOGLE_APPLICATION_CREDENTIALS` |
| `timeout` | `"10s"` | bound on one request |
| `max_idle_conns` | `4` | idle HTTP connections kept for the client |

`metadata` and `static` do not read `credentials_file`, so configuring both is
an error. A non-positive timeout or negative connection bound also stops
startup. See [Firestore](/guides/storage/firestore/).

## `[html]`

| Key | Default | Meaning |
| --- | --- | --- |
| `streaming` | `true` | `false` forces the buffered branch even when a chain could stream |
| `async_timeout` | `"3s"` | bound on one await boundary; zero leaves the request context as the only deadline |
| `async_concurrency` | `0` | simultaneous boundary work per render; zero or less is unbounded |
| `bot_detection` | `true` | render the settled document for crawlers and CLI clients |
| `bot_async_timeout` | `"5s"` | boundary bound on a classified bot request |
| `bot_user_agents` | `[]` | additional `User-Agent` substrings, matched case-insensitively |
| `scriptless_detection` | `true` | serve the settled document to a browser with scripting disabled, via a noscript redirect |
| `live` | `true` | answer the live connection that keeps a page updating after its document is complete |
| `live_max_duration` | `"10m"` | lifetime of one live connection before it closes and the client reconnects |
| `live_duration_jitter` | `20` | percentage that lifetime is spread by, per connection |
| `live_idle_timeout` | `"5m"` | close a live connection nothing has delivered on |
| `live_max_boundaries` | `32` | boundaries one live connection may serve; zero or less is unbounded |
| `live_max_responses` | `4` | concurrent live connections per client; zero or less is unbounded |
| `update.enabled` | `false` | answer navigation deltas, redraws, and action responses |
| `update.validator_key` | — | secret keying the boundary digests; required when `update.enabled` is true, and refused under 32 bytes of key material |
| `update.max_manifest_bytes` | `8192` | cap on the digest hint a request may carry |
| `cache.enabled` | `true` | reuse the rendered output of `@cache` components |
| `cache.max_entries` | `1024` | entries the in-process render cache holds; zero or less is unbounded |

A template that opens an await boundary renders correctly under either
`streaming` setting. The key decides only whether the fallbacks reach the
browser before the work behind them settles, which makes `streaming = false` the
escape hatch for a proxy that buffers responses anyway.

`bot_async_timeout` sits above `async_timeout` because a bot request waits for
every boundary before any byte leaves, and an indexer waits longer than a
browser. A zero here falls back to `async_timeout` rather than meaning
unbounded: a mistyped key must not hold a crawler's connection open for the
whole request deadline. Entries in `bot_user_agents` are appended to the
built-in catalog and never replace a built-in token.

Every `live_` key depends on `streaming`, because a buffered document settles
its live boundaries in place and writes no placeholder a delivery could replace.
`live = false` is a load dial rather than an outage: documents stay valid and
keep the content their live boundaries committed, and no client is invited to
connect. See [Live Rendering](/guides/cross-layer/live-rendering/) for what each bound
buys.

`update.validator_key` is refused at startup when it is missing and updates are
on, rather than serving unkeyed digests: an unkeyed digest of low-entropy content
lets a guess be confirmed by comparing digests. A key carrying fewer than 32
bytes of material is refused the same way, because a guessable key is an unkeyed
digest with extra steps — a base64 value is measured decoded, anything else as
the bytes it is, the same floor the session keyring enforces. Rotating it is not a break —
comparisons miss and the next response is a complete document. An oversized
manifest is dropped rather than rejected, so a request past
`update.max_manifest_bytes` costs a larger delta instead of an error. See
[Partial Updates](/guides/cross-layer/partial-updates/) for what each path buys.

`cache.enabled` is on where every other capability here is off, because the
opt-in is the [`@cache`](/reference/template-syntax/#cache) annotation rather
than this key: generation refuses one on a component whose stored bytes could
not stand in for a fresh render, so a template carrying it has already been
checked and has already asked. A project writing no annotation never reaches the
store and pays nothing. Turn it off to rule the cache out while diagnosing a
stale region. `cache.max_entries` bounds what one process holds — the key covers
every declared parameter, so a component taking an arbitrary string has as many
entries as it has callers.

Raise that bound once anything is cached at `scope: "private"`. A private key
carries the reader's identity as well as the parameters, so the entry count
multiplies by the number of active readers, and a cap chosen when every key was
shared will evict entries faster than they are reused.

## `[cache]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | reuse what a fetch returned for equal keys |

### `[[cache.stores]]`

| Key | Default | Meaning |
| --- | --- | --- |
| `name` | *(empty)* | the name a call site addresses this store by |
| `backend` | `"memory"` | where entries live; memory is the only implemented backend |
| `ttl` | `"1m"` | how long an entry is fresh |
| `stale` | `"0s"` | how long a stale entry may still answer while one revalidation runs; zero disables the window |
| `scope` | `"private"` | `private` keys entries per reader; `public` shares one entry between all of them |
| `max_entries` | `1024` | entries this store holds; zero or less is unbounded |
| `fetch_timeout` | `"30s"` | bound on a fetch running detached from its waiters |

This store holds what a handler *fetched*, which is a different question from
the `html.cache` above: that one holds rendered bytes and this one holds the
data those bytes were rendered from. They are sized separately because they fill
at different rates from different sources, and one cap covering both would let
whichever is busier evict the other.

`enabled` is off where `html.cache.enabled` is on, because the opt-in is not
symmetrical. A component asks to be cached in its own annotation, so the render
store can be on and idle. A data cache has no annotation to read: a store's
`Get` is an ordinary call in a handler, and turning the section on is the only statement
that any of them should store anything. With it off, every call runs its fetch
and returns, which is also how caching is withdrawn from a deployment without
editing code.

`scope` defaults to `private` for the reason the render cache's does. A
per-reader result declared `public` is served to whoever asks next, and nothing
reports it; a shared result left `private` costs hits. See
[Caching Fetched Data](/guides/backend/data-cache/).

`fetch_timeout` exists because concurrent misses are collapsed onto one fetch
that runs detached from every waiter, so no caller's cancellation can end it.
Without a bound of its own, one unresponsive upstream would hold a goroutine per
cold key for as long as it stayed unresponsive.

## `[security]`

| Key | Default | Meaning |
| --- | --- | --- |
| `headers.enabled` | `true` | the switch every key below answers to |
| `headers.content_type_options` | `true` | `X-Content-Type-Options: nosniff` |
| `headers.frame_options` | `"deny"` | `X-Frame-Options` |
| `headers.referrer_policy` | `"strict-origin-when-cross-origin"` | `Referrer-Policy` |
| `headers.content_security_policy` | *(empty)* | `Content-Security-Policy` (no environment binding) |
| `headers.content_security_policy_report_only` | *(empty)* | the report-only variant (no environment binding) |
| `headers.permissions_policy` | *(empty)* | `Permissions-Policy` (no environment binding) |
| `headers.hsts.enabled` | `false` | `Strict-Transport-Security`, on verified HTTPS requests only |
| `headers.hsts.max_age` | `"0s"` | |
| `headers.hsts.include_subdomains` | `false` | |
| `headers.hsts.preload` | `false` | |

HSTS is applied only on a verified HTTPS request. Sending it over plaintext
would ask a browser to remember a policy the connection could not vouch for.

### `[security.cors]`

| Key | Default | Meaning |
| --- | --- | --- |
| `cors.enabled` | `false` | the switch every key below answers to |
| `cors.include` | `["/**"]` | paths the policy covers, in the segment grammar |
| `cors.exclude` | `[]` | paths it does not, taking precedence over `include` |
| `cors.allowed_origins` | `[]` | exact `scheme://host[:port]` values, or the single `"*"` |
| `cors.allow_credentials` | `false` | whether a listed origin may read a response sent with cookies |
| `cors.allowed_methods` | `["GET", "HEAD", "POST"]` | methods a preflight admits |
| `cors.allowed_headers` | `["Content-Type", "Authorization"]` | request headers a preflight admits |
| `cors.exposed_headers` | `["X-Request-ID", "Retry-After", "X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"]` | response headers script may read |
| `cors.max_age` | `"10m"` | how long a browser may cache one preflight |

Four combinations fail startup rather than serving: an enabled policy with no
origin, `allow_credentials` with `"*"`, `allow_credentials` with `"*"` in
`allowed_headers`, and `allow_credentials` with an `include` of `"/**"`. The
first three are configurations a browser drops the response for; the last is a
grant wider than any deployment means. See [Cross-Origin
Requests](/guides/backend/cors/).

Browsers cap `max_age` themselves — Safari at ten minutes, Chrome at two hours —
so a larger value is reduced rather than honoured. The generated OpenAPI
document is readable cross-origin whether or not this section exists.

## `[observability]`

| Key | Default | Meaning |
| --- | --- | --- |
| `minimum_level` | `"info"` | severity floor: `trace`, `debug`, `info`, `warn`, `error`, `off` |
| `stdout_format` | `"json"` | terminal record encoding: `json` or `plaintext` |
| `service_name` | *(empty)* | also read from `OTEL_SERVICE_NAME` |
| `resource_attributes` | `[]` | extra `key=value` identifiers reported with the service name |
| `boot_log` | `"auto"` | startup summary: `auto`, `tree`, `record`, `off` |

`auto` renders the tree on an interactive terminal and one structured record
everywhere else. See [Configuration Summary](/productivity/startup-summary/).

### `[observability.query]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `"auto"` | log every generated statement: `auto`, `on`, `off` — `auto` is on in `dev` |
| `level` | `"info"` | severity of an ordinary statement record |
| `slow_threshold` | `"200ms"` | duration above which a statement is slow; zero disables slow detection |
| `slow_level` | `"warn"` | severity of a slow statement record |
| `bind_values` | `"auto"` | log argument values: `auto`, `on`, `off` |
| `explain` | `true` | capture a plan-only `EXPLAIN` for a slow statement |
| `reproduction` | `true` | emit a paste-able rerun snippet for a slow statement |
| `max_sql_length` | `4096` | bound on the logged statement text |
| `max_value_length` | `256` | bound on each logged argument value |

`auto` ties the setting to the environment, so a development run is instrumented
without configuration and every other environment stays silent until someone
opts in. `explain` and `reproduction` depend on `slow_threshold`, not on
`enabled`: setting the threshold to zero switches off all three at once. See
[Slow Query Diagnostics](/productivity/query-diagnostics/).

### `[observability.trace]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `"auto"` | open framework spans: `auto`, `on`, `off` — `auto` follows whether traces are exported |
| `render` | `true` | a span per HTML response, with the initial build inside it |
| `boundary` | `true` | a span per settled async boundary and per live delivery |
| `database` | `true` | a client span per executed statement |
| `statement` | `true` | the statement text on that span |
| `sampler` | *(by environment)* | which traces are recorded: `always_on`, `always_off`, `traceidratio`, or a `parentbased_` form |
| `sampler_arg` | *(by environment)* | the sampler argument; for either ratio form, the fraction of traces kept |

`auto` reads the export switch rather than the environment, because a span
nothing exports is pure cost. `on` also installs the request root span, so a
project holding its own tracer provider gets a complete tree without configuring
an endpoint here.

`boundary` depends on `render` and `statement` depends on `database`, so
switching a parent off switches its child off with it. `statement` is bounded by
`observability.query.max_sql_length`, which bounds the same text on the query
record.

Bind values never reach a span, whatever `statement` says. They stay on the
query record, which names the statement span rather than the request root. See
[Request Tracing](/guides/architecture/telemetry/#reading-a-request-trace).

`sampler` is the only key here with no fixed default. It resolves to
`parentbased_always_on` when `APP_ENV` is `dev` and to `parentbased_traceidratio`
at `0.1` in every other environment, including one whose name this framework
does not know. Setting the key replaces both, and the startup summary reports
which applied. An argument that cannot be parsed stops the process rather than
falling back to recording everything — see
[Sampling](/guides/architecture/telemetry/#sampling-which-traces-are-kept).

### `[observability.metrics]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `"auto"` | record framework metrics: `auto`, `on`, `off` — `auto` follows whether metrics are exported |
| `interval` | `"60s"` | how often a collection is exported |
| `temporality` | `"delta"` | `delta` reports each interval; `cumulative` reports the total since process start |
| `http` | `true` | `http.server` request duration, concurrency, and body sizes |
| `db` | `true` | `db.client` operation duration and connection pool state |
| `runtime` | `true` | the `go.*` memory, goroutine, and GC instruments |
| `render` | `true` | `pw.render` duration and bytes, boundary settle, and live delivery |
| `cache` | `true` | component output and data result cache hits and misses |

`enabled` reads the export switch the way `trace.enabled` does, and it is
independent of it: metrics on with tracing off is the configuration a heavily
sampled deployment ends up in, and a sampling ratio changes no count here.

`interval` is the resolution of every chart of these instruments, and it is a
different number from `otel.flush_interval`, which is how often a batch of spans
leaves. Turn off `runtime` when the platform already collects those values from
its own agent; the rest of the groups have no second source. See
[Metrics](/guides/architecture/telemetry/#metrics).

### `[observability.otel]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | export traces and logs |
| `endpoint` | *(empty)* | OTLP/HTTP base URL; `/v1/traces`, `/v1/logs`, and `/v1/metrics` are appended |
| `headers` | *(empty)* | comma-separated `key=value` list; values are never logged |
| `request_timeout` | `"10s"` | bound on one export request |
| `queue_size` | `2048` | records held in memory; a full queue drops rather than blocking the request |
| `max_export_size` | `512` | bound on one exported batch |
| `flush_interval` | `"5s"` | how often a partial batch is sent |

These defaults restate the bounds the exporter applies to a zero value, so a
scaffolded file says what the process will do instead of showing a zero that
means "ask someone else".

`OTEL_EXPORTER_OTLP_TIMEOUT` is deliberately **not** bound to `request_timeout`.
The standard variable counts milliseconds, while every duration here is a Go
duration string, and one key cannot mean both.

## `[session]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | |
| `backend` | `"rdb"` | server backend a server-placed slot uses: `rdb`, `cookie`, `redis`, `dynamo`, or `firestore` |
| `retention` | `"720h"` | how long the store may hold one record; the `[auth]` lifetime narrows it |
| `cookie.name` | `"pw_session"` | |
| `cookie.path` | `"/"` | |
| `cookie.domain` | *(empty)* | |
| `cookie.secure` | `true` | `false` only for loopback development; outside `dev` the process refuses to start with it |
| `cookie.http_only` | `true` | |
| `cookie.same_site` | `"lax"` | |
| `rdb.source` | `"middleware"` | `middleware` reuses the `middleware.rdb` pool; `dedicated` opens `session.rdb.dsn` |
| `rdb.group` | *(empty)* | connection group holding the session table; empty resolves to `middleware.rdb.write_group` |
| `rdb.dsn` | *(empty)* | dedicated session database; only its credential is masked where it is reported |
| `rdb.table` | `"popcornweb_session"` | |
| `redis.dsn` | *(empty)* | `redis://` or `rediss://` server; only its credential is masked where it is reported |
| `redis.key_prefix` | `"pw:session:"` | key space the session store owns |
| `redis.connect_timeout` | `"5s"` | startup ping and per-command deadline |
| `cookie_store.name` | `"pw_session_data"` | cookie holding the sealed record |
| `keyring.secret` | *(empty)* | base64 secret signing and sealing anything the browser carries (masked) |
| `keyring.previous_secrets` | `[]` | retired secrets kept readable during a rotation (masked) |
| `dynamo.table` | `"popcornweb_session"` | declared session table, mapped onto the deployed one by `middleware.dynamo` |
| `dynamo.consistent_read` | `false` | read sessions with strong consistency, at twice the read capacity |
| `firestore.kind` | `"popcornweb_session"` | entity kind holding session records |

Only the keys of the selected backend are read, and a backend other than
`cookie` reaches the binary through its own blank import — the startup error
quotes the line to add. [Session storage](/guides/storage/session-storage/) compares the
five and lists what each one requires.

This section declares no duration. An expiry states how long a proof of identity
stays good, so `session.ttl`, `session.idle_timeout`, and
`session.renewal_interval` are declared under `[auth]` instead.

The token in the browser is opaque in every backend, so nothing here signs it.
The CSRF secret is not a key here either: it is a registered session slot, so
one keyring seals it too and `security.csrf` carries no secret of its own.

`keyring.secret` protects what travels beside it: a `session.ReadOnly` slot is
signed and a `session.Private` slot is sealed, both from that one secret. It is
therefore required unless every registered slot is `session.Shared` or
`session.RequestScope`, whatever
`backend` names — a private slot rides a sealed cookie while a visitor is still
anonymous. `pw init` generates one into `config.dev.toml`; every other
environment reads `SESSION_KEYRING_SECRET`.

## `[ratelimit]`

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | |
| `backend` | `"memory"` | counter storage: `memory` or `redis` |
| `window` | `"1m"` | period every count below is measured over; also what `X-RateLimit-Reset` reports |
| `per_subject` | `600` | requests one authenticated subject may make in a window; `0` disables this bucket |
| `per_address` | `300` | requests one caller with no session may make in a window; must be positive |
| `process` | `0` | total arrivals allowed in a window, unkeyed; `0` leaves only the identity buckets |
| `redis.dsn` | *(empty)* | `redis://` or `rediss://` counter server; only its credential is masked where it is reported |
| `redis.key_prefix` | `"pw:ratelimit:"` | key space this limiter owns |
| `redis.connect_timeout` | `"5s"` | startup ping and per-command deadline |

The `redis.*` keys are read only under `backend = "redis"`, which reaches the
binary through a blank import of `ratelimitstore/redis` — the startup error
quotes the line to add. Setting `redis.dsn` under the `memory` backend is
refused rather than ignored, and `backend = "redis"` without a DSN is refused
too. A positive `process` must be at least `per_address` and `per_subject`,
since one caller allowed more than the total describes a limit that can never
bind.

The counts have no per-route form; one budget covers the whole application,
and the framework's operational endpoints and the public asset mount are
exempt without a key to change it. [Rate
Limiting](/guides/backend/rate-limiting/) explains how the three counts
compose and what happens when the store is unreachable.

## `[auth]`

These keys exist only when `plugin/auth` is linked into the binary, which
happens when the application registers an account resolver. An application that
imports nothing authentication-related has no `[auth]` prefix to configure.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | |
| `backend` | `"rdb"` | storage for ceremony, allowlist, credential, and bootstrap records: `rdb`, `dynamo`, `firestore`, or a name the application registered with `auth.RegisterBackend`. A name nothing linked fails startup with the list of those that are |
| `mode` | `"oidc_only"` | browser modes plus `jwt_only` for a bearer-token API |
| `login_path` | `"/auth/login"` | starts the provider flow |
| `callback_path` | `"/auth/callback"` | verifies the result and starts the session |
| `logout_path` | `"/auth/logout"` | ends the session; `POST` only |
| `post_login_path` | `"/"` | local path a completed login lands on |
| `session.ttl` | `"24h"` | absolute session lifetime |
| `session.idle_timeout` | `"0s"` | inactivity expiry; zero disables it |
| `session.renewal_interval` | `"0s"` | minimum interval between idle expiry renewals |
| `recent_auth_max_age` | `"5m"` | how recently a request must have authenticated to change a login method |
| `protection.include` | `[]` | path patterns that require authentication, for hand-written handlers and non-page paths; a page declares `Access` in its `page.go` instead, and `pw check` reports a page this covers (PW0206) |
| `protection.exclude` | `[]` | path patterns that stay public |
| `protection.unauthenticated` | `"redirect"` | `redirect` sends a request that asks for a page to the login and answers every other request `401`; `unauthorized` answers `401` to all |

### `[auth.oidc]`

| Key | Default | Meaning |
| --- | --- | --- |
| `issuer` | *(empty)* | `AUTH_OIDC_ISSUER` |
| `client_id` | *(empty)* | `AUTH_OIDC_CLIENT_ID` |
| `client_secret` | *(empty)* | `AUTH_OIDC_CLIENT_SECRET` (masked in the startup summary) |
| `redirect_url` | *(empty)* | `AUTH_OIDC_REDIRECT_URL`; empty or a rooted path is derived from the request origin only with `allow_loopback_http` and a loopback `Host`; deployments require an absolute URL |
| `scopes` | `[]` | |
| `identity_claim` | `"sub"` | the verified claim that identifies a local account |
| `admission` | `"authenticated"` | `authenticated`, `claim`, `registered`, or `existing` |
| `auto_provision` | `true` | let an unknown verified identity create an account through the resolver |
| `claim.path` | *(empty)* | JSON Pointer into verified claims, for `admission = "claim"` |
| `claim.values` | `[]` | accepted values |
| `claim.match` | `"any"` | `any` or `all` |
| `registered_claims` | `[]` | claims compared against the allowlist; defaults to `identity_claim` |
| `logout_scope` | `"reconfirm"` | `reconfirm` revokes the local session and makes authorization requests carry `prompt` until a sign-in completes, for an hour at most; `global` also ends the provider session through its `end_session_endpoint` |
| `allow_global_logout_request` | `false` | let a same-origin logout form escalate to `global` by posting `scope=global`; a request may only escalate |
| `allow_loopback_http` | `false` | permit an `http` loopback issuer and an `http` loopback callback during development, whether that callback is written out or derived from the request |

An `http` `redirect_url` is refused at startup unless `allow_loopback_http` is
true and the host is loopback, so the two are written together or not at all.
Before that check existed, `/auth/callback` was refused here while
`http://localhost:8080/auth/callback` — the same deployment, spelled longer —
started and then answered the first login `503`.

`identity_claim` becomes the account link, so whatever it names must be stable
for the life of the account and unique within the issuer. A reissued or reused
value hands one person another person's account. A deployment that provisions
users in advance usually cannot know a subject yet and points this at its own
directory identifier, such as an employee number.

There is deliberately no local-only scope. Revoking the local session alone
leaves the next login silent, so the sign-out reads as having done nothing —
which is the failure `reconfirm` exists to fix. `auth.shared_device` requires
`global`, and a mode that reaches no provider session at all — `passkey_only`,
`oauth_only` — refuses a typed `logout_scope` rather than binding it inert. The
key that used to spell this, `provider_logout`, is removed: a configuration
still carrying `true` is refused at startup with `logout_scope` named.

An enabled OIDC mode with an empty `issuer`, `client_id`, or `client_secret`
fails at startup rather than at the first login, and the error names both the
missing keys and their environment variables. That is why a project scaffolded
for the local emulator carries no provider values at all —
[`pw dev`](/pw/project/dev/) injects them. See
[Authentication](/guides/backend/authentication/).

### `[auth.oauth]`

These keys are read by `auth.mode = "oauth_only"`, the login through a provider
that authenticates people and issues no ID Token. `provider` selects a built-in
definition that supplies the authorization, token, and account endpoints, the
minimum scopes, and the claim names — a deployment configures none of them.

| Key | Default | Meaning |
| --- | --- | --- |
| `provider` | *(empty)* | **required**; `x` is the only definition |
| `client_id` | *(empty)* | **required**; `AUTH_OAUTH_CLIENT_ID` |
| `client_secret` | *(empty)* | **required**; `AUTH_OAUTH_CLIENT_SECRET` (masked in the startup summary) |
| `redirect_url` | *(empty)* | absolute deployed callback; empty or a rooted path is derived from the request origin only with `allow_loopback_http` and a loopback `Host` |
| `scopes` | `[]` | replaces the provider's minimum login set rather than adding to it; one scope token per entry |
| `identity_claim` | `"sub"` | the profile claim that identifies a local account; refused unless the provider reports it |
| `admission` | `"authenticated"` | `authenticated`, `claim`, `registered`, or `existing` |
| `auto_provision` | `true` | let an unknown profile create an account through the resolver |
| `claim.path` | *(empty)* | JSON Pointer into the profile claims, for `admission = "claim"` |
| `claim.values` | `[]` | accepted values |
| `claim.match` | `"any"` | `any` or `all` |
| `registered_claims` | `[]` | claims compared against the allowlist; defaults to `identity_claim` |
| `allow_loopback_http` | `false` | permit an `http` loopback callback during development, whether written out or derived from the request |

The `x` provider reports `sub` — the X user id — plus `preferred_username`,
`name`, and `picture`. X's own spellings are renamed on the way in, so
`identity_claim = "username"` is refused at startup with the reported names
listed, rather than refusing every login afterwards.

`identity_claim` becomes the account link and defaults to the provider's own
identifier. Pointing it at a handle links accounts to a value the provider lets
people rename and release, which eventually hands one person another person's
account.

This mode refuses `auth.shared_device` and a typed `auth.oidc.logout_scope`, and
a guard requiring a fresh confirmation answers `503`: neither a global sign-out
nor a verifiable re-proof exists in plain OAuth. See
[Signing in with X](/guides/backend/authentication/#signing-in-with-x).

### `[auth.jwt]`

These keys are read by `auth.mode = "jwt_only"`. The mode verifies a bearer
access token on every request and creates no browser session or authentication
endpoint.

| Key | Default | Meaning |
| --- | --- | --- |
| `issuer` | *(empty)* | **required** exact `iss`; also `AUTH_JWT_ISSUER` |
| `audience` | `[]` | **required** `aud` values naming this API |
| `audience_match` | `"any"` | require `any` or `all` configured audiences |
| `algorithms` | `[]` | **required** RSA verification allowlist, such as `["RS256"]` |
| `required_token_type` | `"at+jwt"` | required `typ`; empty explicitly permits an absent type |
| `required_scopes` | `[]` | scope values every token must carry |
| `discovery` | `"oidc"` | `oidc`, `oauth`, or `manual` key discovery |
| `jwks_uri` | *(empty)* | **required** for `manual`; must share the issuer origin |
| `leeway` | `"30s"` | clock-skew allowance; at most 5 minutes |
| `max_token_lifetime` | *(empty)* | **required** upper bound for `exp - iat`; at most 24 hours |
| `max_token_bytes` | `8192` | compact-token size limit; at most 64 KiB |
| `jwks_refresh_cooldown` | `"1m"` | minimum delay between unknown-`kid` key refreshes |
| `allow_loopback_http` | `false` | permit an HTTP loopback issuer during development |
| `identity_claim` | `"sub"` | verified claim that identifies the local account |
| `admission` | *(empty)* | **required**: `authenticated`, `claim`, `registered`, or `existing` |
| `auto_provision` | `false` | let an unknown verified identity create an account |
| `claim.path` | *(empty)* | JSON Pointer into verified claims for `admission = "claim"` |
| `claim.values` | `[]` | accepted values at that pointer |
| `claim.match` | `"any"` | `any` or `all` |
| `registered_claims` | `[]` | claims compared with the allowlist; defaults to `identity_claim` |
| `revocation.mode` | *(empty)* | **required**: `off`, `token`, `subject`, or `both` |
| `revocation.on_unavailable` | `"refuse"` | `refuse` or `admit` when the revocation store cannot answer |
| `revocation.max_propagation_delay` | `"0s"` | revocation-result cache duration; zero disables the cache |
| `dev.verify_tokens` | `false` | verify tokens under `pw dev` too; without it, `pw dev` admits an unverified token from loopback |

`registered` admission and every revocation mode except `off` require the
relational auth tables and `middleware.rdb`. The other admission rules can stay
stateless. `protection.unauthenticated` must be `unauthorized`, and
`security.csrf.enabled` must be false because this mode has no session secret.
See [JWT-only API servers](/guides/backend/authentication/#jwt-only-api-servers).

### `[auth.server]`

The built-in OAuth 2.1 authorization server, for MCP clients. It issues
access tokens for the people who sign in with this deployment's login methods,
so it needs a mode that has one, which `jwt_only` does not. It verifies the
tokens it issued itself, with its own key, beside the browser sessions, so no
external issuer is involved.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | run the server |
| `issuer` | *(empty)* | **required**: the deployment's origin, e.g. `https://app.example.com` |
| `resources` | `[]` | **required**: resource URIs tokens are issued for, e.g. the MCP endpoint's URL |
| `signing_key` | *(empty)* | PEM RSA private key, at least 2048 bits; also `AUTH_SERVER_SIGNING_KEY`. Required outside development |
| `verification_keys` | `[]` | PEM RSA keys also published in the JWKS and accepted, never signed with; at most 4. For rotation |
| `access_token_ttl` | `"10m"` | access token lifetime; at most 1 hour |
| `refresh_token_ttl` | `"720h"` | refresh token lifetime; each use rotates it |
| `scopes` | `[]` | scopes offered beyond those the MCP operations declare |
| `dynamic_registration` | `false` | open `/oauth/register` (RFC 7591) to public clients that cannot publish a Client ID Metadata Document. A registration lives a day until a person approves the client, then a year |
| `requests_per_minute` | `60` | requests one address may make to `/oauth/authorize`, `/oauth/token`, `/oauth/revoke` and the device endpoints together; no off position. Counted per process |
| `dev.verify_tokens` | `false` | verify tokens under `pw dev` too; without it, `pw dev` admits an unverified token from loopback |

The endpoints are fixed. They are `/.well-known/oauth-authorization-server`,
`/oauth/authorize`, `/oauth/token`, `/oauth/revoke`, `/oauth/jwks.json`, and,
for the device authorization grant (RFC 8628), `/oauth/device_authorization`
and the page a person enters the device's code on, `/oauth/device`.
They are answered before the guard, so a client with no session reaches the
token endpoint. For the same reason the deployment's `security.ratelimit` does
not see them, and the server limits them itself: `requests_per_minute` per
address, and a fixed ceiling of 120 uncached client-metadata fetches a minute
for the whole process. Clients register through Client ID Metadata Documents:
a client's ID is the URL of its metadata, which the server fetches with
SSRF protections, and nothing is registered ahead of time. PKCE with S256 is
required. A refresh token is rotated on every use, and presenting a rotated
one again revokes the whole chain, its access tokens included. `/oauth/revoke` ends a grant when given a refresh token, and a single access token, by its `jti`, when given one; either way only the client the token was issued to can revoke it. Every bearer request checks the revocation records, so the auth backend must be one that can read without consuming, which every built-in backend can. Outside development, `issuer` and
`resources` must be https; plain http on localhost is a development
convenience only. Pair it with `server.mcp_authorization_servers =
["<issuer>"]`, so the MCP endpoint points clients here.

To rotate the signing key without invalidating a token, deploy three times.
First add the new key to `verification_keys`, and wait five minutes, which is
how long a client may cache the JWKS. Then make it `signing_key` and move the
old key to `verification_keys`, as its public half (`PUBLIC KEY` PEM) so the
private half can be destroyed. Once `access_token_ttl` has passed, every token
the old key signed has expired, and you remove it. A suspected leak skips the
waiting: replace `signing_key` at once and accept that every token is refused
and every client signs in again.

A client authenticates at the token endpoint in one of two ways. A public
client, which is what most MCP clients are, sends only its `client_id`. A
client whose metadata document declares `token_endpoint_auth_method =
"private_key_jwt"` and publishes its keys (`jwks` or `jwks_uri`) signs a client
assertion instead, and is held to that for every grant, so an intercepted code
is worth nothing without its key.

### `[auth.server.id_jag]`

Enterprise-managed authorization: the server redeems an identity assertion
(ID-JAG, the IETF draft that the MCP extension
`io.modelcontextprotocol/enterprise-managed-authorization` profiles) from the
organization's IdP for an access token, with no consent page. The person
signed in to the IdP, and the client asked the IdP for an assertion naming
this server. Setting `issuer` turns it on.

| Key | Default | Meaning |
| --- | --- | --- |
| `issuer` | *(empty)* | the IdP whose assertions are accepted; empty accepts none |
| `tenant` | *(empty)* | the `tenant` claim an assertion must carry. Set it for a multi-tenant IdP, or every other organization on it is trusted too |
| `discovery` | `"oauth"` | where the IdP's keys are found: `oauth` (RFC 8414) or `oidc` |
| `admission` | *(empty)* | **required** with an issuer: `authenticated`, `claim`, `registered`, or `existing`, as for a login |
| `auto_provision` | `false` | let an unknown person create an account |
| `claim.path`, `claim.values`, `claim.match`, `registered_claims` | | the admission rule, as under `[auth.jwt]` |
| `max_lifetime` | `"5m"` | longest exp-minus-iat accepted on an assertion; at most 1 hour |

The client must authenticate with `private_key_jwt`, and the assertion must
name it as `client_id`, because an assertion alone is a bearer credential. The
assertion's `typ` must be `oauth-id-jag+jwt`, its `aud` exactly this server's
issuer, and its `resource`, when present, one of `auth.server.resources`. The
account is resolved through admission from the IdP's `iss` and `sub`, so a
person who also signs in through `auth.oidc` with the same IdP is the same
account. No refresh token is issued: the client presents a fresh assertion.
Sender-constrained assertions (`cnf`) are refused, because the server does not
verify DPoP or mTLS.

## A key you set that the startup summary does not show

Many keys above answer to a parent switch. `server.api_doc_path` depends on
`server.api_doc`; every `[auth.oidc]` and `[auth.oauth]` key depends on
`auth.enabled`;
`observability.otel.endpoint` depends on `otel.enabled`.

When the parent is empty or false, the summary omits the dependents and keeps
the parent — an empty parent is the reason its dependents vanished, and printing
seven keys that decide nothing would bury the one that does. Binding is
unaffected: the value was read, it simply has nothing to act on yet. So a key
you set and cannot find in the summary is a question about its parent, not about
your spelling.

## The list your binary actually has

The tables here cover the framework and the authentication plugin. Your build
also carries whatever your own packages registered, and only the binary knows
the union:

```sh
./myapp --generate-config toml > config.dev.toml
./myapp --generate-config env > .env.example
```

Because the scaffold is assembled from registrations present in that build, it
is the authoritative list for that binary — including your `[app]` prefix and
excluding any framework capability you never imported. Adding a struct and
rerunning the command is how the new keys appear; nothing here needs editing.
See [Custom Commands](/guides/architecture/custom-commands/).

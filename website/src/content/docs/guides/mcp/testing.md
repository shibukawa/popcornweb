---
title: Testing agents
description: Assert what an agent sees with pwtest.Agent, next to the tests of what a person sees, and run the OAuth flow end to end the way plugin/auth/mcpe2e does.
sidebar:
  order: 8
---

An application with two audiences needs tests from both sides. A browser test
says a person can add an item. It does not say an agent can, because the agent
reaches the same function through a different entry, with different names (a
bundle, an action), different failures (an `isError` result, not a `422`) and
different authentication. `pwtest.Agent` is a test's MCP client. It calls the
endpoint the way an agent does, so a test can say what an agent sees, beside the
tests that say what a person sees.

:::note[Before you start]
These tests use the harness from [Testing](/productivity/testing/), which starts
the application with its middleware chain and a database. This page adds only
what is specific to MCP.
:::

## A first agent test

`pwtest.NewAgent` takes the test, an `Exchanger` that runs one request through a
real server, and the endpoint's path. The MCP endpoint is part of the
application's middleware chain, so the server has to be the application started
the way `main` starts it, with `server.origin` naming the address the test
reaches it at. `testutil.TestRun` does that,
and a few lines turn its running server into an exchanger:

```go
package main

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/popcornweb/testutil"
)

// served runs an Agent's requests through the running test server, so an
// agent passes through the whole middleware chain a deployment has.
type served struct {
	t      *testing.T
	server *testutil.Server
}

func (s served) Exchange(request pwtest.Request) pwtest.Response {
	s.t.Helper()
	built, err := http.NewRequest(request.ResolvedMethod(), s.server.URL+request.ResolvedTarget(), bytes.NewReader(request.Body))
	if err != nil {
		s.t.Fatal(err)
	}
	for _, header := range request.SortedHeader() {
		built.Header.Add(header.Name, header.Value)
	}
	response, err := s.server.Client().Do(built)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return pwtest.Response{Status: response.StatusCode, Header: response.Header, Body: body}
}

func TestAgentReadsTheList(t *testing.T) {
	server := testutil.TestRun(t, mux(), func(config *testutil.Config) {
		config.Update(func(server *pw.ServerConfig) {
			server.MCP = "/mcp"
			server.Origin = "http://127.0.0.1"
		})
	})
	agent := pwtest.NewAgent(t, served{t, server}, "/mcp")

	t.Logf("tools/list: %v", agent.ToolNames())
	if result := agent.Call("todos.list", ""); result.IsError {
		t.Fatalf("todos.list: %s", result.Text)
	}
}
```

`mux()` is the application's own mux, composed as `main` composes it; the todo
example defines it once in its test file. Pass `TestRun` the database and
migration options your Resources need, as [Testing](/productivity/testing/#options)
describes; the todo list reads PostgreSQL, so the example adds
`testutil.WithDatabase` and `testutil.WithMigrations`. A test of the endpoint alone, without
an application around it, can pass `testutil.NewHarness(t, handler)` instead,
which is an exchanger already.

The agent speaks revision 2026-07-28, which has no session and no handshake.
Each call is one `POST` carrying its own `_meta` and the headers the transport
requires, so the agent needs no setup.

Its methods mirror what a client does. `Tools` returns `tools/list` with each
tool's schemas and its hints (`ReadOnly`, `Destructive`, `Idempotent`,
`OpenWorld`, `AppOnly`), and `ToolNames` just the names. `Call(name, arguments)`
runs `tools/call` with a JSON arguments object, or `""` for none, and returns
the first text block as `Text`, the `Structured` result, and `IsError`. `Read`
runs `resources/read` on an absolute URI and returns its `Data`.

The split between failures is deliberate. A JSON-RPC error fails the test
immediately, because it means the call never reached a tool. A tool's own
failure, such as a `pw.ToolFailure`, is an `IsError` result the test inspects.
When the protocol error is what you expect, use `CallRaw`, which returns it as a
`*pwtest.ProtocolError` with its code and HTTP status instead of failing.
`RequestRaw` sends any other method, such as `server/discover` or
`skills/list`.

Two variations cover the other kinds of client. `AsHost()` returns an agent that
declares the MCP Apps extension, as Claude or ChatGPT do, so it is also shown
the app-only operations and every bundled operation under its own name. Its
tools report the `View` a host would open, and its results the `Page` and
`PageHTML` it would show, as [Pages in an MCP App](/guides/mcp/apps/#testing)
describes. Setting
`agent.Origin` sends an `Origin` header, which is how a test proves a foreign
page is refused.

## The end-to-end pattern

`examples/todo/popcornweb/cmd/popcornweb/app_test.go` is the pattern to copy.
It starts the application as `main` wires it, against a real PostgreSQL run in
the test process, with the session, CSRF and partial updates that
`config.dev.toml` turns on, and tests the browser and the agent against the same
server through the `served` exchanger above.

The test then makes a change as an agent and checks that a person sees it:

```go
func TestAgentOverMCP(t *testing.T) {
	server := app(t)
	agent := pwtest.NewAgent(t, served{t, server}, "/mcp")
	tools := map[string]pwtest.Tool{}
	for _, tool := range agent.Tools() {
		tools[tool.Name] = tool
	}

	added := callOperation(t, agent, tools, "todos.add", `{"title":"from an agent"}`)
	if added.IsError || !strings.Contains(string(added.Structured), `"title":"from an agent"`) {
		t.Fatalf("todos.add: %+v", added)
	}
	if refused := callOperation(t, agent, tools, "todos.delete", `{"id":42}`); !refused.IsError ||
		!strings.Contains(refused.Text, "there is no todo item 42") {
		t.Errorf("todos.delete of nothing: %+v", refused)
	}

	read := agent.Read(origin + "/_r/todos")
	if !strings.Contains(string(read.Data), `"title":"from an agent"`) {
		t.Errorf("resources/read: %s", read.Data)
	}

	// The page shows the same data.
	if _, page := newBrowser(t, server).get("/"); !strings.Contains(page, "from an agent") {
		t.Errorf("the page does not show the agent's change:\n%s", page)
	}
}
```

`app`, `newBrowser` and `origin` are the file's own helpers. `callOperation` is
the one worth copying as is. It calls an operation by its ID however the
endpoint exposes it: as a tool of its own when it is alone in its tier, or as an
`action` of the bundle it shares. A test written against operation IDs keeps
passing when a new tool joins a group and turns a single tool into a bundle.

For an application whose operations need a signed-in person, the exchanger
carries the person's cookies. `examples/auction/cmd/auction/app_test.go` signs a
browser in through the development identity provider, then wraps that browser's
client as the exchanger, so the agent calls as that account. The same test then
checks the record rules reach the agent as the tool's own message.

## The OAuth flow

A test with a session does not exercise the path a real MCP client takes once
`server.mcp_authorization_servers` is set. `plugin/auth/mcpe2e` in the
repository is the reference for that test. It runs the whole path in one
process with real listeners and the development identity provider:

1. A call with no token gets `401`, and the challenge names the
   protected-resource metadata.
2. The metadata names the deployment's own authorization server, and its
   metadata names the endpoints and scopes.
3. The person logs in and consents in a cookie-carrying client, and the agent
   exchanges the code with a PKCE verifier.
4. The tool runs with the access token, as that person.
5. Revoking the refresh token ends the access token at once.

A second test asks for a token without the tool's scope and checks the `403`
names it. Copy the shape when your application has its own scopes: one test that
the flow works, and one per scope that a token without it is refused. The
package is its own because framework configuration is parsed once per process,
and so should yours be.

## What not to test this way

Do not use the agent to test the function's logic. `todos.Add` is a Go function;
call it directly in a unit test with a context and an input. The agent tests are
for what only the endpoint adds: the names a model sees, the bundling, the
annotations, the scope and `Authorize` answers, and that a change made by one
audience is visible to the other.

Under `pw dev` you can instead connect a real client, as
[The MCP endpoint](/guides/mcp/endpoint/#connecting-a-client) shows, which is
the quickest way to read how a model actually uses your descriptions.

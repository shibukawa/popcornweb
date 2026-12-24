package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"todo-popcornweb/handlers"
	"todo-popcornweb/pages"

	"github.com/shibukawa/pgmem/pgmemtest"
	"github.com/shibukawa/popcornweb/database/postgres"
	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/popcornweb/testutil"
	"github.com/shibukawa/tinybind-go/configbind"
)

// The tests run the application as main wires it, against a real PostgreSQL
// that pgmem runs inside the test process, so go test needs no database set
// up beforehand.
var fixture *pgmemtest.Fixture

func TestMain(m *testing.M) {
	// Configuration comes from the test, not from a file next to it.
	pw.SetConfigLoadOptions(configbind.LoadOptions{
		Vendor: "popcornweb-test", Tool: "todo", FileName: "missing.toml",
		Args: []string{}, Environ: []string{},
	})
	os.Exit(pgmemtest.Run(m, pgmemtest.Options{MaxForks: 2}, func(f *pgmemtest.Fixture) { fixture = f }))
}

const origin = "http://127.0.0.1"

// app starts the application on its own copy of the database, with what
// config.dev.toml turns on: a cookie session and CSRF for the page, partial
// updates, and the MCP endpoint.
func app(t *testing.T) *testutil.Server {
	t.Helper()
	return testutil.TestRun(t, mux(), func(config *testutil.Config) {
		config.Update(func(server *pw.ServerConfig) {
			server.MCP = "/mcp"
			server.MCPOrigin = origin
		})
		config.Update(func(html *pw.HTMLConfig) {
			html.Update.Enabled = true
			html.Update.ValidatorKey = base64.StdEncoding.EncodeToString(make([]byte, 32))
		})
		config.Update(func(middleware *pw.MiddlewareConfig) {
			middleware.RDB = pw.RDBConfig{Enabled: true}
		})
		config.Update(func(security *pw.SecurityConfig) {
			security.CSRF.Enabled = true
			// Spelled out because this config is built in code, and the
			// default lives in a struct tag only the file decoder reads.
			security.CSRF.Include = []string{"/**"}
		})
		config.Update(func(session *pw.SessionConfig) {
			session.Enabled = true
			session.Backend = "cookie"
			session.Retention = time.Hour
			session.Cookie.Secure = false
			session.Keyring.Secret = base64.StdEncoding.EncodeToString(make([]byte, 32))
		})
	}, testutil.WithDatabase(postgres.FromPool(fixture.PgxPool(t))), testutil.WithMigrations("../../migrations"))
}

// mux is the application's mux, composed once as main composes it: the
// handlers package registers on a mux of its own at init.
var mux = sync.OnceValue(func() *pw.ServeMux {
	mux := handlers.Handlers()
	pages.Register(mux)
	return mux
})

// browser is a client with no script: it keeps cookies and follows the page's
// redirects, which is all a form needs.
type browser struct {
	t      *testing.T
	base   string
	client *http.Client
	csrf   string
}

func newBrowser(t *testing.T, server *testutil.Server) *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, base: server.URL, client: &http.Client{Jar: jar}}
}

var csrfField = regexp.MustCompile(`name="_csrf" value="([^"]+)"`)

func (b *browser) read(response *http.Response, err error) (int, string) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if match := csrfField.FindSubmatch(body); match != nil {
		b.csrf = string(match[1])
	}
	return response.StatusCode, string(body)
}

func (b *browser) get(path string) (int, string) {
	b.t.Helper()
	request, err := http.NewRequest(http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	return b.read(b.client.Do(request))
}

// post submits a form the page rendered: its fields, the tool it names, and
// the CSRF token every form carries.
func (b *browser) post(operation string, fields url.Values, header http.Header) *http.Request {
	b.t.Helper()
	fields.Set("_action", operation)
	fields.Set("_csrf", b.csrf)
	request, err := http.NewRequest(http.MethodPost, b.base+"/", strings.NewReader(fields.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header = header
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// A browser names the page's origin on a POST, and CSRF checks it.
	request.Header.Set("Origin", b.base)
	return request
}

func (b *browser) submit(operation string, fields url.Values) (int, string) {
	b.t.Helper()
	return b.read(b.client.Do(b.post(operation, fields, http.Header{"Accept": {"text/html"}})))
}

// A person with no script adds, completes and deletes an item. Each form runs
// a tool and redirects back, and the page that comes back is a fresh load of
// the Resource.
func TestBrowserWithoutScript(t *testing.T) {
	b := newBrowser(t, app(t))
	status, page := b.get("/")
	if status != 200 || !strings.Contains(page, `<p class="count">0 items</p>`) ||
		!strings.Contains(page, `name="_action" value="todos.add"`) || b.csrf == "" {
		t.Fatalf("empty list: %d\n%s", status, page)
	}

	status, page = b.submit("todos.add", url.Values{"title": {"write <tests> & ship"}})
	if status != 200 || !strings.Contains(page, `<span class="title">write &lt;tests&gt; &amp; ship</span>`) ||
		!strings.Contains(page, `<li class="open">`) || !strings.Contains(page, `<p class="count">1 items</p>`) {
		t.Fatalf("after add: %d\n%s", status, page)
	}
	if !strings.Contains(page, `value="todos.toggle"`) || !strings.Contains(page, `value="todos.delete"`) {
		t.Errorf("an item has no toggle and delete forms:\n%s", page)
	}

	if status, page = b.submit("todos.toggle", url.Values{"id": {"1"}}); status != 200 || !strings.Contains(page, `<li class="done">`) {
		t.Fatalf("after toggle: %d\n%s", status, page)
	}
	if status, page = b.submit("todos.delete", url.Values{"id": {"1"}}); status != 200 || !strings.Contains(page, `<p class="count">0 items</p>`) {
		t.Fatalf("after delete: %d\n%s", status, page)
	}

	// The tool's own refusals reach the person: the binder's check is a 400,
	// and an item that is not there is the tool's message with a 422.
	if status, page = b.submit("todos.add", url.Values{"title": {""}}); status != http.StatusBadRequest {
		t.Errorf("an empty title: %d\n%s", status, page)
	}
	if status, page = b.submit("todos.toggle", url.Values{"id": {"99"}}); status != http.StatusUnprocessableEntity ||
		!strings.Contains(page, "there is no todo item 99") {
		t.Errorf("a missing item: %d\n%s", status, page)
	}

	// The JSON list the benchmark reads is the same Resource.
	b.submit("todos.add", url.Values{"title": {"one"}})
	if status, body := b.read(b.client.Get(b.base + "/api/todos")); status != 200 ||
		strings.TrimSpace(body) != `{"todos":[{"id":2,"title":"one","done":false}]}` {
		t.Errorf("api: %d %s", status, body)
	}
}

// With the runtime loaded, a submit asks for an update rather than a page, and
// the redirect back arrives as the directive the runtime follows in place.
func TestBrowserWithScriptGetsAnUpdate(t *testing.T) {
	b := newBrowser(t, app(t))
	b.get("/")
	header := http.Header{"Pw-Render": {"action"}, "Pw-Build": {pw.UpdateBuildID()}}
	// The runtime posts with redirect: "error", so a raw 303 would fail it.
	b.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := b.client.Do(b.post("todos.add", url.Values{"title": {"partial"}}, header))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Pw-Render") != "action" ||
		!strings.Contains(string(body), `"navigate":"/"`) {
		t.Fatalf("an update submit: %d %v\n%s", response.StatusCode, response.Header, body)
	}
	b.client.CheckRedirect = nil
	if _, page := b.get("/"); !strings.Contains(page, `<span class="title">partial</span>`) {
		t.Errorf("the tool did not run:\n%s", page)
	}
}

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

// An agent reaches the same functions over MCP: it reads the list as a
// Resource, changes it with the tools, and a person sees what it did.
func TestAgentOverMCP(t *testing.T) {
	server := app(t)
	agent := pwtest.NewAgent(t, served{t, server}, "/mcp")
	tools := map[string]pwtest.Tool{}
	for _, tool := range agent.Tools() {
		tools[tool.Name] = tool
	}
	t.Logf("tools/list: %v", agent.ToolNames())

	added := callOperation(t, agent, tools, "todos.add", `{"title":"from an agent"}`)
	if added.IsError || !strings.Contains(string(added.Structured), `"title":"from an agent"`) {
		t.Fatalf("todos.add: %+v", added)
	}
	if toggled := callOperation(t, agent, tools, "todos.toggle", `{"id":1}`); toggled.IsError || toggled.Text != "Todo 1 is done." {
		t.Errorf("todos.toggle: %+v", toggled)
	}
	if refused := callOperation(t, agent, tools, "todos.delete", `{"id":42}`); !refused.IsError ||
		!strings.Contains(refused.Text, "there is no todo item 42") {
		t.Errorf("todos.delete of nothing: %+v", refused)
	}

	read := agent.Read(origin + "/_r/todos")
	if !strings.Contains(string(read.Data), `"todos":[{"id":1,"title":"from an agent","done":true}]`) {
		t.Errorf("resources/read: %+v %s", read, read.Data)
	}

	// The page shows the same data.
	if _, page := newBrowser(t, server).get("/"); !strings.Contains(page, `<li class="done"> <span class="title">from an agent</span>`) {
		t.Errorf("the page does not show the agent's change:\n%s", page)
	}
}

// callOperation calls an operation by its ID however the endpoint exposes it:
// as a tool of its own, or as an action of the tool its risk tier shares
// (server.mcp_bundle = "tier", the default).
func callOperation(t *testing.T, agent *pwtest.Agent, tools map[string]pwtest.Tool, operation, arguments string) pwtest.ToolResult {
	t.Helper()
	if _, ok := tools[operation]; ok {
		return agent.Call(operation, arguments)
	}
	action := operation[strings.LastIndex(operation, ".")+1:]
	for name, tool := range tools {
		if !tool.ReadOnly && strings.Contains(string(tool.InputSchema), `"`+action+`"`) {
			return agent.Call(name, `{"action":"`+action+`","args":`+arguments+`}`)
		}
	}
	t.Fatalf("no tool carries %s: %v", operation, agent.ToolNames())
	return pwtest.ToolResult{}
}

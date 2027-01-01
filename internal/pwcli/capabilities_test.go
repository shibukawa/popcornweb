package pwcli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// capabilityProject writes a project with a resources/ and a tools/ tree, the
// way an application lays them out, and a test that calls them over MCP.
func capabilityProject(t *testing.T, fastHTTP bool) string {
	t.Helper()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile(filepath.Join(repository, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	tinybind := ""
	for _, line := range strings.Split(string(own), "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "github.com/shibukawa/tinybind-go" {
			tinybind = fields[1]
		}
	}
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.test/capabilities\n\ngo 1.27.0\n\n"+
		"require (\n\tgithub.com/shibukawa/popcornweb v0.0.0\n\tgithub.com/shibukawa/tinybind-go "+tinybind+"\n)\n\n"+
		"replace github.com/shibukawa/popcornweb => "+filepath.ToSlash(repository)+"\n")
	project := "[project]\nname = \"capabilities\"\nmain = \"./cmd/app\"\ndatabase = \"sqlite\"\n"
	if fastHTTP {
		project += "fasthttp = true\n"
	}
	writeTestFile(t, filepath.Join(root, "popcornweb.toml"), project+"\n[generate]\n"+
		"handlers = []\ntemplates = []\nconfig = []\nresources = [\"resources\"]\ntools = [\"tools\"]\nskills = [\"skills\"]\npages = [\"pages\"]\nqueries = [\"queries\"]\n")
	// The resource the page loads imports a query package this run writes, as
	// a resource reading a database does. Compiling the page tree before that
	// package is on disk failed every clean checkout of such a project.
	writeNestedTestFile(t, filepath.Join(root, "queries", "doc.go"), "// Package queries is the data access.\npackage queries\n")
	writeNestedTestFile(t, filepath.Join(root, "queries", "users.pw.sql"), `package queries

type UserRow {
  id: int
  name: string
}

export statement FindUser(id: int): sql.one<UserRow> {
SELECT id, name FROM users WHERE id = {id}
}
`)
	// A page that reads users.get through load and posts to users.retire, so
	// a person in a browser reaches the same code an agent does over MCP.
	// The route root holds a Go file before generation, so the first go mod
	// tidy finds the package the test imports.
	writeNestedTestFile(t, filepath.Join(root, "pages", "doc.go"), "// Package pages is the page tree.\npackage pages\n")
	writeNestedTestFile(t, filepath.Join(root, "pages", "users", "id_", "page.pw.html"), `package id_

import "example.test/capabilities/resources/users"

load user = users.Get(id: id)

export component Page(id: int): html {
  <h1>{user.Name}</h1>
  <form server-action="users.retire">
    <input type="hidden" name="id" value={id}/>
    <input name="reason" required/>
    <button>Retire</button>
  </form>
}
`)
	writeNestedTestFile(t, filepath.Join(root, "cmd", "app", "pages_test.go"), `//go:build !fasthttp

package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"example.test/capabilities/pages"
	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwruntime"
)

func serve(t *testing.T, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	secret, err := pwruntime.NewCSRFSecret(nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := pw.NewServeMux()
	pages.Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request.WithContext(pwruntime.WithCSRFSecret(request.Context(), secret)))
	return recorder
}

// post submits a form as a signed-in person, whose session holds the scope
// users.retire declares.
func post(t *testing.T, path string, values url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(pwruntime.WithAuthentication(request.Context(),
		pwruntime.Authentication{Authenticated: true, Subject: "ann", Method: "session"}))
	return serve(t, request)
}

func TestPagesLoadAndPost(t *testing.T) {
	page := serve(t, httptest.NewRequest(http.MethodGet, "/users/42", nil))
	if page.Code != 200 || !strings.Contains(page.Body.String(), "<h1>Ann</h1>") ||
		!strings.Contains(page.Body.String(), `+"`"+`value="users.retire"`+"`"+`) {
		t.Errorf("page: %d\n%s", page.Code, page.Body)
	}
	// The audit resource's Authorize refuses this anonymous reader, and a
	// page loading it is refused the same way rather than rendering it.
	if audit := serve(t, httptest.NewRequest(http.MethodGet, "/audit", nil)); audit.Code != 403 || strings.Contains(audit.Body.String(), "secret") {
		t.Errorf("a page loading a refused resource: %d\n%s", audit.Code, audit.Body)
	}
	if start := serve(t, httptest.NewRequest(http.MethodGet, "/start", nil)); start.Code != 303 ||
		start.Header().Get("Location") != "/welcome" || strings.Contains(start.Body.String(), "ready") {
		t.Errorf("a page whose load redirects: %d %v\n%s", start.Code, start.Header(), start.Body)
	}
	if missing := serve(t, httptest.NewRequest(http.MethodGet, "/users/404", nil)); missing.Code != 404 {
		t.Errorf("a load of nothing: %d\n%s", missing.Code, missing.Body)
	}
	if retired := post(t, "/users/3", url.Values{"_action": {"users.retire"}, "id": {"3"}, "reason": {"moved"}}); retired.Code != 303 ||
		retired.Header().Get("Location") != "/users/3" {
		t.Errorf("retire: %d %v\n%s", retired.Code, retired.Header(), retired.Body)
	}
	if refused := post(t, "/users/2", url.Values{"_action": {"users.retire"}, "id": {"2"}, "reason": {"x"}}); refused.Code != 422 ||
		!strings.Contains(refused.Body.String(), "user 2 is already retired") {
		t.Errorf("a tool failure: %d\n%s", refused.Code, refused.Body)
	}
}
`)
	// The same page on the second build: pwfast's dispatcher and binder.
	writeNestedTestFile(t, filepath.Join(root, "cmd", "app", "pages_fast_test.go"), `//go:build fasthttp

package main

import (
	"net/url"
	"strings"
	"testing"

	"example.test/capabilities/pages"
	"github.com/shibukawa/popcornweb/fasttestutil"
	"github.com/shibukawa/popcornweb/pwfast"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

func TestPagesLoadAndPostOnFastHTTP(t *testing.T) {
	secret, err := pwruntime.NewCSRFSecret(nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := pwfast.NewServeMux()
	pages.Register(mux)
	handler := func(r *fasthttp.RequestCtx) {
		pwruntime.StoreCSRFSecret(r, secret)
		mux.Handler(r)
	}
	page := fasttestutil.Exchange(t, handler, pwtest.Request{Target: "/users/42"})
	if page.Status != 200 || !strings.Contains(page.Text(), "<h1>Ann</h1>") {
		t.Errorf("page: %d\n%s", page.Status, page.Text())
	}
	start := fasttestutil.Exchange(t, handler, pwtest.Request{Target: "/start"})
	if start.Status != 303 || start.Get("Location") != "/welcome" {
		t.Errorf("a page whose load redirects: %d %v\n%s", start.Status, start.Header, start.Text())
	}
	form := url.Values{"_action": {"users.retire"}, "id": {"3"}, "reason": {"moved"}}.Encode()
	signedIn := func(r *fasthttp.RequestCtx) {
		pwruntime.StoreAuthentication(r, pwruntime.Authentication{Authenticated: true, Subject: "ann", Method: "session"})
		handler(r)
	}
	retired := fasttestutil.Exchange(t, signedIn, pwtest.Request{Method: "POST", Target: "/users/3",
		Header: map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}}, Body: []byte(form)})
	if retired.Status != 303 || retired.Get("Location") != "/users/3" {
		t.Errorf("retire: %d %v\n%s", retired.Status, retired.Header, retired.Text())
	}
}
`)
	writeNestedTestFile(t, filepath.Join(root, "skills", "user-admin", "SKILL.md"),
		"---\nname: user-admin\ndescription: How to look users up and retire them.\n---\n\nRead users.get first, then call users.retire.\n")
	writeNestedTestFile(t, filepath.Join(root, "skills", "user-admin", "references", "policy.md"), "# Retirement policy\n")
	// The application imports neither tree. The generated bootstrap in its
	// main package links them, which this test checks by building main and by
	// reading the bootstrap.
	writeNestedTestFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\n\nfunc main() {}\n")
	writeNestedTestFile(t, filepath.Join(root, "resources", "users", "types.go"), `package users

// GetInput names one user.
type GetInput struct {
	// The user's ID.
	ID int `+"`input:\"id\" check:\"min=1\"`"+`
}

// User is one user.
type User struct {
	ID   int    `+"`json:\"id\"`"+`
	Name string `+"`json:\"name\"`"+`
}
`)
	writeNestedTestFile(t, filepath.Join(root, "resources", "users", "get.go"), `package users

import (
	"context"

	"example.test/capabilities/queries"

	"github.com/shibukawa/popcornweb/pw"
)

const GetURI = "users/{id}"

// Get returns one user.
func Get(ctx context.Context, in GetInput) (User, error) {
	if in.ID == 404 {
		return User{}, pw.ErrNotFound
	}
	return User{ID: in.ID, Name: "Ann"}, nil
}

var GetOptions = pw.ResourceOptions{Title: "A user"}

// The generated query this package depends on, so it cannot type-check
// before the query stage is written.
var _ = queries.FindUser
`)
	writeNestedTestFile(t, filepath.Join(root, "tools", "users", "retire.go"), `package users

import (
	"context"
	"strconv"

	"github.com/shibukawa/popcornweb/pw"
)

// RetireInput is what Retire takes.
type RetireInput struct {
	// The user to retire.
	ID int `+"`input:\"id\" check:\"min=1\"`"+`
	// Why. Kept in the audit log.
	Reason string `+"`input:\"reason\" check:\"required\"`"+`
}

// Retired is what Retire reports.
type Retired struct {
	ID int `+"`json:\"id\"`"+`
}

// Retire marks a user as retired.
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[Retired], error) {
	if in.ID == 2 {
		return pw.ToolResult[Retired]{}, pw.ToolFailure("user 2 is already retired")
	}
	return pw.ToolResult[Retired]{Structured: Retired{ID: in.ID}, Text: "User " + strconv.Itoa(in.ID) + " is retired."}, nil
}

var RetireOptions = pw.ToolOptions{Scope: "users:write"}

func format(id int) string { return strconv.Itoa(id) }
`)
	// A resource only administrators may read, and a page that loads it: the
	// page's load is held to the resource's Authorize too.
	writeNestedTestFile(t, filepath.Join(root, "resources", "users", "audit.go"), `package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// AuditInput takes nothing.
type AuditInput struct{}

// AuditLog is the audit log.
type AuditLog struct {
	Entries []string `+"`json:\"entries\"`"+`
}

const AuditURI = "audit"

// Audit returns the audit log.
func Audit(ctx context.Context, in AuditInput) (AuditLog, error) {
	return AuditLog{Entries: []string{"secret"}}, nil
}

var AuditOptions = pw.ResourceOptions{Authorize: adminsOnly}

func adminsOnly(ctx context.Context) error {
	if pw.RequestAuthenticationContext(ctx).Subject != "admin" {
		return pw.Forbidden()
	}
	return nil
}
`)
	writeNestedTestFile(t, filepath.Join(root, "pages", "audit", "page.pw.html"), `package audit

import "example.test/capabilities/resources/users"

load log? = users.Audit()

export component Page(): html {
  {if log}<ul>{for entry in log.Entries}<li>{entry}</li>{/for}</ul>{/if}
}
`)
	// The resource's Authorize cannot be read, so the page declares it may be
	// drawn without an account; a refusal that is not about signing in still
	// fails the page.
	writeNestedTestFile(t, filepath.Join(root, "pages", "audit", "page.go"), pageAccessOptional("audit"))
	// A resource whose Authorize redirects, which is how a page sends a visitor
	// elsewhere for a reason that is not about the data: the page that loads it
	// is answered with the redirect before anything is written.
	writeNestedTestFile(t, filepath.Join(root, "resources", "users", "onboarding.go"), `package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// OnboardingInput takes nothing.
type OnboardingInput struct{}

// OnboardingState is how far the caller got.
type OnboardingState struct {
	Done bool `+"`json:\"done\"`"+`
}

const OnboardingURI = "onboarding"

// Onboarding reports whether the caller finished setting up.
func Onboarding(ctx context.Context, in OnboardingInput) (OnboardingState, error) {
	return OnboardingState{Done: true}, nil
}

var OnboardingOptions = pw.ResourceOptions{Authorize: onboarded}

func onboarded(ctx context.Context) error {
	if pw.RequestAuthenticationContext(ctx).Subject == "" {
		return pw.SeeOther("/welcome")
	}
	return nil
}
`)
	writeNestedTestFile(t, filepath.Join(root, "pages", "start", "page.pw.html"), `package start

import "example.test/capabilities/resources/users"

load state? = users.Onboarding()

export component Page(): html {
  {if state}<p>{state.Done ? 'ready' : 'not yet'}</p>{/if}
}
`)
	writeNestedTestFile(t, filepath.Join(root, "pages", "start", "page.go"), pageAccessOptional("start"))
	// A role check declared on the operation, which generation passes through
	// to every entry.
	writeNestedTestFile(t, filepath.Join(root, "tools", "users", "promote.go"), `package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// PromoteInput names the user to promote.
type PromoteInput struct {
	ID int `+"`input:\"id\"`"+`
}

// Promoted reports the promotion.
type Promoted struct {
	ID int `+"`json:\"id\"`"+`
}

// Promote makes a user an administrator.
func Promote(ctx context.Context, in PromoteInput) (Promoted, error) {
	return Promoted{ID: in.ID}, nil
}

var PromoteOptions = pw.ToolOptions{Effect: pw.EffectAdditive, Authorize: onlyAdmins}

func onlyAdmins(ctx context.Context) error {
	if pw.RequestAuthenticationContext(ctx).Subject != "admin" {
		return pw.Forbidden()
	}
	return nil
}
`)
	writeTestFile(t, filepath.Join(root, "cmd", "app", "mcp_test.go"), `package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/popcornweb/pwruntime"
)

func call(t *testing.T, s *pwmcp.Server, method, name, params string) string {
	t.Helper()
	body := `+"`"+`{"jsonrpc":"2.0","id":1,"method":"`+"`"+` + method + `+"`"+`","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`+"`"+`
	if params != "" {
		body += "," + params
	}
	body += "}}"
	headers := map[string]string{"mcp-protocol-version": "2026-07-28", "mcp-method": method, "mcp-name": name}
	response := s.Serve(context.Background(), pwmcp.Request{Method: "POST", Body: []byte(body),
		Header: func(h string) string { return headers[strings.ToLower(h)] }})
	if response.Status != 200 {
		t.Fatalf("%s: status %d: %s", method, response.Status, response.Body)
	}
	return string(response.Body)
}

func TestGeneratedCapabilities(t *testing.T) {
	s := pwmcp.NewServer(pwmcp.Implementation{Name: "app", Version: "1"}, pwmcp.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	pwmcp.Mount(s, pwruntime.DefaultCapabilities, pwmcp.MountOptions{ResourceBase: "https://app.example.com/_r/"})
	for _, c := range []struct{ method, name, params, want string }{
		{"tools/list", "", "", `+"`"+`"name":"users.retire"`+"`"+`},
		{"tools/list", "", "", `+"`"+`"description":"Retire marks a user as retired."`+"`"+`},
		{"tools/list", "", "", `+"`"+`"description":"Why. Kept in the audit log."`+"`"+`},
		{"tools/list", "", "", `+"`"+`"destructiveHint":true`+"`"+`},
		{"tools/call", "users.retire", `+"`"+`"name":"users.retire","arguments":{"id":3,"reason":"moved"}`+"`"+`, `+"`"+`"text":"User 3 is retired."`+"`"+`},
		{"tools/call", "users.retire", `+"`"+`"name":"users.retire","arguments":{"id":3,"reason":"moved"}`+"`"+`, `+"`"+`"structuredContent":{"id":3}`+"`"+`},
		{"tools/call", "users.retire", `+"`"+`"name":"users.retire","arguments":{"id":3}`+"`"+`, `+"`"+`"isError":true`+"`"+`},
		{"tools/call", "users.retire", `+"`"+`"name":"users.retire","arguments":{"id":2,"reason":"x"}`+"`"+`, `+"`"+`user 2 is already retired`+"`"+`},
		{"resources/templates/list", "", "", `+"`"+`"uriTemplate":"https://app.example.com/_r/users/{id}"`+"`"+`},
		{"resources/read", "https://app.example.com/_r/users/42", `+"`"+`"uri":"https://app.example.com/_r/users/42"`+"`"+`, `+"`"+`"text":"{\"id\":42,\"name\":\"Ann\"}"`+"`"+`},
		{"resources/read", "https://app.example.com/_r/users/404", `+"`"+`"uri":"https://app.example.com/_r/users/404"`+"`"+`, `+"`"+`resource not found`+"`"+`},
		{"skills/list", "", "", `+"`"+`"uri":"skill://user-admin/SKILL.md"`+"`"+`},
		{"skills/list", "", "", `+"`"+`"uri":"skill://user-admin/references/policy.md"`+"`"+`},
		{"resources/read", "skill://user-admin/SKILL.md", `+"`"+`"uri":"skill://user-admin/SKILL.md"`+"`"+`, `+"`"+`then call users.retire`+"`"+`},
		{"resources/read", "https://app.example.com/_r/users/0", `+"`"+`"uri":"https://app.example.com/_r/users/0"`+"`"+`, `+"`"+`invalid arguments`+"`"+`},
	} {
		if got := call(t, s, c.method, c.name, c.params); !strings.Contains(got, c.want) {
			t.Errorf("%s %s: %s\nwant it to contain %s", c.method, c.name, got, c.want)
		}
	}
	// Anonymous here, so PromoteOptions.Authorize refuses and the tool is not
	// listed.
	if got := call(t, s, "tools/list", "", ""); strings.Contains(got, "users.promote") {
		t.Errorf("a tool its Authorize refuses is listed: %s", got)
	}
}
`)
	return root
}

func runGo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("go", args...)
	command.Dir = dir
	// The proxy stays on. Unlike the offline fixtures elsewhere in this
	// package, this project depends on the whole framework, and tidy resolves
	// the test-only dependencies of its dependencies too. Those are in the
	// module cache of a machine that has run the full test suite, and not in
	// CI's.
	command.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}

// The whole path: pw generate scans the trees, tinybind generates the codecs
// and schemas, and the registration compiles and answers over MCP with the
// author's descriptions, defaults and errors.
func TestGenerateCapabilitiesEndToEnd(t *testing.T) {
	for _, fastHTTP := range []bool{false, true} {
		name := "net/http"
		if fastHTTP {
			name = "with a second fasthttp build"
		}
		t.Run(name, func(t *testing.T) {
			root := capabilityProject(t, fastHTTP)
			runGo(t, root, "mod", "tidy")
			t.Chdir(root)
			var output bytes.Buffer
			if err := runGenerate(context.Background(), []string{"--code-only"}, &output, &output); err != nil {
				t.Fatalf("generate: %v\n%s", err, &output)
			}
			for _, generated := range []string{
				filepath.Join("resources", "users", "capabilities_pw_gen.go"),
				filepath.Join("tools", "users", "capabilities_pw_gen.go"),
			} {
				if _, err := os.Stat(generated); err != nil {
					t.Fatalf("%s was not generated: %v\n%s", generated, err, &output)
				}
			}
			bootstrap, err := os.ReadFile(filepath.Join("cmd", "app", "popcornweb_bootstrap_pw_gen.go"))
			if err != nil || !bytes.Contains(bootstrap, []byte(`_ "example.test/capabilities/resources/users"`)) ||
				!bytes.Contains(bootstrap, []byte(`_ "example.test/capabilities/tools/users"`)) ||
				!bytes.Contains(bootstrap, []byte(`_ "example.test/capabilities/skills"`)) {
				t.Fatalf("the bootstrap does not link the trees: %v\n%s", err, bootstrap)
			}
			runGo(t, root, "mod", "tidy")
			runGo(t, root, "test", "-count=1", "./cmd/app")
			if fastHTTP {
				// tinybind writes the second build's own copy of the bindings
				// (tinybind_fasthttp_pw_gen.go), and the registration, which
				// names no transport, compiles against either.
				runGo(t, root, "test", "-count=1", "-tags", "fasthttp", "./cmd/app")
			}
		})
	}
}

func TestGenerateRefusesOverlappingCapabilityTrees(t *testing.T) {
	root := t.TempDir()
	for _, directory := range []string{"handlers", "tools"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.test/overlap\n\ngo 1.27.0\n")
	writeTestFile(t, filepath.Join(root, "popcornweb.toml"), "[project]\nname = \"overlap\"\n\n[generate]\n"+
		"handlers = [\"tools\"]\ntemplates = []\nqueries = []\nconfig = []\ntools = [\"tools\"]\n")
	t.Chdir(root)
	var output bytes.Buffer
	err := runGenerate(context.Background(), []string{"--code-only"}, &output, &output)
	if err == nil || !strings.Contains(err.Error(), "cannot share directories with another purpose") {
		t.Errorf("error %v\n%s", err, &output)
	}
}

// The budget is counted the way the endpoint serves: operations in one group
// and tier share a tool, and app-only operations cost nothing.
func TestToolBudgetWarning(t *testing.T) {
	root := t.TempDir()
	tool := func(group, name string, extra string) {
		directory := filepath.Join(root, "tools", group)
		source := "package " + group + "\n\nimport (\n\t\"context\"\n\n\t\"github.com/shibukawa/popcornweb/pw\"\n)\n\n" +
			"type " + operationName(name) + "Input struct{}\ntype " + operationName(name) + "Output struct{}\n\n" +
			"func " + operationName(name) + "(ctx context.Context, in " + operationName(name) + "Input) (" + operationName(name) + "Output, error) { return " + operationName(name) + "Output{}, nil }\n" + extra
		writeNestedTestFile(t, filepath.Join(directory, name+".go"), source)
	}
	scope := generationScope{Tools: []string{"tools"}}
	count := func() (string, error) {
		var directories []string
		entries, _ := os.ReadDir(filepath.Join(root, "tools"))
		for _, entry := range entries {
			directories = append(directories, filepath.Join(root, "tools", entry.Name()))
		}
		var output bytes.Buffer
		err := reportToolBudget(root, scope, directories, &output)
		return output.String(), err
	}

	// Thirty groups of one tool each is exactly the budget.
	for i := range 30 {
		tool("g"+strconv.Itoa(i), "run", "")
	}
	if output, err := count(); err != nil || output != "" {
		t.Fatalf("at the budget: %q %v", output, err)
	}
	// A second destructive tool in a group shares the first one's tool.
	tool("g0", "stop", "")
	// An app-only tool costs nothing.
	tool("g1", "reorder", "\nvar ReorderOptions = pw.ToolOptions{AppOnly: true}\n")
	if output, err := count(); err != nil || output != "" {
		t.Fatalf("still at the budget: %q %v", output, err)
	}
	// An additive tool is a different tier, so it is a tool of its own.
	tool("g2", "add", "\nvar AddOptions = pw.ToolOptions{Effect: pw.EffectAdditive}\n")
	output, err := count()
	if err != nil || !strings.Contains(output, "shows models 31 tools, over the budget of 30") {
		t.Errorf("over the budget: %q %v", output, err)
	}
}

func operationName(base string) string {
	return strings.ToUpper(base[:1]) + base[1:]
}

// pageAccessOptional is a page.go declaring the page SignInOptional.
func pageAccessOptional(pkg string) string {
	return "package " + pkg + "\n\nimport \"github.com/shibukawa/popcornweb/pw\"\n\nvar Access = pw.PageAccess{SignIn: pw.SignInOptional}\n"
}

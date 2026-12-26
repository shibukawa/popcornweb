// Package pagesfixture_test serves the committed page tree, so the generated
// registry is exercised as a running router rather than only compared as text.
//
// The tree itself is internal/pagesfixture/pages: a root page under a layout,
// and a dynamic route that loads a Resource from internal/pagesfixture/resources
// and whose form posts to a Tool in internal/pagesfixture/tools. internal/pwcli
// owns generating all three.
package pagesfixture_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/internal/pagesfixture/audit"
	"github.com/shibukawa/popcornweb/internal/pagesfixture/pages"
	_ "github.com/shibukawa/popcornweb/internal/pagesfixture/tools/users"
	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/testutil"
)

// fixtureMux registers the tree on a mux and installs a document shell.
//
// The shell is the fixture's own layout bound a second time: a wrapper is a
// wrapper, and reusing one keeps the fixture free of a second template while
// still proving that the registered document ends up outside the route's own
// layouts.
func fixtureMux(t *testing.T) *pw.ServeMux {
	t.Helper()
	mux := pw.NewServeMux()
	pages.Register(mux)
	return mux
}

// fixtureRequest is a request carrying a CSRF secret, which is what the session
// middleware supplies in a running application and what this fixture has no
// middleware stack to install.
//
// A page whose template declares a form action renders an unsafe form, and the
// module fails such a render outright rather than emitting an empty token. So
// the secret is not decoration here: without it the users page answers 500 and
// the reason reaches the log only.
func fixtureRequest(method, path string) *http.Request {
	request := httptest.NewRequest(method, path, nil)
	return request.WithContext(pwruntime.WithCSRFSecret(request.Context(), fixtureCSRFSecret))
}

// A real secret rather than any string: the token derivation decodes it and
// yields nothing when it cannot, so a placeholder would fail the render exactly
// as an absent one does, and say the same thing about it.
var fixtureCSRFSecret = func() string {
	secret, err := pwruntime.NewCSRFSecret(nil)
	if err != nil {
		panic(err)
	}
	return secret
}()

func TestMain(m *testing.M) {
	pw.RegisterHTMLDocument(pages.BindLayout(pages.LayoutParams{}))
	m.Run()
}

// A directory holding a page template answers its route, with no registration
// written by hand anywhere in this package.
func TestPagesServeDiscoveredRoutes(t *testing.T) {
	mux := fixtureMux(t)
	for _, testCase := range []struct {
		path string
		want []string
	}{
		{"/", []string{"<h1>home</h1>"}},
		{"/users/42?page=3", []string{
			"<p>page 3</p>",
			// The directory context of /users ran, and the page read it.
			`<p class="directory">Staff</p>`,
			// The heading is the load: users.Get ran with the route's id. A
			// client handler is lowered away and named on the element, so the
			// runtime finds every bound element with one indexed query.
			`<h1 data-tb-on="click:highlight">user 42</h1>`,
			// The form lowering: no action attribute, so a native submit goes to
			// the document URL, which already holds this page's path parameters,
			// and the selector is the operation ID.
			`<form data-tb-action="/_tool/users.retire" method="post">`,
			`<input type="hidden" name="_action" value="users.retire" />`,
			`name="_csrf"`,
		}},
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, fixtureRequest(http.MethodGet, testCase.path))
		body := recorder.Body.String()
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d\n%s", testCase.path, recorder.Code, body)
		}
		for _, want := range testCase.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body is missing %q:\n%s", testCase.path, want, body)
			}
		}
		// The registered document wraps the route's own layout, so the same
		// element appears twice and the outer one is the document.
		if strings.Count(body, `<main class="app">`) != 2 {
			t.Errorf("%s: document did not wrap the layout:\n%s", testCase.path, body)
		}
	}
}

// A load that fails stops the page before any byte is written, and its error
// chooses the status: a Resource that names nothing is a 404, not a page with a
// hole in it.
func TestPagesAnswerALoadErrorWithItsStatus(t *testing.T) {
	recorder := httptest.NewRecorder()
	fixtureMux(t).ServeHTTP(recorder, fixtureRequest(http.MethodGet, "/users/missing"))
	if recorder.Code != http.StatusNotFound || strings.Contains(recorder.Body.String(), "<section>") {
		t.Errorf("status %d, want 404 with no page\n%s", recorder.Code, recorder.Body.String())
	}
}

func postForm(t *testing.T, path string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	fixtureMux(t).ServeHTTP(recorder, request)
	return recorder
}

// A form's operation is reachable by a native submit, which is the half of
// the feature that needs no browser runtime at all.
//
// The form carries no action attribute, so the browser posts to the document
// URL, and the hidden selector names the operation. It runs as tools/call runs
// it, through the same binder, and the page answers post-redirect-get.
func TestPagesServeAFormOperation(t *testing.T) {
	recorder := postForm(t, "/users/42", url.Values{"_action": {"users.retire"}, "id": {"42"}, "reason": {"left"}})
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303\n%s", recorder.Code, recorder.Body.String())
	}
	// Back to the page it was submitted from, so a reload does not resubmit.
	if location := recorder.Header().Get("Location"); location != "/users/42" {
		t.Errorf("Location is %q, want the page it came from", location)
	}
	if !slices.Contains(audit.Entries(), "retired 42: left") {
		t.Errorf("the tool did not run: %v", audit.Entries())
	}
}

// A tool's Next is where the form goes afterwards, instead of the page itself.
func TestPagesFollowTheToolsNext(t *testing.T) {
	recorder := postForm(t, "/users/42", url.Values{"_action": {"users.retire"}, "id": {"42"}, "reason": {"replaced"}})
	if recorder.Code != http.StatusSeeOther || recorder.Header().Get("Location") != "/" {
		t.Errorf("status %d, Location %q, want 303 to /", recorder.Code, recorder.Header().Get("Location"))
	}
}

// The operation's own answers reach the person: the binder's refusal of a
// missing required input is a 400, and a ToolFailure is a 422 carrying its
// message.
func TestPagesAnswerAnOperationFailure(t *testing.T) {
	for name, testCase := range map[string]struct {
		values url.Values
		want   int
		says   string
	}{
		"a missing required input": {url.Values{"_action": {"users.retire"}, "id": {"42"}}, http.StatusBadRequest, ""},
		"a tool failure":           {url.Values{"_action": {"users.retire"}, "id": {"busy"}, "reason": {"x"}}, http.StatusUnprocessableEntity, "cannot be retired now"},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := postForm(t, "/users/42", testCase.values)
			if recorder.Code != testCase.want || !strings.Contains(recorder.Body.String(), testCase.says) {
				t.Errorf("status %d, want %d\n%s", recorder.Code, testCase.want, recorder.Body.String())
			}
		})
	}
}

// A page reaches only the operations its forms name, so a page is not a way
// to call any tool: an unknown selector is refused, and so is any operation
// the page does not post to.
func TestPagesServeOnlyTheirOwnOperations(t *testing.T) {
	for _, selector := range []string{"000000000000/Nothing", "users.purge", ""} {
		if recorder := postForm(t, "/users/42", url.Values{"_action": {selector}}); recorder.Code != http.StatusBadRequest {
			t.Errorf("selector %q: status %d, want 400\n%s", selector, recorder.Code, recorder.Body.String())
		}
	}
}

// A route with no page is not a route, and a page is GET only.
func TestPagesServeRejectsWhatIsNotAPage(t *testing.T) {
	mux := fixtureMux(t)
	for _, testCase := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/users", http.StatusNotFound},
		{http.MethodGet, "/nothing/here", http.StatusNotFound},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(testCase.method, testCase.path, nil))
		if recorder.Code != testCase.want {
			t.Errorf("%s %s: status %d, want %d", testCase.method, testCase.path, recorder.Code, testCase.want)
		}
	}
}

// A URL input that cannot be read is an error rather than a zero value, and it
// is answered through the framework's problem response.
func TestPagesServeRejectsUnreadableInput(t *testing.T) {
	mux := fixtureMux(t)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/users/42?page=x", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400\n%s", recorder.Code, recorder.Body.String())
	}
}

// The redraw endpoint, from the template annotation to the served region.
//
// Nothing in this package registers Card: the .pw.html source carries
// @reloadable, generation derived an init from that, and linking the package is
// what put it in the runtime registry. Serving it here is the only assertion
// that covers the whole chain, because every link in it is invisible in Go
// source a person wrote.
//
// It runs the real server rather than the mux, so the request passes through the
// same middleware an ordinary page request does — which is the point: the redraw
// is answered at the page's own URL and inherits everything that guards it.
func TestPagesServeRedrawsAnAnnotatedComponent(t *testing.T) {
	server := testutil.TestRun(t, fixtureMux(t), func(config *testutil.Config) {
		config.Update(func(html *pw.HTMLConfig) {
			html.Update.Enabled = true
			html.Update.ValidatorKey = "fixture-validator-key"
		})
		// The fixture registers no public filesystem, and startup refuses the
		// endpoint without one.
		config.Update(func(server *pw.ServerConfig) {
			server.Public.Enabled = false
		})
	})
	defer server.Close()

	// The browser asks the page it is on, naming the component in headers. That
	// is what puts the redraw behind the page's own authentication instead of a
	// reserved path with a protection rule of its own.
	request, err := http.NewRequest(http.MethodGet, server.URL+"/?page=7", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Pw-Render", "redraw")
	request.Header.Set("Pw-Kind", pages.CardKind)
	request.Header.Set("Pw-Instance", "card-1")
	// A redraw from another build is left to the page, so carrying the identity
	// is part of what the endpoint is being asked here.
	request.Header.Set("Pw-Build", pw.UpdateBuildID())
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("redraw: status %d\n%s", response.StatusCode, body)
	}
	// The parameter arrived through the generated typed decoder, so a rendered
	// 7 is what separates a real redraw from a page that merely rendered.
	if strings.Contains(string(body), "<h1>home</h1>") {
		t.Fatalf("the whole page was rendered rather than the one region:\n%s", body)
	}
	if !strings.Contains(string(body), "card page 7") {
		t.Errorf("redraw did not render the component:\n%s", body)
	}
}

// The shape a handler writes: name the page, not a list beside it. The set comes
// from what the page's markup can contain, folded at generation, so adding a
// component to the template is the only edit adding it to the surface needs.
//
// It compiles at all only because the page's parameters carry the set, which is
// the property under test here — a page reaching no reloadable component does
// not satisfy the constraint and this call would not build.
func TestRedrawTakesThePageItself(t *testing.T) {
	server := testutil.TestRun(t, pw.NewServeMux(), func(config *testutil.Config) {
		config.Update(func(html *pw.HTMLConfig) {
			html.Update.Enabled = true
			html.Update.ValidatorKey = "fixture-validator-key"
		})
		config.Update(func(server *pw.ServerConfig) {
			server.Public.Enabled = false
		})
	})
	defer server.Close()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/?page=3", nil)
	request.Header.Set("Pw-Render", "redraw")
	request.Header.Set("Pw-Kind", pages.CardKind)
	request.Header.Set("Pw-Instance", "card-1")
	request.Header.Set("Pw-Build", pw.UpdateBuildID())
	request = request.WithContext(server.Context())

	if !pw.Redraw(recorder, request, pages.Page) {
		t.Fatal("naming the page did not answer its redraw")
	}
	if body := recorder.Body.String(); !strings.Contains(body, "card page 3") {
		t.Errorf("the redraw did not render the component: %s", body)
	}
}

// The route table reports what the filesystem knows, which is the material a
// sitemap or a route inspector is built from.
func TestPagesRouteTable(t *testing.T) {
	want := map[string]string{
		"GET /{$}":        "",
		"GET /users/{id}": "users/id_",
	}
	if len(pages.Routes) != len(want) {
		t.Fatalf("route table: %+v", pages.Routes)
	}
	for _, route := range pages.Routes {
		directory, ok := want[route.Pattern]
		if !ok {
			t.Errorf("unexpected route %q", route.Pattern)
			continue
		}
		if route.Dir != directory {
			t.Errorf("%s: directory %q, want %q", route.Pattern, route.Dir, directory)
		}
	}
}

// The tree registers itself for MCP Apps: a page drawn alone, with its
// directory context and its load but no layout and no document, and the
// operations its forms name.
func TestPagesDrawAPageForAnMCPApp(t *testing.T) {
	views := pwruntime.RegisteredPages()
	if views == nil {
		t.Fatal("the tree registered no pages")
	}
	html, err := views.Render(context.Background(), "/users/42?page=3")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1", "user 42", "<p>page 3</p>", `<p class="directory">Staff</p>`,
		`<input type="hidden" name="_action" value="users.retire" />`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, `<main class="app">`) || strings.Contains(html, "<html") {
		t.Errorf("a layout or the document was drawn:\n%s", html)
	}
	// A view's form is sent as a tool call, so it is drawn with no token.
	if !strings.Contains(html, `name="_csrf" value=""`) {
		t.Errorf("a view's form carries a token:\n%s", html)
	}

	if _, err := views.Render(context.Background(), "/nowhere"); !errors.Is(err, pwruntime.ErrPageNotFound) {
		t.Errorf("an unknown path: %v", err)
	}
	if _, err := views.Render(context.Background(), "/users/missing"); pwruntime.MapProblem(err).Status != http.StatusNotFound {
		t.Errorf("a load that found nothing: %v", err)
	}
	if got := views.Operations("/users/42"); !slices.Equal(got, []string{"users.retire"}) {
		t.Errorf("operations %v", got)
	}
	if got := views.Operations("/"); got != nil {
		t.Errorf("the home page names no operation: %v", got)
	}
}

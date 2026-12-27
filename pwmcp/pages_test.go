package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// pageSet is a small site whose tools show pages: creating a room shows it,
// and the room page's form renames it.
func pageSet() *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{
		Name: "rooms.create", Description: "Opens a room.",
		InputSchema:  `{"type":"object","properties":{"title":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Page:         "/rooms/{id}",
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Structured: []byte(`{"id":7}`)}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "rooms.rename", Description: "Renames a room.",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"},"name":{"type":"string"}},"required":["id"]}`,
		Visibility:  pwruntime.VisibleToAppOnly,
		Call: func(_ context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			var in struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			}
			_ = json.Unmarshal(arguments, &in)
			switch in.Name {
			case "":
				return pwruntime.ToolOutcome{}, pwruntime.Validation(pwruntime.Field("name", "body", "a room needs a name"))
			case "lobby":
				return pwruntime.ToolOutcome{Next: "/"}, nil
			case "crash":
				return pwruntime.ToolOutcome{}, errors.New("UPDATE rooms failed")
			}
			return pwruntime.ToolOutcome{Structured: []byte(`{}`)}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "rooms.close", Description: "Closes a room.",
		InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Structured: []byte(`{}`)}, nil
		},
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "rooms.get", URITemplate: "rooms/{id}", Page: "/rooms/{id}",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{"name":"Blue"}`), nil },
	})
	return set
}

func init() {
	// What a generated views_pw_gen.go registers for this site.
	pwruntime.RegisterPageRoutes([]pwruntime.PageRoute{
		{Path: "/"},
		{Path: "/rooms/{id}", Query: []string{"tab"}, Operations: []string{"rooms.rename"}},
		{Path: "/secret"},
		{Path: "/broken"},
	})
}

// fakePages stands in for the application's handler: a whole document per
// path, the site's 404 page for anything else.
func fakePages(_ context.Context, path string) (pwruntime.PageDocument, error) {
	page := func(status int, body string) pwruntime.PageDocument {
		return pwruntime.PageDocument{Path: path, Status: status,
			HTML: `<!doctype html><html lang="en"><head><title>t</title></head><body>` + body + `</body></html>`}
	}
	switch {
	case path == "/secret":
		return page(http.StatusForbidden, "<h1>forbidden</h1>"), nil
	case path == "/broken":
		return pwruntime.PageDocument{}, errors.New("the handler panicked")
	case path == "/" || strings.HasPrefix(path, "/rooms/"):
		return page(http.StatusOK, "<h1>"+path+"</h1>"), nil
	}
	return page(http.StatusNotFound, "<h1>not found</h1>"), nil
}

func pagesServer(t *testing.T, pages pwruntime.PageRenderer) *Server {
	t.Helper()
	s := NewServer(Implementation{Name: "Room App", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, pageSet(), MountOptions{ResourceBase: resourceBase, Pages: pages})
	return s
}

type toolResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	StructuredContent json.RawMessage   `json:"structuredContent"`
	IsError           bool              `json:"isError"`
	Meta              map[string]string `json:"-"`
}

func callResult(t *testing.T, s *Server, params string, host bool) toolResult {
	t.Helper()
	got := request(t, s, MethodToolsCall, params, host)
	if got.Error != nil {
		t.Fatalf("%s: %+v", params, got.Error)
	}
	var r toolResult
	raw, _ := json.Marshal(got.Result)
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	// _meta also carries the server's serverInfo; only the page is kept.
	var meta struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(raw, &meta)
	for _, key := range []string{MetaPagePath, MetaPageHTML, MetaPageStatus} {
		raw, ok := meta.Meta[key]
		if !ok {
			continue
		}
		if r.Meta == nil {
			r.Meta = map[string]string{}
		}
		var value string
		if json.Unmarshal(raw, &value) != nil {
			value = string(raw)
		}
		r.Meta[key] = value
	}
	return r
}

func toolMetas(t *testing.T, s *Server, host bool) map[string]string {
	t.Helper()
	var tools []struct {
		Name string          `json:"name"`
		Meta json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(request(t, s, MethodToolsList, "", host).Result["tools"], &tools); err != nil {
		t.Fatal(err)
	}
	metas := map[string]string{}
	for _, tool := range tools {
		metas[tool.Name] = string(tool.Meta)
	}
	return metas
}

func TestAHostIsShownThePagesOfToolsThatHaveOne(t *testing.T) {
	s := pagesServer(t, fakePages)
	host := toolMetas(t, s, true)
	if got := host["rooms.create"]; got != `{"ui":{"resourceUri":"ui://room-app/view/rooms.create"}}` {
		t.Errorf("rooms.create: %s", got)
	}
	if got := host["rooms.get"]; got != `{"ui":{"resourceUri":"ui://room-app/view/rooms.get"}}` {
		t.Errorf("rooms.get, a resource's twin: %s", got)
	}
	if got := host["rooms.close"]; got != "" {
		t.Errorf("rooms.close shows no page: %s", got)
	}
	for _, name := range []string{RenderPageTool, SubmitPageTool} {
		if got := host[name]; got != `{"ui":{"visibility":["app"]}}` {
			t.Errorf("%s: %q", name, got)
		}
	}

	other := toolMetas(t, s, false)
	if got := other["rooms.create"]; got != "" {
		t.Errorf("a client that is no host is told of no view: %s", got)
	}
	if _, ok := other[RenderPageTool]; ok {
		t.Errorf("the page tools are listed only to a host")
	}
}

func TestAToolResultCarriesItsPageForAHost(t *testing.T) {
	s := pagesServer(t, fakePages)

	t.Run("filled from the structured result", func(t *testing.T) {
		r := callResult(t, s, `"name":"rooms.create","arguments":{"title":"Blue"}`, true)
		if r.IsError || r.Meta[MetaPagePath] != "/rooms/7" || r.Meta[MetaPageStatus] != "200" ||
			!strings.Contains(r.Meta[MetaPageHTML], "<h1>/rooms/7</h1>") {
			t.Errorf("%+v", r)
		}
		// The whole document, marked for an app, its relative URLs based on
		// the page's own address on the site.
		if !strings.Contains(r.Meta[MetaPageHTML], `<html data-surface="app" lang="en"><head><base href="https://app.example.com/rooms/7">`) {
			t.Errorf("not prepared for the view: %s", r.Meta[MetaPageHTML])
		}
		if string(r.StructuredContent) != `{"id":7}` {
			t.Errorf("the model still reads the result: %s", r.StructuredContent)
		}
	})
	t.Run("filled from the arguments", func(t *testing.T) {
		r := callResult(t, s, `"name":"rooms.get","arguments":{"id":3}`, true)
		if r.Meta[MetaPagePath] != "/rooms/3" {
			t.Errorf("%+v", r)
		}
	})
	t.Run("the page's query inputs are filled by name, as a browser sends them", func(t *testing.T) {
		r := callResult(t, s, `"name":"rooms.get","arguments":{"id":3,"tab":"bids","other":"x"}`, true)
		if r.Meta[MetaPagePath] != "/rooms/3?tab=bids" {
			t.Errorf("%+v", r.Meta)
		}
	})
	t.Run("not for a client that is no host", func(t *testing.T) {
		r := callResult(t, s, `"name":"rooms.create","arguments":{}`, false)
		if r.IsError || r.Meta != nil {
			t.Errorf("%+v", r)
		}
	})
}

func TestThePageToolsDrawAndSubmitPages(t *testing.T) {
	s := pagesServer(t, fakePages)

	t.Run("render draws a page", func(t *testing.T) {
		r := callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"path":"/rooms/9"}`, true)
		if r.IsError || !strings.Contains(r.Meta[MetaPageHTML], "<h1>/rooms/9</h1>") {
			t.Errorf("%+v", r)
		}
	})
	t.Run("render draws the page a tool result belongs to, when the host dropped its _meta", func(t *testing.T) {
		r := callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"tool":"rooms.create","arguments":{"title":"Blue"},"result":{"id":7}}`, true)
		if r.IsError || r.Meta[MetaPagePath] != "/rooms/7" {
			t.Errorf("%+v", r)
		}
		r = callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"tool":"rooms.close","result":{}}`, true)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "shows no page") {
			t.Errorf("a tool with no page: %+v", r)
		}
	})
	// The site's own error page is still a page, and the view shows it.
	for _, c := range []struct{ path, want, status string }{
		{"/nowhere", "the page /nowhere answered 404 Not Found", "404"},
		{"/secret", "the page /secret answered 403 Forbidden", "403"},
	} {
		t.Run("render shows the site's answer for "+c.path, func(t *testing.T) {
			r := callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"path":"`+c.path+`"}`, true)
			if !r.IsError || r.Content[0].Text != c.want || r.Meta[MetaPageStatus] != c.status || r.Meta[MetaPageHTML] == "" {
				t.Errorf("%+v", r)
			}
		})
	}
	t.Run("render hides a failure it cannot describe", func(t *testing.T) {
		r := callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"path":"/broken"}`, true)
		if !r.IsError || r.Content[0].Text != toolFailedMessage || r.Meta != nil {
			t.Errorf("%+v", r)
		}
	})
	for _, c := range []struct{ path, want string }{
		{"https://evil.example/", "path must be a path on this site"},
		{"//evil.example/", "path must be a path on this site"},
	} {
		t.Run("render refuses "+c.path, func(t *testing.T) {
			r := callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"path":"`+c.path+`"}`, true)
			if !r.IsError || !strings.Contains(r.Content[0].Text, c.want) || r.Meta != nil {
				t.Errorf("%+v", r)
			}
		})
	}
	t.Run("only a host may call them", func(t *testing.T) {
		got := request(t, s, MethodToolsCall, `"name":"`+RenderPageTool+`","arguments":{"path":"/"}`, false)
		if got.Error == nil {
			t.Errorf("%+v", got.Result)
		}
	})

	submit := func(t *testing.T, operation, fields string) toolResult {
		return callResult(t, s, `"name":"`+SubmitPageTool+`","arguments":{"path":"/rooms/7","operation":"`+operation+`","fields":`+fields+`}`, true)
	}
	t.Run("submit runs the form's operation and draws the page again", func(t *testing.T) {
		r := submit(t, "rooms.rename", `{"id":"7","name":"Green"}`)
		if r.IsError || r.Meta[MetaPagePath] != "/rooms/7" {
			t.Errorf("%+v", r)
		}
	})
	t.Run("submit follows the operation's Next", func(t *testing.T) {
		r := submit(t, "rooms.rename", `{"id":"7","name":"lobby"}`)
		if r.IsError || r.Meta[MetaPagePath] != "/" {
			t.Errorf("%+v", r)
		}
	})
	t.Run("submit reports the fields an operation refused", func(t *testing.T) {
		r := submit(t, "rooms.rename", `{"id":"7","name":""}`)
		if !r.IsError || r.Meta != nil || !strings.Contains(string(r.StructuredContent), `"field":"name","message":"a room needs a name"`) {
			t.Errorf("%+v %s", r, r.StructuredContent)
		}
	})
	t.Run("submit reaches only the operations the page's forms name", func(t *testing.T) {
		r := submit(t, "rooms.close", `{}`)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "no operation on this page") {
			t.Errorf("%+v", r)
		}
	})
	t.Run("submit hides a failure it cannot describe", func(t *testing.T) {
		r := submit(t, "rooms.rename", `{"id":"7","name":"crash"}`)
		if !r.IsError || r.Content[0].Text != toolFailedMessage {
			t.Errorf("%+v", r)
		}
	})
	t.Run("submit refuses a field that is no string", func(t *testing.T) {
		r := submit(t, "rooms.rename", `{"id":7}`)
		if !r.IsError {
			t.Errorf("%+v", r)
		}
	})
}

func TestTheViewIsAnMCPAppView(t *testing.T) {
	s := pagesServer(t, fakePages)
	got := request(t, s, MethodResourcesRead, `"uri":"ui://room-app/view"`, true)
	if got.Error != nil {
		t.Fatalf("%+v", got.Error)
	}
	var contents []struct {
		URI      string          `json:"uri"`
		MimeType string          `json:"mimeType"`
		Text     string          `json:"text"`
		Meta     json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(got.Result["contents"], &contents); err != nil || len(contents) != 1 {
		t.Fatalf("%v %s", err, got.Result["contents"])
	}
	view := contents[0]
	if view.MimeType != AppMIMEType {
		t.Errorf("mimeType %q", view.MimeType)
	}
	if !strings.Contains(view.Text, RenderPageTool) || !strings.Contains(view.Text, "ui/set-view-state") {
		t.Errorf("the view does not call its tools or save its state")
	}
	// The site's origin, for the page's own stylesheets and scripts and for
	// the base URL its relative links resolve against.
	if string(view.Meta) != `{"ui":{"csp":{"baseUriDomains":["https://app.example.com"],"connectDomains":[],"resourceDomains":["https://app.example.com"]},"prefersBorder":true}}` {
		t.Errorf("_meta %s", view.Meta)
	}

	// A tool's own view names the tool, so the view knows it from any host.
	got = request(t, s, MethodResourcesRead, `"uri":"ui://room-app/view/rooms.create"`, true)
	if got.Error != nil || !strings.Contains(string(got.Result["contents"]), `\u003cmeta name=\"popcornweb-tool\" content=\"rooms.create\"\u003e`) {
		t.Errorf("the tool's view: %+v %s", got.Error, got.Result["contents"])
	}
	if got := request(t, s, MethodResourcesRead, `"uri":"ui://room-app/view/rooms.close"`, true); got.Error == nil {
		t.Errorf("a view for a tool that shows no page: %s", got.Result["contents"])
	}

	listed := names(t, request(t, s, MethodResourcesList, "", true).Result, "resources", "uri")
	if len(listed) == 0 || listed[0] != "ui://room-app/view" {
		t.Errorf("a host is not shown the view: %v", listed)
	}
}

func TestABundleShowsAPageWhenEveryMemberDoes(t *testing.T) {
	set := &pwruntime.CapabilitySet{}
	for _, name := range []string{"rooms.join", "rooms.bid", "notes.add", "notes.pin"} {
		page := "/rooms/{roomId}"
		if name == "notes.pin" {
			page = ""
		}
		set.RegisterTool(pwruntime.Tool{
			Name: name, InputSchema: `{"type":"object"}`, Annotations: pwruntime.Annotations{Idempotent: true}, Page: page,
			Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
				return pwruntime.ToolOutcome{Structured: []byte(`{"roomId":4}`)}, nil
			},
		})
	}
	s := NewServer(Implementation{Name: "app", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{ResourceBase: resourceBase, Bundle: true, Pages: fakePages})
	metas := toolMetas(t, s, true)
	if got := metas["rooms.write"]; got != `{"ui":{"resourceUri":"ui://app/view/rooms.write"}}` {
		t.Errorf("rooms.write: %q", got)
	}
	if got := metas["notes.write"]; got != "" {
		t.Errorf("notes.write has a member with no page: %q", got)
	}
	r := callResult(t, s, `"name":"rooms.write","arguments":{"action":"bid","args":{}}`, true)
	if r.IsError || r.Meta[MetaPagePath] != "/rooms/4" {
		t.Errorf("a call through the bundle: %+v", r)
	}
	// A view that lost the page derives it again from the bundle's call.
	r = callResult(t, s, `"name":"`+RenderPageTool+`","arguments":{"tool":"rooms.write","arguments":{"action":"bid","args":{}},"result":{"roomId":9}}`, true)
	if r.IsError || r.Meta[MetaPagePath] != "/rooms/9" {
		t.Errorf("render from a bundle's result: %+v", r)
	}
}

func TestASiteWithoutPagesShowsNone(t *testing.T) {
	s := pagesServer(t, nil)
	if got := toolMetas(t, s, true)["rooms.create"]; got != "" {
		t.Errorf("rooms.create: %s", got)
	}
	if got := request(t, s, MethodResourcesRead, `"uri":"ui://room-app/view"`, true); got.Error == nil {
		t.Errorf("the view is served: %+v", got.Result)
	}
	if _, listed := toolMetas(t, s, true)[RenderPageTool]; listed {
		t.Errorf("the page tools are listed")
	}
	if got := request(t, s, MethodToolsCall, `"name":"`+RenderPageTool+`","arguments":{"path":"/"}`, true); got.Error == nil {
		t.Errorf("a page tool answered: %+v", got.Result)
	}
	r := callResult(t, s, `"name":"rooms.create","arguments":{}`, true)
	if r.Meta != nil {
		t.Errorf("%+v", r)
	}
}

func TestPagePath(t *testing.T) {
	op := &operation{page: "/rooms/{id}/seats/{seat}"}
	for _, c := range []struct {
		arguments, structured, next, want string
	}{
		{`{"id":7}`, `{"seat":"a b"}`, "", "/rooms/7/seats/a%20b"},
		{`{"id":7}`, `{}`, "", ""},
		{`{"id":{"x":1}}`, `{"seat":"a"}`, "", ""},
		{`{"id":7}`, `{}`, "/done", "/done"},
	} {
		got := pagePath(op, pwruntime.ToolOutcome{Structured: []byte(c.structured), Next: c.next}, []byte(c.arguments))
		if got != c.want {
			t.Errorf("%s %s %q: %q, want %q", c.arguments, c.structured, c.next, got, c.want)
		}
	}
}

func TestPrepareDocument(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`<!doctype html><HTML lang="ja"><HEAD><title>x</title></HEAD></HTML>`,
			`<!doctype html><HTML data-surface="app" lang="ja"><HEAD><base href="https://app.example.com/a?b=1&amp;c=2"><title>x</title></HEAD></HTML>`},
		{`<html><body>no head</body></html>`,
			`<html data-surface="app"><head><base href="https://app.example.com/a?b=1&amp;c=2"></head><body>no head</body></html>`},
		{`<p>not a document</p>`, `<p>not a document</p>`},
	} {
		if got := prepareDocument(c.in, "https://app.example.com", "/a?b=1&c=2"); got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.in, got, c.want)
		}
	}
}

// A Resource twin that names no Page shows the one page that loads it and can
// be addressed from its arguments.
func TestAResourcesPageIsTheOneThatLoadsIt(t *testing.T) {
	pwruntime.RegisterPageRoutes([]pwruntime.PageRoute{
		{Path: "/articles/{slug}", Loads: []string{"example.com/app/resources/articles.Get"}},
		{Path: "/archive/new", Loads: []string{"example.com/app/resources/articles.List"}},
		{Path: "/archive/old", Loads: []string{"example.com/app/resources/articles.List"}},
		{Path: "/tags/{tag}", Loads: []string{"example.com/app/resources/tags.Get"}},
		{Path: "/authors/{id}", Loads: []string{"example.com/app/resources/authors.Get"}},
	})
	set := &pwruntime.CapabilitySet{}
	resource := func(name, uri, callee, schema, page string) {
		set.RegisterResource(pwruntime.Resource{
			Name: name, URITemplate: uri, Callee: callee, InputSchema: schema, Page: page,
			Read: func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
		})
	}
	resource("articles.get", "articles/{slug}", "example.com/app/resources/articles.Get", `{"type":"object","properties":{"slug":{"type":"string"}}}`, "")
	resource("articles.list", "articles", "example.com/app/resources/articles.List", `{"type":"object"}`, "")
	resource("tags.get", "tags/{name}", "example.com/app/resources/tags.Get", `{"type":"object","properties":{"name":{"type":"string"}}}`, "")
	resource("authors.get", "authors/{id}", "example.com/app/resources/authors.Get", `{"type":"object","properties":{"id":{"type":"integer"}}}`, "/people/{id}")
	anyPage := func(_ context.Context, path string) (pwruntime.PageDocument, error) {
		return pwruntime.PageDocument{Path: path, Status: http.StatusOK, HTML: "<html><head></head><body>" + path + "</body></html>"}, nil
	}
	s := NewServer(Implementation{Name: "blog", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{ResourceBase: resourceBase, Pages: anyPage})

	m := map[string]string{}
	var tools []struct {
		Name string          `json:"name"`
		Meta json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(request(t, s, MethodToolsList, "", true).Result["tools"], &tools)
	for _, tool := range tools {
		m[tool.Name] = string(tool.Meta)
	}
	if got := m["articles.get"]; !strings.Contains(got, "view/articles.get") {
		t.Errorf("articles.get, loaded by /articles/{slug}: %s", got)
	}
	if got := m["articles.list"]; strings.Contains(got, "resourceUri") {
		t.Errorf("articles.list is loaded by two pages and names neither: %s", got)
	}
	if got := m["tags.get"]; strings.Contains(got, "resourceUri") {
		t.Errorf("tags.get cannot fill {tag} from its inputs: %s", got)
	}
	r := callResult(t, s, `"name":"articles.get","arguments":{"slug":"hello"}`, true)
	if r.Meta[MetaPagePath] != "/articles/hello" {
		t.Errorf("articles.get's page: %+v", r.Meta)
	}
	r = callResult(t, s, `"name":"authors.get","arguments":{"id":4}`, true)
	if r.Meta[MetaPagePath] != "/people/4" {
		t.Errorf("a declared Page wins: %+v", r.Meta)
	}
}

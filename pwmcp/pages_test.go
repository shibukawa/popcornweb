package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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

// fakePages stands in for the generated page renderer.
var fakePages = &pwruntime.Pages{
	Render: func(_ context.Context, path string) (string, error) {
		switch {
		case path == "/secret":
			return "", &pwruntime.AuthorizationError{Err: errors.New("not yours")}
		case path == "/" || strings.HasPrefix(path, "/rooms/"):
			return "<h1>" + path + "</h1>", nil
		}
		return "", pwruntime.ErrPageNotFound
	},
	Operations: func(path string) []string {
		if strings.HasPrefix(path, "/rooms/") {
			return []string{"rooms.rename"}
		}
		return nil
	},
}

func pagesServer(t *testing.T, pages *pwruntime.Pages) *Server {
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
	for _, key := range []string{MetaPagePath, MetaPageHTML} {
		var value string
		if json.Unmarshal(meta.Meta[key], &value) == nil {
			if r.Meta == nil {
				r.Meta = map[string]string{}
			}
			r.Meta[key] = value
		}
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
	if got := host["rooms.create"]; got != `{"ui":{"resourceUri":"ui://room-app/shell"}}` {
		t.Errorf("rooms.create: %s", got)
	}
	if got := host["rooms.get"]; got != `{"ui":{"resourceUri":"ui://room-app/shell"}}` {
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
		if r.IsError || r.Meta[MetaPagePath] != "/rooms/7" || r.Meta[MetaPageHTML] != "<h1>/rooms/7</h1>" {
			t.Errorf("%+v", r)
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
		if r.IsError || r.Meta[MetaPageHTML] != "<h1>/rooms/9</h1>" {
			t.Errorf("%+v", r)
		}
	})
	for _, c := range []struct{ path, want string }{
		{"/nowhere", "no page answers /nowhere"},
		{"/secret", "you may not view /secret"},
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

func TestTheShellIsAnMCPAppView(t *testing.T) {
	s := pagesServer(t, fakePages)
	got := request(t, s, MethodResourcesRead, `"uri":"ui://room-app/shell"`, true)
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
	shell := contents[0]
	if shell.MimeType != AppMIMEType {
		t.Errorf("mimeType %q", shell.MimeType)
	}
	if !strings.Contains(shell.Text, `const ORIGIN = "https://app.example.com";`) || !strings.Contains(shell.Text, RenderPageTool) {
		t.Errorf("the shell knows neither its site nor its tools")
	}
	if string(shell.Meta) != `{"ui":{"csp":{"connectDomains":[],"resourceDomains":["https://app.example.com"]},"prefersBorder":true}}` {
		t.Errorf("_meta %s", shell.Meta)
	}

	listed := names(t, request(t, s, MethodResourcesList, "", true).Result, "resources", "uri")
	if len(listed) == 0 || listed[0] != "ui://room-app/shell" {
		t.Errorf("a host is not shown the shell: %v", listed)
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
	if got := metas["rooms.write"]; got != `{"ui":{"resourceUri":"ui://app/shell"}}` {
		t.Errorf("rooms.write: %q", got)
	}
	if got := metas["notes.write"]; got != "" {
		t.Errorf("notes.write has a member with no page: %q", got)
	}
	r := callResult(t, s, `"name":"rooms.write","arguments":{"action":"bid","args":{}}`, true)
	if r.IsError || r.Meta[MetaPagePath] != "/rooms/4" {
		t.Errorf("a call through the bundle: %+v", r)
	}
}

func TestASiteWithoutPagesShowsNone(t *testing.T) {
	s := pagesServer(t, nil)
	if got := toolMetas(t, s, true)["rooms.create"]; got != "" {
		t.Errorf("rooms.create: %s", got)
	}
	if got := request(t, s, MethodResourcesRead, `"uri":"ui://room-app/shell"`, true); got.Error == nil {
		t.Errorf("the shell is served: %+v", got.Result)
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

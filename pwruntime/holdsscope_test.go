package pwruntime

import (
	"context"
	"errors"
	"testing"
)

// One rule for every entry: a token holds what it was granted, a person's own
// session holds every scope, and an anonymous caller holds none.
func TestHoldsScope(t *testing.T) {
	as := func(authentication Authentication) context.Context {
		return WithAuthentication(context.Background(), authentication)
	}
	for _, testCase := range []struct {
		name  string
		ctx   context.Context
		scope string
		want  bool
	}{
		{"no scope, anonymous", context.Background(), "", true},
		{"anonymous", context.Background(), "users:write", false},
		{"a session", as(Authentication{Authenticated: true, Method: "session"}), "users:write", true},
		{"an OIDC session", as(Authentication{Authenticated: true, Method: "oidc"}), "users:write", true},
		{"a token with the scope", as(Authentication{Authenticated: true, Method: MethodBearer, Scope: []string{"users:write"}}), "users:write", true},
		{"a token without it", as(Authentication{Authenticated: true, Method: MethodBearer, Scope: []string{"users:read"}}), "users:write", false},
	} {
		if got := HoldsScope(testCase.ctx, testCase.scope); got != testCase.want {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// A page's form is held to the same rule: an anonymous caller is asked to
// sign in, a token without the scope is forbidden.
func TestAFormOperationIsHeldToItsScope(t *testing.T) {
	previous := DefaultCapabilities
	DefaultCapabilities = &CapabilitySet{}
	t.Cleanup(func() { DefaultCapabilities = previous })
	DefaultCapabilities.RegisterTool(Tool{Name: "users.retire", Scope: "users:write", InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (ToolOutcome, error) { return ToolOutcome{}, nil }})
	call := func(ctx context.Context) int {
		if _, err := CallFormOperation(ctx, []string{"users.retire"}, "users.retire", nil); err != nil {
			return MapProblem(err).Status
		}
		return 200
	}
	if got := call(context.Background()); got != 401 {
		t.Errorf("anonymous: %d", got)
	}
	if got := call(WithAuthentication(context.Background(), Authentication{Authenticated: true, Method: MethodBearer})); got != 403 {
		t.Errorf("a token without the scope: %d", got)
	}
	if got := call(WithAuthentication(context.Background(), Authentication{Authenticated: true, Method: "session"})); got != 200 {
		t.Errorf("a session: %d", got)
	}
}

func TestLocalPath(t *testing.T) {
	for location, want := range map[string]bool{
		"/rooms/12": true, "/": true, "/a?b=c#d": true,
		"": false, "rooms/12": false, "//evil.example/x": false, "https://evil.example/": false,
		"/\\evil.example": false, "/a\x00b": false, "javascript:alert(1)": false,
	} {
		if got := LocalPath(location); got != want {
			t.Errorf("LocalPath(%q) = %v, want %v", location, got, want)
		}
	}
}

// A tool's Next becomes where the form goes; one that is not a local path is
// refused rather than followed.
func TestAFormOperationGoesWhereTheToolSays(t *testing.T) {
	previous := DefaultCapabilities
	DefaultCapabilities = &CapabilitySet{}
	t.Cleanup(func() { DefaultCapabilities = previous })
	next := ""
	DefaultCapabilities.RegisterTool(Tool{Name: "rooms.create", InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (ToolOutcome, error) { return ToolOutcome{Next: next}, nil }})
	for location, want := range map[string]int{"/rooms/12": 200, "": 200, "https://evil.example/": 500} {
		next = location
		got, err := CallFormOperation(context.Background(), []string{"rooms.create"}, "rooms.create", nil)
		status := 200
		if err != nil {
			status = MapProblem(err).Status
		}
		if status != want || (err == nil && got != location) {
			t.Errorf("Next %q: %q, status %d", location, got, status)
		}
	}
}

// A page's load is held to the same rule, so a page drawn for an MCP App under
// a token shows only what the token may read.
func TestAuthorizeLoadChecksTheResourcesScope(t *testing.T) {
	set := &CapabilitySet{}
	set.RegisterResource(Resource{
		Name: "notes.list", URITemplate: "notes", InputSchema: `{"type":"object"}`,
		Scope: "notes:read", Callee: "example.com/app/resources/notes.List",
		Read: func(context.Context, []byte) ([]byte, error) { return []byte(`[]`), nil },
	})
	as := func(authentication Authentication) context.Context {
		return WithAuthentication(context.Background(), authentication)
	}
	const callee = "example.com/app/resources/notes.List"
	if err := set.AuthorizeLoad(as(Authentication{Authenticated: true, Method: "session"}), callee); err != nil {
		t.Errorf("a session: %v", err)
	}
	if err := set.AuthorizeLoad(as(Authentication{Authenticated: true, Method: MethodBearer, Scope: []string{"notes:read"}}), callee); err != nil {
		t.Errorf("a token with the scope: %v", err)
	}
	var authorization *AuthorizationError
	if err := set.AuthorizeLoad(as(Authentication{Authenticated: true, Method: MethodBearer}), callee); !errors.As(err, &authorization) {
		t.Errorf("a token without it: %v", err)
	}
	if err := set.AuthorizeLoad(context.Background(), callee); MapProblem(err).Status != 401 {
		t.Errorf("anonymous: %v", err)
	}
	if err := set.AuthorizeLoad(context.Background(), "example.com/app/other.Func"); err != nil {
		t.Errorf("a function that is no resource: %v", err)
	}
}

// A page's address is filled the way a browser's request carries it: the
// route's query inputs, by name, from the sources in order.
func TestPagePath(t *testing.T) {
	route := PageRoute{Path: "/rooms/{id}", Query: []string{"tab", "page"}}
	source := func(values map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) { v, ok := values[name]; return v, ok }
	}
	for _, c := range []struct {
		path string
		want string
	}{
		{"/rooms/1", "/rooms/1?page=2&tab=bids"},
		{"/rooms/1?tab=info", "/rooms/1?page=2&tab=info"},
	} {
		got := PagePath(c.path, route, source(map[string]string{"tab": "bids", "other": "x"}), source(map[string]string{"page": "2", "tab": "lost"}))
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.path, got, c.want)
		}
	}
	if got := PagePath("/rooms/1", PageRoute{}, source(map[string]string{"tab": "x"})); got != "/rooms/1" {
		t.Errorf("a route with no query inputs: %s", got)
	}
}

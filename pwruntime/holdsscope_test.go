package pwruntime

import (
	"context"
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
		if err := CallFormOperation(ctx, []string{"users.retire"}, "users.retire", nil); err != nil {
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

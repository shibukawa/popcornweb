package pwmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func directSet() *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	set.RegisterResource(pwruntime.Resource{
		Name: "users.get", URITemplate: "users/{id}{?fields}",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"},"fields":{"type":"string"}}}`,
		Read: func(_ context.Context, arguments []byte) ([]byte, error) {
			if strings.Contains(string(arguments), `"id":404`) {
				return nil, pwruntime.ErrResourceNotFound
			}
			return arguments, nil
		},
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "posts.get", URITemplate: "posts/{id}", Public: true,
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{"public":true}`), nil },
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "billing.invoice", URITemplate: "invoices/{id}", Scope: "billing:read",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "users.retire", Scope: "users:write",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"},"reason":{"type":"string"}}}`,
		Call: func(_ context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			if strings.Contains(string(arguments), `"id":2`) {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("user 2 is already retired")
			}
			return pwruntime.ToolOutcome{Structured: arguments, Text: "retired"}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "notes.ping", InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Text: "pong"}, nil
		},
	})
	return set
}

func directEndpoint(t *testing.T, protected bool) *Endpoint {
	t.Helper()
	settings := EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: directSet()}
	if protected {
		settings.AuthorizationServers = []string{"https://auth.example.com"}
	}
	endpoint, err := NewEndpoint(settings)
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func direct(method, path, query, contentType, body string, header ...string) DirectRequest {
	headers := map[string]string{"content-type": contentType}
	for i := 0; i+1 < len(header); i += 2 {
		headers[strings.ToLower(header[i])] = header[i+1]
	}
	return DirectRequest{Method: method, Path: path, RawQuery: query, Body: []byte(body),
		Header: func(name string) string { return headers[strings.ToLower(name)] }}
}

// A Resource's URI is a URL that answers its JSON, through the same matching
// and binding resources/read uses.
func TestDirectResourceRead(t *testing.T) {
	endpoint := directEndpoint(t, false)
	for _, testCase := range []struct {
		path, query string
		wantStatus  int
		want        string
	}{
		{"/_r/users/42", "", 200, `"id":42`},
		{"/_r/users/42", "fields=name", 200, `"fields":"name"`},
		{"/_r/users/404", "", 404, `"status":404`},
		{"/_r/nothing/here", "", 404, `"status":404`},
	} {
		response := endpoint.ServeDirect(context.Background(), direct("GET", testCase.path, testCase.query, "", ""))
		if response.Status != testCase.wantStatus || !strings.Contains(string(response.Body), testCase.want) {
			t.Errorf("%s?%s: %d %s", testCase.path, testCase.query, response.Status, response.Body)
		}
	}
	if response := endpoint.ServeDirect(context.Background(), direct("POST", "/_r/users/42", "", "", "")); response.Status != 405 {
		t.Errorf("POST to a resource: %d", response.Status)
	}
}

// A Tool has an HTTP entry beside tools/call: a JSON object of arguments, or
// a form, through the same binder.
func TestDirectToolCall(t *testing.T) {
	endpoint := directEndpoint(t, false)
	for _, testCase := range []struct {
		name, path, contentType, body string
		wantStatus                    int
		want                          string
	}{
		{"JSON", "/_tool/users.retire", "application/json", `{"id":3,"reason":"moved"}`, 200, `"reason":"moved"`},
		{"a form", "/_tool/users.retire", "application/x-www-form-urlencoded", "id=3&reason=moved", 200, `"id":3`},
		{"a text-only result", "/_tool/notes.ping", "", "", 200, `{"text":"pong"}`},
		{"a tool failure", "/_tool/users.retire", "application/json", `{"id":2}`, 422, "already retired"},
		{"not an object", "/_tool/users.retire", "application/json", `[1]`, 400, "invalid_json"},
		{"an unknown operation", "/_tool/users.purge", "application/json", `{}`, 404, "unknown_operation"},
		{"another media type", "/_tool/users.retire", "text/plain", "x", 415, "unsupported_media_type"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := endpoint.ServeDirect(as("someone"), direct("POST", testCase.path, "", testCase.contentType, testCase.body))
			if response.Status != testCase.wantStatus || !strings.Contains(string(response.Body), testCase.want) {
				t.Errorf("%d %s", response.Status, response.Body)
			}
		})
	}
	if response := endpoint.ServeDirect(context.Background(), direct("POST", "/_tool/users.retire", "", "application/json", `{"id":3}`)); response.Status != 401 {
		t.Errorf("an anonymous call of a scoped tool: %d %s", response.Status, response.Body)
	}
	if response := endpoint.ServeDirect(context.Background(), direct("GET", "/_tool/notes.ping", "", "", "")); response.Status != 405 {
		t.Errorf("GET of a tool: %d", response.Status)
	}
}

// A browser on another site cannot drive either entry with a visitor's
// cookies; the deployment's own pages can.
func TestDirectEntriesCheckTheOrigin(t *testing.T) {
	endpoint := directEndpoint(t, false)
	for origin, want := range map[string]int{"https://evil.example": 403, "https://app.example.com": 200, "": 200} {
		response := endpoint.ServeDirect(context.Background(), direct("POST", "/_tool/notes.ping", "", "", "", "Origin", origin))
		if response.Status != want {
			t.Errorf("Origin %q: %d, want %d", origin, response.Status, want)
		}
	}
}

// On a protected endpoint the direct entries apply its rules: sign in unless
// the resource is public, a token for this resource only, and a token holds
// only the scopes it was granted while a session holds every one.
func TestDirectEntriesFollowTheEndpointsAuthorization(t *testing.T) {
	endpoint := directEndpoint(t, true)
	session := pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Subject: "u1", Method: "session"})
	for _, testCase := range []struct {
		name       string
		ctx        context.Context
		request    DirectRequest
		wantStatus int
	}{
		{"anonymous read", context.Background(), direct("GET", "/_r/users/1", "", "", ""), 401},
		{"anonymous read of a public resource", context.Background(), direct("GET", "/_r/posts/1", "", "", ""), 200},
		{"anonymous call", context.Background(), direct("POST", "/_tool/notes.ping", "", "", ""), 401},
		{"a token for another resource", pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{
			Authenticated: true, Method: "bearer", Audience: []string{"https://api.example.com"}}), direct("GET", "/_r/users/1", "", "", ""), 401},
		{"a token without the scope", signedIn(), direct("POST", "/_tool/users.retire", "", "application/json", `{"id":3}`), 403},
		{"a token with the scope", signedIn("users:write"), direct("POST", "/_tool/users.retire", "", "application/json", `{"id":3}`), 200},
		{"a token without a resource's scope", signedIn(), direct("GET", "/_r/invoices/1", "", "", ""), 403},
		{"a session, which holds every scope", session, direct("GET", "/_r/invoices/1", "", "", ""), 200},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := endpoint.ServeDirect(testCase.ctx, testCase.request)
			if response.Status != testCase.wantStatus {
				t.Errorf("status %d, want %d\n%s", response.Status, testCase.wantStatus, response.Body)
			}
			if response.Status == 401 && !strings.Contains(response.WWWAuthenticate, "resource_metadata=") {
				t.Errorf("a 401 that does not say where to authorize: %q", response.WWWAuthenticate)
			}
		})
	}
}

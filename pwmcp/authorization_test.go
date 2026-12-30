package pwmcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func protectedEndpoint(t *testing.T) *Endpoint {
	t.Helper()
	set := bundleSet()
	// users.promote needs users:admin; the rest need nothing. Its scope keeps
	// it out of the users.write bundle, so it is a tool of its own.
	set.RegisterTool(pwruntime.Tool{Name: "users.promote", Scope: "users:admin", InputSchema: `{"type":"object"}`,
		Annotations: pwruntime.Annotations{Idempotent: true},
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Text: "promoted"}, nil
		}})
	set.RegisterResource(pwruntime.Resource{
		Name: "billing.invoice", URITemplate: "invoices/{id}", Scope: "billing:read",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
	})
	endpoint, err := NewEndpoint(EndpointSettings{
		Path: "/mcp", Origin: "https://app.example.com", Capabilities: set,
		AuthorizationServers: []string{"https://auth.example.com"},
		Info:                 Implementation{Name: "app", Version: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func signedIn(scopes ...string) context.Context {
	return pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{
		Authenticated: true, Subject: "u1", Method: "bearer", Scope: scopes,
		Audience: []string{"https://app.example.com/mcp"},
	})
}

// Baseline section 1.7: a server accepts only tokens issued for it. A token
// for another resource is refused even if the verifying middleware's
// audience setting let it through.
func TestProtectedEndpointRefusesTokensForOtherResources(t *testing.T) {
	endpoint := protectedEndpoint(t)
	for _, testCase := range []struct {
		name           string
		authentication pwruntime.Authentication
		wantStatus     int
	}{
		{"this resource", pwruntime.Authentication{Authenticated: true, Method: "bearer", Audience: []string{"https://app.example.com/mcp"}}, 200},
		{"this resource with a trailing slash", pwruntime.Authentication{Authenticated: true, Method: "bearer", Audience: []string{"https://app.example.com/mcp/"}}, 200},
		{"one of several", pwruntime.Authentication{Authenticated: true, Method: "bearer", Audience: []string{"https://api.example.com", "https://app.example.com/mcp"}}, 200},
		{"another service", pwruntime.Authentication{Authenticated: true, Method: "bearer", Audience: []string{"https://api.example.com"}}, 401},
		{"the origin rather than the endpoint", pwruntime.Authentication{Authenticated: true, Method: "bearer", Audience: []string{"https://app.example.com"}}, 401},
		{"no audience at all", pwruntime.Authentication{Authenticated: true, Method: "bearer"}, 401},
		{"a session, which has no audience", pwruntime.Authentication{Authenticated: true, Method: "session"}, 200},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := pwruntime.WithAuthentication(context.Background(), testCase.authentication)
			response, _ := serveAs(t, endpoint, ctx, MethodToolsList, "", "")
			if response.Status != testCase.wantStatus {
				t.Errorf("status %d, want %d", response.Status, testCase.wantStatus)
			}
			if testCase.wantStatus == 401 && !strings.HasPrefix(response.WWWAuthenticate, `Bearer error="invalid_token", resource_metadata=`) {
				t.Errorf("challenge %q", response.WWWAuthenticate)
			}
		})
	}
}

func serveAs(t *testing.T, endpoint *Endpoint, ctx context.Context, method, name, params string) (Response, wire) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + meta
	if params != "" {
		body += "," + params
	}
	body += "}}"
	response := endpoint.Serve(ctx, Request{Method: "POST", Body: []byte(body),
		Header: headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, method, HeaderName, name)})
	var got wire
	if len(response.Body) > 0 {
		_ = json.Unmarshal(response.Body, &got)
	}
	return response, got
}

func TestProtectedResourceMetadata(t *testing.T) {
	endpoint := protectedEndpoint(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		if !endpoint.IsMetadataPath(path) {
			t.Errorf("%s is not served", path)
		}
	}
	if endpoint.IsMetadataPath("/.well-known/oauth-protected-resource/other") {
		t.Error("another resource's metadata path is answered")
	}
	response := endpoint.ServeMetadata("GET")
	var document struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
		BearerMethods        []string `json:"bearer_methods_supported"`
		ResourceName         string   `json:"resource_name"`
	}
	if err := json.Unmarshal(response.Body, &document); err != nil {
		t.Fatal(err)
	}
	if document.Resource != "https://app.example.com/mcp" ||
		strings.Join(document.AuthorizationServers, ",") != "https://auth.example.com" ||
		strings.Join(document.ScopesSupported, ",") != "billing:read,users:admin" ||
		strings.Join(document.BearerMethods, ",") != "header" || document.ResourceName != "app" {
		t.Errorf("metadata %+v", document)
	}
	if !response.AllowAnyOrigin || response.ContentType != "application/json" {
		t.Errorf("response %+v", response)
	}
	if got := endpoint.ServeMetadata("POST"); got.Status != 405 {
		t.Errorf("POST to the metadata: %d", got.Status)
	}
}

// Baseline section 1.7: no credential is a 401 pointing at the metadata, with
// the scopes to ask for.
func TestProtectedEndpointChallengesAnonymousCallers(t *testing.T) {
	response, _ := serveAs(t, protectedEndpoint(t), context.Background(), MethodToolsList, "", "")
	if response.Status != 401 {
		t.Fatalf("status %d", response.Status)
	}
	want := `Bearer resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp", scope="billing:read users:admin"`
	if response.WWWAuthenticate != want {
		t.Errorf("challenge %q\nwant      %q", response.WWWAuthenticate, want)
	}
}

func TestProtectedEndpointChecksScopes(t *testing.T) {
	endpoint := protectedEndpoint(t)

	// Without users:admin, users.promote is not listed.
	_, listed := serveAs(t, endpoint, signedIn(), MethodToolsList, "", "")
	if strings.Contains(string(listed.Result["tools"]), `users.promote`) {
		t.Errorf("an action outside the caller's scopes was listed: %s", listed.Result["tools"])
	}
	_, allowed := serveAs(t, endpoint, signedIn(), MethodToolsCall, "users.write",
		`"name":"users.write","arguments":{"action":"invite","args":{"name":"ann"}}`)
	if allowed.Error != nil {
		t.Errorf("an allowed call: %+v", allowed.Error)
	}

	// Calling it anyway is the step-up: 403 naming the scope.
	for _, testCase := range []struct {
		name, method, target, params, scope string
	}{
		{"a scoped tool", MethodToolsCall, "users.promote", `"name":"users.promote","arguments":{}`, "users:admin"},
		{"a resource read", MethodResourcesRead, "https://app.example.com/_r/invoices/1", `"uri":"https://app.example.com/_r/invoices/1"`, "billing:read"},
		{"a twin tool", MethodToolsCall, "billing.invoice", `"name":"billing.invoice","arguments":{"id":1}`, "billing:read"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response, got := serveAs(t, endpoint, signedIn(), testCase.method, testCase.target, testCase.params)
			if response.Status != 403 || response.WWWAuthenticate != `Bearer error="insufficient_scope", scope="`+testCase.scope+`"` {
				t.Errorf("status %d, challenge %q", response.Status, response.WWWAuthenticate)
			}
			if got.Error == nil {
				t.Error("no JSON-RPC error in the body")
			}
		})
	}

	// With the scope, the same calls go through.
	response, got := serveAs(t, endpoint, signedIn("users:admin"), MethodToolsCall, "users.promote",
		`"name":"users.promote","arguments":{}`)
	if response.Status != 200 || got.Error != nil {
		t.Errorf("with the scope: %d %+v", response.Status, got.Error)
	}
}

func TestUnprotectedEndpointHasNoMetadata(t *testing.T) {
	endpoint, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: bundleSet()})
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.IsMetadataPath("/.well-known/oauth-protected-resource/mcp") {
		t.Error("an unprotected endpoint publishes metadata")
	}
	if response, _ := serveAs(t, endpoint, context.Background(), MethodToolsList, "", ""); response.Status != 200 {
		t.Errorf("an unprotected endpoint challenged: %d", response.Status)
	}
}

func TestAuthorizationServersAreValidated(t *testing.T) {
	for _, testCase := range []struct {
		issuer  string
		wantErr string
	}{
		{"https://auth.example.com", ""},
		{"https://auth.example.com/tenant/v2.0", ""},
		{"auth.example.com", "must be an issuer URL"},
		{"https://auth.example.com?x=1", "must be an issuer URL"},
		{"http://auth.example.com", "must be https"},
		{"http://localhost:9000", "allowed only in development"},
	} {
		_, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com",
			Capabilities: &pwruntime.CapabilitySet{}, AuthorizationServers: []string{testCase.issuer}})
		switch {
		case testCase.wantErr == "" && err != nil:
			t.Errorf("%s: %v", testCase.issuer, err)
		case testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)):
			t.Errorf("%s: error %v, want %q", testCase.issuer, err, testCase.wantErr)
		}
	}
}

// A local identity provider over http is fine under pw dev, and only there.
func TestLoopbackHTTPIssuerOnlyInDevelopment(t *testing.T) {
	settings := EndpointSettings{Path: "/mcp", Origin: "http://localhost:8080", Capabilities: &pwruntime.CapabilitySet{},
		AuthorizationServers: []string{"http://localhost:9000"}, Development: true}
	if _, err := NewEndpoint(settings); err != nil {
		t.Errorf("development: %v", err)
	}
	settings.Development = false
	if _, err := NewEndpoint(settings); err == nil {
		t.Error("an http issuer was accepted outside development")
	}
}

// The browser's own session calls the protected endpoint holding every scope,
// as it does on every other entry: nobody delegated anything to it. A token is
// held to what it was granted.
func TestProtectedEndpointGivesASessionEveryScope(t *testing.T) {
	endpoint := protectedEndpoint(t)
	session := pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Subject: "u1", Method: "session"})
	if response, _ := serveAs(t, endpoint, session, MethodResourcesRead, "https://app.example.com/_r/invoices/1",
		`"uri":"https://app.example.com/_r/invoices/1"`); response.Status != 200 || strings.Contains(string(response.Body), `"error"`) {
		t.Errorf("a session reading a scoped resource: %d %s", response.Status, response.Body)
	}
	if response, _ := serveAs(t, endpoint, signedIn(), MethodResourcesRead, "https://app.example.com/_r/invoices/1",
		`"uri":"https://app.example.com/_r/invoices/1"`); !strings.Contains(string(response.Body), "billing:read") && response.Status != 403 {
		t.Errorf("a token without the scope was not refused: %d %s", response.Status, response.Body)
	}
}

// With server.mcp_anonymous, a protected endpoint answers anonymous callers
// and challenges only the call that needs sign-in, on /mcp and on the direct
// entries alike.
func TestAnEndpointThatAdmitsAnonymousCallers(t *testing.T) {
	set := bundleSet()
	set.RegisterResource(pwruntime.Resource{
		Name: "billing.invoice", URITemplate: "invoices/{id}", Scope: "billing:read",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
	})
	endpoint, err := NewEndpoint(EndpointSettings{
		Path: "/mcp", Origin: "https://app.example.com", Capabilities: set,
		AuthorizationServers: []string{"https://auth.example.com"}, Anonymous: true,
		Info: Implementation{Name: "app", Version: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	anonymous := context.Background()
	if response, listed := serveAs(t, endpoint, anonymous, MethodToolsList, "", ""); response.Status != 200 || listed.Error != nil {
		t.Fatalf("tools/list, anonymous: %d %+v", response.Status, listed.Error)
	}
	response, _ := serveAs(t, endpoint, anonymous, MethodResourcesRead, "https://app.example.com/_r/invoices/1", `"uri":"https://app.example.com/_r/invoices/1"`)
	want := `Bearer resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp", scope="billing:read"`
	if response.Status != 401 || response.WWWAuthenticate != want {
		t.Errorf("a scoped read, anonymous: %d %q", response.Status, response.WWWAuthenticate)
	}
	direct := endpoint.ServeDirect(anonymous, DirectRequest{Method: "GET", Path: "/_r/invoices/1"})
	if direct.Status != 401 || direct.WWWAuthenticate != want {
		t.Errorf("GET /_r/ of a scoped resource, anonymous: %d %q", direct.Status, direct.WWWAuthenticate)
	}
}

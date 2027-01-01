package pwmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func TestValidateEndpointSettings(t *testing.T) {
	for _, testCase := range []struct {
		path, origin string
		wantErr      string
	}{
		{"", "https://app.example.com", ""}, // the default path
		{"", "", "server.origin is required"},
		{"/mcp", "https://app.example.com", ""},
		{"/mcp", "https://app.example.com/", ""},
		{"/mcp", "https://app.example.com:8443", ""},
		{"/mcp", "http://localhost:8080", ""},
		{"/mcp", "http://127.0.0.1:8080", ""},
		{"/mcp", "http://[::1]:8080", ""},

		{"mcp", "https://app.example.com", "must start with /"},
		{"/_r", "https://app.example.com", "resource namespace"},
		{"/_r/mcp", "https://app.example.com", "resource namespace"},
		{"/mcp", "", "server.origin is required"},
		{"/mcp", "app.example.com", "scheme and a host"},
		{"/mcp", "https://app.example.com/base", "scheme and a host"},
		{"/mcp", "https://user@app.example.com", "scheme and a host"},
		{"/mcp", "https://app.example.com?x=1", "scheme and a host"},
		{"/mcp", "http://app.example.com", "https except for localhost"},
		{"/mcp", "ftp://app.example.com", "must be https"},
	} {
		t.Run(testCase.path+" "+testCase.origin, func(t *testing.T) {
			err := ValidateEndpointSettings(testCase.path, testCase.origin)
			switch {
			case testCase.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)):
				t.Errorf("error %v, want one containing %q", err, testCase.wantErr)
			}
		})
	}
}

// The endpoint is always served; an empty path is DefaultPath.
func TestNewEndpointWithNoPathAnswersAtTheDefault(t *testing.T) {
	endpoint, err := NewEndpoint(EndpointSettings{Origin: "https://app.example.com"})
	if err != nil || endpoint == nil || endpoint.Path() != DefaultPath {
		t.Errorf("NewEndpoint = %v, %v; want one at %s", endpoint, err, DefaultPath)
	}
}

func TestNewEndpointRefusesBadSettings(t *testing.T) {
	if _, err := NewEndpoint(EndpointSettings{Path: "/mcp"}); err == nil {
		t.Error("an endpoint without an origin was built")
	}
}

func testEndpoint(t *testing.T) *Endpoint {
	t.Helper()
	set := &pwruntime.CapabilitySet{}
	set.RegisterResource(pwruntime.Resource{
		Name: "users.get", URITemplate: "users/{id}",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
	})
	endpoint, err := NewEndpoint(EndpointSettings{
		Path: "/mcp", Origin: "https://App.Example.com/", Capabilities: set,
	})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func endpointRequest(origin string) Request {
	return Request{
		Method: "POST",
		Header: headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodResourceTemplatesList, "Origin", origin),
		Body:   []byte(`{"jsonrpc":"2.0","id":1,"method":"resources/templates/list","params":{` + meta + `}}`),
	}
}

// Baseline section 1.3: an invalid Origin MUST get 403. That is the defense
// against a page on another site driving a visitor's browser at this server.
func TestEndpointAdmitsOnlyItsOwnBrowserOrigin(t *testing.T) {
	endpoint := testEndpoint(t)
	for _, testCase := range []struct {
		origin     string
		wantStatus int
	}{
		{"", 200}, // not a browser page: a host's servers, a CLI
		{"https://app.example.com", 200},
		{"HTTPS://APP.EXAMPLE.COM", 200},
		{"https://app.example.com:443", 200},
		{"https://evil.example", 403},
		{"https://app.example.com.evil.example", 403},
		{"http://app.example.com", 403},
		{"https://app.example.com:8443", 403},
		{"null", 403}, // a sandboxed or file: page
	} {
		t.Run(testCase.origin, func(t *testing.T) {
			response := endpoint.Serve(context.Background(), endpointRequest(testCase.origin))
			if response.Status != testCase.wantStatus {
				t.Errorf("status %d, want %d\n%s", response.Status, testCase.wantStatus, response.Body)
			}
		})
	}
}

func TestSameOriginNormalizesIPv6(t *testing.T) {
	if !sameOrigin("http://[::1]:8080", "http://[::1]:8080") || sameOrigin("http://[::1]:8080", "http://[::1]:9090") {
		t.Error("IPv6 origins compared wrongly")
	}
}

// Resource URIs are built from the configured origin, without its trailing
// slash, beneath the framework's own namespace.
func TestEndpointBuildsResourceURIsFromTheOrigin(t *testing.T) {
	response := testEndpoint(t).Serve(context.Background(), endpointRequest(""))
	if !strings.Contains(string(response.Body), `"uriTemplate":"https://App.Example.com/_r/users/{id}"`) {
		t.Errorf("templates:\n%s", response.Body)
	}
}

func TestProgramInfoNamesTheExecutable(t *testing.T) {
	if info := ProgramInfo(); info.Name == "" || strings.Contains(info.Name, "/") {
		t.Errorf("ProgramInfo() = %+v", info)
	}
}

func TestNewEndpointValidatesTheBundleMode(t *testing.T) {
	for _, mode := range []string{"", "tier", "none"} {
		if _, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Bundle: mode, Capabilities: &pwruntime.CapabilitySet{}}); err != nil {
			t.Errorf("mode %q: %v", mode, err)
		}
	}
	if _, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Bundle: "all", Capabilities: &pwruntime.CapabilitySet{}}); err == nil ||
		!strings.Contains(err.Error(), "server.mcp_bundle must be tier or none") {
		t.Errorf("error %v", err)
	}
}

// A naming conflict is the application's mistake, so it is a startup error
// with a remedy, not a panic.
func TestNewEndpointReportsAmbiguousToolNames(t *testing.T) {
	set := bundleSet()
	set.RegisterTool(pwruntime.Tool{Name: "users.write", InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	_, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: set})
	if err == nil || !strings.Contains(err.Error(), "rename one of them") {
		t.Errorf("error %v", err)
	}
}

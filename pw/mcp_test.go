package pw

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// mcpDiscover is a conforming server/discover request. pwfast's test sends
// the same one, and both expect the same answers.
const mcpDiscover = `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`

func mcpHandler(t *testing.T) http.Handler {
	t.Helper()
	server, security, middleware, _ := validRuntimeConfigs()
	server.MCP, server.Origin = "/mcp", "https://app.example.com"
	handler, err := buildRuntimeHandler(http.NotFoundHandler(), server, security, middleware, pwruntime.Resources{}, false)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func mcpRequest(method, origin string) *http.Request {
	request := httptest.NewRequest(method, "/mcp", strings.NewReader(mcpDiscover))
	request.Header.Set(pwmcp.HeaderProtocolVersion, pwmcp.ProtocolVersion)
	request.Header.Set(pwmcp.HeaderMethod, pwmcp.MethodDiscover)
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	return request
}

func TestMCPEndpointIsServedWhenConfigured(t *testing.T) {
	handler := mcpHandler(t)
	for _, testCase := range []struct {
		name, method, origin string
		wantStatus           int
	}{
		{"a conforming request", http.MethodPost, "", http.StatusOK},
		{"from the deployment's own page", http.MethodPost, "https://app.example.com", http.StatusOK},
		{"from another site's page", http.MethodPost, "https://evil.example", http.StatusForbidden},
		{"a GET, which has no stream in this revision", http.MethodGet, "", http.StatusMethodNotAllowed},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, mcpRequest(testCase.method, testCase.origin))
			if response.Code != testCase.wantStatus {
				t.Fatalf("status %d, want %d\n%s", response.Code, testCase.wantStatus, response.Body)
			}
			if testCase.wantStatus == http.StatusOK && !strings.Contains(response.Body.String(), `"supportedVersions":["2026-07-28"]`) {
				t.Errorf("body %s", response.Body)
			}
		})
	}
}

// The endpoint is always served: with no server.mcp it answers at /mcp, and
// in dev with no server.origin the origin is the loopback listener.
func TestMCPEndpointIsServedWithNothingConfigured(t *testing.T) {
	server, security, middleware, _ := validRuntimeConfigs()
	handler, err := buildRuntimeHandler(http.NotFoundHandler(), server, security, middleware, pwruntime.Resources{}, false)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, mcpRequest(http.MethodPost, ""))
	if response.Code != http.StatusOK {
		t.Errorf("status %d, want the MCP endpoint's answer\n%s", response.Code, response.Body)
	}
}

func TestMCPSettingsAreValidated(t *testing.T) {
	for _, testCase := range []struct {
		name, path, origin, openAPI, wantErr string
	}{
		{"plain HTTP to another host", "/mcp", "http://app.example.com", "", "https except for localhost"},
		{"a path another endpoint uses", "/openapi.json", "https://app.example.com", "/openapi.json", "duplicates"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			server, _, _, _ := validRuntimeConfigs()
			server.MCP, server.Origin, server.OpenAPI = testCase.path, testCase.origin, testCase.openAPI
			err := validateServerConfig(server)
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Errorf("error %v, want one containing %q", err, testCase.wantErr)
			}
		})
	}
}

// A protected endpoint challenges an anonymous call and publishes its
// metadata from the operational frame, which no guard can hide.
func TestProtectedMCPEndpoint(t *testing.T) {
	server, security, middleware, _ := validRuntimeConfigs()
	server.MCP, server.Origin = "/mcp", "https://app.example.com"
	server.MCPAuthorizationServers = []string{"https://auth.example.com"}
	handler, err := buildRuntimeHandler(http.NotFoundHandler(), server, security, middleware, pwruntime.Resources{}, false)
	if err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"resource":"https://app.example.com/mcp"`) ||
		response.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("metadata: %d %s %v", response.Code, response.Body, response.Header())
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, mcpRequest(http.MethodPost, ""))
	if response.Code != http.StatusUnauthorized ||
		!strings.Contains(response.Header().Get("WWW-Authenticate"), `resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp"`) ||
		response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("anonymous call: %d %v", response.Code, response.Header())
	}
}

// The direct entries answer on this transport too, under the endpoint's
// rules.
func TestDirectEntriesAreServed(t *testing.T) {
	server, security, middleware, _ := validRuntimeConfigs()
	server.MCP, server.Origin = "/mcp", "https://app.example.com"
	server.MCPAuthorizationServers = []string{"https://auth.example.com"}
	handler, err := buildRuntimeHandler(http.NotFoundHandler(), server, security, middleware, pwruntime.Resources{}, false)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_r/nothing/here", nil))
	if response.Code != http.StatusNotFound || response.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("an unknown resource: %d %v", response.Code, response.Header())
	}
	request := httptest.NewRequest(http.MethodPost, "/_tool/nothing", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("an unknown operation: %d %v", response.Code, response.Header())
	}
	request = httptest.NewRequest(http.MethodPost, "/_tool/nothing", nil)
	request.Header.Set("Origin", "https://evil.example")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Errorf("another site's page: %d", response.Code)
	}
}

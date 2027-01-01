package pwfast

import (
	"strconv"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// The same request and the same expectations as the net/http transport's
// TestMCPEndpointIsServedWhenConfigured.
const mcpDiscover = `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`

func TestMCPEndpointIsServedWhenConfigured(t *testing.T) {
	publishChainSettings(t, pwruntime.ChainSettings{MCP: "/mcp", Origin: "https://app.example.com"})
	handler, err := Middlewares(func(r *fasthttp.RequestCtx) { r.SetStatusCode(fasthttp.StatusNotFound) }, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	headers := func(origin string) string {
		h := "MCP-Protocol-Version: 2026-07-28\r\nMcp-Method: server/discover\r\n" +
			"Content-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(mcpDiscover)) + "\r\n"
		if origin != "" {
			h += "Origin: " + origin + "\r\n"
		}
		return h
	}
	for _, testCase := range []struct {
		name, method, origin string
		wantStatus           int
	}{
		{"a conforming request", "POST", "", fasthttp.StatusOK},
		{"from the deployment's own page", "POST", "https://app.example.com", fasthttp.StatusOK},
		{"from another site's page", "POST", "https://evil.example", fasthttp.StatusForbidden},
		{"a GET, which has no stream in this revision", "GET", "", fasthttp.StatusMethodNotAllowed},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			body := mcpDiscover
			if testCase.method == "GET" {
				body = ""
			}
			requestHeaders := headers(testCase.origin)
			if body == "" {
				requestHeaders = strings.Replace(requestHeaders, "Content-Length: "+strconv.Itoa(len(mcpDiscover)), "Content-Length: 0", 1)
			}
			status, header, responseBody := serveRequest(t, handler, testCase.method, "/mcp", requestHeaders, body)
			if status != testCase.wantStatus {
				t.Fatalf("status %d, want %d\n%s", status, testCase.wantStatus, responseBody)
			}
			if status == fasthttp.StatusOK && !strings.Contains(responseBody, `"supportedVersions":["2026-07-28"]`) {
				t.Errorf("body %s", responseBody)
			}
			if status == fasthttp.StatusMethodNotAllowed && !strings.Contains(header, "Allow: POST") {
				t.Errorf("a 405 without Allow: POST:\n%s", header)
			}
		})
	}
}

func TestMCPEndpointRefusesBadSettingsAtStartup(t *testing.T) {
	publishChainSettings(t, pwruntime.ChainSettings{MCP: "/mcp", Origin: "http://app.example.com"})
	if _, err := Middlewares(func(*fasthttp.RequestCtx) {}, RuntimeOptions{}); err == nil ||
		!strings.Contains(err.Error(), "https except for localhost") {
		t.Errorf("error %v", err)
	}
}

func TestProtectedMCPEndpoint(t *testing.T) {
	publishChainSettings(t, pwruntime.ChainSettings{MCP: "/mcp", Origin: "https://app.example.com",
		MCPAuthorizationServers: []string{"https://auth.example.com"}})
	handler, err := Middlewares(func(r *fasthttp.RequestCtx) { r.SetStatusCode(fasthttp.StatusNotFound) }, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	status, header, body := serve(t, handler, "/.well-known/oauth-protected-resource/mcp")
	if status != fasthttp.StatusOK || !strings.Contains(body, `"resource":"https://app.example.com/mcp"`) ||
		!strings.Contains(header, "Access-Control-Allow-Origin: *") {
		t.Errorf("metadata: %d %s\n%s", status, body, header)
	}
	requestHeaders := "MCP-Protocol-Version: 2026-07-28\r\nMcp-Method: server/discover\r\n" +
		"Content-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(mcpDiscover)) + "\r\n"
	status, header, _ = serveRequest(t, handler, "POST", "/mcp", requestHeaders, mcpDiscover)
	if status != fasthttp.StatusUnauthorized ||
		!strings.Contains(header, `resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp"`) ||
		!strings.Contains(header, "Cache-Control: no-store") {
		t.Errorf("anonymous call: %d\n%s", status, header)
	}
}

// The direct entries answer on this transport too, under the endpoint's
// rules: an anonymous read of a protected endpoint is challenged, and an
// unknown operation is a problem document.
func TestDirectEntriesAreServed(t *testing.T) {
	publishChainSettings(t, pwruntime.ChainSettings{MCP: "/mcp", Origin: "https://app.example.com",
		MCPAuthorizationServers: []string{"https://auth.example.com"}})
	handler, err := Middlewares(func(r *fasthttp.RequestCtx) { r.SetStatusCode(fasthttp.StatusNotFound) }, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	status, header, _ := serve(t, handler, "/_r/nothing/here")
	if status != fasthttp.StatusNotFound || !strings.Contains(header, "application/problem+json") {
		t.Errorf("an unknown resource: %d\n%s", status, header)
	}
	status, header, _ = serveRequest(t, handler, "POST", "/_tool/nothing", "Content-Type: application/json\r\nContent-Length: 2\r\n", "{}")
	if status != fasthttp.StatusNotFound || !strings.Contains(header, "Cache-Control: no-store") {
		t.Errorf("an unknown operation: %d\n%s", status, header)
	}
	status, _, _ = serveRequest(t, handler, "POST", "/_tool/nothing", "Origin: https://evil.example\r\nContent-Length: 0\r\n", "")
	if status != fasthttp.StatusForbidden {
		t.Errorf("another site's page: %d", status)
	}
}

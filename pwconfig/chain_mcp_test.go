package pwconfig

import (
	"slices"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The reduction both transports build from excludes the MCP endpoint from the
// CSRF check. An MCP client holds no session to bind a token to, so under
// the include-everything default every call would be refused. The endpoint
// defends itself with its Origin check instead.
func TestChainSettingsExcludeTheMCPEndpointFromCSRF(t *testing.T) {
	security := SecurityConfig{CSRF: pwruntime.CSRFConfig{Enabled: true, Include: []string{"/**"}, Exclude: []string{"/webhooks/**"}}}

	settings := ChainSettings(ServerConfig{MCP: "/mcp", MCPOrigin: "https://app.example.com"}, security, MiddlewareConfig{})
	if want := []string{"/webhooks/**", "/mcp"}; !slices.Equal(settings.CSRF.Exclude, want) {
		t.Errorf("exclude %v, want %v", settings.CSRF.Exclude, want)
	}
	if settings.MCP != "/mcp" || settings.MCPOrigin != "https://app.example.com" {
		t.Errorf("MCP settings %q %q", settings.MCP, settings.MCPOrigin)
	}
	if !slices.Equal(security.CSRF.Exclude, []string{"/webhooks/**"}) {
		t.Errorf("the configuration's own list was changed: %v", security.CSRF.Exclude)
	}

	without := ChainSettings(ServerConfig{}, security, MiddlewareConfig{})
	if !slices.Equal(without.CSRF.Exclude, []string{"/webhooks/**"}) {
		t.Errorf("with no MCP endpoint, exclude %v", without.CSRF.Exclude)
	}
}

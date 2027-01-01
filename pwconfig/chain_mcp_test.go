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

	settings := ChainSettings(ServerConfig{MCP: "/mcp", Origin: "https://app.example.com"}, security, MiddlewareConfig{})
	if want := []string{"/webhooks/**", "/mcp"}; !slices.Equal(settings.CSRF.Exclude, want) {
		t.Errorf("exclude %v, want %v", settings.CSRF.Exclude, want)
	}
	if settings.MCP != "/mcp" || settings.Origin != "https://app.example.com" {
		t.Errorf("MCP settings %q %q", settings.MCP, settings.Origin)
	}
	if !slices.Equal(security.CSRF.Exclude, []string{"/webhooks/**"}) {
		t.Errorf("the configuration's own list was changed: %v", security.CSRF.Exclude)
	}

}

// In dev an empty server.origin is the loopback listener; anywhere else it
// stays empty, which the MCP endpoint refuses at startup.
func TestResolvedOriginDefaultsToLocalhostInDev(t *testing.T) {
	if Development() {
		if got := (ServerConfig{Port: 8092}).ResolvedOrigin(); got != "http://localhost:8092" {
			t.Errorf("dev default %q", got)
		}
	}
	if got := (ServerConfig{Port: 8092, Origin: "https://app.example.com/"}).ResolvedOrigin(); got != "https://app.example.com" {
		t.Errorf("configured %q", got)
	}
}

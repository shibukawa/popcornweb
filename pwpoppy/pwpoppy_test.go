package pwpoppy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// A shop: reading orders needs orders:read and shows personal data, cancelling
// one is destructive, saving a note only adds.
func shop() *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	read := func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil }
	call := func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }
	set.RegisterResource(pwruntime.Resource{Name: "orders.list", Title: "Your orders", URITemplate: "orders", InputSchema: `{"type":"object"}`,
		Scope: "orders:read", PersonalData: true, Read: read})
	set.RegisterResource(pwruntime.Resource{Name: "catalog", URITemplate: "catalog", InputSchema: `{"type":"object"}`, Public: true, Read: read})
	set.RegisterTool(pwruntime.Tool{Name: "orders.cancel", Title: "Cancel an order", InputSchema: `{"type":"object"}`,
		Annotations: pwruntime.Annotations{Destructive: true}, Scope: "orders:write", Call: call})
	set.RegisterTool(pwruntime.Tool{Name: "notes.add", Title: "Save a note", InputSchema: `{"type":"object"}`,
		Scope: "notes:write", Call: call})
	set.RegisterTool(pwruntime.Tool{Name: "orders.track", Title: "Track an order", InputSchema: `{"type":"object"}`,
		Annotations: pwruntime.Annotations{ReadOnly: true}, Scope: "orders:read", Call: call})
	return set
}

func settings() Settings {
	return Settings{
		Origin: "https://shop.example.com", Name: "Example Shop", LogoURI: "https://shop.example.com/logo.png",
		MCPPath: "/mcp", AuthorizationServers: []string{"https://shop.example.com"},
		Capabilities: shop(),
	}
}

func TestTheDocumentDescribesTheSite(t *testing.T) {
	discovery, err := New(settings())
	if err != nil {
		t.Fatal(err)
	}
	response := discovery.Serve(http.MethodGet, DocumentPath)
	if response.Status != http.StatusOK || response.ContentType != "application/json" || !response.AllowAnyOrigin {
		t.Fatalf("%+v", response)
	}
	var document struct {
		ProtocolVersion string `json:"protocol_version"`
		Organization    struct {
			Name, Domain string
			LogoURI      string `json:"logo_uri"`
		} `json:"organization"`
		Auth struct {
			Issuer     string            `json:"issuer"`
			Scopes     map[string]string `json:"scopes"`
			ScopeHints map[string]struct {
				Changes      string `json:"changes"`
				PersonalData *bool  `json:"personal_data"`
			} `json:"scope_hints"`
		} `json:"auth"`
		APIs []struct{ Type, URL, Description string } `json:"apis"`
	}
	if err := json.Unmarshal(response.Body, &document); err != nil {
		t.Fatal(err)
	}
	if document.ProtocolVersion != "1.0" || document.Organization.Name != "Example Shop" ||
		document.Organization.Domain != "shop.example.com" || document.Organization.LogoURI != "https://shop.example.com/logo.png" {
		t.Errorf("organization: %+v", document)
	}
	// The MCP endpoint alone: the OpenAPI document describes the same
	// operations, and is offered only when asked for.
	if len(document.APIs) != 1 || document.APIs[0].Type != "mcp" || document.APIs[0].URL != "https://shop.example.com/mcp" {
		t.Errorf("apis: %+v", document.APIs)
	}
	if document.Auth.Issuer != "https://shop.example.com" {
		t.Errorf("issuer: %q", document.Auth.Issuer)
	}
	// The hints are what the operations in each scope do.
	for name, want := range map[string]struct {
		changes  string
		personal bool
	}{
		"orders:read":  {"none", true},
		"orders:write": {"irreversible", false},
		"notes:write":  {"reversible", false},
	} {
		hint, ok := document.Auth.ScopeHints[name]
		if !ok || hint.Changes != want.changes || hint.PersonalData == nil || *hint.PersonalData != want.personal {
			t.Errorf("%s: %+v", name, hint)
		}
	}
	if got := document.Auth.Scopes["orders:read"]; got != "Lets an agent read your orders; track an order." {
		t.Errorf("orders:read description: %q", got)
	}
	if len(document.Auth.Scopes) != 3 {
		t.Errorf("an unscoped operation names no scope: %v", document.Auth.Scopes)
	}
}

func TestTheDomainIsAProtectedResource(t *testing.T) {
	discovery, _ := New(settings())
	if !discovery.Handles(ResourceMetadataPath) {
		t.Fatal("the domain's metadata is not served")
	}
	var metadata struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	_ = json.Unmarshal(discovery.Serve(http.MethodGet, ResourceMetadataPath).Body, &metadata)
	if metadata.Resource != "https://shop.example.com" || len(metadata.AuthorizationServers) != 1 || len(metadata.ScopesSupported) != 3 {
		t.Errorf("%+v", metadata)
	}

	// Without an issuer there is no sign-in, and the protocol reads a 404
	// there as exactly that.
	open := settings()
	open.AuthorizationServers = nil
	discovery, _ = New(open)
	if discovery.Handles(ResourceMetadataPath) {
		t.Errorf("a site with no issuer serves the domain's metadata")
	}
	if strings.Contains(string(discovery.Serve(http.MethodGet, DocumentPath).Body), `"issuer"`) {
		t.Errorf("a site with no issuer names one")
	}
}

func TestServing(t *testing.T) {
	discovery, _ := New(settings())
	if response := discovery.Serve(http.MethodHead, DocumentPath); response.Status != http.StatusOK || len(response.Body) != 0 {
		t.Errorf("HEAD: %+v", response)
	}
	if response := discovery.Serve(http.MethodPost, DocumentPath); response.Status != http.StatusMethodNotAllowed || response.Allow != "GET, HEAD" {
		t.Errorf("POST: %+v", response)
	}
	if discovery.Handles("/.well-known/oauth-protected-resource/mcp") {
		t.Errorf("the MCP endpoint's own metadata is not this package's")
	}
	var off *Discovery
	if off.Handles(DocumentPath) {
		t.Errorf("a nil Discovery handles a path")
	}
}

func TestAPortOtherThan443IsPartOfTheDomain(t *testing.T) {
	s := settings()
	s.Origin = "http://localhost:8080"
	s.Development = true
	discovery, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(discovery.Serve(http.MethodGet, DocumentPath).Body), `"domain":"localhost:8080"`) {
		t.Errorf("%s", discovery.Serve(http.MethodGet, DocumentPath).Body)
	}
}

func TestConfigurationsPoppyCannotDescribe(t *testing.T) {
	for name, change := range map[string]func(*Settings){
		"no origin":             func(s *Settings) { s.Origin = "" },
		"an origin with a path": func(s *Settings) { s.Origin = "https://shop.example.com/app" },
		"no name at all":        func(s *Settings) { s.Name, s.DefaultName = " ", "" },
		"a logo over http":      func(s *Settings) { s.LogoURI = "http://shop.example.com/logo.png" },
	} {
		s := settings()
		change(&s)
		if _, err := New(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Poppy refuses a plain-http site, so none is published for one; the site
	// still starts, for the people and MCP clients it serves.
	for name, origin := range map[string]string{
		"plain http":                           "http://shop.example.com",
		"http on loopback outside development": "http://localhost:8080",
	} {
		s := settings()
		s.Origin = origin
		if discovery, err := New(s); discovery != nil || err != nil {
			t.Errorf("%s: %v %v", name, discovery, err)
		}
	}
}

// With no poppy.name, the document names the application.
func TestTheApplicationsNameStandsInForTheOrganizations(t *testing.T) {
	s := settings()
	s.Name, s.DefaultName = "", "shop"
	discovery, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(discovery.Serve(http.MethodGet, DocumentPath).Body); !strings.Contains(body, `"name":"shop"`) {
		t.Errorf("%s", body)
	}
}

func TestOperationsThatAskForApprovalDeclareTheExtension(t *testing.T) {
	s := settings()
	s.Capabilities.RegisterTool(pwruntime.Tool{Name: "orders.refund", InputSchema: `{"type":"object"}`, Approval: true,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	discovery, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(discovery.Serve(http.MethodGet, DocumentPath).Body); !strings.Contains(body, `"extensions":{"operations":[{"version":"3"}]}`) {
		t.Errorf("%s", body)
	}
	plain, _ := New(settings())
	if strings.Contains(string(plain.Serve(http.MethodGet, DocumentPath).Body), `"extensions"`) {
		t.Errorf("a site with no such operation declares the extension")
	}
}

// A site whose authentication plugin joins browsers says where, that its
// website applies no other scope, and where a browser's operations are.
func TestAWebsiteThatJoinsBrowsers(t *testing.T) {
	s := settings()
	s.Capabilities.RegisterTool(pwruntime.Tool{Name: "orders.refund", InputSchema: `{"type":"object"}`, Approval: true,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	discovery, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	pwruntime.SetPoppyWebsite(&pwruntime.PoppyWebsite{BrowserSessionPath: "/_poppy/browser-session", OperationsPath: "/_poppy/operations"})
	t.Cleanup(func() { pwruntime.SetPoppyWebsite(nil) })
	var document struct {
		Web        map[string]any                 `json:"web"`
		Extensions map[string][]map[string]string `json:"extensions"`
		Auth       struct {
			Scopes map[string]string `json:"scopes"`
		} `json:"auth"`
	}
	if err := json.Unmarshal(discovery.Serve(http.MethodGet, DocumentPath).Body, &document); err != nil {
		t.Fatal(err)
	}
	origin := strings.TrimSuffix(s.Origin, "/")
	if document.Web["browser_session_endpoint"] != origin+"/_poppy/browser-session" || document.Web["unscoped"] != true {
		t.Errorf("web = %v", document.Web)
	}
	if operations := document.Extensions["operations"]; len(operations) != 1 || operations[0]["endpoint"] != origin+"/_poppy/operations" {
		t.Errorf("operations = %v", operations)
	}
	if len(document.Extensions["browser-control"]) != 1 {
		t.Errorf("extensions = %v", document.Extensions)
	}
	if len(s.AuthorizationServers) > 0 && document.Auth.Scopes[BrowserSignInScope] == "" {
		t.Errorf("scopes = %v", document.Auth.Scopes)
	}
}

// Only an operation that needs sign-in, through its Authorize, and names no
// Scope is one any signed-in token may call. One with neither is open to
// anyone by design, such as rooms read without signing in.
func TestUnscopedOperationsAreTheSignedInOnesWithNoScope(t *testing.T) {
	set := &pwruntime.CapabilitySet{}
	read := func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil }
	call := func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }
	signedIn := func(context.Context) error { return nil }
	set.RegisterResource(pwruntime.Resource{Name: "rooms.list", URITemplate: "rooms", InputSchema: `{"type":"object"}`, Read: read})
	set.RegisterResource(pwruntime.Resource{Name: "me.get", URITemplate: "me", InputSchema: `{"type":"object"}`, Authorize: signedIn, Read: read})
	set.RegisterTool(pwruntime.Tool{Name: "watch.add", InputSchema: `{"type":"object"}`, Call: call})
	set.RegisterTool(pwruntime.Tool{Name: "rooms.join", InputSchema: `{"type":"object"}`, Authorize: signedIn, Call: call})
	set.RegisterTool(pwruntime.Tool{Name: "rooms.bid", InputSchema: `{"type":"object"}`, Authorize: signedIn, Scope: "rooms:bid", Call: call})
	if got := strings.Join(UnscopedOperations(set), ","); got != "me.get,rooms.join" {
		t.Errorf("UnscopedOperations = %s", got)
	}
}

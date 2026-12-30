// Package pwpoppy publishes the discovery documents of the Personal Agent
// Protocol (https://personalagentprotocol.org/docs/1.0/spec), "Poppy": the
// protocol by which an agent working for one person finds and uses a site.
//
// Poppy defines no API of its own. It points an agent at the APIs a site
// already has, an MCP server and an OpenAPI document, and at the OAuth
// authorization server that grants access to them, and it says per OAuth scope
// what an agent may do with it. A Popcorn Web application has all of these, so
// supporting Poppy is a matter of describing them:
//
//   - /.well-known/poppy.json names the organization, its domain, the MCP
//     endpoint and the OpenAPI document, the authorization server, and every
//     scope with a description and the hints an agent shows a person;
//   - /.well-known/oauth-protected-resource describes the domain itself as a
//     protected resource, which is where an agent finds the authorization
//     server. The MCP endpoint keeps its own metadata, beneath that path.
//
// The scope hints are derived, not written: a scope that only Resources need
// changes nothing; one a destructive Tool needs is irreversible; any other is
// reversible. Whether a scope reaches personal data is the PersonalData option
// of the operations in it. The descriptions name the operations, so what an
// agent is told a scope does is what the scope's operations do.
//
// The package is transport-neutral: Serve takes a method and a path and
// returns a response both transports write.
package pwpoppy

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// ProtocolVersion is the Poppy version the documents follow.
const ProtocolVersion = "1.0"

// DocumentPath is where the discovery document is published.
const DocumentPath = "/.well-known/poppy.json"

// ResourceMetadataPath is where the domain's own protected-resource metadata
// is published (RFC 9728 for the resource https://{domain}).
const ResourceMetadataPath = "/.well-known/oauth-protected-resource"

// Settings are what a deployment configures: server.poppy and the settings it
// draws on.
type Settings struct {
	// Enabled is server.poppy. When false, New returns nil.
	Enabled bool
	// Origin is server.mcp_origin: the deployment's origin, whose host is the
	// organization's domain.
	Origin string
	// Name is server.poppy_name, and LogoURI server.poppy_logo_uri.
	Name    string
	LogoURI string
	// MCPPath is server.mcp, and OpenAPIPath server.openapi. At least one is
	// needed: an agent is told of the APIs, and Poppy has nothing else to
	// point at here.
	MCPPath     string
	OpenAPIPath string
	// OfferOpenAPI lists the OpenAPI document beside the MCP endpoint
	// (server.poppy_openapi). Without it the document is offered only when
	// there is no MCP endpoint: both describe the same operations, and an
	// agent offered two may read both.
	OfferOpenAPI bool
	// AuthorizationServers is server.mcp_authorization_servers. With none,
	// the documents offer no sign-in.
	AuthorizationServers []string
	// Capabilities is the operation table the scopes come from. Nil reads
	// pwruntime.DefaultCapabilities.
	Capabilities *pwruntime.CapabilitySet
	// Development allows a plain-http origin on loopback, as server.mcp_origin
	// does under pw dev. Poppy itself asks for HTTPS everywhere.
	Development bool
}

// Discovery serves the documents.
type Discovery struct {
	base      map[string]any
	origin    string
	approvals bool
	signIn    bool
	// document is the document without a website, and website the one
	// with the website the authentication plugin serves, built once it does.
	document         []byte
	website          atomic.Pointer[websiteDocument]
	resourceMetadata []byte
}

type websiteDocument struct {
	endpoints pwruntime.PoppyWebsite
	body      []byte
}

// build is the document, with the website's endpoints when it is served.
func (d *Discovery) build(website pwruntime.PoppyWebsite, served bool) ([]byte, error) {
	document := make(map[string]any, len(d.base)+2)
	for key, value := range d.base {
		document[key] = value
	}
	extensions := map[string]any{}
	if d.approvals {
		// Operations that ask for approval are the Operations extension's,
		// which an agent must declare to be asked. Its endpoint is where an
		// agent fetches and approves what the website asked for.
		entry := map[string]string{"version": pwruntime.OperationsExtensionVersion}
		if served {
			entry["endpoint"] = d.origin + website.OperationsPath
		}
		extensions[pwruntime.OperationsExtension] = []map[string]string{entry}
	}
	if served {
		// A browser joined to a Session is signed in with a website session,
		// which holds every scope: the website does not apply the others.
		document["web"] = map[string]any{"browser_session_endpoint": d.origin + website.BrowserSessionPath, "unscoped": true}
		extensions["browser-control"] = []map[string]string{{"version": "1"}}
		if auth, ok := document["auth"].(map[string]any); ok && d.signIn {
			auth = maps.Clone(auth)
			scopes, _ := auth["scopes"].(map[string]string)
			hints, _ := auth["scope_hints"].(map[string]map[string]any)
			scopes, hints = maps.Clone(scopes), maps.Clone(hints)
			if scopes == nil {
				scopes, hints = map[string]string{}, map[string]map[string]any{}
			}
			scopes[BrowserSignInScope] = "Lets an agent sign your browser in to this website, with full access to your account there."
			hints[BrowserSignInScope] = map[string]any{"changes": changesIrreversible, "personal_data": true}
			auth["scopes"], auth["scope_hints"] = scopes, hints
			document["auth"] = auth
		}
	}
	if len(extensions) > 0 {
		document["extensions"] = extensions
	}
	return json.Marshal(document)
}

// BrowserSignInScope is the scope an agent asks for to sign the person's
// browser in to the website.
const BrowserSignInScope = "poppy:browser-sign-in"

// current is the document as served now.
func (d *Discovery) current() []byte {
	website, served := pwruntime.PoppyWebsiteEndpoints()
	if !served {
		return d.document
	}
	if built := d.website.Load(); built != nil && built.endpoints == website {
		return built.body
	}
	body, err := d.build(website, true)
	if err != nil {
		return d.document
	}
	d.website.Store(&websiteDocument{endpoints: website, body: body})
	return body
}

// New builds the documents, or returns nil when Poppy is off. A configuration
// Poppy cannot describe is an error at startup.
func New(settings Settings) (*Discovery, error) {
	if !settings.Enabled {
		return nil, nil
	}
	origin := strings.TrimSuffix(settings.Origin, "/")
	if origin == "" {
		return nil, errors.New("server.poppy requires server.mcp_origin, whose host is the organization's domain")
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("server.mcp_origin must be a scheme and a host for server.poppy: " + origin)
	}
	if parsed.Scheme != "https" && !(settings.Development && isLoopback(parsed.Hostname())) {
		return nil, errors.New("server.poppy needs an https server.mcp_origin; Poppy refuses any other URL: " + origin)
	}
	if strings.TrimSpace(settings.Name) == "" {
		return nil, errors.New("server.poppy requires server.poppy_name, the organization's name an agent shows a person")
	}
	if settings.LogoURI != "" {
		if logo, err := url.Parse(settings.LogoURI); err != nil || logo.Scheme != "https" || logo.Host == "" {
			return nil, errors.New("server.poppy_logo_uri must be an https URL: " + settings.LogoURI)
		}
	}
	if settings.MCPPath == "" && settings.OpenAPIPath == "" {
		return nil, errors.New("server.poppy needs server.mcp or server.openapi: poppy.json points an agent at the site's APIs")
	}
	set := settings.Capabilities
	if set == nil {
		set = pwruntime.DefaultCapabilities
	}

	scopes := describeScopes(set)
	document := map[string]any{
		"protocol_version": ProtocolVersion,
		"organization":     organization(settings.Name, settings.LogoURI, parsed),
		"apis":             apis(origin, settings.MCPPath, openAPIOffered(settings)),
	}
	if auth := authSection(settings.AuthorizationServers, scopes); auth != nil {
		document["auth"] = auth
	}
	approvals := false
	for _, tool := range set.Tools() {
		if tool.Approval {
			approvals = true
			break
		}
	}
	if len(settings.AuthorizationServers) > 0 {
		if unscoped := UnscopedOperations(set); len(unscoped) > 0 {
			slog.Default().Warn("operations need sign-in and name no scope, so any agent's token for this site may call them; give them a Scope (pw check PW0439)",
				"operations", strings.Join(unscoped, ", "))
		}
	}
	discovery := &Discovery{base: document, origin: origin, approvals: approvals, signIn: len(settings.AuthorizationServers) > 0}
	if discovery.document, err = discovery.build(pwruntime.PoppyWebsite{}, false); err != nil {
		return nil, err
	}
	if len(settings.AuthorizationServers) > 0 {
		names := make([]string, 0, len(scopes))
		for _, scope := range scopes {
			names = append(names, scope.name)
		}
		// The domain's own resource. An agent reads it to find the issuer;
		// without an issuer it answers 404, which the protocol reads as "no
		// sign-in".
		discovery.resourceMetadata, err = json.Marshal(struct {
			Resource               string   `json:"resource"`
			AuthorizationServers   []string `json:"authorization_servers"`
			ScopesSupported        []string `json:"scopes_supported,omitempty"`
			BearerMethodsSupported []string `json:"bearer_methods_supported"`
			ResourceName           string   `json:"resource_name,omitempty"`
		}{origin, settings.AuthorizationServers, names, []string{"header"}, settings.Name})
		if err != nil {
			return nil, err
		}
	}
	return discovery, nil
}

// UnscopedOperations lists the operations an agent's grant covers without
// naming them: each Tool, and each Resource that is not Public, with no
// Scope. A token for the site may call them whatever scopes it was given,
// which is what the consent page tells the person as well.
func UnscopedOperations(set *pwruntime.CapabilitySet) []string {
	var names []string
	for _, tool := range set.Tools() {
		if tool.Scope == "" {
			names = append(names, tool.Name)
		}
	}
	for _, resource := range set.Resources() {
		if resource.Scope == "" && !resource.Public {
			names = append(names, resource.Name)
		}
	}
	sort.Strings(names)
	return names
}

// Handles reports whether a path is one of the documents, so a transport can
// answer it above any authentication: an agent reads them before it holds a
// credential.
func (d *Discovery) Handles(path string) bool {
	if d == nil {
		return false
	}
	return path == DocumentPath || (path == ResourceMetadataPath && d.resourceMetadata != nil)
}

// Serve answers a request for one of the documents. They are public and the
// same for every caller, so a browser-based agent may read them from any
// origin, and a cache may keep them briefly.
func (d *Discovery) Serve(method, path string) pwmcp.Response {
	if method != http.MethodGet && method != http.MethodHead {
		return pwmcp.Response{Status: http.StatusMethodNotAllowed, Allow: "GET, HEAD"}
	}
	body := d.current()
	if path == ResourceMetadataPath {
		body = d.resourceMetadata
	}
	if body == nil {
		return pwmcp.Response{Status: http.StatusNotFound}
	}
	response := pwmcp.Response{
		Status: http.StatusOK, ContentType: "application/json",
		AllowAnyOrigin: true, CacheControl: "public, max-age=300",
	}
	if method == http.MethodGet {
		response.Body = body
	}
	return response
}

// organization is the organization object. Its domain is the serving host,
// with the port when that is not 443.
func organization(name, logo string, origin *url.URL) map[string]any {
	domain := origin.Hostname()
	if port := origin.Port(); port != "" && port != "443" {
		domain += ":" + port
	}
	section := map[string]any{"name": name, "domain": domain}
	if logo != "" {
		section["logo_uri"] = logo
	}
	return section
}

// openAPIOffered is the OpenAPI path poppy.json lists, or "".
func openAPIOffered(settings Settings) string {
	if settings.MCPPath != "" && !settings.OfferOpenAPI {
		return ""
	}
	return settings.OpenAPIPath
}

func apis(origin, mcpPath, openAPIPath string) []map[string]string {
	var out []map[string]string
	if mcpPath != "" {
		out = append(out, map[string]string{
			"type": "mcp", "url": origin + mcpPath,
			"description": "The site's reads and changes as MCP Resources and Tools, the same operations its pages use.",
		})
	}
	if openAPIPath != "" {
		out = append(out, map[string]string{
			"type": "openapi", "url": origin + openAPIPath,
			"description": "The site's HTTP API, including GET /_r/ for Resources and POST /_tool/ for Tools.",
		})
	}
	return out
}

// authSection is the auth object: the issuer when there is one, and every
// scope with its description and hints. It is nil for a site with neither.
func authSection(servers []string, scopes []scope) map[string]any {
	if len(servers) == 0 && len(scopes) == 0 {
		return nil
	}
	section := map[string]any{}
	if len(servers) > 0 {
		section["issuer"] = servers[0]
	}
	if len(scopes) > 0 {
		descriptions := make(map[string]string, len(scopes))
		hints := make(map[string]map[string]any, len(scopes))
		for _, s := range scopes {
			descriptions[s.name] = s.description
			hints[s.name] = map[string]any{"changes": s.changes, "personal_data": s.personalData}
		}
		section["scopes"] = descriptions
		section["scope_hints"] = hints
	}
	return section
}

// The changes a scope allows, as Poppy names them.
const (
	changesNone         = "none"
	changesReversible   = "reversible"
	changesIrreversible = "irreversible"
)

type scope struct {
	name         string
	description  string
	changes      string
	personalData bool
}

// describeScopes derives every scope's description and hints from the
// operations that need it, in name order.
func describeScopes(set *pwruntime.CapabilitySet) []scope {
	byName := map[string]*scope{}
	operations := map[string][]string{}
	get := func(name string) *scope {
		if byName[name] == nil {
			byName[name] = &scope{name: name, changes: changesNone}
		}
		return byName[name]
	}
	for _, resource := range set.Resources() {
		if resource.Scope == "" {
			continue
		}
		s := get(resource.Scope)
		s.personalData = s.personalData || resource.PersonalData
		operations[resource.Scope] = append(operations[resource.Scope], "read "+label(resource.Title, resource.Name))
	}
	for _, tool := range set.Tools() {
		if tool.Scope == "" {
			continue
		}
		s := get(tool.Scope)
		s.personalData = s.personalData || tool.PersonalData
		switch {
		case tool.Annotations.ReadOnly:
		case tool.Annotations.Destructive:
			s.changes = changesIrreversible
		case s.changes == changesNone:
			s.changes = changesReversible
		}
		operations[tool.Scope] = append(operations[tool.Scope], label(tool.Title, tool.Name))
	}
	out := make([]scope, 0, len(byName))
	for name, s := range byName {
		s.description = "Lets an agent " + strings.Join(operations[name], "; ") + "."
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// label is how an operation is named in a scope's description: its title, in
// lower case at the start, or its name.
func label(title, name string) string {
	if title == "" {
		return name
	}
	return strings.ToLower(title[:1]) + title[1:]
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

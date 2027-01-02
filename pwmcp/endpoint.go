package pwmcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// EndpointSettings are what a deployment configures for its MCP endpoint:
// server.mcp and server.origin.
type EndpointSettings struct {
	// Path is where the endpoint answers, such as "/mcp". Empty serves none.
	Path string
	// Origin is the absolute origin the deployment is reached at, such as
	// "https://app.example.com", with no path. It does two jobs. Resource URIs
	// are built from it, because a resource URI is only meaningful as an
	// absolute one. And it is the one browser Origin the endpoint admits.
	Origin string
	// Info names this server in server/discover and on every result.
	Info Implementation
	// Capabilities is the table to serve. Nil serves the application's own,
	// pwruntime.DefaultCapabilities.
	Capabilities *pwruntime.CapabilitySet
	// Bundle is server.mcp_bundle: "tier" (also the empty default) or "none".
	Bundle string
	// AuthorizationServers is server.mcp_authorization_servers: the issuers of
	// the endpoint's access tokens. Naming any makes the endpoint a protected
	// resource. It answers 401 without authentication, publishes RFC 9728
	// metadata, and checks each operation's scope against the caller's.
	// Empty serves without authentication, which is a deployment's choice:
	// an open website may serve one.
	AuthorizationServers []string
	// Anonymous is server.mcp_anonymous: a protected endpoint answers callers
	// that have not signed in, for whatever needs no sign-in, and challenges
	// only a call that does. It has no effect without AuthorizationServers.
	Anonymous bool
	// Development is whether APP_ENV is development. Only there may an
	// authorization server be named over plain http on loopback, which is how
	// a local identity provider is reached under pw dev.
	Development bool
	// Logger receives the endpoint's log records; nil is slog.Default.
	Logger *slog.Logger
}

// ResourcePath is where Resources are addressed beneath the origin. It is
// the framework's own namespace, like /_action/ before it, so it cannot
// collide with an application's pages.
const ResourcePath = "/_r/"

// Endpoint is the MCP endpoint as both transports mount it. It adds to Server
// the one check that belongs to the HTTP surface and not to the protocol: the
// Origin header.
type Endpoint struct {
	path    string
	origin  string
	server  *Server
	auth    *authorization
	set     *pwruntime.CapabilitySet
	mounted *mounted
}

// Origin is the absolute origin the deployment is reached at, without a
// trailing slash: server.origin.
func (e *Endpoint) Origin() string { return e.origin }

// SetPageRenderer lets the endpoint show the site's pages in MCP Apps hosts.
// A transport calls it once, when it composes its middleware chain, with a
// renderer that draws a path through the handler beneath the endpoint, so a
// page reaches the host through the same routes, layouts and error pages a
// browser's request does. It does nothing when no page tree registered its
// routes.
func (e *Endpoint) SetPageRenderer(render pwruntime.PageRenderer) {
	if e == nil || !pwruntime.PageRoutesRegistered() {
		return
	}
	e.mounted.setRenderer(render)
}

// NewEndpoint builds the endpoint. The settings are validated here, so both
// transports refuse the same configuration at startup, for the same reason.
func NewEndpoint(settings EndpointSettings) (*Endpoint, error) {
	if settings.Path == "" {
		settings.Path = DefaultPath
	}
	if err := ValidateEndpointSettings(settings.Path, settings.Origin); err != nil {
		return nil, err
	}
	bundle, err := bundleMode(settings.Bundle)
	if err != nil {
		return nil, err
	}
	origin := strings.TrimSuffix(settings.Origin, "/")
	info := settings.Info
	if info.Name == "" {
		info.Name = "popcornweb"
	}
	if info.Version == "" {
		// The schema requires a version. A build that carries none (TinyGo
		// embeds no module information) says so, rather than inventing one.
		info.Version = "unknown"
	}
	capabilities := settings.Capabilities
	if capabilities == nil {
		capabilities = pwruntime.DefaultCapabilities
	}
	if message, conflict := pwruntime.ExposureConflict(capabilities); conflict {
		return nil, errors.New("MCP tools: " + message + "; rename one of them")
	}
	for _, issuer := range settings.AuthorizationServers {
		if err := validateIssuer(issuer, settings.Development); err != nil {
			return nil, err
		}
	}
	var serverOptions []Option
	if settings.Logger != nil {
		serverOptions = append(serverOptions, WithLogger(settings.Logger))
	}
	server := NewServer(info, serverOptions...)
	auth := newAuthorization(origin, settings.Path, settings.AuthorizationServers, capabilities, info)
	// Every endpoint checks scopes, by the one rule every entry shares: an
	// operation with a scope needs a caller that holds it, and an anonymous
	// caller holds none. Only a protected endpoint can tell a client how to
	// get one, so only it answers a refusal with step-up.
	options := MountOptions{ResourceBase: origin + ResourcePath, InquiryBase: origin + pwruntime.InquiryPath, Bundle: bundle, Authorize: authorize}
	if auth != nil {
		options.StepUp = true
		if settings.Anonymous {
			auth.anonymous = true
			options.Challenge = auth.challengeError
		}
	}
	mounted := mount(server, capabilities, options)
	return &Endpoint{path: settings.Path, origin: origin, server: server, auth: auth, set: capabilities, mounted: mounted}, nil
}

func bundleMode(value string) (bool, error) {
	switch value {
	case "", "tier":
		return true, nil
	case "none":
		return false, nil
	}
	return false, fmt.Errorf("server.mcp_bundle must be tier or none: %q", value)
}

// validateIssuer checks one authorization server: an issuer identifier is an
// https URL with no query or fragment (RFC 8414 section 2), or plain http on
// this machine during development. Outside development, http is refused even
// on loopback: authenticating callers and then fetching the issuer's keys in
// the clear is verification that only looks strict.
func validateIssuer(issuer string, development bool) error {
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("server.mcp_authorization_servers: %q must be an issuer URL, e.g. https://auth.example.com", issuer)
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if host := parsed.Hostname(); development && parsed.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return nil
	}
	return fmt.Errorf("server.mcp_authorization_servers: %q must be https (plain http to localhost is allowed only in development)", issuer)
}

// DefaultPath is where the endpoint answers when server.mcp names no other
// path. The endpoint is always served; an empty path is this one.
const DefaultPath = "/mcp"

// ValidateEndpointSettings reports what is wrong with a configured path and
// origin. The config validator calls it, and so does NewEndpoint.
func ValidateEndpointSettings(path, origin string) error {
	if path == "" {
		path = DefaultPath
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("server.mcp must start with /: %q", path)
	}
	if strings.HasPrefix(path+"/", ResourcePath) {
		return fmt.Errorf("server.mcp may not be inside the framework's resource namespace %s", ResourcePath)
	}
	if origin == "" {
		return errors.New("server.origin is required outside dev: the absolute origin this deployment is reached at, e.g. https://app.example.com")
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return fmt.Errorf("server.origin must be a scheme and a host, with no path: %q", origin)
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		// Plain HTTP is for a development server on this machine. The
		// authorization the endpoint will carry (milestone M2) must not
		// travel in the clear anywhere else.
		if host := parsed.Hostname(); host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return fmt.Errorf("server.origin must be https except for localhost: %q", origin)
		}
	default:
		return fmt.Errorf("server.origin must be https: %q", origin)
	}
	return nil
}

// Path is where the endpoint answers.
func (e *Endpoint) Path() string { return e.path }

// Server is the protocol server behind the endpoint.
func (e *Endpoint) Server() *Server { return e.server }

// Serve answers one request to the endpoint. It refuses a browser Origin other
// than the deployment's own with 403 before the protocol sees the request.
//
// The revision requires this check (MUST), as the defense against DNS
// rebinding. Without it, a page on any site could make a visitor's browser
// call tools on a server running on their own machine. A request with no
// Origin is not from a browser page, such as a host calling from its own
// servers or a CLI, and is passed on. Who may call what is the authorization
// layer's question, not this one's.
func (e *Endpoint) Serve(ctx context.Context, request Request) Response {
	if request.Header != nil {
		if origin := request.Header("Origin"); origin != "" && !sameOrigin(origin, e.origin) {
			return Response{Status: http.StatusForbidden}
		}
	}
	if e.auth != nil {
		authentication := pwruntime.RequestAuthentication(ctx)
		if !authentication.Authenticated {
			if !e.auth.anonymous {
				return e.auth.challenge()
			}
			// Answered as an anonymous caller; a call that needs sign-in is
			// challenged by the operation's own check.
			return e.server.Serve(ctx, request)
		}
		if !e.auth.admitsAudience(authentication) {
			return e.auth.wrongAudience()
		}
	}
	return e.server.Serve(ctx, request)
}

// HTTPHandler serves the endpoint over net/http, with the same body limit as
// Server.HTTPHandler.
func (e *Endpoint) HTTPHandler() http.Handler {
	protocol := serveOverHTTP(e.Serve)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.IsMetadataPath(r.URL.Path) {
			WriteHTTP(w, e.ServeMetadata(r.Method))
			return
		}
		protocol.ServeHTTP(w, r)
	})
}

// sameOrigin compares two serialized origins. The scheme and the host are
// case-insensitive. A default port written out explicitly ("https://a:443")
// is the same origin as one left implicit.
func sameOrigin(a, b string) bool {
	return normalizeOrigin(a) == normalizeOrigin(b)
}

func normalizeOrigin(origin string) string {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return "\x00" + origin // never equal to a real origin
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // an IPv6 literal
	}
	port := parsed.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// ProgramInfo names this server after its executable and its main module's
// version. serverInfo identifies the server to a person reading a client's
// connection list. The executable is the name the deployment already chose,
// and the main module is the application, not the framework. When either is
// unavailable (os.Args is empty under some WebAssembly hosts, and TinyGo
// records no module information), NewEndpoint's fallback applies.
func ProgramInfo() Implementation {
	info := Implementation{Version: mainModuleVersion()}
	if len(os.Args) > 0 {
		name := filepath.Base(os.Args[0])
		if name != "" && name != "." && name != string(filepath.Separator) {
			info.Name = strings.TrimSuffix(name, ".exe")
		}
	}
	return info
}

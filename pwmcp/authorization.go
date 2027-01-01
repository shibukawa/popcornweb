package pwmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The endpoint as an OAuth 2.1 protected resource, per the MCP authorization
// spec (2026-07-28, basic/authorization):
//
//   - It publishes RFC 9728 metadata naming the authorization servers that
//     issue its tokens, at the path-inserted well-known URI, so that a client
//     knowing only the endpoint's URL can find where to sign in.
//   - A request with no authentication gets 401 and a WWW-Authenticate
//     challenge pointing at that metadata, with every scope the server uses.
//     A client asks for those scopes at once, so it rarely has to come back
//     for more.
//   - An operation the caller holds no scope for gets 403 insufficient_scope
//     with the scope it needs, which is the step-up the spec describes.
//
// Who the caller is comes from the request's pwruntime.Authentication, which
// the framework's authentication middleware records before this endpoint
// runs: a verified bearer token today, the browser's session when the
// built-in authorization server lands. Verifying tokens (signature, issuer,
// audience, expiry, revocation) is that middleware's job, not this file's.
// The token's audience must be this endpoint's resource URI, the RFC 8707
// resource the client asks for, which is what auth.jwt.audience must list.

// ProtectedResourceMetadataPath is RFC 9728's well-known prefix.
const ProtectedResourceMetadataPath = "/.well-known/oauth-protected-resource"

// authorization is the endpoint's protected-resource half. A nil
// *authorization is an endpoint that requires no authentication.
type authorization struct {
	// anonymous is server.mcp_anonymous: callers that have not signed in are
	// answered, and challenged only by a call that needs sign-in.
	anonymous bool
	resource  string
	metadata  []byte
	// metadataURL is the absolute URL the challenge points at.
	metadataURL string
	// challengeScope is every scope the server's operations use, as the
	// space-delimited value of the 401 challenge's scope parameter.
	challengeScope string
}

func newAuthorization(origin, path string, servers []string, set *pwruntime.CapabilitySet, info Implementation) *authorization {
	if len(servers) == 0 {
		return nil
	}
	resource := origin + path
	scopes := capabilityScopes(set)
	document, _ := json.Marshal(struct {
		Resource               string   `json:"resource"`
		AuthorizationServers   []string `json:"authorization_servers"`
		ScopesSupported        []string `json:"scopes_supported,omitempty"`
		BearerMethodsSupported []string `json:"bearer_methods_supported"`
		ResourceName           string   `json:"resource_name,omitempty"`
	}{resource, servers, scopes, []string{"header"}, info.Name})
	return &authorization{
		resource:       resource,
		metadata:       document,
		metadataURL:    origin + ProtectedResourceMetadataPath + path,
		challengeScope: strings.Join(scopes, " "),
	}
}

// capabilityScopes collects the scopes the set's operations declare.
func capabilityScopes(set *pwruntime.CapabilitySet) []string {
	seen := map[string]bool{}
	for _, tool := range set.Tools() {
		if tool.Scope != "" {
			seen[tool.Scope] = true
		}
	}
	for _, resource := range set.Resources() {
		if resource.Scope != "" {
			seen[resource.Scope] = true
		}
	}
	scopes := make([]string, 0, len(seen))
	for scope := range seen {
		scopes = append(scopes, scope)
	}
	sort.Strings(scopes)
	return scopes
}

// SignInChallenge is the WWW-Authenticate value this endpoint answers a
// refusal signing in would lift with, or empty where it names no
// authorization server. A page that needs an account answers with the same
// one, so an agent turned away from a page finds where to sign in as it would
// from MCP.
func (e *Endpoint) SignInChallenge(scope string) string {
	if e == nil || e.auth == nil {
		return ""
	}
	return e.auth.challengeValue(scope)
}

// challenge is the 401 answer to a request with no authentication.
func (a *authorization) challenge() Response {
	return Response{Status: http.StatusUnauthorized, WWWAuthenticate: a.challengeValue("")}
}

// challengeValue is the WWW-Authenticate challenge: the metadata to find the
// authorization server at, and the scope to ask for, which is the operation's
// when one is named and every scope otherwise.
func (a *authorization) challengeValue(scope string) string {
	value := `Bearer resource_metadata="` + a.metadataURL + `"`
	if scope == "" {
		scope = a.challengeScope
	}
	if scope != "" {
		value += `, scope="` + scope + `"`
	}
	return value
}

// challengeError is MountOptions.Challenge for an endpoint that admits
// anonymous callers: the 401 that tells the host to sign the person in, for
// the call that needed it, and then to repeat it.
func (a *authorization) challengeError(scope string) *Error {
	return &Error{Code: CodeInvalidRequest, Message: "sign in to use this", Status: http.StatusUnauthorized,
		WWWAuthenticate: a.challengeValue(scope)}
}

// admitsAudience refuses a bearer token issued for another resource. The
// spec requires (MUST) that a server accept only tokens issued for it, so
// that a token a client obtained for some other service cannot be replayed
// here. The verifying middleware checks auth.jwt.audience, but that is a
// setting a deployment can get wrong, so the endpoint checks its own URI
// too. A token's aud may name the resource with or without a trailing
// slash. A session carries no audience and is the deployment's own.
func (a *authorization) admitsAudience(authentication pwruntime.Authentication) bool {
	if authentication.Method != "bearer" {
		return true
	}
	for _, audience := range authentication.Audience {
		if strings.TrimSuffix(audience, "/") == a.resource {
			return true
		}
	}
	return false
}

// wrongAudience is the 401 for a valid token issued for another resource. It
// is invalid here, which is all the caller is told, as for any other token
// this endpoint does not accept.
func (a *authorization) wrongAudience() Response {
	return Response{Status: http.StatusUnauthorized,
		WWWAuthenticate: `Bearer error="invalid_token", resource_metadata="` + a.metadataURL + `"`}
}

// authorize is MountOptions.Authorize for a protected endpoint, by the rule
// every entry shares: a token holds what it was granted, a person's own
// session holds every scope.
func authorize(ctx context.Context, scope string) bool {
	return pwruntime.HoldsScope(ctx, scope)
}

// insufficientScope is the error for an operation the caller may not use. It
// carries the scope it needs, so the client can ask for exactly that.
func insufficientScope(scope string) *Error {
	return &Error{
		Code:            CodeInvalidRequest,
		Message:         "insufficient scope: this operation needs " + scope,
		Status:          http.StatusForbidden,
		WWWAuthenticate: `Bearer error="insufficient_scope", scope="` + scope + `"`,
	}
}

// IsMetadataPath reports whether path is where this endpoint's RFC 9728
// metadata is served. The path-inserted form is the spec's. The bare prefix
// is answered too, because a client that fails the first falls back to it.
func (e *Endpoint) IsMetadataPath(path string) bool {
	if e.auth == nil {
		return false
	}
	return path == ProtectedResourceMetadataPath+e.path || path == ProtectedResourceMetadataPath
}

// ServeMetadata answers the metadata document. It is public, because a
// client reads it before it has any credential, and it names nothing the
// endpoint's 401 does not already point at.
func (e *Endpoint) ServeMetadata(method string) Response {
	if method != http.MethodGet && method != http.MethodHead {
		return Response{Status: http.StatusMethodNotAllowed, Allow: "GET, HEAD"}
	}
	body := e.auth.metadata
	if method == http.MethodHead {
		body = nil
	}
	return Response{Status: http.StatusOK, ContentType: "application/json", Body: body, AllowAnyOrigin: true}
}

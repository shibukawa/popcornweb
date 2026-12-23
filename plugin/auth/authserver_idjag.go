package auth

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// The Identity Assertion JWT Authorization Grant (ID-JAG,
// draft-ietf-oauth-identity-assertion-authz-grant-06), which the MCP
// extension io.modelcontextprotocol/enterprise-managed-authorization profiles.
//
// A person signed in to the organization's IdP. Their MCP client asks the IdP
// for an ID-JAG naming this server (RFC 8693 token exchange, at the IdP), and
// presents it here with the jwt-bearer grant. This server trusts the IdP it is
// configured with, maps the IdP's subject to a local account through the same
// admission as a login, and issues an access token with no consent page. So
// connecting an agent is governed by the organization's IdP policy rather
// than by a click per server.
//
// What it requires, per the draft and threat model A15:
//   - the client authenticates (private_key_jwt). An ID-JAG alone is a bearer
//     assertion, and a public client presenting one would let anyone who saw
//     it redeem it.
//   - the ID-JAG's client_id is that client
//   - typ oauth-id-jag+jwt, iss the configured IdP, aud exactly this server,
//     a signature from the IdP's published keys, and a bounded lifetime
//   - a tenant, when one is configured, so a multi-tenant IdP's other
//     tenants are not trusted along with it
//   - a resource this server serves
// It issues no refresh token, as the draft asks: the client presents a fresh
// ID-JAG instead.

const (
	grantJWTBearer    = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	grantProfileIDJAG = "urn:ietf:params:oauth:grant-profile:id-jag"
	idJAGTokenType    = "oauth-id-jag+jwt"
)

// newIDJAGVerifier builds the assertion verifier from auth.server.id_jag. It
// is the bearer verifier configured for the IdP: the same discovery, key
// cache, unknown-kid refresh bound and checks a bearer token gets.
func newIDJAGVerifier(server AuthServerConfig, issuer string) (*bearerVerifier, error) {
	config := server.IDJAG
	return newBearerVerifier(JWTConfig{
		Issuer:              config.Issuer,
		Audience:            []string{issuer},
		Algorithms:          []string{"RS256"},
		RequiredTokenType:   idJAGTokenType,
		Discovery:           config.Discovery,
		Leeway:              30 * time.Second,
		MaxTokenLifetime:    config.MaxLifetime,
		MaxTokenBytes:       8192,
		JWKSRefreshCooldown: time.Minute,
		AllowLoopbackHTTP:   pwconfig.Development(),
		IdentityClaim:       ClaimSubject,
	})
}

func (s *authServer) assertionGrant(rt *runtime, x Exchange, client authenticatedClient) {
	if s.idjag == nil {
		s.tokenError(x, "unsupported_grant_type", "this server accepts no identity assertions")
		return
	}
	if !client.Authenticated {
		s.clientError(x)
		return
	}
	identity, err := s.idjag.verify(x.Context(), x.FormValue("assertion"))
	if err != nil {
		s.assertionRefused(x, "invalid_grant", "the assertion did not verify", err)
		return
	}
	claim := func(name string) string {
		var value string
		if raw, ok := identity.Claims.Raw(name); ok {
			_ = json.Unmarshal(raw, &value)
		}
		return value
	}
	audiences, _ := identity.Claims.Raw("aud")
	switch {
	case identity.TokenID == "":
		s.assertionRefused(x, "invalid_grant", "the assertion has no jti", nil)
		return
	case !singleAudience(audiences):
		s.assertionRefused(x, "invalid_grant", "the assertion must name exactly one audience", nil)
		return
	case claim("client_id") != client.ID:
		s.assertionRefused(x, "invalid_grant", "the assertion was issued for another client", nil)
		return
	case claim("tenant") != s.config.IDJAG.Tenant:
		s.assertionRefused(x, "invalid_grant", "the assertion names another tenant", nil)
		return
	}
	if _, bound := identity.Claims.Raw("cnf"); bound {
		// A sender-constrained ID-JAG needs a DPoP proof or mTLS, which this
		// server does not verify; accepting it unchecked would drop the
		// binding the IdP asked for.
		s.assertionRefused(x, "invalid_grant", "sender-constrained assertions are not supported", nil)
		return
	}
	resource, ok := s.assertionResource(identity.Claims)
	if !ok {
		s.assertionRefused(x, "invalid_target", "the assertion names no resource this server serves", nil)
		return
	}
	account, err := admitIdentity(x.Context(), s.config.IDJAG.admissionRule(), rt.allowlist, identity)
	switch {
	case errors.Is(err, ErrAccessDenied):
		s.assertionRefused(x, "access_denied", "the person may not use this application", nil)
		return
	case err != nil:
		logger(x).Log(x.Context(), pwruntime.LevelError, "an identity assertion could not be admitted", pwruntime.Err(err))
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	s.issue(rt, x, serverRecord{
		ClientID: client.ID, Subject: account.ID, Resource: resource,
		Scope: strings.Join(s.grantedScopes(claim("scope")), " "), AuthMethod: authMethodPrivateKeyJWT,
	})
}

// assertionResource is the one resource the token is for: the assertion's
// resource claim, which must name exactly one this server serves, or, when
// the claim is absent and this server serves one resource, that one.
func (s *authServer) assertionResource(claims Claims) (string, bool) {
	raw, present := claims.Raw("resource")
	if !present {
		if len(s.resources) != 1 {
			return "", false
		}
		for resource := range s.resources {
			return resource, true
		}
	}
	values := claimStrings(raw)
	if len(values) != 1 {
		return "", false
	}
	resource := strings.TrimSuffix(values[0], "/")
	return resource, s.resources[resource]
}

// grantedScopes keeps the requested scopes this server knows, and drops the
// rest: the draft lets the server narrow the request by policy.
func (s *authServer) grantedScopes(requested string) []string {
	var granted []string
	for _, scope := range strings.Fields(requested) {
		if s.scopes[scope] {
			granted = append(granted, scope)
		}
	}
	return granted
}

func singleAudience(raw json.RawMessage) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one != ""
	}
	var list []string
	return json.Unmarshal(raw, &list) == nil && len(list) == 1
}

func (s *authServer) assertionRefused(x Exchange, code, description string, reason error) {
	attributes := []pwruntime.Attribute{pwruntime.String("reason", description)}
	if reason != nil {
		attributes = append(attributes, pwruntime.Err(reason))
	}
	logger(x).Log(x.Context(), pwruntime.LevelInfo, "identity assertion refused", attributes...)
	s.tokenError(x, code, description)
}

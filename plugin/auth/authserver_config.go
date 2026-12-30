package auth

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// AuthServerConfig is auth.server: the built-in OAuth 2.1 authorization
// server (docs/design/mcp-first-architecture.md section 5, and the threat
// model in docs/design/mcp-auth-threat-model.md section 3.2).
//
// It issues access tokens to MCP clients for the people who sign in with this
// deployment's login methods, and verifies the tokens it issued. So one
// deployment can be its own authorization server, with no external issuer,
// and a person who connects an agent is the same account as the person in
// the browser.
//
// The help text stays short, because TinyGo refuses a struct tag over 255
// bytes.
type AuthServerConfig struct {
	Enabled bool `default:"false" help:"run the built-in OAuth authorization server for MCP clients"`
	// Issuer is this server's issuer identifier, the deployment's origin. It
	// is the value of every token's iss and every authorization response's
	// iss, and the base of the endpoints the metadata names.
	Issuer string `dependon:".enabled" help:"issuer identifier: the deployment's origin, e.g. https://app.example.com"`
	// Resources are the resource URIs a token may be issued for (RFC 8707).
	// A token's aud is exactly one of them. For the MCP endpoint it is
	// server.mcp_origin plus server.mcp.
	Resources []string `dependon:".enabled" help:"resource URIs tokens may be issued for, e.g. https://app.example.com/mcp"`
	// SigningKey is a PEM-encoded RSA private key. Empty generates a key per
	// process, which is allowed only in development, because every restart
	// would then invalidate every token.
	SigningKey string `secret:"mask" env:"AUTH_SERVER_SIGNING_KEY" dependon:".enabled" help:"PEM RSA private key that signs access tokens"`
	// VerificationKeys are published in the JWKS and accepted, but never
	// signed with: the next key before it takes over, or the previous one
	// until the tokens it signed have expired. A retired key belongs here as
	// its public half (PUBLIC KEY PEM); a private key is accepted too.
	VerificationKeys []string      `secret:"mask" dependon:".enabled" help:"PEM RSA keys also published and accepted, never signed with; for rotation"`
	AccessTokenTTL   time.Duration `default:"10m" dependon:".enabled" help:"access token lifetime"`
	RefreshTokenTTL  time.Duration `default:"720h" dependon:".enabled" help:"refresh token lifetime; each use rotates it"`
	// Scopes are the scopes a client may ask for, besides those the MCP
	// endpoint's operations declare, which are always allowed.
	Scopes []string `dependon:".enabled" help:"scopes a client may request beyond those the MCP operations declare"`
	// RequestsPerMinute bounds one address's requests to the authorize,
	// token and revoke endpoints. It has no off position: it is what stands
	// between an anonymous caller and the metadata fetches /oauth/authorize
	// makes. One person connecting a client makes a handful.
	// DynamicRegistration opens /oauth/register (RFC 7591) to clients that
	// cannot publish a Client ID Metadata Document.
	DynamicRegistration bool        `default:"false" key:"dynamic_registration" dependon:".enabled" help:"let public clients register themselves at /oauth/register (RFC 7591)"`
	RequestsPerMinute   int         `default:"60" key:"requests_per_minute" dependon:".enabled" help:"requests one address may make to the authorize, token and revoke endpoints in a minute"`
	IDJAG               IDJAGConfig `key:"id_jag"`
	Dev                 AuthServerDevConfig
}

// IDJAGConfig is auth.server.id_jag: the one IdP whose identity assertions
// (ID-JAG) this server redeems for access tokens, and who among its people
// may enter. Setting the issuer turns it on.
type IDJAGConfig struct {
	Issuer string `help:"issuer identifier of the IdP whose ID-JAGs are accepted; empty accepts none"`
	// Tenant is the tenant claim an ID-JAG must carry. A multi-tenant IdP
	// signs for every tenant under one issuer, so without it every other
	// organization on that IdP would be trusted too. Empty accepts only an
	// assertion that carries no tenant.
	Tenant    string `help:"tenant claim the assertion must carry; set it for a multi-tenant IdP"`
	Discovery string `default:"oauth" enum:"oidc,oauth" help:"where the IdP's keys are found: oauth (RFC 8414) or oidc"`
	// Admission decides who among the IdP's people may enter, exactly as for
	// a login. It has no default.
	Admission        string      `help:"authenticated, claim, registered, or existing; required with an issuer"`
	AutoProvision    bool        `default:"false" key:"auto_provision" help:"permit an unknown person to create an account"`
	Claim            ClaimConfig `help:"admission rule applied when admission is claim"`
	RegisteredClaims []string    `key:"registered_claims" help:"claims compared against the allowlist; defaults to sub"`
	// MaxLifetime bounds exp minus iat of an assertion, which the IdP means
	// to be redeemed at once.
	MaxLifetime time.Duration `default:"5m" key:"max_lifetime" help:"longest exp-minus-iat accepted on an assertion"`
}

func (c IDJAGConfig) admissionRule() admissionRule {
	return admissionRule{Admission: c.Admission, Claim: c.Claim, RegisteredClaims: c.RegisteredClaims, AutoProvision: c.AutoProvision}
}

func (c IDJAGConfig) validate() error {
	if c.Issuer == "" {
		return nil
	}
	if err := checkIssuerURL("auth.server.id_jag.issuer", c.Issuer); err != nil {
		return err
	}
	if c.MaxLifetime <= 0 || c.MaxLifetime > time.Hour {
		return errors.New("auth.server.id_jag.max_lifetime must be positive and at most 1h")
	}
	return validateAdmissionRule("auth.server.id_jag", c.admissionRule())
}

// AuthServerDevConfig is auth.server.dev. Under pw dev, from loopback, the
// server admits a bearer token without verifying it, so a hand-written JWT
// can be curled; a binary built without pw dev verifies always.
type AuthServerDevConfig struct {
	VerifyTokens bool `default:"false" key:"verify_tokens" help:"under pw dev, verify bearer tokens as production does"`
}

// The server's own endpoints. Their paths are fixed, and the metadata names
// them, so a deployment has nothing to configure.
const (
	authServerMetadataPath = "/.well-known/oauth-authorization-server"
	authorizePath          = "/oauth/authorize"
	tokenPath              = "/oauth/token"
	revokePath             = "/oauth/revoke"
	jwksPath               = "/oauth/jwks.json"
)

func (c AuthServerConfig) validate(mode string) error {
	if !c.Enabled {
		return nil
	}
	if ModeUsesJWT(mode) {
		return errors.New("auth.server needs a login method for people to sign in with, which auth.mode jwt_only has none of")
	}
	if err := checkIssuerURL("auth.server.issuer", c.Issuer); err != nil {
		return err
	}
	if issuer, _ := url.Parse(c.Issuer); issuer.Path != "" && issuer.Path != "/" {
		return fmt.Errorf("auth.server.issuer must be an origin with no path: %q", c.Issuer)
	}
	if len(c.Resources) == 0 {
		return errors.New("auth.server.resources must list the resource URIs tokens are issued for, e.g. the MCP endpoint's URL")
	}
	for _, resource := range c.Resources {
		if err := checkIssuerURL("auth.server.resources", resource); err != nil {
			return err
		}
	}
	if c.AccessTokenTTL <= 0 || c.AccessTokenTTL > time.Hour {
		return errors.New("auth.server.access_token_ttl must be positive and at most 1h; a refresh token is how a client keeps access")
	}
	if c.RefreshTokenTTL <= 0 {
		return errors.New("auth.server.refresh_token_ttl must be positive")
	}
	if err := c.IDJAG.validate(); err != nil {
		return err
	}
	if c.RequestsPerMinute <= 0 {
		return errors.New("auth.server.requests_per_minute must be positive; it has no off position")
	}
	for _, scope := range c.Scopes {
		if scope == "" || strings.ContainsAny(scope, " \"\\") {
			return fmt.Errorf("auth.server.scopes: %q is not a scope token", scope)
		}
	}
	return nil
}

// checkIssuerURL accepts an https URL, or plain http on this machine during
// development, with no query, fragment or credentials. The development half is
// refuseLaxVerification's.
func checkIssuerURL(key, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return fmt.Errorf("%s: %q must be an absolute URL with no query or fragment", key, value)
	}
	if parsed.Scheme == "https" || (parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return nil
	}
	return fmt.Errorf("%s: %q must be https except for localhost", key, value)
}

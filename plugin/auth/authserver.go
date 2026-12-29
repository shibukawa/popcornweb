package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/authstate"
	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// authServer is the built-in OAuth 2.1 authorization server (auth.server).
//
// It lives in this package's runtime rather than beside it, because what it
// needs is what the runtime already owns: the session a person signed in with
// (the authorization endpoint asks them to consent as that account), the
// persistent single-use stores (codes, consents and refresh tokens), the
// account gate (a suspended account's tokens stop working), and the Exchange
// that serves both transports. It answers only the paths it owns, and passes
// everything else on.
//
// docs/design/mcp-auth-threat-model.md section 3.2 lists what it defends
// against and where.
type authServer struct {
	config AuthServerConfig
	issuer string
	signer *tokenSigner
	store  authstate.Store[serverRecord]
	// revoked reads the revocation records without consuming them; Take would
	// remove the very record that refuses a token.
	revoked   authstate.Reader[serverRecord]
	clients   *clientResolver
	scopes    map[string]bool
	resources map[string]bool
	metadata  []byte
	// resourceMetadata is the protected-resource metadata URL a 401 names,
	// derived from the first resource, which is the MCP endpoint.
	resourceMetadata string
	loginPath        string
	limit            *serverLimiter
	// idjag verifies identity assertions, or is nil when auth.server.id_jag
	// names no IdP.
	idjag *bearerVerifier
	now   func() time.Time
}

// serverRecord is everything the server stores. One shape serves every kind,
// so one namespace and one codec cover them.
type serverRecord struct {
	Kind        string `json:"kind"`
	ClientID    string `json:"client_id,omitempty"`
	RedirectURI string `json:"redirect_uri,omitempty"`
	Challenge   string `json:"challenge,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Resource    string `json:"resource,omitempty"`
	Subject     string `json:"subject,omitempty"`
	State       string `json:"state,omitempty"`
	Family      string `json:"family,omitempty"`
	Current     string `json:"current,omitempty"`
	// AuthMethod is how the client authenticates at the token endpoint, from
	// its metadata when the grant began, so every later token request of the
	// grant is held to it.
	AuthMethod string `json:"auth_method,omitempty"`
	// Client is a registered client's metadata (dynamic registration).
	Client    *clientDocument `json:"client,omitempty"`
	ExpiresAt time.Time       `json:"expires_at"`
}

const (
	recordConsent = "consent"
	recordCode    = "code"
	recordRefresh = "refresh"
	recordFamily  = "family"
	recordUsed    = "used"
	// recordRevoked marks an access token (key jti:<id>) or a whole grant
	// (key sid:<family>) as withdrawn until every token it covers has expired.
	recordRevoked = "revoked"
)

type serverRecordCodec struct{}

func (serverRecordCodec) Encode(value serverRecord) ([]byte, error) { return json.Marshal(value) }
func (serverRecordCodec) Decode(encoded []byte) (serverRecord, error) {
	var value serverRecord
	err := json.Unmarshal(encoded, &value)
	return value, err
}

// Lifetimes the threat model fixes rather than leaves to configuration: an
// authorization code is short-lived (A1), and so is a consent page left open.
const (
	// jwksMaxAge is how long a client or resource server may cache the
	// metadata and the JWKS, and so how long a key published for rotation
	// must wait before it signs.
	jwksMaxAge = 5 * time.Minute
	codeTTL    = 60 * time.Second
	consentTTL = 10 * time.Minute
)

func newAuthServer(ctx context.Context, rt *runtime, config Config) (*authServer, error) {
	server := config.Server
	if strings.TrimSpace(server.SigningKey) == "" && !pwconfig.Development() {
		return nil, errors.New("auth.server.signing_key is required outside development; a generated key would invalidate every token on restart")
	}
	signer, err := newTokenSigner(server.SigningKey, server.VerificationKeys)
	if err != nil {
		return nil, err
	}
	store, err := openState(ctx, rt, "authserver", serverRecordCodec{})
	if err != nil {
		return nil, err
	}
	revoked, ok := authstate.AsReader(store)
	if !ok {
		return nil, errors.New("auth.server needs a state backend that can read a record without consuming it, which access-token revocation checks on every request; this backend cannot")
	}
	issuer := strings.TrimSuffix(server.Issuer, "/")
	s := &authServer{
		config: server, issuer: issuer, signer: signer, store: store, revoked: revoked,
		clients:   newClientResolver(pwconfig.Development()),
		limit:     newServerLimiter(server.RequestsPerMinute),
		scopes:    map[string]bool{},
		resources: map[string]bool{},
		loginPath: config.LoginPath,
		now:       time.Now,
	}
	s.clients.admitFetch = s.limit.admitFetch
	for _, resource := range server.Resources {
		s.resources[strings.TrimSuffix(resource, "/")] = true
	}
	if first, err := url.Parse(server.Resources[0]); err == nil {
		s.resourceMetadata = first.Scheme + "://" + first.Host + "/.well-known/oauth-protected-resource" + first.Path
	}
	for _, scope := range server.Scopes {
		s.scopes[scope] = true
	}
	// The MCP endpoint's operations declare their scopes, and a client may
	// ask for any of them. They are registered from init, so they are known
	// by the time the runtime starts.
	for _, tool := range pwruntime.DefaultCapabilities.Tools() {
		if tool.Scope != "" {
			s.scopes[tool.Scope] = true
		}
	}
	for _, resource := range pwruntime.DefaultCapabilities.Resources() {
		if resource.Scope != "" {
			s.scopes[resource.Scope] = true
		}
	}
	// A Personal Agent Protocol agent asks for this scope to sign the
	// person's browser in to the website (Personal Agent Protocol 1.0,
	// section 6). It is offered only where the website joins browsers.
	if rt.poppy != nil {
		s.scopes[poppyBrowserScope] = true
	}
	if server.IDJAG.Issuer != "" {
		if s.idjag, err = newIDJAGVerifier(server, issuer); err != nil {
			return nil, err
		}
	}
	s.metadata, err = authServerMetadata(issuer, s.scopeList(), s.resourceList(), s.idjag != nil, s.deviceEnabled(), s.registrationEnabled())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// clientAssertionAlgorithms are what a private_key_jwt client may sign its
// assertion with: RS256, and the ES256 and PS384 that Personal Agent Protocol
// agents use.
var clientAssertionAlgorithms = []string{"RS256", "ES256", "PS384"}

// authServerMetadata is the RFC 8414 document. It declares what MCP clients
// check before they use a server: S256 PKCE (ChatGPT refuses a server
// without it), Client ID Metadata Documents, and the iss parameter (RFC 9207),
// which lets a client tell this server's responses from another's.
//
// protected_resources (RFC 9728 section 4) lists the deployment's own origin,
// which the Personal Agent Protocol requires of an issuer for every domain it
// serves, and the resources tokens are issued for, such as the MCP endpoint.
func authServerMetadata(issuer string, scopes, resources []string, idjag, device, registration bool) ([]byte, error) {
	grants := []string{"authorization_code", "refresh_token"}
	if idjag {
		grants = append(grants, grantJWTBearer)
	}
	if device {
		grants = append(grants, grantDeviceCode)
	}
	metadata := map[string]any{
		"issuer":                                           issuer,
		"authorization_endpoint":                           issuer + authorizePath,
		"token_endpoint":                                   issuer + tokenPath,
		"revocation_endpoint":                              issuer + revokePath,
		"jwks_uri":                                         issuer + jwksPath,
		"response_types_supported":                         []string{"code"},
		"grant_types_supported":                            grants,
		"code_challenge_methods_supported":                 []string{"S256"},
		"token_endpoint_auth_methods_supported":            []string{authMethodNone, authMethodPrivateKeyJWT},
		"token_endpoint_auth_signing_alg_values_supported": clientAssertionAlgorithms,
		"revocation_endpoint_auth_methods_supported":       []string{authMethodNone, authMethodPrivateKeyJWT},
		"client_id_metadata_document_supported":            true,
		"authorization_response_iss_parameter_supported":   true,
		"scopes_supported":                                 scopes,
		"protected_resources":                              protectedResources(issuer, resources),
	}
	if registration {
		metadata["registration_endpoint"] = issuer + registrationPath
	}
	if device {
		metadata["device_authorization_endpoint"] = issuer + deviceAuthorizationPath
	}
	if idjag {
		// Draft section 7.2. It names the profile, not the trusted IdP: the
		// allow list is not disclosed (section 9.7).
		metadata["authorization_grant_profiles_supported"] = []string{grantProfileIDJAG}
	}
	return json.Marshal(metadata)
}

// protectedResources is the issuer's origin followed by the other resources,
// each once.
func protectedResources(issuer string, resources []string) []string {
	out := []string{issuer}
	for _, resource := range resources {
		if resource != issuer && !slices.Contains(out, resource) {
			out = append(out, resource)
		}
	}
	return out
}

// resourceList is the resources tokens may be issued for, in sorted order.
func (s *authServer) resourceList() []string {
	list := make([]string, 0, len(s.resources))
	for resource := range s.resources {
		list = append(list, resource)
	}
	sort.Strings(list)
	return list
}

func (s *authServer) scopeList() []string {
	list := make([]string, 0, len(s.scopes))
	for scope := range s.scopes {
		list = append(list, scope)
	}
	sort.Strings(list)
	return list
}

// handles answers the server's own paths and reports whether it did.
func (s *authServer) handles(rt *runtime, x Exchange, path string) bool {
	switch path {
	case authServerMetadataPath:
		s.writePublicJSON(x, s.metadata)
	case jwksPath:
		s.writePublicJSON(x, s.signer.jwks)
	case authorizePath, tokenPath, revokePath, deviceAuthorizationPath, verificationPath, registrationPath:
		if (path == deviceAuthorizationPath || path == verificationPath) && !s.deviceEnabled() {
			return false
		}
		if path == registrationPath && !s.registrationEnabled() {
			return false
		}
		if s.limit != nil && !s.limit.admit(x) {
			return true
		}
		switch path {
		case authorizePath:
			s.handleAuthorize(rt, x)
		case tokenPath:
			s.handleToken(rt, x)
		case deviceAuthorizationPath:
			s.handleDeviceAuthorization(x)
		case verificationPath:
			s.handleVerification(x)
		case registrationPath:
			s.handleRegistration(x)
		default:
			s.handleRevoke(x)
		}
	default:
		return false
	}
	return true
}

// writePublicJSON answers a document anyone may read from any origin: the
// metadata and the keys, which a client fetches before it holds anything.
func (s *authServer) writePublicJSON(x Exchange, body []byte) {
	if x.Method() != "GET" && x.Method() != "HEAD" {
		x.SetHeader("Allow", "GET, HEAD")
		x.Write(405, nil)
		return
	}
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Access-Control-Allow-Origin", "*")
	x.SetHeader("Cache-Control", "public, max-age="+strconv.Itoa(int(jwksMaxAge.Seconds())))
	if x.Method() == "HEAD" {
		x.Write(200, nil)
		return
	}
	x.Write(200, body)
}

// put and take wrap the store with the record's kind in its key, so a value
// of one kind can never be taken as another.
func (s *authServer) put(ctx context.Context, kind, key string, record serverRecord) error {
	record.Kind = kind
	return s.store.Put(ctx, kind+":"+key, record, record.ExpiresAt)
}

func (s *authServer) take(ctx context.Context, kind, key string) (serverRecord, bool) {
	record, err := s.store.Take(ctx, kind+":"+key)
	if err != nil || record.Kind != kind || !s.now().Before(record.ExpiresAt) {
		return serverRecord{}, false
	}
	return record, true
}

// authenticateBearer verifies a token this server issued and records the
// caller, or refuses the request. It reports whether the request carried a
// bearer token at all.
//
// A deployment running this server verifies its own tokens here, with its own
// key and no JWKS fetch, beside the sessions its people sign in with.
func (s *authServer) authenticateBearer(rt *runtime, x Exchange) (handled bool, ok bool) {
	header := x.Header("Authorization")
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return false, false
	}
	refuse := func(reason error) {
		logger(x).Log(x.Context(), pwruntime.LevelInfo, "bearer token refused", pwruntime.Err(reason))
		x.SetHeader("Cache-Control", "no-store")
		challenge := `Bearer error="invalid_token"`
		if s.resourceMetadata != "" {
			challenge += `, resource_metadata="` + s.resourceMetadata + `"`
		}
		x.SetHeader("WWW-Authenticate", challenge)
		x.Problem(pwruntime.Unauthorized())
	}
	token = strings.TrimSpace(token)
	claims, relaxed := s.devClaims(x, token)
	if !relaxed {
		var err error
		claims, err = s.signer.verify(token, s.issuer, s.now())
		if err != nil {
			refuse(err)
			return true, false
		}
	}
	audience := ""
	if len(claims.Audience) == 1 {
		audience = claims.Audience[0]
	}
	if !s.resources[audience] || claims.Subject == "" {
		refuse(ErrInvalidToken)
		return true, false
	}
	// A revoked token, or one from a revoked grant, is refused until it would
	// have expired anyway. A store that cannot answer is not an answer, so the
	// request is refused rather than admitted.
	var grant string
	_ = json.Unmarshal(claims.Raw["sid"], &grant)
	switch revoked, err := s.isRevoked(x.Context(), claims.ID, grant); {
	case err != nil:
		logger(x).Log(x.Context(), pwruntime.LevelError, "token revocation could not be checked", pwruntime.Err(err))
		x.Problem(pwruntime.ServiceUnavailable())
		return true, false
	case revoked:
		refuse(ErrInvalidToken)
		return true, false
	}
	// A token outlives the session it was granted from, so the account is
	// re-read: suspending an account stops its agents too.
	switch rt.accounts.admit(x.Context(), claims.Subject) {
	case accountEnded:
		refuse(ErrInvalidToken)
		return true, false
	case accountUnknown:
		x.Problem(pwruntime.ServiceUnavailable())
		return true, false
	}
	var scope string
	if raw, ok := claims.Raw["scope"]; ok {
		_ = json.Unmarshal(raw, &scope)
	}
	var clientID string
	if raw, ok := claims.Raw["client_id"]; ok {
		_ = json.Unmarshal(raw, &clientID)
	}
	authentication := pwruntime.Authentication{
		Authenticated: true,
		Subject:       claims.Subject,
		Method:        MethodBearer,
		Scope:         strings.Fields(scope),
		Audience:      []string{audience},
		ClientID:      clientID,
	}
	if claims.IssuedAt != nil {
		authentication.AuthenticatedAt = time.Unix(*claims.IssuedAt, 0)
	}
	if claims.ExpiresAt != nil {
		authentication.ExpiresAt = time.Unix(*claims.ExpiresAt, 0)
	}
	if relaxed {
		markDevResponse(x)
	}
	x.RecordAuthentication(authentication)
	return true, true
}

// isRevoked reports whether an access token, or the grant it came from, has
// been withdrawn.
func (s *authServer) isRevoked(ctx context.Context, tokenID, grant string) (bool, error) {
	for _, key := range []string{"jti:" + tokenID, "sid:" + grant} {
		if strings.HasSuffix(key, ":") {
			continue
		}
		record, err := s.revoked.Get(ctx, recordRevoked+":"+key)
		switch {
		case err == nil && record.Kind == recordRevoked:
			return true, nil
		case err == nil, errors.Is(err, authstate.ErrNotFound), errors.Is(err, authstate.ErrExpired):
		default:
			return false, err
		}
	}
	return false, nil
}

// revoke records that a token or a grant is withdrawn. The record only has to
// outlive the access tokens it refuses, and none lives longer than
// access_token_ttl from now. Revoking twice is not an error.
func (s *authServer) revoke(ctx context.Context, key string) error {
	err := s.put(ctx, recordRevoked, key, serverRecord{ExpiresAt: s.now().Add(s.config.AccessTokenTTL + time.Minute)})
	if errors.Is(err, authstate.ErrAlreadyExists) {
		return nil
	}
	return err
}

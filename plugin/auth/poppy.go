package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/contrib/jwt"
	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// A Personal Agent Protocol agent sends a Poppy-Session header with every
// request to a site's APIs: a JWT, signed for this one request, that names the
// agent (its client_id), a Session and a User ID the agent assigned for this
// site. It identifies the agent's activity before any sign-in, and grants
// nothing (Personal Agent Protocol 1.0, section 5).
//
// The JWT is signed by a key the agent delegated for at most a day; the
// delegation, carried in the poppy_dlg header, is signed by a key the agent
// publishes in its client metadata. So verifying it is: the delegation against
// the agent's published keys, then the Session JWT against the delegated key,
// then the claims against this request.
//
// A verified Session sets Authentication.Pseudonym, which IdentityOf reads as
// a pseudonymous caller: no scope, but a stable identity, so state such as a
// cart can follow the agent's User. An access token on the same request still
// decides account access.

const (
	headerPoppySession    = "Poppy-Session"
	headerPoppyVersion    = "Poppy-Version"
	headerPoppyExtensions = "Poppy-Extensions"

	poppySessionType    = "poppy-session+jwt"
	poppyDelegationType = "poppy-delegation+jwt"

	// poppyMajorVersion is the protocol major this site serves; a request
	// is compatible when its Poppy-Version has the same major.
	poppyMajorVersion = "1"

	// poppyIATWindow is how far a Session JWT's iat may be from now. The spec
	// leaves the window to the site and suggests a minute.
	poppyIATWindow = time.Minute
	// poppyDelegationMaxLifetime is the spec's bound on exp minus iat.
	poppyDelegationMaxLifetime = 24 * time.Hour

	// MethodPoppySession is Authentication.Method for a caller identified by
	// a Poppy Session and nothing else.
	MethodPoppySession = "poppy-session"
)

var (
	errPoppyVersion = errors.New("version_unsupported")
	errPoppySession = errors.New("invalid_session")
)

// poppyRefusal is a Session that did not verify, with why. The agent is told
// only invalid_session; the reason is logged, because an interoperability
// failure is otherwise invisible from both sides.
type poppyRefusal struct{ reason string }

func (e *poppyRefusal) Error() string        { return errPoppySession.Error() }
func (e *poppyRefusal) Is(target error) bool { return target == errPoppySession }

func refused(format string, args ...any) error {
	return &poppyRefusal{reason: fmt.Sprintf(format, args...)}
}

// poppySessions verifies Session headers for one deployment.
type poppySessions struct {
	// audience is the site's identifier: its issuer when it has one, and
	// https://{domain} otherwise. aud is compared with it exactly.
	audience string
	// origin is the deployment's origin, which htu is compared against.
	origin  string
	clients *clientResolver
	now     func() time.Time
}

// newPoppySessions builds the verifier. The Personal Agent Protocol is always
// on; it is nil only without an origin to compare htu against, which the
// MCP endpoint refuses at startup anyway.
func newPoppySessions(ctx context.Context) *poppySessions {
	server := pwruntime.ResolveConfig[pwconfig.ServerConfig](ctx)
	if server.ResolvedOrigin() == "" {
		return nil
	}
	origin := strings.ToLower(server.ResolvedOrigin())
	audience := origin
	if len(server.MCPAuthorizationServers) > 0 {
		audience = server.MCPAuthorizationServers[0]
	}
	return &poppySessions{audience: audience, origin: origin, clients: newClientResolver(pwconfig.Development()), now: time.Now}
}

// poppySession is what a verified header says.
type poppySession struct {
	ClientID  string
	SessionID string
	UserID    string
	AgentID   string
	// Extensions are what the request declared in Poppy-Extensions.
	Extensions map[string]string
	// ExpiresAt is when the delegation that signed the Session JWT ends. A
	// browser joined to the Session leaves it then, at the latest.
	ExpiresAt time.Time
}

// pseudonym is the stable key of the agent's User at this site. User IDs are
// assigned by each agent, so the client_id is part of it.
func (s poppySession) pseudonym() string { return s.ClientID + "#" + s.UserID }

// verify checks a request's Session header. It returns false when there is
// none, and an error the caller answers 400 with when it does not verify.
func (p *poppySessions) verify(x Exchange) (poppySession, bool, error) {
	header := x.Header(headerPoppySession)
	if header == "" {
		return poppySession{}, false, nil
	}
	version := x.Header(headerPoppyVersion)
	if major, _, ok := strings.Cut(version, "."); !ok || major != poppyMajorVersion {
		return poppySession{}, true, errPoppyVersion
	}
	session, err := p.verifySession(x, header)
	if err != nil {
		return poppySession{}, true, err
	}
	session.Extensions = parseExtensions(x.Header(headerPoppyExtensions))
	return session, true, nil
}

func (p *poppySessions) verifySession(x Exchange, compact string) (poppySession, error) {
	parse := jwt.ParseOptions{MaxTokenBytes: 16384}
	token, err := jwt.Parse(compact, parse)
	if err != nil || token.Header.Type != poppySessionType || token.Header.Algorithm != "ES256" {
		return poppySession{}, refused("the Session JWT does not parse, or is not typ %s with ES256", poppySessionType)
	}
	var header struct {
		Delegation string `json:"poppy_dlg"`
	}
	if json.Unmarshal(token.Header.Raw, &header) != nil || header.Delegation == "" {
		// A Session JWT signed directly with a published key, with no
		// delegation, is refused (section 5.2).
		return poppySession{}, refused("the Session JWT carries no poppy_dlg delegation")
	}
	clientID := token.Claims.Issuer
	delegated, err := p.verifyDelegation(x.Context(), header.Delegation, clientID)
	if err != nil {
		return poppySession{}, err
	}
	if token.Header.KeyID != delegated.KeyID {
		return poppySession{}, refused("the Session JWT kid %q is not the delegated key %q", token.Header.KeyID, delegated.KeyID)
	}
	claims, err := jwt.Verify(token, jwt.KeyResolverFunc(func(jwt.Header) (jwt.VerificationKey, error) { return delegated.Key, nil }),
		jwt.VerifyOptions{AllowedAlgorithms: []string{"ES256"}, Issuer: clientID, TokenType: poppySessionType,
			AllowMissingExpiration: true, AllowFutureIssuedAt: true, Clock: p.now})
	if err != nil {
		return poppySession{}, refused("the Session JWT does not verify against the delegated key: %v", err)
	}
	// aud is a single string, compared character for character.
	if len(claims.Audience) != 1 || claims.Audience[0] != p.audience {
		return poppySession{}, refused("aud is %v, want %q", claims.Audience, p.audience)
	}
	session := poppySession{ClientID: clientID, UserID: claims.Subject, ExpiresAt: delegated.ExpiresAt}
	session.SessionID = rawString(claims.Raw, "sid")
	session.AgentID = rawString(claims.Raw, "agent_id")
	if session.SessionID == "" || session.UserID == "" || claims.ID == "" || claims.IssuedAt == nil {
		return poppySession{}, refused("sid, sub, jti and iat are all required")
	}
	if issued := time.Unix(*claims.IssuedAt, 0); issued.Sub(p.now()).Abs() > poppyIATWindow {
		return poppySession{}, refused("iat is %s from now, beyond %s", time.Unix(*claims.IssuedAt, 0).Sub(p.now()).Round(time.Second), poppyIATWindow)
	}
	// The JWT is bound to this request, as a DPoP proof is: its method, and
	// its URL without query or fragment.
	if rawString(claims.Raw, "htm") != x.Method() || rawString(claims.Raw, "htu") != p.origin+x.Path() {
		return poppySession{}, refused("htm %q htu %q, want %q %q", rawString(claims.Raw, "htm"), rawString(claims.Raw, "htu"), x.Method(), p.origin+x.Path())
	}
	// With an access token, ath is its hash; without one, ath is absent.
	_, hasHash := claims.Raw["ath"]
	if token := presentedAccessToken(x); token != "" {
		digest := sha256.Sum256([]byte(token))
		if rawString(claims.Raw, "ath") != base64.RawURLEncoding.EncodeToString(digest[:]) {
			return poppySession{}, refused("ath is not the hash of the access token")
		}
	} else if hasHash {
		return poppySession{}, refused("ath is present without an access token")
	}
	return session, nil
}

// delegatedKey is the key a delegation hands the Session JWT's signer.
type delegatedKey struct {
	KeyID     string
	Key       jwt.VerificationKey
	ExpiresAt time.Time
}

func (p *poppySessions) verifyDelegation(ctx context.Context, compact, clientID string) (delegatedKey, error) {
	if clientID == "" {
		return delegatedKey{}, refused("the Session JWT names no iss")
	}
	document, err := p.clients.resolve(ctx, clientID)
	if err != nil {
		return delegatedKey{}, refused("the client metadata of %q could not be resolved: %v", clientID, err)
	}
	keys, err := p.clients.keys(ctx, document)
	if err != nil {
		return delegatedKey{}, refused("the keys in the client metadata of %q could not be read: %v", clientID, err)
	}
	claims, err := jwt.ParseAndVerify(compact, jwt.KeyResolverFunc(keys.ResolveKey), jwt.ParseOptions{MaxTokenBytes: 8192},
		jwt.VerifyOptions{AllowedAlgorithms: []string{"ES256", "PS384"}, Issuer: clientID, TokenType: poppyDelegationType, Clock: p.now})
	if err != nil || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return delegatedKey{}, refused("the delegation does not verify against the client's keys, or lacks iat or exp: %v", err)
	}
	if time.Unix(*claims.ExpiresAt, 0).Sub(time.Unix(*claims.IssuedAt, 0)) > poppyDelegationMaxLifetime {
		return delegatedKey{}, refused("the delegation lives longer than %s", poppyDelegationMaxLifetime)
	}
	var confirmation struct {
		JWK map[string]any `json:"jwk"`
	}
	if raw, ok := claims.Raw["cnf"]; !ok || json.Unmarshal(raw, &confirmation) != nil || confirmation.JWK == nil {
		return delegatedKey{}, refused("the delegation carries no cnf.jwk")
	}
	jwk := confirmation.JWK
	if jwk["kty"] != "EC" || jwk["crv"] != "P-256" || jwk["d"] != nil {
		return delegatedKey{}, refused("the delegated key is not a public P-256 EC key")
	}
	x, _ := jwk["x"].(string)
	y, _ := jwk["y"].(string)
	thumbprint := ecThumbprint(x, y)
	set, err := json.Marshal(map[string]any{"keys": []map[string]string{{"kty": "EC", "crv": "P-256", "alg": "ES256", "kid": thumbprint, "x": x, "y": y}}})
	if err != nil {
		return delegatedKey{}, refused("the delegated key could not be read: %v", err)
	}
	parsed, err := jwt.ParseJWKS(set, jwt.JWKSOptions{MaxKeys: 1})
	if err != nil {
		return delegatedKey{}, refused("the delegated key could not be read: %v", err)
	}
	key, err := parsed.ResolveKey(jwt.Header{Algorithm: "ES256", KeyID: thumbprint})
	if err != nil {
		return delegatedKey{}, refused("the delegated key could not be read: %v", err)
	}
	return delegatedKey{KeyID: thumbprint, Key: key, ExpiresAt: time.Unix(*claims.ExpiresAt, 0)}, nil
}

// ecThumbprint is the RFC 7638 thumbprint of a P-256 public key: SHA-256 of
// its required members in lexicographic order, base64url.
func ecThumbprint(x, y string) string {
	members, _ := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{"P-256", "EC", x, y})
	digest := sha256.Sum256(members)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// presentedAccessToken is the access token in Authorization, Bearer or DPoP.
func presentedAccessToken(x Exchange) string {
	authorization := x.Header("Authorization")
	for _, scheme := range []string{"Bearer ", "DPoP "} {
		if len(authorization) > len(scheme) && strings.EqualFold(authorization[:len(scheme)], scheme) {
			return strings.TrimSpace(authorization[len(scheme):])
		}
	}
	return ""
}

func rawString(raw map[string]json.RawMessage, key string) string {
	var value string
	if member, ok := raw[key]; ok {
		_ = json.Unmarshal(member, &value)
	}
	return value
}

// refusePoppy answers a Session header that did not verify: 400 with the
// protocol's error code, not 401, so a client keeps a token that is still
// good (section 5.3).
func refusePoppy(x Exchange, err error) {
	reason := "the Poppy-Version is missing or of another major version"
	var refusal *poppyRefusal
	if errors.As(err, &refusal) {
		reason = refusal.reason
	} else if errors.Is(err, errPoppySession) {
		reason = "the Session does not belong with the request's other credentials"
	}
	logger(x).Log(x.Context(), pwruntime.LevelInfo, "Poppy-Session refused",
		pwruntime.String("error", err.Error()), pwruntime.String("reason", reason),
		pwruntime.String("poppy_version", x.Header(headerPoppyVersion)),
		pwruntime.String("poppy_extensions", x.Header(headerPoppyExtensions)),
		pwruntime.String("path", x.Path()))
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.Write(400, []byte(`{"error":`+strconv.Quote(err.Error())+`}`))
}

// recordPoppySession adds a verified Session to what the request's other
// credentials recorded: the pseudonym on an account, or a pseudonymous caller
// when there is no account.
func recordPoppySession(x Exchange, session poppySession) {
	logger(x).Log(x.Context(), pwruntime.LevelDebug, "Poppy-Session verified",
		pwruntime.String("client_id", session.ClientID), pwruntime.String("sid", session.SessionID),
		pwruntime.String("agent_id", session.AgentID),
		pwruntime.String("poppy_version", x.Header(headerPoppyVersion)),
		pwruntime.String("poppy_extensions", x.Header(headerPoppyExtensions)))
	current := pwruntime.RequestAuthentication(x.Context())
	current.Pseudonym = session.pseudonym()
	current.Poppy = &pwruntime.PoppySession{ClientID: session.ClientID, UserID: session.UserID,
		SessionID: session.SessionID, Extensions: session.Extensions}
	if !current.Authenticated {
		current.Method = MethodPoppySession
	}
	x.RecordAuthentication(current)
}

// withPoppySession verifies the request's Session header, if any, before the
// other credentials are judged. It returns the continuation that records the
// Session on top of what they recorded, or false when it already answered.
func (rt *runtime) withPoppySession(x Exchange, next func()) (func(), bool) {
	if rt.poppy == nil {
		return next, true
	}
	session, present, err := rt.poppy.verify(x)
	if err != nil {
		refusePoppy(x, err)
		return nil, false
	}
	if !present {
		return next, true
	}
	return func() {
		// A token on the same request must have been issued to the agent
		// the Session names (section 5.3, step 3). One whose client cannot
		// be told is refused, since the check cannot be made.
		if current := pwruntime.RequestAuthentication(x.Context()); current.Authenticated && current.Method == MethodBearer &&
			current.ClientID != session.ClientID {
			refusePoppy(x, errPoppySession)
			return
		}
		recordPoppySession(x, session)
		next()
	}, true
}

// parseExtensions reads Poppy-Extensions, a Structured Field List of strings
// with a v parameter (RFC 9651): "operations";v="3", "browser-control";v="1".
// A member that does not parse is skipped.
func parseExtensions(header string) map[string]string {
	declared := map[string]string{}
	if strings.TrimSpace(header) == "" {
		return declared
	}
	for _, member := range splitOutsideQuotes(header, ',') {
		parts := splitOutsideQuotes(member, ';')
		name, ok := unquote(parts[0])
		if !ok {
			continue
		}
		version := ""
		for _, parameter := range parts[1:] {
			key, value, found := strings.Cut(strings.TrimSpace(parameter), "=")
			if found && key == "v" {
				version, _ = unquote(value)
			}
		}
		declared[name] = version
	}
	return declared
}

// splitOutsideQuotes splits on a separator that is not inside a quoted string.
func splitOutsideQuotes(value string, separator rune) []string {
	var parts []string
	var current strings.Builder
	quoted, escaped := false, false
	for _, r := range value {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == separator && !quoted:
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	return append(parts, current.String())
}

// unquote reads a Structured Field String.
func unquote(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return "", false
	}
	if unquoted, err := strconv.Unquote(value); err == nil {
		return unquoted, true
	}
	return value[1 : len(value)-1], true
}

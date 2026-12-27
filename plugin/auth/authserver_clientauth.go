package auth

import (
	"context"
	"errors"
	"time"

	"github.com/shibukawa/popcornweb/contrib/jwt"
)

// Client authentication at the token endpoint by private_key_jwt (RFC 7523
// section 2.2, OpenID Connect Core section 9): the client signs a short JWT
// with a key its metadata document publishes. It is what ID-JAG requires of
// a client, and a client whose metadata declares it is held to it for every
// grant.

const (
	clientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	// clientAssertionMaxLifetime bounds exp minus now, so a captured
	// assertion is useful for minutes at most. The jti record that refuses a
	// replay is kept as long.
	clientAssertionMaxLifetime = 5 * time.Minute
	clientAssertionLeeway      = 30 * time.Second
	recordAssertion            = "assertion"
)

var errClientAuthentication = errors.New("client authentication failed")

// authenticatedClient is the result of the token endpoint's client check.
type authenticatedClient struct {
	ID            string
	Authenticated bool
	Document      clientDocument
}

// authenticateClient reads the client of a token request. Without a client
// assertion the request names a public client by client_id, and the caller
// decides whether that is enough. With one, the assertion must verify, and
// the client is the one it names.
func (s *authServer) authenticateClient(x Exchange) (authenticatedClient, error) {
	assertionType, assertion := x.FormValue("client_assertion_type"), x.FormValue("client_assertion")
	if assertionType == "" && assertion == "" {
		return authenticatedClient{ID: x.FormValue("client_id")}, nil
	}
	if assertionType != clientAssertionType || assertion == "" {
		return authenticatedClient{}, errClientAuthentication
	}
	// The issuer is read before verification only to find the keys; the
	// verification below then requires it.
	unverified, err := jwt.Parse(assertion, jwt.ParseOptions{MaxTokenBytes: 8192})
	if err != nil {
		return authenticatedClient{}, errClientAuthentication
	}
	clientID := unverified.Claims.Issuer
	if named := x.FormValue("client_id"); clientID == "" || (named != "" && named != clientID) {
		return authenticatedClient{}, errClientAuthentication
	}
	document, err := s.clients.resolve(x.Context(), clientID)
	if err != nil || document.AuthMethod != authMethodPrivateKeyJWT {
		return authenticatedClient{}, errClientAuthentication
	}
	keys, err := s.clients.keys(x.Context(), document)
	if err != nil {
		return authenticatedClient{}, errClientAuthentication
	}
	claims, err := jwt.ParseAndVerify(assertion, jwt.KeyResolverFunc(keys.ResolveKey), jwt.ParseOptions{MaxTokenBytes: 8192},
		jwt.VerifyOptions{AllowedAlgorithms: clientAssertionAlgorithms, Issuer: clientID, Clock: s.now, Leeway: clientAssertionLeeway})
	if err != nil || claims.Subject != clientID || claims.ID == "" || claims.ExpiresAt == nil {
		return authenticatedClient{}, errClientAuthentication
	}
	// The audience is this server: its issuer identifier, or the token
	// endpoint's URL, which older clients send.
	if !containsString(claims.Audience, s.issuer) && !containsString(claims.Audience, s.issuer+tokenPath) {
		return authenticatedClient{}, errClientAuthentication
	}
	expires := time.Unix(*claims.ExpiresAt, 0)
	if expires.Sub(s.now()) > clientAssertionMaxLifetime+clientAssertionLeeway {
		return authenticatedClient{}, errClientAuthentication
	}
	if err := s.spendAssertion(x.Context(), clientID, claims.ID, expires.Add(clientAssertionLeeway)); err != nil {
		return authenticatedClient{}, errClientAuthentication
	}
	return authenticatedClient{ID: clientID, Authenticated: true, Document: document}, nil
}

// spendAssertion records a client assertion's jti until it expires, so the
// same assertion cannot authenticate twice. Put refuses a live key, which is
// the replay check itself.
func (s *authServer) spendAssertion(ctx context.Context, clientID, id string, until time.Time) error {
	return s.put(ctx, recordAssertion, tokenHash(clientID+"\x00"+id), serverRecord{ExpiresAt: until})
}

// clientError answers a failed client authentication (RFC 6749 section 5.2).
func (s *authServer) clientError(x Exchange) {
	x.SetHeader("WWW-Authenticate", `Bearer error="invalid_client"`)
	s.tokenErrorStatus(x, 401, "invalid_client", "client authentication failed")
}

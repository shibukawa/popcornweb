package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/contrib/jwt"
)

// The access tokens the built-in authorization server issues: RFC 9068 JWTs,
// signed RS256, typ at+jwt. RS256 because it is the algorithm this
// repository's verifier and every MCP client's resource-server library
// accept. at+jwt because RFC 9068 asks for it, and because it keeps an
// access token from being accepted where an ID token is expected.
//
// Signing is here, a few lines over crypto/rsa. Verification is
// contrib/jwt's ParseAndVerify, the same code that verifies every other
// bearer token in this repository.

// tokenSigner holds the server's signing key.
type tokenSigner struct {
	key  *rsa.PrivateKey
	kid  string
	jwks []byte
}

// newTokenSigner reads the configured PEM key. An empty key generates one,
// and the caller allows that only in development.
func newTokenSigner(pemKey string) (*tokenSigner, error) {
	var key *rsa.PrivateKey
	if strings.TrimSpace(pemKey) == "" {
		generated, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		key = generated
	} else {
		block, _ := pem.Decode([]byte(pemKey))
		if block == nil {
			return nil, errors.New("auth.server.signing_key is not PEM")
		}
		parsed, err := parsePrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("auth.server.signing_key: %w", err)
		}
		key = parsed
	}
	if key.N.BitLen() < 2048 {
		return nil, errors.New("auth.server.signing_key must be an RSA key of at least 2048 bits")
	}
	n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())
	// The key ID is the RFC 7638 thumbprint, so it changes exactly when the
	// key does, and a resource server caching the JWKS notices a rotation.
	thumbprint := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))
	kid := base64.RawURLEncoding.EncodeToString(thumbprint[:])
	jwks, err := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid, "n": n, "e": e,
	}}})
	if err != nil {
		return nil, err
	}
	return &tokenSigner{key: key, kid: kid, jwks: jwks}, nil
}

func parsePrivateKey(der []byte) (*rsa.PrivateKey, error) {
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("not an RSA private key in PKCS #1 or PKCS #8 form")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	return key, nil
}

// accessClaims are the claims of one access token (RFC 9068 section 2.2).
type accessClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat"`
	ID        string `json:"jti"`
	ClientID  string `json:"client_id"`
	Scope     string `json:"scope,omitempty"`
	// Grant names the refresh-token family the token was issued from, so
	// revoking the family (a person disconnecting the client, or a rotated
	// refresh token presented again) ends its access tokens too, not only
	// its refresh token. It is an identifier, not a credential: nothing
	// accepts it in place of a token.
	Grant string `json:"sid"`
}

func (s *tokenSigner) sign(claims accessClaims) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "at+jwt", "kid": s.kid})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// verify checks a token this server issued: signature, kid, alg, typ, iss
// and expiry, through contrib/jwt. The caller checks the audience against the
// resource being served.
func (s *tokenSigner) verify(compact, issuer string, now time.Time) (jwt.Claims, error) {
	resolver := jwt.KeyResolverFunc(func(header jwt.Header) (jwt.VerificationKey, error) {
		if header.KeyID != s.kid {
			return jwt.VerificationKey{}, ErrInvalidToken
		}
		return jwt.VerificationKey{Algorithm: "RS256", RSA: &s.key.PublicKey}, nil
	})
	return jwt.ParseAndVerify(compact, resolver, jwt.ParseOptions{}, jwt.VerifyOptions{
		AllowedAlgorithms: []string{"RS256"},
		Issuer:            issuer,
		TokenType:         "at+jwt",
		Clock:             func() time.Time { return now },
	})
}

// Codes and refresh tokens are randomToken values (32 bytes, base64url),
// stored only as their SHA-256, so a leaked store holds nothing a caller
// could present.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// pkceMatches checks an S256 code verifier against its challenge (RFC 7636
// section 4.6), in constant time.
func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return constantTimeEqual(computed, challenge)
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

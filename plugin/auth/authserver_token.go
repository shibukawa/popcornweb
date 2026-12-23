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

// tokenSigner holds the key the server signs with, and the keys it also
// publishes and accepts.
//
// Rotation is three deployments, so that no token and no cached JWKS is ever
// left without its key (docs/design/mcp-auth-threat-model.md A7):
//
//  1. publish the next key in verification_keys, and wait until resource
//     servers have refetched the JWKS (it is cached for jwksMaxAge)
//  2. make it signing_key, and move the old key to verification_keys
//  3. after access_token_ttl, when every token the old key signed has
//     expired, remove the old key
type tokenSigner struct {
	key *rsa.PrivateKey
	kid string
	// accepted holds every key a token may be verified with, the signing key
	// included, by key ID.
	accepted map[string]*rsa.PublicKey
	jwks     []byte
}

// maxVerificationKeys bounds the extra keys: rotation needs one, the
// previous or the next, and a long list is keys nobody retired.
const maxVerificationKeys = 4

// newTokenSigner reads the configured PEM keys. An empty signing key
// generates one, and the caller allows that only in development.
func newTokenSigner(pemKey string, verificationKeys []string) (*tokenSigner, error) {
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
	if len(verificationKeys) > maxVerificationKeys {
		return nil, fmt.Errorf("auth.server.verification_keys holds %d keys; at most %d, because rotation needs one at a time", len(verificationKeys), maxVerificationKeys)
	}
	signer := &tokenSigner{key: key, accepted: map[string]*rsa.PublicKey{}}
	published := []map[string]string{}
	add := func(public *rsa.PublicKey) (string, error) {
		jwk, kid := publicJWK(public)
		if _, seen := signer.accepted[kid]; seen {
			return "", errors.New("auth.server.verification_keys repeats a key, or holds the signing key")
		}
		signer.accepted[kid] = public
		published = append(published, jwk)
		return kid, nil
	}
	// The signing key is published first, so a reader that takes the first
	// key takes the one in use.
	signer.kid, _ = add(&key.PublicKey)
	for i, encoded := range verificationKeys {
		public, err := parseVerificationKey(encoded)
		if err != nil {
			return nil, fmt.Errorf("auth.server.verification_keys[%d]: %w", i, err)
		}
		if public.N.BitLen() < 2048 {
			return nil, fmt.Errorf("auth.server.verification_keys[%d] must be an RSA key of at least 2048 bits", i)
		}
		if _, err := add(public); err != nil {
			return nil, err
		}
	}
	jwks, err := json.Marshal(map[string]any{"keys": published})
	if err != nil {
		return nil, err
	}
	signer.jwks = jwks
	return signer, nil
}

// publicJWK renders a public key as a JWK, with the RFC 7638 thumbprint as
// its key ID, so the ID changes exactly when the key does and a resource
// server caching the JWKS notices a rotation.
func publicJWK(key *rsa.PublicKey) (map[string]string, string) {
	n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())
	thumbprint := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))
	kid := base64.RawURLEncoding.EncodeToString(thumbprint[:])
	return map[string]string{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid, "n": n, "e": e}, kid
}

// parseVerificationKey accepts a public key, which is what a retired key
// should be kept as once its private half is destroyed, or a private key,
// whose public half is used.
func parseVerificationKey(encoded string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(encoded))
	if block == nil {
		return nil, errors.New("not PEM")
	}
	switch block.Type {
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("not a PKIX public key")
		}
		public, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("not an RSA key")
		}
		return public, nil
	case "RSA PUBLIC KEY":
		public, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("not a PKCS #1 public key")
		}
		return public, nil
	}
	private, err := parsePrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	return &private.PublicKey, nil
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
		public, ok := s.accepted[header.KeyID]
		if !ok {
			return jwt.VerificationKey{}, ErrInvalidToken
		}
		return jwt.VerificationKey{Algorithm: "RS256", RSA: public}, nil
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

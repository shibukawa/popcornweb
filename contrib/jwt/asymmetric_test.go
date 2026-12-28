package jwt

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// compact builds a token signed by sign over its signing input.
func compact(t *testing.T, alg, kid string, sign func(input []byte) []byte) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": "https://agent.example", "exp": time.Now().Add(time.Minute).Unix()})
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	return input + "." + base64.RawURLEncoding.EncodeToString(sign([]byte(input)))
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func verifyWith(t *testing.T, jwks map[string]any, token string, allowed ...string) error {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"keys": []any{jwks}})
	set, err := ParseJWKS(data, JWKSOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseAndVerify(token, KeyResolverFunc(set.ResolveKey), ParseOptions{}, VerifyOptions{AllowedAlgorithms: allowed, Issuer: "https://agent.example"})
	return err
}

// ES256 is what Personal Agent Protocol agents sign client assertions with.
func TestES256(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	public, _ := key.PublicKey.Bytes() // 0x04 || X || Y
	jwk := map[string]any{"kty": "EC", "crv": "P-256", "alg": "ES256", "kid": "ec1", "x": b64(public[1:33]), "y": b64(public[33:])}
	sign := func(input []byte) []byte {
		digest := sha256.Sum256(input)
		r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, 64)
		r.FillBytes(out[:32])
		s.FillBytes(out[32:])
		return out
	}
	token := compact(t, "ES256", "ec1", sign)
	if err := verifyWith(t, jwk, token, "ES256"); err != nil {
		t.Fatalf("a valid ES256 token: %v", err)
	}
	tampered := token[:len(token)-2] + "AA"
	if err := verifyWith(t, jwk, tampered, "ES256"); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("a tampered signature: %v", err)
	}
	der := compact(t, "ES256", "ec1", func(input []byte) []byte {
		digest := sha256.Sum256(input)
		out, _ := ecdsa.SignASN1(rand.Reader, key, digest[:])
		return out
	})
	if err := verifyWith(t, jwk, der, "ES256"); err == nil {
		t.Errorf("a DER signature was accepted; JWS ES256 is R||S")
	}
	if err := verifyWith(t, jwk, token, "RS256"); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Errorf("ES256 outside the allowed algorithms: %v", err)
	}
	// A point that is not on the curve leaves no usable key.
	offCurve := map[string]any{"kty": "EC", "crv": "P-256", "alg": "ES256", "kid": "ec1", "x": b64(public[1:33]), "y": b64(make([]byte, 32))}
	if err := verifyWith(t, offCurve, token, "ES256"); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("an off-curve key: %v", err)
	}
}

func TestPS384(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	jwk := map[string]any{"kty": "RSA", "alg": "PS384", "kid": "ps1", "n": b64(key.N.Bytes()), "e": b64([]byte{1, 0, 1})}
	token := compact(t, "PS384", "ps1", func(input []byte) []byte {
		digest := sha512.Sum384(input)
		out, err := rsa.SignPSS(rand.Reader, key, crypto.SHA384, digest[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		if err != nil {
			t.Fatal(err)
		}
		return out
	})
	if err := verifyWith(t, jwk, token, "PS384"); err != nil {
		t.Fatalf("a valid PS384 token: %v", err)
	}
	// An RS256 signature under a PS384 header does not verify.
	pkcs := compact(t, "PS384", "ps1", func(input []byte) []byte {
		digest := sha512.Sum384(input)
		out, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA384, digest[:])
		return out
	})
	if err := verifyWith(t, jwk, pkcs, "PS384"); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("a PKCS#1 v1.5 signature under PS384: %v", err)
	}
	// A key published for PS384 does not verify a token that claims RS256.
	rs := compact(t, "RS256", "ps1", func(input []byte) []byte {
		digest := sha256.Sum256(input)
		out, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		return out
	})
	if err := verifyWith(t, jwk, rs, "RS256", "PS384"); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("an RS256 token against a PS384 key: %v", err)
	}
}

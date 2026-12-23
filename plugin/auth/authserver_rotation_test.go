package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

func rsaPEM(t *testing.T, bits int) (private, public string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	private = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	public = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	return private, public
}

func signed(t *testing.T, signer *tokenSigner) string {
	t.Helper()
	now := time.Now()
	token, err := signer.sign(accessClaims{Issuer: asIssuer, Subject: "u1", Audience: asResource,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix(), ID: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func jwksKeyIDs(t *testing.T, signer *tokenSigner) []string {
	t.Helper()
	var document struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(signer.jwks, &document); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, key := range document.Keys {
		ids = append(ids, key.Kid)
	}
	return ids
}

// Threat model A7: the three deployments of a rotation each leave every live
// token verifiable, and the JWKS always lists the key in use first.
func TestSigningKeyRotation(t *testing.T) {
	oldPrivate, oldPublic := rsaPEM(t, 2048)
	newPrivate, newPublic := rsaPEM(t, 2048)

	before, err := newTokenSigner(oldPrivate, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldToken := signed(t, before)

	// 1. The next key is published, and the old one still signs.
	publishing, err := newTokenSigner(oldPrivate, []string{newPublic})
	if err != nil {
		t.Fatal(err)
	}
	if ids := jwksKeyIDs(t, publishing); len(ids) != 2 || ids[0] != before.kid {
		t.Fatalf("JWKS while publishing: %v", ids)
	}
	if publishing.kid != before.kid {
		t.Fatal("a published key took over signing before it was made the signing key")
	}

	// 2. The new key signs, and the old one, kept as its public half only,
	// still verifies what it signed.
	swapped, err := newTokenSigner(newPrivate, []string{oldPublic})
	if err != nil {
		t.Fatal(err)
	}
	newToken := signed(t, swapped)
	for name, token := range map[string]string{"old": oldToken, "new": newToken} {
		if _, err := swapped.verify(token, asIssuer, time.Now()); err != nil {
			t.Errorf("the %s key's token was refused after the swap: %v", name, err)
		}
	}
	if ids := jwksKeyIDs(t, swapped); ids[0] != swapped.kid || ids[1] != before.kid {
		t.Errorf("JWKS after the swap: %v", ids)
	}

	// 3. The old key is removed, and what it signed is refused.
	after, err := newTokenSigner(newPrivate, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := after.verify(oldToken, asIssuer, time.Now()); err == nil {
		t.Error("a token signed by a removed key was accepted")
	}
	if _, err := after.verify(newToken, asIssuer, time.Now()); err != nil {
		t.Errorf("the signing key's token was refused: %v", err)
	}
}

func TestVerificationKeysAreChecked(t *testing.T) {
	signing, signingPublic := rsaPEM(t, 2048)
	_, other := rsaPEM(t, 2048)
	_, small := rsaPEM(t, 1024)
	for name, testCase := range map[string]struct {
		keys []string
		want string
	}{
		"not PEM":         {[]string{"hello"}, "not PEM"},
		"too small":       {[]string{small}, "at least 2048 bits"},
		"the signing key": {[]string{signingPublic}, "holds the signing key"},
		"a repeat":        {[]string{other, other}, "repeats a key"},
		"too many":        {[]string{other, other, other, other, other}, "at most 4"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTokenSigner(signing, testCase.keys)
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("error %v, want one containing %q", err, testCase.want)
			}
		})
	}
	// A private key is accepted in place of its public half.
	otherPrivate, _ := rsaPEM(t, 2048)
	if _, err := newTokenSigner(signing, []string{otherPrivate}); err != nil {
		t.Errorf("a private verification key: %v", err)
	}
}

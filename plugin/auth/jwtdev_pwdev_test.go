//go:build pwdev

package auth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shibukawa/popcornweb/pwconfig"
)

func TestDevBuildCarriesTheRelaxation(t *testing.T) {
	if !devRelaxationBuilt {
		t.Fatal("a pwdev build does not report the relaxation as present")
	}
}

// unsignedToken is what a developer with a text editor produces: a decodable
// claim set behind a header nobody signed.
func unsignedToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	encode := func(value any) string {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(encoded)
	}
	return encode(map[string]any{"alg": "none"}) + "." + encode(claims) + "."
}

func devRequest(t *testing.T, token, remoteAddr string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/thing", nil)
	request.RemoteAddr = remoteAddr
	request.Header.Set("Authorization", "Bearer "+token)
	return request
}

// The whole point: no authorization server is running, and the token verifies
// against nothing.
func TestDevRelaxationAdmitsAnUnsignedTokenFromLoopback(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)
	token := unsignedToken(t, map[string]any{"sub": "developer"})

	identity, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:54321")))
	if !ok {
		t.Fatal("an unsigned token was refused under the development relaxation")
	}
	if identity.Key != "developer" {
		t.Fatalf("identity = %#v", identity)
	}
	// A hand-written token carries no iat, and the subject form of revocation
	// compares against one, so it is stamped rather than left zero.
	if identity.IssuedAt.IsZero() {
		t.Fatal("a relaxed identity carries no issue time, so subject revocation could not compare")
	}
}

// The network lock has no opt-out. A device that needs a token has devidp,
// which signs.
func TestDevRelaxationRefusesANonLoopbackRequest(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)
	token := unsignedToken(t, map[string]any{"sub": "developer"})

	if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "192.168.1.20:54321"))); ok {
		t.Fatal("the relaxation was reachable from the network")
	}
}

// A forwarded header is a claim made by whoever sent the request. Believing it
// here would hand the relaxation to the network.
func TestDevRelaxationIgnoresForwardedHeaders(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)
	token := unsignedToken(t, map[string]any{"sub": "developer"})

	request := devRequest(t, token, "192.168.1.20:54321")
	request.Header.Set("X-Forwarded-For", "127.0.0.1")
	if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), request)); ok {
		t.Fatal("a forwarded header opened the loopback lock")
	}
}

// verify_tokens is the opt-out: pw dev verifying as production does, for
// testing the real verifier against a real authorization server.
func TestDevRelaxationTurnsOffWithVerifyTokens(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, func(c *JWTConfig) { c.Dev.VerifyTokens = true })
	token := unsignedToken(t, map[string]any{"sub": "developer"})

	if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:54321"))); ok {
		t.Fatal("the relaxation ran with dev.verify_tokens set")
	}
}

// The environment lock, matching policy:devidp-safety: a pw dev binary that
// reached a named environment other than development verifies.
func TestDevRelaxationClosedOutsideDevelopment(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)
	token := unsignedToken(t, map[string]any{"sub": "developer"})

	for _, environment := range []string{pwconfig.EnvStaging, pwconfig.EnvProduction, "production"} {
		t.Run(environment, func(t *testing.T) {
			t.Setenv(pwconfig.EnvVar, environment)
			if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:1"))); ok {
				t.Fatalf("the relaxation ran under %s=%s", pwconfig.EnvVar, environment)
			}
		})
	}

	t.Run("dev", func(t *testing.T) {
		t.Setenv(pwconfig.EnvVar, pwconfig.EnvDevelopment)
		if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:1"))); !ok {
			t.Fatal("the relaxation was closed under development")
		}
	})
}

// Relaxation removes checks; it does not add tolerance for malformed input.
func TestDevRelaxationStillRefusesGarbage(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)

	for name, token := range map[string]string{
		"not a jwt":   "hello",
		"bad base64":  "!!!.!!!.",
		"no identity": unsignedToken(t, map[string]any{"nothing": "here"}),
		"oversized":   "a." + strings.Repeat("x", 9000) + ".",
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:1"))); ok {
				t.Fatalf("%s was admitted", name)
			}
		})
	}
}

// An expired hand-written token is admitted, because time is one of the checks
// the relaxation turns off.
func TestDevRelaxationIgnoresExpiry(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)
	token := unsignedToken(t, map[string]any{
		"sub": "developer",
		"exp": time.Now().Add(-time.Hour).Unix(),
	})

	if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), devRequest(t, token, "127.0.0.1:1"))); !ok {
		t.Fatal("an expired token was refused, but time is one of the relaxed checks")
	}
}

// The response says so, which is where someone notices that a deployment they
// believed was verifying is not.
func TestDevRelaxationMarksTheResponse(t *testing.T) {
	recorder := httptest.NewRecorder()
	markDevResponse(HTTPExchange(recorder, httptest.NewRequest("GET", "/", nil)))
	if recorder.Header().Get(DevUnverifiedHeader) == "" {
		t.Fatalf("a relaxed response carried no %s header", DevUnverifiedHeader)
	}
}

func TestMain(m *testing.M) {
	// The environment lock reads APP_ENV, and an inherited staging value would
	// otherwise make every relaxed case here fail for the wrong reason.
	_ = os.Setenv(pwconfig.EnvVar, pwconfig.EnvDevelopment)
	os.Exit(m.Run())
}

//go:build !pwdev

package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shibukawa/popcornweb/pwconfig"
)

// The build lock is the only structural one: in a production build the relaxed
// verifier is not code that declines to run, it is code that is not present.
func TestProductionBuildCarriesNoRelaxation(t *testing.T) {
	if devRelaxationBuilt {
		t.Fatal("a build without the pwdev tag reports the relaxation as present")
	}
}

// In a development environment, from loopback, with verify_tokens unset, this
// build still has no path that admits an unverified token: the build lock is
// shut, so the others do not matter.
func TestProductionBuildAdmitsNothingUnverified(t *testing.T) {
	issuer := newTestIssuer(t)
	verifier := testVerifier(t, issuer, nil)

	t.Setenv(pwconfig.EnvVar, pwconfig.EnvDevelopment)
	request := httptest.NewRequest(http.MethodGet, "/api/thing", nil)
	request.RemoteAddr = "127.0.0.1:54321"
	request.Header.Set("Authorization", "Bearer "+issuer.mint(t, nil, issuer.standardClaims()))

	if _, ok := verifier.devAdmits(HTTPExchange(httptest.NewRecorder(), request)); ok {
		t.Fatal("a production build admitted a token without verifying it")
	}
}

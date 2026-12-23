//go:build pwdev

package auth

import (
	"net/http/httptest"
	"testing"

	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

func (f *serverFixture) devBearer(token, remoteAddr string) (*httptest.ResponseRecorder, pwruntime.Authentication, bool) {
	f.t.Helper()
	request := httptest.NewRequest("POST", "/mcp", nil)
	request.RemoteAddr = remoteAddr
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	exchange := newHTTPExchange(recorder, request)
	handled, ok := f.server.authenticateBearer(f.rt, exchange)
	if !handled {
		f.t.Fatal("a bearer request was not handled")
	}
	return recorder, pwruntime.RequestAuthentication(exchange.request.Context()), ok
}

// Under pw dev a hand-written token reaches the MCP endpoint from curl, with
// no authorization flow and no signature.
func TestAuthServerAdmitsAnUnsignedTokenFromLoopbackUnderPwDev(t *testing.T) {
	f := newServerFixture(t)
	token := unsignedToken(t, map[string]any{"sub": "u1", "aud": asResource, "scope": "users:read"})

	recorder, authentication, ok := f.devBearer(token, "127.0.0.1:5000")
	if !ok || authentication.Subject != "u1" || authentication.Method != MethodBearer || authentication.Scope[0] != "users:read" {
		t.Fatalf("ok=%v authentication %+v", ok, authentication)
	}
	if recorder.Header().Get(DevUnverifiedHeader) == "" {
		t.Errorf("a relaxed response carried no %s header", DevUnverifiedHeader)
	}
}

// Verification is relaxed; the shape of a token and the account gate are not.
func TestAuthServerRelaxationKeepsTheAudienceAndTheAccountGate(t *testing.T) {
	f := newServerFixture(t)
	for name, claims := range map[string]map[string]any{
		"another audience": {"sub": "u1", "aud": "https://elsewhere.example/mcp"},
		"no audience":      {"sub": "u1"},
		"no subject":       {"aud": asResource},
		"suspended":        {"sub": "u3", "aud": asResource},
	} {
		t.Run(name, func(t *testing.T) {
			f.rt.accounts.remember("u3", false)
			if recorder, _, ok := f.devBearer(unsignedToken(t, claims), "127.0.0.1:5000"); ok || recorder.Code != 401 {
				t.Errorf("admitted: ok=%v status %d", ok, recorder.Code)
			}
		})
	}
}

func TestAuthServerRelaxationIsClosedByItsLocks(t *testing.T) {
	token := unsignedToken(t, map[string]any{"sub": "u1", "aud": asResource})
	t.Run("the network", func(t *testing.T) {
		if _, _, ok := newServerFixture(t).devBearer(token, "192.168.1.20:5000"); ok {
			t.Error("the relaxation was reachable from the network")
		}
	})
	t.Run("verify_tokens", func(t *testing.T) {
		f := newServerFixture(t)
		f.server.config.Dev.VerifyTokens = true
		if _, _, ok := f.devBearer(token, "127.0.0.1:5000"); ok {
			t.Error("the relaxation ran with auth.server.dev.verify_tokens set")
		}
	})
	t.Run("the environment", func(t *testing.T) {
		t.Setenv(pwconfig.EnvVar, pwconfig.EnvProduction)
		if _, _, ok := newServerFixture(t).devBearer(token, "127.0.0.1:5000"); ok {
			t.Error("the relaxation ran in production")
		}
	})
}

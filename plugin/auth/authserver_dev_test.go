//go:build !pwdev

package auth

import (
	"encoding/base64"
	"net/http/httptest"
	"testing"

	"github.com/shibukawa/popcornweb/pwconfig"
)

// A build without pw dev verifies every token, even from loopback in
// development.
func TestAuthServerVerifiesUnsignedTokensWithoutPwDev(t *testing.T) {
	t.Setenv(pwconfig.EnvVar, pwconfig.EnvDevelopment)
	f := newServerFixture(t)
	encode := base64.RawURLEncoding.EncodeToString
	token := encode([]byte(`{"alg":"none"}`)) + "." + encode([]byte(`{"sub":"u1","aud":"`+asResource+`"}`)) + "."

	request := httptest.NewRequest("POST", "/mcp", nil)
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	if _, ok := f.server.authenticateBearer(f.rt, newHTTPExchange(recorder, request)); ok || recorder.Code != 401 {
		t.Fatalf("an unsigned token was admitted: status %d", recorder.Code)
	}
}

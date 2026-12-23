package auth

import (
	"context"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/shibukawa/popcornweb/authstate"
)

// bearerStatus presents an access token the way the MCP endpoint receives
// one, and answers the status: 0 when it was admitted.
func (f *serverFixture) bearerStatus(token string) int {
	f.t.Helper()
	request := httptest.NewRequest("POST", "/mcp", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	if _, ok := f.server.authenticateBearer(f.rt, newHTTPExchange(recorder, request)); ok {
		return 0
	}
	return recorder.Code
}

func (f *serverFixture) revokeToken(token, clientID, hint string) int {
	f.t.Helper()
	form := url.Values{"token": {token}, "client_id": {clientID}}
	if hint != "" {
		form.Set("token_type_hint", hint)
	}
	return f.do(context.Background(), "POST", revokePath, form, nil).Code
}

func (f *serverFixture) refreshWith(token string) (int, map[string]any) {
	return f.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {f.clientID}})
}

// Disconnecting a client ends what it already holds, not only what it could
// refresh: the access token stops working at once rather than at its expiry.
func TestRevokingARefreshTokenEndsItsAccessTokens(t *testing.T) {
	f := newServerFixture(t)
	_, tokens := f.exchange(f.approve("u1"))
	access := tokens["access_token"].(string)
	if status := f.bearerStatus(access); status != 0 {
		t.Fatalf("a fresh token was refused: %d", status)
	}
	if status := f.revokeToken(tokens["refresh_token"].(string), f.clientID, ""); status != 200 {
		t.Fatalf("revoke: %d", status)
	}
	if status := f.bearerStatus(access); status != 401 {
		t.Errorf("an access token outlived its revoked grant: %d", status)
	}
}

// Threat model A6: a reused refresh token means two parties hold the grant,
// and the access tokens either of them got from it end with it.
func TestReuseDetectionEndsTheGrantsAccessTokens(t *testing.T) {
	f := newServerFixture(t)
	_, first := f.exchange(f.approve("u1"))
	_, second := f.refreshWith(first["refresh_token"].(string))
	if status, _ := f.refreshWith(first["refresh_token"].(string)); status != 400 {
		t.Fatalf("reuse was accepted: %d", status)
	}
	for name, token := range map[string]any{"first": first["access_token"], "second": second["access_token"]} {
		if status := f.bearerStatus(token.(string)); status != 401 {
			t.Errorf("the %s access token survived reuse detection: %d", name, status)
		}
	}
}

// Revoking one access token, by its jti, ends that token alone: a client that
// leaked one keeps its grant and refreshes.
func TestRevokingAnAccessTokenEndsOnlyThatToken(t *testing.T) {
	f := newServerFixture(t)
	_, tokens := f.exchange(f.approve("u1"))
	access := tokens["access_token"].(string)

	// Only the client it was issued to can revoke it.
	if status := f.revokeToken(access, "https://evil.example/c.json", "access_token"); status != 200 {
		t.Fatalf("revoke by another client: %d", status)
	}
	if status := f.bearerStatus(access); status != 0 {
		t.Fatalf("another client revoked the token: %d", status)
	}

	if status := f.revokeToken(access, f.clientID, ""); status != 200 {
		t.Fatalf("revoke: %d", status)
	}
	if status := f.bearerStatus(access); status != 401 {
		t.Errorf("a revoked access token was admitted: %d", status)
	}
	status, refreshed := f.refreshWith(tokens["refresh_token"].(string))
	if status != 200 {
		t.Fatalf("the grant did not survive revoking one access token: %d", status)
	}
	if status := f.bearerStatus(refreshed["access_token"].(string)); status != 0 {
		t.Errorf("a new access token from the same grant was refused: %d", status)
	}
}

// Another client presenting a refresh token at the revocation endpoint does
// not end it, so the endpoint cannot be used to disconnect someone else.
func TestAnotherClientCannotRevokeARefreshToken(t *testing.T) {
	f := newServerFixture(t)
	_, tokens := f.exchange(f.approve("u1"))
	if status := f.revokeToken(tokens["refresh_token"].(string), "https://evil.example/c.json", ""); status != 200 {
		t.Fatalf("revoke: %d", status)
	}
	if status, _ := f.refreshWith(tokens["refresh_token"].(string)); status != 200 {
		t.Errorf("another client's revocation ended the grant: %d", status)
	}
}

type failingReader struct{}

func (failingReader) Get(context.Context, string) (serverRecord, error) {
	return serverRecord{}, authstate.ErrUnavailable
}

// A store that cannot say whether a token is revoked is not a "no": the
// request is refused as unavailable rather than admitted.
func TestRevocationCheckFailsClosed(t *testing.T) {
	f := newServerFixture(t)
	_, tokens := f.exchange(f.approve("u1"))
	f.server.revoked = failingReader{}
	if status := f.bearerStatus(tokens["access_token"].(string)); status != 503 {
		t.Errorf("status %d, want 503", status)
	}
}

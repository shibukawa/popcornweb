package auth

import (
	"context"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func (f *serverFixture) fromAddress(address, path string, form url.Values) *httptest.ResponseRecorder {
	f.t.Helper()
	ctx := pwruntime.WithClientAddress(context.Background(), address)
	return f.do(ctx, "POST", path, form, nil)
}

// Threat model A8: one address is bounded across the authorize, token and
// revoke endpoints together, and another address is not affected.
func TestServerEndpointsAreRateLimitedPerAddress(t *testing.T) {
	f := newServerFixture(t)
	f.server.limit = newServerLimiter(3)
	for i := range 3 {
		if code := f.fromAddress("203.0.113.1", revokePath, url.Values{"token": {"x"}}).Code; code != 200 {
			t.Fatalf("request %d: %d", i, code)
		}
	}
	refused := f.fromAddress("203.0.113.1", tokenPath, url.Values{"grant_type": {"refresh_token"}})
	if refused.Code != 429 || refused.Header().Get("Retry-After") == "" {
		t.Errorf("the fourth request: %d, Retry-After %q", refused.Code, refused.Header().Get("Retry-After"))
	}
	if code := f.fromAddress("203.0.113.2", revokePath, url.Values{"token": {"x"}}).Code; code != 200 {
		t.Errorf("another address was limited: %d", code)
	}
	// The metadata and the keys are public, cached documents, and not counted.
	if code := f.do(pwruntime.WithClientAddress(context.Background(), "203.0.113.1"), "GET", jwksPath, nil, nil).Code; code != 200 {
		t.Errorf("the JWKS was limited: %d", code)
	}
}

// Many addresses together cannot make the server fetch arbitrary URLs
// without bound: uncached metadata fetches have a process-wide ceiling, and a
// cached document is not counted.
func TestClientMetadataFetchesHaveAProcessCeiling(t *testing.T) {
	f := newServerFixture(t)
	allowed := 1
	f.server.clients.admitFetch = func(context.Context) bool {
		allowed--
		return allowed >= 0
	}
	if _, err := f.server.clients.resolve(context.Background(), f.clientID); err != nil {
		t.Fatalf("the first fetch: %v", err)
	}
	if _, err := f.server.clients.resolve(context.Background(), f.clientID); err != nil {
		t.Errorf("a cached document was counted: %v", err)
	}
	other := f.clientID + "?other"
	if _, err := f.server.clients.resolve(context.Background(), other); err != errClientFetchLimited {
		t.Errorf("a fetch over the ceiling: %v", err)
	}
	page := f.do(context.Background(), "GET", authorizePath+"?"+url.Values{"client_id": {other}}.Encode(), nil, nil)
	if page.Code != 503 || page.Header().Get("Retry-After") == "" {
		t.Errorf("authorize over the ceiling: %d", page.Code)
	}
}

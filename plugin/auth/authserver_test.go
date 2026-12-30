package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/shibukawa/popcornweb/authstate/memory"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/session"
)

const (
	asIssuer   = "https://app.example.com"
	asResource = "https://app.example.com/mcp"
	asRedirect = "http://127.0.0.1:9999/callback"
	asVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXkdBjftJeZ4CVP"
)

func asChallenge() string {
	sum := sha256.Sum256([]byte(asVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type serverFixture struct {
	t        *testing.T
	server   *authServer
	rt       *runtime
	clientID string
}

// newServerFixture builds the server over a memory store, with a client
// whose metadata document is served from an httptest server on loopback,
// which a development resolver allows.
func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()
	documents := http.NewServeMux()
	cimd := httptest.NewServer(documents)
	t.Cleanup(cimd.Close)
	clientID := cimd.URL + "/client.json"
	documents.HandleFunc("/client.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": clientID, "client_name": "Example Agent",
			"redirect_uris": []string{asRedirect}, "token_endpoint_auth_method": "none",
		})
	})
	signer, err := newTokenSigner("", nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := memory.NewStore[serverRecord](memory.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := &authServer{
		config:           AuthServerConfig{AccessTokenTTL: 10 * time.Minute, RefreshTokenTTL: time.Hour},
		issuer:           asIssuer,
		signer:           signer,
		store:            store,
		revoked:          store,
		clients:          newClientResolver(true),
		scopes:           map[string]bool{"users:read": true, "users:write": true},
		resources:        map[string]bool{asResource: true},
		resourceMetadata: "https://app.example.com/.well-known/oauth-protected-resource/mcp",
		loginPath:        "/auth/login",
		now:              time.Now,
	}
	rt := &runtime{accounts: newAccountGate()}
	rt.accounts.remember("u1", true)
	rt.accounts.remember("u2", true)
	return &serverFixture{t: t, server: server, rt: rt, clientID: clientID}
}

func signedInAs(account string) context.Context {
	return session.WithValue(context.Background(), SessionData{AccountID: account, Method: "oidc"})
}

// do sends one request through the server's own routing, on the real
// net/http exchange.
func (f *serverFixture) do(ctx context.Context, method, target string, form url.Values, header map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	var request *http.Request
	if form != nil {
		request = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		request = httptest.NewRequest(method, target, nil)
	}
	for name, value := range header {
		request.Header.Set(name, value)
	}
	request = request.WithContext(ctx)
	recorder := httptest.NewRecorder()
	exchange := newHTTPExchange(recorder, request)
	path := request.URL.Path
	if !f.server.handles(f.rt, exchange, path) {
		f.t.Fatalf("%s is not the server's", path)
	}
	return recorder
}

func (f *serverFixture) authorizeQuery(overrides map[string]string) string {
	query := url.Values{
		"response_type": {"code"}, "client_id": {f.clientID}, "redirect_uri": {asRedirect},
		"code_challenge": {asChallenge()}, "code_challenge_method": {"S256"},
		"state": {"xyz"}, "scope": {"users:read"}, "resource": {asResource},
	}
	for key, value := range overrides {
		if value == "" {
			query.Del(key)
		} else {
			query.Set(key, value)
		}
	}
	return authorizePath + "?" + query.Encode()
}

var consentField = `name="consent" value="`

// approve runs the authorization request and the consent, and returns the
// code the client receives.
func (f *serverFixture) approve(account string) string {
	f.t.Helper()
	page := f.do(signedInAs(account), "GET", f.authorizeQuery(nil), nil, nil)
	if page.Code != 200 {
		f.t.Fatalf("consent page: %d %s", page.Code, page.Body)
	}
	body := page.Body.String()
	start := strings.Index(body, consentField) + len(consentField)
	consent := body[start : start+strings.Index(body[start:], `"`)]
	decision := f.do(signedInAs(account), "POST", authorizePath,
		url.Values{"consent": {consent}, "decision": {"approve"}}, map[string]string{"Origin": asIssuer})
	if decision.Code != 303 {
		f.t.Fatalf("decision: %d %s", decision.Code, decision.Body)
	}
	location, _ := url.Parse(decision.Header().Get("Location"))
	if location.Query().Get("iss") != asIssuer || location.Query().Get("state") != "xyz" {
		f.t.Fatalf("redirect %s lacks iss or state", location)
	}
	return location.Query().Get("code")
}

func (f *serverFixture) token(form url.Values) (int, map[string]any) {
	f.t.Helper()
	response := f.do(context.Background(), "POST", tokenPath, form, nil)
	var body map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &body)
	if response.Header().Get("Cache-Control") != "no-store" {
		f.t.Error("a token response may be cached")
	}
	return response.Code, body
}

func (f *serverFixture) exchange(code string) (int, map[string]any) {
	return f.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {f.clientID},
		"redirect_uri": {asRedirect}, "code_verifier": {asVerifier}, "resource": {asResource}})
}

func TestMetadataNamesTheEndpointsAndTheRules(t *testing.T) {
	f := newServerFixture(t)
	f.server.metadata, _ = authServerMetadata(asIssuer, []string{"users:read"}, nil, false, false, false)
	var document map[string]any
	_ = json.Unmarshal(f.server.metadata, &document)
	for key, want := range map[string]string{
		"issuer": asIssuer, "authorization_endpoint": asIssuer + "/oauth/authorize", "token_endpoint": asIssuer + "/oauth/token",
		"jwks_uri": asIssuer + "/oauth/jwks.json", "code_challenge_methods_supported": "[S256]",
		"client_id_metadata_document_supported": "true", "authorization_response_iss_parameter_supported": "true",
		"token_endpoint_auth_methods_supported": "[none private_key_jwt]", "scopes_supported": "[users:read]",
		"grant_types_supported": "[authorization_code refresh_token]",
	} {
		if got := fmt.Sprint(document[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	response := f.do(context.Background(), "GET", authServerMetadataPath, nil, nil)
	if response.Code != 200 || response.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("metadata: %d %v", response.Code, response.Header())
	}
	keys := f.do(context.Background(), "GET", jwksPath, nil, nil)
	if !strings.Contains(keys.Body.String(), `"alg":"RS256"`) || !strings.Contains(keys.Body.String(), `"kid":"`+f.server.signer.kid+`"`) {
		t.Errorf("jwks %s", keys.Body)
	}
}

// An error the client cannot be trusted with is shown, never redirected
// (threat model A2).
func TestAuthorizeShowsUntrustedErrorsInsteadOfRedirecting(t *testing.T) {
	f := newServerFixture(t)
	for _, testCase := range []struct {
		name      string
		overrides map[string]string
	}{
		{"an unknown client", map[string]string{"client_id": "https://unknown.invalid/client.json"}},
		{"a client ID that is not a document URL", map[string]string{"client_id": "my-client"}},
		{"a redirect URI the client did not register", map[string]string{"redirect_uri": "https://evil.example/callback"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := f.do(signedInAs("u1"), "GET", f.authorizeQuery(testCase.overrides), nil, nil)
			if response.Code != 400 || response.Header().Get("Location") != "" {
				t.Errorf("status %d, location %q", response.Code, response.Header().Get("Location"))
			}
		})
	}
}

func TestAuthorizeRedirectsRequestErrorsToTheClient(t *testing.T) {
	f := newServerFixture(t)
	for _, testCase := range []struct {
		name      string
		overrides map[string]string
		wantError string
	}{
		{"no PKCE", map[string]string{"code_challenge": ""}, "invalid_request"},
		{"plain PKCE", map[string]string{"code_challenge_method": "plain"}, "invalid_request"},
		{"an implicit grant", map[string]string{"response_type": "token"}, "unsupported_response_type"},
		{"a resource this server does not issue for", map[string]string{"resource": "https://api.other.example"}, "invalid_target"},
		{"no resource", map[string]string{"resource": ""}, "invalid_target"},
		{"a scope this server does not offer", map[string]string{"scope": "users:read admin"}, "invalid_scope"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := f.do(signedInAs("u1"), "GET", f.authorizeQuery(testCase.overrides), nil, nil)
			location, _ := url.Parse(response.Header().Get("Location"))
			if response.Code != 303 || !strings.HasPrefix(location.String(), asRedirect) ||
				location.Query().Get("error") != testCase.wantError || location.Query().Get("iss") != asIssuer ||
				location.Query().Get("state") != "xyz" {
				t.Errorf("status %d, location %s", response.Code, location)
			}
		})
	}
}

func TestAuthorizeSendsAnonymousPeopleToLogIn(t *testing.T) {
	f := newServerFixture(t)
	target := f.authorizeQuery(nil)
	response := f.do(context.Background(), "GET", target, nil, nil)
	location, _ := url.Parse(response.Header().Get("Location"))
	if response.Code != 303 || location.Path != "/auth/login" || location.Query().Get("next") != target {
		t.Errorf("status %d, location %s", response.Code, location)
	}
	if localReturnPath(location.Query().Get("next")) == "" {
		t.Error("the login would refuse the return path")
	}
}

func TestConsentPageCannotBeFramedAndNamesTheClientsHost(t *testing.T) {
	f := newServerFixture(t)
	response := f.do(signedInAs("u1"), "GET", f.authorizeQuery(nil), nil, nil)
	body := response.Body.String()
	host := strings.TrimPrefix(strings.TrimSuffix(f.clientID, "/client.json"), "http://")
	if !strings.Contains(body, host) || !strings.Contains(body, "Example Agent") || !strings.Contains(body, "users:read") {
		t.Errorf("consent page:\n%s", body)
	}
	csp := response.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "form-action 'self' http://127.0.0.1:9999") {
		t.Errorf("CSP %q", csp)
	}
}

func TestConsentDecisionIsGuarded(t *testing.T) {
	f := newServerFixture(t)
	page := f.do(signedInAs("u1"), "GET", f.authorizeQuery(nil), nil, nil).Body.String()
	start := strings.Index(page, consentField) + len(consentField)
	consent := page[start : start+strings.Index(page[start:], `"`)]
	form := url.Values{"consent": {consent}, "decision": {"approve"}}

	if got := f.do(signedInAs("u1"), "POST", authorizePath, form, nil); got.Code != 403 {
		t.Errorf("no Origin: %d", got.Code)
	}
	if got := f.do(signedInAs("u1"), "POST", authorizePath, form, map[string]string{"Origin": "https://evil.example"}); got.Code != 403 {
		t.Errorf("a foreign Origin: %d", got.Code)
	}
	// Another account cannot answer this account's consent. Taking it uses it
	// up, so the attempt also spends it.
	if got := f.do(signedInAs("u2"), "POST", authorizePath, form, map[string]string{"Origin": asIssuer}); got.Code != 400 {
		t.Errorf("another account: %d", got.Code)
	}
	if got := f.do(signedInAs("u1"), "POST", authorizePath, form, map[string]string{"Origin": asIssuer}); got.Code != 400 {
		t.Errorf("a spent consent: %d", got.Code)
	}

	// Declining redirects with access_denied.
	page = f.do(signedInAs("u1"), "GET", f.authorizeQuery(nil), nil, nil).Body.String()
	start = strings.Index(page, consentField) + len(consentField)
	consent = page[start : start+strings.Index(page[start:], `"`)]
	denied := f.do(signedInAs("u1"), "POST", authorizePath, url.Values{"consent": {consent}, "decision": {"deny"}},
		map[string]string{"Origin": asIssuer})
	if location, _ := url.Parse(denied.Header().Get("Location")); location.Query().Get("error") != "access_denied" {
		t.Errorf("deny: %s", location)
	}
}

func TestCodeExchange(t *testing.T) {
	f := newServerFixture(t)

	t.Run("a wrong verifier spends the code", func(t *testing.T) {
		code := f.approve("u1")
		status, body := f.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {f.clientID},
			"redirect_uri": {asRedirect}, "code_verifier": {strings.Repeat("a", 43)}})
		if status != 400 || body["error"] != "invalid_grant" {
			t.Errorf("%d %v", status, body)
		}
		if status, _ := f.exchange(code); status != 400 {
			t.Error("the code was usable after a failed attempt")
		}
	})
	t.Run("another client or redirect URI", func(t *testing.T) {
		code := f.approve("u1")
		status, _ := f.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"https://evil.example/c.json"},
			"redirect_uri": {asRedirect}, "code_verifier": {asVerifier}})
		if status != 400 {
			t.Errorf("another client: %d", status)
		}
	})
	t.Run("a code works once", func(t *testing.T) {
		code := f.approve("u1")
		status, body := f.exchange(code)
		if status != 200 || body["token_type"] != "Bearer" || body["refresh_token"] == "" || body["scope"] != "users:read" {
			t.Fatalf("%d %v", status, body)
		}
		if status, body := f.exchange(code); status != 400 || body["error"] != "invalid_grant" {
			t.Errorf("a replayed code: %d %v", status, body)
		}
	})
}

// The token this server issued is verified by the same server and records
// the caller, its scopes and its audience.
func TestIssuedTokensAuthenticateRequests(t *testing.T) {
	f := newServerFixture(t)
	_, body := f.exchange(f.approve("u1"))
	access := body["access_token"].(string)

	bearer := func(token string) (*httptest.ResponseRecorder, pwruntime.Authentication) {
		request := httptest.NewRequest("GET", "/mcp", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		recorder := httptest.NewRecorder()
		exchange := newHTTPExchange(recorder, request)
		handled, ok := f.server.authenticateBearer(f.rt, exchange)
		if !handled {
			t.Fatal("a bearer request was not handled")
		}
		if !ok {
			return recorder, pwruntime.Authentication{}
		}
		return recorder, pwruntime.RequestAuthentication(exchange.request.Context())
	}

	_, authentication := bearer(access)
	if !authentication.Authenticated || authentication.Subject != "u1" || authentication.Method != MethodBearer ||
		strings.Join(authentication.Scope, " ") != "users:read" || strings.Join(authentication.Audience, " ") != asResource {
		t.Errorf("authentication %+v", authentication)
	}

	tampered := access[:len(access)-4] + "AAAA"
	refused, _ := bearer(tampered)
	if refused.Code != 401 || !strings.Contains(refused.Header().Get("WWW-Authenticate"), `resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Errorf("a tampered token: %d %v", refused.Code, refused.Header())
	}

	// A suspended account's tokens stop working.
	f.rt.accounts.remember("u1", false)
	if suspended, _ := bearer(access); suspended.Code != 401 {
		t.Errorf("a suspended account: %d", suspended.Code)
	}
}

// Threat model A6: a refresh token works once, and presenting a rotated one
// again revokes the family.
func TestRefreshRotationAndReuseDetection(t *testing.T) {
	f := newServerFixture(t)
	_, first := f.exchange(f.approve("u1"))
	refresh := func(token, clientID string) (int, map[string]any) {
		return f.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {clientID}})
	}

	if status, _ := refresh(first["refresh_token"].(string), "https://evil.example/c.json"); status != 400 {
		t.Fatalf("another client refreshed: %d", status)
	}
	status, second := refresh(first["refresh_token"].(string), f.clientID)
	if status != 200 || second["refresh_token"] == first["refresh_token"] {
		t.Fatalf("rotation: %d %v", status, second)
	}
	// The first token again: two parties hold it, so the family goes.
	if status, body := refresh(first["refresh_token"].(string), f.clientID); status != 400 || body["error"] != "invalid_grant" {
		t.Errorf("reuse: %d %v", status, body)
	}
	if status, _ := refresh(second["refresh_token"].(string), f.clientID); status != 400 {
		t.Error("the newest token survived a reuse of its predecessor")
	}
}

func TestRevocationEndsTheFamily(t *testing.T) {
	f := newServerFixture(t)
	_, tokens := f.exchange(f.approve("u1"))
	revoked := f.do(context.Background(), "POST", revokePath,
		url.Values{"token": {tokens["refresh_token"].(string)}, "client_id": {f.clientID}}, nil)
	if revoked.Code != 200 {
		t.Fatalf("revoke: %d", revoked.Code)
	}
	if status, _ := f.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)},
		"client_id": {f.clientID}}); status != 400 {
		t.Error("a revoked refresh token still works")
	}
	// An unknown token is answered the same way, so revocation is no oracle.
	if unknown := f.do(context.Background(), "POST", revokePath, url.Values{"token": {"nope"}}, nil); unknown.Code != 200 {
		t.Errorf("unknown token: %d", unknown.Code)
	}
}

// Threat model A4: what the client-metadata fetch refuses to reach.
func TestClientResolverRefusesInternalAddresses(t *testing.T) {
	production := newClientResolver(false)
	for _, address := range []string{
		"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"fe80::1", "100.64.0.1", "0.0.0.0", "224.0.0.1", "fc00::1",
	} {
		if !production.forbidden(net.ParseIP(address)) {
			t.Errorf("%s is reachable", address)
		}
	}
	for _, address := range []string{"93.184.216.34", "2606:4700::1111"} {
		if production.forbidden(net.ParseIP(address)) {
			t.Errorf("%s, a public address, is refused", address)
		}
	}
	if newClientResolver(true).forbidden(net.ParseIP("127.0.0.1")) {
		t.Error("development refuses a client on this machine")
	}
	for _, clientID := range []string{"http://agent.example/client.json", "https://agent.example", "https://agent.example/", "not a url", "https://user@agent.example/c.json"} {
		if production.checkClientID(clientID) == nil {
			t.Errorf("%s was accepted as a client ID", clientID)
		}
	}
	if production.checkClientID("https://agent.example/oauth/client.json") != nil {
		t.Error("a valid client ID was refused")
	}
}

func TestRedirectURIRules(t *testing.T) {
	for uri, valid := range map[string]bool{
		"https://agent.example/cb":      true,
		"http://127.0.0.1:8080/cb":      true,
		"http://localhost/cb":           true,
		"com.example.agent:/cb":         true,
		"http://agent.example/cb":       false,
		"https://agent.example/cb#frag": false,
		"javascript:alert(1)":           false,
	} {
		if got := checkRedirectURI(uri) == nil; got != valid {
			t.Errorf("checkRedirectURI(%q) valid = %v, want %v", uri, got, valid)
		}
	}
	client := clientDocument{RedirectURIs: []string{"http://127.0.0.1/cb", "https://agent.example/cb"}}
	for requested, allowed := range map[string]bool{
		"https://agent.example/cb":     true,
		"https://agent.example/cb?x=1": false,
		"https://agent.example/cb2":    false,
		"http://127.0.0.1:53111/cb":    true, // a native app's port is chosen at run time
		"http://127.0.0.1:53111/other": false,
		"http://localhost:53111/cb":    false,
	} {
		if got := client.allowsRedirect(requested); got != allowed {
			t.Errorf("allowsRedirect(%q) = %v, want %v", requested, got, allowed)
		}
	}
}

func TestAuthServerConfigValidation(t *testing.T) {
	valid := AuthServerConfig{Enabled: true, Issuer: asIssuer, Resources: []string{asResource},
		AccessTokenTTL: 10 * time.Minute, RefreshTokenTTL: time.Hour, RequestsPerMinute: 60}
	if err := valid.validate(ModeOIDCOnly); err != nil {
		t.Fatalf("a valid configuration: %v", err)
	}
	for _, testCase := range []struct {
		name    string
		mode    string
		change  func(*AuthServerConfig)
		wantErr string
	}{
		{"jwt_only has nobody to sign in", ModeJWTOnly, func(*AuthServerConfig) {}, "login method"},
		{"an issuer with a path", ModeOIDCOnly, func(c *AuthServerConfig) { c.Issuer = asIssuer + "/auth" }, "no path"},
		{"an http issuer", ModeOIDCOnly, func(c *AuthServerConfig) { c.Issuer = "http://app.example.com" }, "https"},
		{"no resources", ModeOIDCOnly, func(c *AuthServerConfig) { c.Resources = nil }, "resources must list"},
		{"a long access token", ModeOIDCOnly, func(c *AuthServerConfig) { c.AccessTokenTTL = 2 * time.Hour }, "at most 1h"},
		{"a scope with a space", ModeOIDCOnly, func(c *AuthServerConfig) { c.Scopes = []string{"a b"} }, "not a scope token"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			config := valid
			testCase.change(&config)
			if err := config.validate(testCase.mode); err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Errorf("error %v, want %q", err, testCase.wantErr)
			}
		})
	}
}

func TestPKCE(t *testing.T) {
	if !pkceMatches(asVerifier, asChallenge()) {
		t.Error("a matching verifier was refused")
	}
	if pkceMatches("short", asChallenge()) || pkceMatches(strings.Repeat("x", 129), asChallenge()) {
		t.Error("a verifier outside RFC 7636's length was accepted")
	}
}

// An agent's token has no session, and auth.User still answers for it, so a
// resource a page and an MCP client both call knows who is asking either way.
func TestUserAnswersForABearerCaller(t *testing.T) {
	ctx := pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{
		Authenticated: true, Subject: "acct-7", Method: MethodBearer, AuthenticatedAt: time.Unix(100, 0)})
	SetAccountLookup(func(_ context.Context, id string) (Account, error) {
		return Account{ID: id, DisplayName: "Seven", Email: "seven@example.com"}, nil
	})
	t.Cleanup(func() { SetAccountLookup(nil) })
	user, ok := User(ctx)
	if !ok || user.AccountID != "acct-7" || user.Method != MethodBearer || user.DisplayName != "Seven" || user.Email != "seven@example.com" {
		t.Fatalf("User = %+v, %v", user, ok)
	}
	if _, ok := User(context.Background()); ok {
		t.Error("an anonymous request has a user")
	}
	if _, ok := User(pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Subject: "x", Method: "basic"})); ok {
		t.Error("an authentication that is neither a session nor a bearer token became a user")
	}
}

// The issuer lists its own origin among its protected resources, as the
// Personal Agent Protocol requires of an issuer for each domain it serves, and
// the resources it issues tokens for.
func TestAuthServerMetadataListsProtectedResources(t *testing.T) {
	metadata, err := authServerMetadata("https://app.example.com", nil,
		[]string{"https://app.example.com/mcp", "https://app.example.com"}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		ProtectedResources []string `json:"protected_resources"`
	}
	_ = json.Unmarshal(metadata, &document)
	if strings.Join(document.ProtectedResources, " ") != "https://app.example.com https://app.example.com/mcp" {
		t.Errorf("%v", document.ProtectedResources)
	}
}

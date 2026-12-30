package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// idjagFixture is the server with an IdP it trusts and a private_key_jwt
// client, each with its own key.
type idjagFixture struct {
	*serverFixture
	idp      *testIssuer
	agent    *testIssuer // the client's signing key; its server is unused
	agentID  string
	agentDoc map[string]any
}

func newIDJAGFixture(t *testing.T, adjust func(*IDJAGConfig)) *idjagFixture {
	t.Helper()
	f := &idjagFixture{serverFixture: newServerFixture(t), idp: newTestIssuer(t), agent: newTestIssuer(t)}
	documents := http.NewServeMux()
	server := httptest.NewServer(documents)
	t.Cleanup(server.Close)
	f.agentID = server.URL + "/agent.json"
	f.agentDoc = map[string]any{
		"client_id": f.agentID, "client_name": "Enterprise Agent", "redirect_uris": []string{asRedirect},
		"token_endpoint_auth_method": "private_key_jwt",
		"jwks": map[string]any{"keys": []map[string]string{{
			"kid": f.agent.keyID, "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(f.agent.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(f.agent.key.E)).Bytes()),
		}}},
	}
	documents.HandleFunc("/agent.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(f.agentDoc)
	})
	config := IDJAGConfig{Issuer: f.idp.server.URL, Discovery: DiscoveryOIDC, Admission: AdmissionAuthenticated, MaxLifetime: 5 * time.Minute}
	if adjust != nil {
		adjust(&config)
	}
	f.server.config.IDJAG = config
	verifier, err := newIDJAGVerifier(f.server.config, asIssuer)
	if err != nil {
		t.Fatal(err)
	}
	f.server.idjag = verifier
	return f
}

// clientAssertion is what the agent signs to authenticate (private_key_jwt).
func (f *idjagFixture) clientAssertion(overrides map[string]any) string {
	now := time.Now()
	claims := map[string]any{"iss": f.agentID, "sub": f.agentID, "aud": asIssuer,
		"exp": now.Add(time.Minute).Unix(), "iat": now.Unix(), "jti": randomTestID(f.t)}
	for key, value := range overrides {
		if value == nil {
			delete(claims, key)
		} else {
			claims[key] = value
		}
	}
	return f.agent.mint(f.t, nil, claims)
}

// idJAG is what the IdP issues for this server.
func (f *idjagFixture) idJAG(header, overrides map[string]any) string {
	now := time.Now()
	if header == nil {
		header = map[string]any{"typ": idJAGTokenType}
	}
	claims := map[string]any{"iss": f.idp.server.URL, "sub": "alice", "aud": asIssuer, "client_id": f.agentID,
		"jti": randomTestID(f.t), "iat": now.Unix(), "exp": now.Add(2 * time.Minute).Unix(),
		"resource": asResource, "scope": "users:read unknown:scope"}
	for key, value := range overrides {
		if value == nil {
			delete(claims, key)
		} else {
			claims[key] = value
		}
	}
	return f.idp.mint(f.t, header, claims)
}

func (f *idjagFixture) redeem(assertion, clientAssertion string) (int, map[string]any) {
	form := url.Values{"grant_type": {grantJWTBearer}, "assertion": {assertion}}
	if clientAssertion != "" {
		form.Set("client_assertion_type", clientAssertionType)
		form.Set("client_assertion", clientAssertion)
	}
	return f.token(form)
}

func randomTestID(t *testing.T) string {
	id, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIDJAGIsRedeemedForAnAccessTokenWithoutARefreshToken(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	status, body := f.redeem(f.idJAG(nil, nil), f.clientAssertion(nil))
	if status != 200 {
		t.Fatalf("redeem: %d %v", status, body)
	}
	if _, has := body["refresh_token"]; has {
		t.Error("an ID-JAG grant returned a refresh token")
	}
	// Unknown scopes are dropped rather than granted.
	if body["scope"] != "users:read" {
		t.Errorf("scope %v", body["scope"])
	}
	claims, err := f.server.signer.verify(body["access_token"].(string), asIssuer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The account is the one a login through the same IdP resolves to.
	want, _ := derivedAccount(context.Background(), Identity{Issuer: f.idp.server.URL, KeyClaim: ClaimSubject, Key: "alice"}, false)
	if claims.Subject != want.ID || strings.Join(claims.Audience, " ") != asResource {
		t.Errorf("token for %s at %v, want %s at %s", claims.Subject, claims.Audience, want.ID, asResource)
	}
}

// Threat model A15: an ID-JAG is a bearer assertion, so it is redeemed only by
// the authenticated client it names.
func TestIDJAGRequiresTheClientItNames(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	if status, body := f.redeem(f.idJAG(nil, nil), ""); status != 401 || body["error"] != "invalid_client" {
		t.Errorf("a public client: %d %v", status, body)
	}
	other := f.idJAG(nil, map[string]any{"client_id": "https://other.example/agent.json"})
	if status, body := f.redeem(other, f.clientAssertion(nil)); status != 400 || body["error"] != "invalid_grant" {
		t.Errorf("an ID-JAG for another client: %d %v", status, body)
	}
}

func TestClientAssertionIsChecked(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	replayed := f.clientAssertion(nil)
	if status, _ := f.redeem(f.idJAG(nil, nil), replayed); status != 200 {
		t.Fatalf("first use: %d", status)
	}
	for name, assertion := range map[string]string{
		"replayed":           replayed,
		"another audience":   f.clientAssertion(map[string]any{"aud": "https://elsewhere.example"}),
		"a long lifetime":    f.clientAssertion(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
		"expired":            f.clientAssertion(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}),
		"no jti":             f.clientAssertion(map[string]any{"jti": nil}),
		"another subject":    f.clientAssertion(map[string]any{"sub": "https://evil.example/agent.json"}),
		"signed by the IdP":  f.idp.mint(t, nil, map[string]any{"iss": f.agentID, "sub": f.agentID, "aud": asIssuer, "exp": time.Now().Add(time.Minute).Unix(), "jti": "x"}),
		"the token endpoint": "",
	} {
		if name == "the token endpoint" {
			// The token endpoint's URL is an accepted audience too.
			if status, _ := f.redeem(f.idJAG(nil, nil), f.clientAssertion(map[string]any{"aud": asIssuer + tokenPath})); status != 200 {
				t.Errorf("aud = token endpoint: %d", status)
			}
			continue
		}
		if status, body := f.redeem(f.idJAG(nil, nil), assertion); status != 401 || body["error"] != "invalid_client" {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
}

func TestIDJAGIsChecked(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	for name, testCase := range map[string]struct {
		header, claims map[string]any
		want           string
	}{
		"an access token":    {map[string]any{"typ": "at+jwt"}, nil, "invalid_grant"},
		"another audience":   {nil, map[string]any{"aud": "https://other.example"}, "invalid_grant"},
		"two audiences":      {nil, map[string]any{"aud": []string{asIssuer, "https://other.example"}}, "invalid_grant"},
		"another issuer":     {nil, map[string]any{"iss": "https://attacker.example"}, "invalid_grant"},
		"a long lifetime":    {nil, map[string]any{"exp": time.Now().Add(time.Hour).Unix()}, "invalid_grant"},
		"no jti":             {nil, map[string]any{"jti": nil}, "invalid_grant"},
		"a tenant":           {nil, map[string]any{"tenant": "other-org"}, "invalid_grant"},
		"sender-constrained": {nil, map[string]any{"cnf": map[string]string{"jkt": "x"}}, "invalid_grant"},
		"another resource":   {nil, map[string]any{"resource": "https://other.example/mcp"}, "invalid_target"},
		"two resources":      {nil, map[string]any{"resource": []string{asResource, "https://other.example/mcp"}}, "invalid_target"},
	} {
		t.Run(name, func(t *testing.T) {
			if status, body := f.redeem(f.idJAG(testCase.header, testCase.claims), f.clientAssertion(nil)); status != 400 || body["error"] != testCase.want {
				t.Errorf("%d %v, want %s", status, body, testCase.want)
			}
		})
	}
	// With no resource claim, the server's only resource is meant.
	if status, _ := f.redeem(f.idJAG(nil, map[string]any{"resource": nil}), f.clientAssertion(nil)); status != 200 {
		t.Errorf("no resource claim: %d", status)
	}
}

// A multi-tenant IdP's other organizations are not trusted along with it.
func TestIDJAGTenantIsRequiredWhenConfigured(t *testing.T) {
	f := newIDJAGFixture(t, func(c *IDJAGConfig) { c.Tenant = "acme" })
	if status, _ := f.redeem(f.idJAG(nil, map[string]any{"tenant": "acme"}), f.clientAssertion(nil)); status != 200 {
		t.Errorf("the configured tenant: %d", status)
	}
	for _, tenant := range []any{nil, "other-org"} {
		if status, _ := f.redeem(f.idJAG(nil, map[string]any{"tenant": tenant}), f.clientAssertion(nil)); status != 400 {
			t.Errorf("tenant %v: %d", tenant, status)
		}
	}
}

// Admission is the login's: a claim rule refuses people outside it.
func TestIDJAGAppliesAdmission(t *testing.T) {
	f := newIDJAGFixture(t, func(c *IDJAGConfig) {
		c.Admission = AdmissionClaim
		c.Claim = ClaimConfig{Path: "/org", Values: []string{"acme"}, Match: MatchAny}
	})
	if status, _ := f.redeem(f.idJAG(nil, map[string]any{"org": "acme"}), f.clientAssertion(nil)); status != 200 {
		t.Errorf("an admitted person: %d", status)
	}
	if status, body := f.redeem(f.idJAG(nil, map[string]any{"org": "other"}), f.clientAssertion(nil)); status != 400 || body["error"] != "access_denied" {
		t.Errorf("a person outside the rule: %d %v", status, body)
	}
}

func TestIDJAGIsUnsupportedWithoutAnIdP(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	f.server.idjag = nil
	if status, body := f.redeem(f.idJAG(nil, nil), f.clientAssertion(nil)); status != 400 || body["error"] != "unsupported_grant_type" {
		t.Errorf("%d %v", status, body)
	}
}

// A client whose metadata declares private_key_jwt is held to it for the
// authorization code grant too, so an intercepted code is worth nothing
// without its key.
func TestPrivateKeyJWTClientsMustAuthenticateForCodes(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	f.clientID = f.agentID
	code := f.approve("u1")
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {asRedirect},
		"client_id": {f.agentID}, "code_verifier": {asVerifier}}
	if status, body := f.token(exchange); status != 401 || body["error"] != "invalid_client" {
		t.Fatalf("without authentication: %d %v", status, body)
	}
	code = f.approve("u1")
	exchange.Set("code", code)
	exchange.Set("client_assertion_type", clientAssertionType)
	exchange.Set("client_assertion", f.clientAssertion(nil))
	status, body := f.token(exchange)
	if status != 200 {
		t.Fatalf("with authentication: %d %v", status, body)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {body["refresh_token"].(string)}, "client_id": {f.agentID}}
	if status, _ := f.token(refresh); status != 400 {
		t.Errorf("an unauthenticated refresh: %d", status)
	}
	refresh.Set("client_assertion_type", clientAssertionType)
	refresh.Set("client_assertion", f.clientAssertion(nil))
	if status, body := f.token(refresh); status != 200 {
		t.Errorf("an authenticated refresh: %d %v", status, body)
	}
}

func TestIDJAGMetadata(t *testing.T) {
	metadata, _ := authServerMetadata(asIssuer, nil, nil, true, false, false)
	var document map[string]any
	_ = json.Unmarshal(metadata, &document)
	if got := document["grant_types_supported"].([]any); got[len(got)-1] != grantJWTBearer {
		t.Errorf("grant types %v", got)
	}
	if profiles := document["authorization_grant_profiles_supported"].([]any); len(profiles) != 1 || profiles[0] != grantProfileIDJAG {
		t.Errorf("profiles %v", profiles)
	}
}

// A client that signs its assertion with ES256, as a Personal Agent Protocol
// agent does, is authenticated like an RS256 one.
func TestAClientAssertionMaySignWithES256(t *testing.T) {
	f := newIDJAGFixture(t, nil)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := key.PublicKey.Bytes()
	f.agentDoc["jwks"] = map[string]any{"keys": []map[string]string{{
		"kid": "ec-1", "kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig",
		"x": base64.RawURLEncoding.EncodeToString(public[1:33]), "y": base64.RawURLEncoding.EncodeToString(public[33:]),
	}}}
	now := time.Now()
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": "ec-1", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": f.agentID, "sub": f.agentID, "aud": asIssuer,
		"exp": now.Add(time.Minute).Unix(), "iat": now.Unix(), "jti": randomTestID(t)})
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	assertion := input + "." + base64.RawURLEncoding.EncodeToString(signature)

	status, body := f.redeem(f.idJAG(nil, nil), assertion)
	if status != http.StatusOK || body["access_token"] == nil {
		t.Fatalf("%d %v", status, body)
	}
}

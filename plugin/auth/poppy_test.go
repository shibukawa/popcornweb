package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shibukawa/popcornweb/pwruntime"
)

const poppySite = "https://shop.example.com"

// poppyAgent is a Personal Agent: a published key in its client metadata,
// and a session key it delegates.
type poppyAgent struct {
	t          *testing.T
	clientID   string
	published  *ecdsa.PrivateKey
	sessionKey *ecdsa.PrivateKey
}

func newPoppyAgent(t *testing.T) *poppyAgent {
	t.Helper()
	agent := &poppyAgent{t: t}
	agent.published, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	agent.sessionKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	documents := http.NewServeMux()
	server := httptest.NewServer(documents)
	t.Cleanup(server.Close)
	agent.clientID = server.URL + "/agent.json"
	x, y := agent.xy(agent.published)
	documents.HandleFunc("/agent.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": agent.clientID, "client_name": "Personal Agent", "redirect_uris": []string{"https://agent.example/callback"},
			"token_endpoint_auth_method": "private_key_jwt",
			"jwks":                       map[string]any{"keys": []map[string]string{{"kid": "pub-1", "kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "x": x, "y": y}}},
		})
	})
	return agent
}

func (a *poppyAgent) xy(key *ecdsa.PrivateKey) (string, string) {
	public, _ := key.PublicKey.Bytes()
	return base64.RawURLEncoding.EncodeToString(public[1:33]), base64.RawURLEncoding.EncodeToString(public[33:])
}

func (a *poppyAgent) sign(key *ecdsa.PrivateKey, header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// session builds a Session header; change adjusts the delegation's claims,
// the Session JWT's header and claims before signing.
func (a *poppyAgent) session(change func(delegation, header, claims map[string]any)) string {
	now := time.Now()
	x, y := a.xy(a.sessionKey)
	delegation := map[string]any{"iss": a.clientID, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": "d-1",
		"cnf": map[string]any{"jwk": map[string]string{"kty": "EC", "crv": "P-256", "x": x, "y": y}}}
	header := map[string]any{"alg": "ES256", "typ": poppySessionType, "kid": ecThumbprint(x, y)}
	claims := map[string]any{"iss": a.clientID, "aud": poppySite, "sid": "s-1", "sub": "user-42",
		"htm": "GET", "htu": poppySite + "/mcp", "iat": now.Unix(), "jti": "j-1"}
	if change != nil {
		change(delegation, header, claims)
	}
	if _, ok := header["poppy_dlg"]; !ok {
		header["poppy_dlg"] = a.sign(a.published, map[string]any{"alg": "ES256", "typ": poppyDelegationType, "kid": "pub-1"}, delegation)
	}
	if header["poppy_dlg"] == nil {
		delete(header, "poppy_dlg")
	}
	return a.sign(a.sessionKey, header, claims)
}

func poppyVerifier() *poppySessions {
	return &poppySessions{audience: poppySite, origin: poppySite, clients: newClientResolver(true), now: time.Now}
}

func poppyRequest(header, version, authorization string) Exchange {
	request := httptest.NewRequest("GET", poppySite+"/mcp", nil)
	if header != "" {
		request.Header.Set(headerPoppySession, header)
	}
	if version != "" {
		request.Header.Set(headerPoppyVersion, version)
	}
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	return newHTTPExchange(httptest.NewRecorder(), request)
}

func TestAPoppySessionIsVerified(t *testing.T) {
	agent := newPoppyAgent(t)
	verifier := poppyVerifier()
	session, present, err := verifier.verify(poppyRequest(agent.session(nil), "1.0", ""))
	if err != nil || !present || session.ClientID != agent.clientID || session.UserID != "user-42" || session.SessionID != "s-1" {
		t.Fatalf("%+v %v %v", session, present, err)
	}
	if _, present, err := verifier.verify(poppyRequest("", "", "")); present || err != nil {
		t.Errorf("a request with no Session header: %v %v", present, err)
	}
	// With an access token, ath is its hash.
	token := "an-access-token"
	digest := sha256.Sum256([]byte(token))
	withToken := agent.session(func(_, _, claims map[string]any) { claims["ath"] = base64.RawURLEncoding.EncodeToString(digest[:]) })
	if _, _, err := verifier.verify(poppyRequest(withToken, "1.0", "Bearer "+token)); err != nil {
		t.Errorf("ath matching the token: %v", err)
	}
}

func TestAPoppySessionThatDoesNotVerify(t *testing.T) {
	agent := newPoppyAgent(t)
	verifier := poppyVerifier()
	stranger, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for name, c := range map[string]struct {
		change        func(delegation, header, claims map[string]any)
		version, auth string
		want          error
	}{
		"no Poppy-Version":                    {nil, "", "", errPoppyVersion},
		"another major version":               {nil, "2.0", "", errPoppyVersion},
		"another audience":                    {func(_, _, c map[string]any) { c["aud"] = "https://other.example" }, "1.0", "", errPoppySession},
		"another method":                      {func(_, _, c map[string]any) { c["htm"] = "POST" }, "1.0", "", errPoppySession},
		"another URL":                         {func(_, _, c map[string]any) { c["htu"] = poppySite + "/other" }, "1.0", "", errPoppySession},
		"a stale iat":                         {func(_, _, c map[string]any) { c["iat"] = time.Now().Add(-5 * time.Minute).Unix() }, "1.0", "", errPoppySession},
		"no sid":                              {func(_, _, c map[string]any) { delete(c, "sid") }, "1.0", "", errPoppySession},
		"no delegation":                       {func(_, h, _ map[string]any) { h["poppy_dlg"] = nil }, "1.0", "", errPoppySession},
		"a delegation over a day":             {func(d, _, _ map[string]any) { d["exp"] = time.Now().Add(25 * time.Hour).Unix() }, "1.0", "", errPoppySession},
		"a kid that is not the delegated key": {func(_, h, _ map[string]any) { h["kid"] = "something-else" }, "1.0", "", errPoppySession},
		"a delegation by a key the agent did not publish": {func(d, h, _ map[string]any) {
			h["poppy_dlg"] = agent.sign(stranger, map[string]any{"alg": "ES256", "typ": poppyDelegationType, "kid": "pub-1"}, d)
		}, "1.0", "", errPoppySession},
		"ath without an access token": {func(_, _, c map[string]any) { c["ath"] = "x" }, "1.0", "", errPoppySession},
		"no ath with an access token": {nil, "1.0", "Bearer a-token", errPoppySession},
	} {
		_, _, err := verifier.verify(poppyRequest(agent.session(c.change), c.version, c.auth))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A verified Session makes the caller pseudonymous, and an account stays an
// account with the pseudonym beside it; a bad one is answered 400.
func TestAPoppySessionIdentifiesTheCaller(t *testing.T) {
	agent := newPoppyAgent(t)
	rt := &runtime{poppy: poppyVerifier()}
	request := httptest.NewRequest("GET", poppySite+"/mcp", nil)
	request.Header.Set(headerPoppySession, agent.session(nil))
	request.Header.Set(headerPoppyVersion, "1.0")
	recorder := httptest.NewRecorder()
	exchange := newHTTPExchange(recorder, request)
	var seen pwruntime.Authentication
	next, ok := rt.withPoppySession(exchange, func() {
		exchange.continueWith(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen = pwruntime.RequestAuthentication(r.Context())
		}))
	})
	if !ok {
		t.Fatalf("refused: %d %s", recorder.Code, recorder.Body)
	}
	next()
	if seen.Pseudonym != agent.clientID+"#user-42" || seen.Authenticated || seen.Method != MethodPoppySession {
		t.Errorf("%+v", seen)
	}

	bad := httptest.NewRequest("GET", poppySite+"/mcp", nil)
	bad.Header.Set(headerPoppySession, agent.session(func(_, _, c map[string]any) { c["aud"] = "https://other.example" }))
	bad.Header.Set(headerPoppyVersion, "1.0")
	recorder = httptest.NewRecorder()
	if _, ok := rt.withPoppySession(newHTTPExchange(recorder, bad), func() {}); ok || recorder.Code != 400 || recorder.Body.String() != `{"error":"invalid_session"}` {
		t.Errorf("a bad Session: %v %d %s", ok, recorder.Code, recorder.Body)
	}
}

// A token on the same request must belong to the agent the Session names.
func TestAPoppySessionAndATokenMustNameOneClient(t *testing.T) {
	agent := newPoppyAgent(t)
	rt := &runtime{poppy: poppyVerifier()}
	token := "a-token"
	digest := sha256.Sum256([]byte(token))
	header := agent.session(func(_, _, c map[string]any) { c["ath"] = base64.RawURLEncoding.EncodeToString(digest[:]) })
	for name, c := range map[string]struct {
		client string
		ok     bool
	}{"the same client": {agent.clientID, true}, "another client": {"https://other.example/agent.json", false}, "an unknown client": {"", false}} {
		request := httptest.NewRequest("GET", poppySite+"/mcp", nil)
		request.Header.Set(headerPoppySession, header)
		request.Header.Set(headerPoppyVersion, "1.0")
		request.Header.Set("Authorization", "Bearer "+token)
		recorder := httptest.NewRecorder()
		exchange := newHTTPExchange(recorder, request)
		reached := false
		next, ok := rt.withPoppySession(exchange, func() { reached = true })
		if !ok {
			t.Fatalf("%s: refused before the token: %s", name, recorder.Body)
		}
		exchange.RecordAuthentication(pwruntime.Authentication{Authenticated: true, Method: MethodBearer, Subject: "alice", ClientID: c.client})
		next()
		if reached != c.ok || (!c.ok && recorder.Code != 400) {
			t.Errorf("%s: reached %v, status %d", name, reached, recorder.Code)
		}
	}
}

func TestParseExtensions(t *testing.T) {
	got := parseExtensions(`"operations";v="3", "browser-control";v="1", example.com/x, "vendor.example/thing";v="2"`)
	if got["operations"] != "3" || got["browser-control"] != "1" || got["vendor.example/thing"] != "2" || len(got) != 3 {
		t.Errorf("%v", got)
	}
	if len(parseExtensions("")) != 0 {
		t.Errorf("an empty header declares something")
	}
}

// A refusal tells the agent only invalid_session, and keeps why for the log.
func TestAPoppyRefusalSaysWhy(t *testing.T) {
	agent := newPoppyAgent(t)
	_, _, err := poppyVerifier().verify(poppyRequest(agent.session(func(_, _, c map[string]any) { c["aud"] = "https://other.example" }), "1.0", ""))
	var refusal *poppyRefusal
	if !errors.Is(err, errPoppySession) || err.Error() != "invalid_session" || !errors.As(err, &refusal) ||
		refusal.reason != `aud is [https://other.example], want "`+poppySite+`"` {
		t.Errorf("%v %+v", err, refusal)
	}
}

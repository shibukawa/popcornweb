package mcpe2e

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwmcp"
)

const verifier = "e2e-verifier-0123456789-abcdefghijklmnopqrstuvwxyz-ABCDEFG"

var consentField = regexp.MustCompile(`name="consent" value="([^"]+)"`)

// agent is the MCP client: it calls the endpoint and the token endpoint
// itself, and sends the person's browser through the authorization flow.
type agent struct {
	t          *testing.T
	deployment *deployment
	browser    *http.Client
	api        *http.Client
}

func newAgent(t *testing.T) *agent {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &agent{
		t: t, deployment: start(t), api: &http.Client{},
		browser: &http.Client{Jar: jar, CheckRedirect: func(request *http.Request, _ []*http.Request) error {
			// The client's own callback is where the browser leaves this
			// deployment; the test reads the redirect instead of following it.
			if strings.HasPrefix(request.URL.String(), clientRedirect) {
				return http.ErrUseLastResponse
			}
			return nil
		}},
	}
}

func (a *agent) read(response *http.Response, err error) (*http.Response, string) {
	a.t.Helper()
	if err != nil {
		a.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return response, string(body)
}

func (a *agent) getJSON(target string, into any) {
	a.t.Helper()
	response, body := a.read(a.api.Get(target))
	if response.StatusCode != 200 || json.Unmarshal([]byte(body), into) != nil {
		a.t.Fatalf("GET %s: %d %s", target, response.StatusCode, body)
	}
}

// callTool calls one tool over MCP, with the token when there is one.
func (a *agent) callTool(token, name string) (*http.Response, string) {
	a.t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":{"text":"hi"},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"` + pwmcp.ProtocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}`
	request, err := http.NewRequest(http.MethodPost, a.deployment.origin+"/mcp", strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set(pwmcp.HeaderProtocolVersion, pwmcp.ProtocolVersion)
	request.Header.Set(pwmcp.HeaderMethod, "tools/call")
	request.Header.Set(pwmcp.HeaderName, name)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return a.read(a.api.Do(request))
}

// authorize sends the browser through the flow and exchanges the code,
// returning the token response.
func (a *agent) authorize(authorizationEndpoint, tokenEndpoint, resource, scope string) map[string]any {
	a.t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {a.deployment.clientID}, "redirect_uri": {clientRedirect},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {"xyz"}, "scope": {scope}, "resource": {resource},
	}
	// Anonymous: the authorization endpoint sends the person to log in, the
	// login goes through the OIDC provider, and lands back on the consent page.
	response, page := a.read(a.browser.Get(authorizationEndpoint + "?" + query.Encode()))
	match := consentField.FindStringSubmatch(page)
	if response.StatusCode != 200 || match == nil {
		a.t.Fatalf("consent page: %d %s\n%s", response.StatusCode, response.Request.URL, page)
	}
	if !strings.Contains(page, "127.0.0.1") {
		a.t.Errorf("the consent page does not name the client's host:\n%s", page)
	}
	request, err := http.NewRequest(http.MethodPost, authorizationEndpoint,
		strings.NewReader(url.Values{"consent": {match[1]}, "decision": {"approve"}}.Encode()))
	if err != nil {
		a.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", a.deployment.origin)
	response, _ = a.read(a.browser.Do(request))
	location, err := url.Parse(response.Header.Get("Location"))
	if response.StatusCode != http.StatusSeeOther && response.StatusCode != http.StatusFound || err != nil {
		a.t.Fatalf("decision: %d %v", response.StatusCode, response.Header)
	}
	returned := location.Query()
	if returned.Get("state") != "xyz" || returned.Get("iss") != a.deployment.origin || returned.Get("code") == "" {
		a.t.Fatalf("authorization response %s", location)
	}

	response, body := a.read(a.api.PostForm(tokenEndpoint, url.Values{
		"grant_type": {"authorization_code"}, "code": {returned.Get("code")}, "redirect_uri": {clientRedirect},
		"client_id": {a.deployment.clientID}, "code_verifier": {verifier}, "resource": {resource},
	}))
	var tokens map[string]any
	if response.StatusCode != 200 || json.Unmarshal([]byte(body), &tokens) != nil {
		a.t.Fatalf("token: %d %s", response.StatusCode, body)
	}
	return tokens
}

// The whole path an MCP client takes, from its first refused call to a tool
// call made as the person who consented.
func TestAnMCPClientConnectsThroughTheBuiltInAuthorizationServer(t *testing.T) {
	a := newAgent(t)
	origin := a.deployment.origin

	// 1. The first call is refused, naming where to learn how to authorize.
	response, _ := a.callTool("", "notes.add")
	challenge := response.Header.Get("WWW-Authenticate")
	metadataURL := regexp.MustCompile(`resource_metadata="([^"]+)"`).FindStringSubmatch(challenge)
	if response.StatusCode != 401 || metadataURL == nil {
		t.Fatalf("anonymous call: %d %q", response.StatusCode, challenge)
	}

	// 2. The protected-resource metadata names this deployment's
	// authorization server, and its metadata names the endpoints.
	var resource struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	a.getJSON(metadataURL[1], &resource)
	if resource.Resource != origin+"/mcp" || len(resource.AuthorizationServers) != 1 || resource.AuthorizationServers[0] != origin {
		t.Fatalf("protected resource metadata %+v", resource)
	}
	var server struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RevocationEndpoint    string   `json:"revocation_endpoint"`
		Scopes                []string `json:"scopes_supported"`
	}
	a.getJSON(origin+"/.well-known/oauth-authorization-server", &server)
	if server.Issuer != origin || !containsString(server.Scopes, writeScope) {
		t.Fatalf("authorization server metadata %+v", server)
	}

	// 3. The person logs in and consents; the client exchanges the code.
	tokens := a.authorize(server.AuthorizationEndpoint, server.TokenEndpoint, resource.Resource, writeScope)
	access, _ := tokens["access_token"].(string)
	if access == "" || tokens["refresh_token"] == nil || tokens["scope"] != writeScope {
		t.Fatalf("tokens %v", tokens)
	}

	// 4. The tool runs as the person.
	response, body := a.callTool(access, "notes.add")
	if response.StatusCode != 200 || !strings.Contains(body, "added by ") || strings.Contains(body, `"isError":true`) {
		t.Fatalf("tool call: %d %s", response.StatusCode, body)
	}

	// 5. Disconnecting the client ends the access token at once.
	response, _ = a.read(a.api.PostForm(server.RevocationEndpoint, url.Values{
		"token": {tokens["refresh_token"].(string)}, "client_id": {a.deployment.clientID},
	}))
	if response.StatusCode != 200 {
		t.Fatalf("revoke: %d", response.StatusCode)
	}
	if response, _ := a.callTool(access, "notes.add"); response.StatusCode != 401 {
		t.Errorf("a revoked grant's access token still calls tools: %d", response.StatusCode)
	}
}

// A token granted without the tool's scope is refused with a step-up
// challenge naming it, rather than running the tool.
func TestAToolNeedsItsScope(t *testing.T) {
	a := newAgent(t)
	origin := a.deployment.origin
	tokens := a.authorize(origin+"/oauth/authorize", origin+"/oauth/token", origin+"/mcp", "")
	response, body := a.callTool(tokens["access_token"].(string), "notes.add")
	if response.StatusCode != 403 || !strings.Contains(response.Header.Get("WWW-Authenticate"), writeScope) {
		t.Errorf("a call without the scope: %d %q %s", response.StatusCode, response.Header.Get("WWW-Authenticate"), body)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

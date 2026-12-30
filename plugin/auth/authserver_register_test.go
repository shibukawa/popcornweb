package auth

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func (f *serverFixture) register(body string) (int, map[string]any) {
	f.t.Helper()
	request := httptest.NewRequest("POST", registrationPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	if !f.server.handles(f.rt, newHTTPExchange(recorder, request), registrationPath) {
		return 404, nil
	}
	var response map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &response)
	return recorder.Code, response
}

// A client that registers itself is a public client the person approves by
// where it returns them, and it then gets tokens as any other client.
func TestDynamicRegistration(t *testing.T) {
	f := newServerFixture(t)
	if status, _ := f.register(`{"redirect_uris":["` + asRedirect + `"]}`); status != 404 {
		t.Fatalf("registration while off = %d", status)
	}
	f.server.config.DynamicRegistration = true

	status, client := f.register(`{"redirect_uris":["` + asRedirect + `"],"client_name":"Some\u0007 Host","token_endpoint_auth_method":"client_secret_basic"}`)
	if status != 201 || !strings.HasPrefix(client["client_id"].(string), registeredClientPrefix) ||
		client["token_endpoint_auth_method"] != "none" || client["client_secret"] != nil || client["client_name"] != "Some Host" {
		t.Fatalf("registration = %d %v", status, client)
	}
	f.clientID = client["client_id"].(string)

	page := f.do(signedInAs("u1"), "GET", f.authorizeQuery(nil), nil, nil)
	if body := page.Body.String(); page.Code != 200 || !strings.Contains(body, `<span class="host">127.0.0.1:9999</span>`) || !strings.Contains(body, "not verified") {
		t.Fatalf("consent page = %d %s", page.Code, body)
	}
	record, _ := f.server.revoked.Get(context.Background(), recordClient+":"+f.clientID)
	if record.ExpiresAt.Sub(time.Now()) > registrationPendingTTL {
		t.Errorf("an unapproved registration lives %s", record.ExpiresAt.Sub(time.Now()))
	}
	code := f.approve("u1")
	if status, tokens := f.exchange(code); status != 200 || tokens["access_token"] == nil {
		t.Fatalf("token = %d %v", status, tokens)
	}
	record, _ = f.server.revoked.Get(context.Background(), recordClient+":"+f.clientID)
	if record.ExpiresAt.Sub(time.Now()) < registrationApprovedTTL-time.Hour {
		t.Errorf("an approved registration lives only %s", record.ExpiresAt.Sub(time.Now()))
	}

	// A registered ID that does not exist identifies nobody.
	f.clientID = registeredClientPrefix + "unknown"
	if page := f.do(signedInAs("u1"), "GET", f.authorizeQuery(nil), nil, nil); page.Code != 400 {
		t.Errorf("an unknown registered client = %d", page.Code)
	}
}

func TestDynamicRegistrationRefusesWhatItCannotServe(t *testing.T) {
	f := newServerFixture(t)
	f.server.config.DynamicRegistration = true
	for name, c := range map[string]struct{ body, code string }{
		"no redirect URIs":      {`{}`, "invalid_redirect_uri"},
		"a plain http redirect": {`{"redirect_uris":["http://client.example/cb"]}`, "invalid_redirect_uri"},
		"a fragment":            {`{"redirect_uris":["https://client.example/cb#x"]}`, "invalid_redirect_uri"},
		"another grant":         {`{"redirect_uris":["https://client.example/cb"],"grant_types":["client_credentials"]}`, "invalid_client_metadata"},
		"an implicit response":  {`{"redirect_uris":["https://client.example/cb"],"response_types":["token"]}`, "invalid_client_metadata"},
		"not JSON":              {`redirect_uris=x`, "invalid_client_metadata"},
	} {
		if status, response := f.register(c.body); status != 400 || response["error"] != c.code {
			t.Errorf("%s: %d %v", name, status, response)
		}
	}
	// A loopback http redirect is a native app's, and is accepted.
	if status, _ := f.register(`{"redirect_uris":["http://127.0.0.1:33418/callback"]}`); status != 201 {
		t.Errorf("a loopback redirect = %d", status)
	}
}

func TestMetadataNamesTheRegistrationEndpointWhenOn(t *testing.T) {
	on, _ := authServerMetadata(asIssuer, nil, nil, false, false, true)
	off, _ := authServerMetadata(asIssuer, nil, nil, false, false, false)
	if !strings.Contains(string(on), `"registration_endpoint":"`+asIssuer+registrationPath+`"`) || strings.Contains(string(off), "registration_endpoint") {
		t.Errorf("on: %s\noff: %s", on, off)
	}
}

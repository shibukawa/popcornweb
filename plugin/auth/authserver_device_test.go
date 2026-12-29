package auth

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

// startDevice asks for a device grant and returns the device code and the
// code the person types.
func (f *serverFixture) startDevice(clientID string) (string, string) {
	f.t.Helper()
	response := f.do(context.Background(), "POST", deviceAuthorizationPath,
		url.Values{"client_id": {clientID}, "scope": {"users:read"}, "resource": {asResource}}, nil)
	var body struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != 200 {
		f.t.Fatalf("device authorization: %d %s", response.Code, response.Body)
	}
	if body.VerificationURI != asIssuer+verificationPath || !strings.Contains(body.VerificationURIComplete, "user_code=") ||
		body.ExpiresIn != 600 || body.Interval != 5 || len(body.UserCode) != 9 || body.UserCode[4] != '-' {
		f.t.Fatalf("device authorization body: %+v", body)
	}
	return body.DeviceCode, body.UserCode
}

func (f *serverFixture) pollDevice(clientID, deviceCode string) (int, map[string]any) {
	return f.token(url.Values{"grant_type": {grantDeviceCode}, "device_code": {deviceCode}, "client_id": {clientID}})
}

// answerDevice opens the verification page with the code and answers.
func (f *serverFixture) answerDevice(account, userCode, decision string) string {
	f.t.Helper()
	page := f.do(signedInAs(account), "GET", verificationPath+"?user_code="+url.QueryEscape(userCode), nil, nil)
	body := page.Body.String()
	start := strings.Index(body, consentField)
	if start < 0 {
		f.t.Fatalf("no consent on the verification page: %d %s", page.Code, body)
	}
	start += len(consentField)
	consent := body[start : start+strings.Index(body[start:], `"`)]
	answer := f.do(signedInAs(account), "POST", verificationPath,
		url.Values{"consent": {consent}, "decision": {decision}}, map[string]string{"Origin": asIssuer})
	return answer.Body.String()
}

func TestTheDeviceGrant(t *testing.T) {
	f := newServerFixture(t)
	deviceCode, userCode := f.startDevice(f.clientID)

	if status, body := f.pollDevice(f.clientID, deviceCode); status != 400 || body["error"] != "authorization_pending" {
		t.Fatalf("before the person answers: %d %v", status, body)
	}
	// The person may type the code in lower case and without the dash.
	typed := strings.ToLower(strings.ReplaceAll(userCode, "-", ""))
	if page := f.answerDevice("alice", typed, "approve"); !strings.Contains(page, "Access allowed") {
		t.Fatalf("approval: %s", page)
	}
	status, body := f.pollDevice(f.clientID, deviceCode)
	if status != 200 || body["access_token"] == nil || body["refresh_token"] == nil || body["scope"] != "users:read" {
		t.Fatalf("after approval: %d %v", status, body)
	}
	if status, body := f.pollDevice(f.clientID, deviceCode); status != 400 || body["error"] != "invalid_grant" {
		t.Errorf("a device code used twice: %d %v", status, body)
	}
}

func TestADeniedDeviceGrant(t *testing.T) {
	f := newServerFixture(t)
	deviceCode, userCode := f.startDevice(f.clientID)
	if page := f.answerDevice("alice", userCode, "deny"); !strings.Contains(page, "Access denied") {
		t.Fatalf("denial: %s", page)
	}
	if status, body := f.pollDevice(f.clientID, deviceCode); status != 400 || body["error"] != "access_denied" {
		t.Errorf("%d %v", status, body)
	}
}

func TestTheVerificationPageIsGuarded(t *testing.T) {
	f := newServerFixture(t)
	deviceCode, userCode := f.startDevice(f.clientID)

	if page := f.do(context.Background(), "GET", verificationPath, nil, nil); page.Code != 303 || !strings.HasPrefix(page.Header().Get("Location"), "/auth/login") {
		t.Errorf("an anonymous person is not sent to sign in: %d %s", page.Code, page.Header().Get("Location"))
	}
	if page := f.do(signedInAs("alice"), "GET", verificationPath+"?user_code=BBBB-BBBB", nil, nil); !strings.Contains(page.Body.String(), "not one we issued") {
		t.Errorf("a wrong code: %s", page.Body)
	}
	if page := f.do(signedInAs("alice"), "GET", verificationPath, nil, nil); page.Header().Get("X-Frame-Options") != "DENY" ||
		!strings.Contains(page.Body.String(), `name="user_code"`) {
		t.Errorf("the code entry page: %v %s", page.Header(), page.Body)
	}
	// The decision is a state change, accepted only from this site's pages.
	page := f.do(signedInAs("alice"), "GET", verificationPath+"?user_code="+url.QueryEscape(userCode), nil, nil)
	body := page.Body.String()
	start := strings.Index(body, consentField) + len(consentField)
	consent := body[start : start+strings.Index(body[start:], `"`)]
	if foreign := f.do(signedInAs("alice"), "POST", verificationPath,
		url.Values{"consent": {consent}, "decision": {"approve"}}, map[string]string{"Origin": "https://evil.example"}); foreign.Code != 403 {
		t.Errorf("a decision from another origin: %d", foreign.Code)
	}
	if other := f.do(signedInAs("mallory"), "POST", verificationPath,
		url.Values{"consent": {consent}, "decision": {"approve"}}, map[string]string{"Origin": asIssuer}); !strings.Contains(other.Body.String(), "expired") {
		t.Errorf("someone else's consent: %s", other.Body)
	}
	if status, body := f.pollDevice("https://other.example/client.json", deviceCode); status != 400 || body["error"] != "invalid_grant" {
		t.Errorf("another client polling: %d %v", status, body)
	}
}

func TestAnExpiredDeviceGrant(t *testing.T) {
	f := newServerFixture(t)
	deviceCode, _ := f.startDevice(f.clientID)
	later := time.Now().Add(deviceTTL + time.Minute)
	f.server.now = func() time.Time { return later }
	if status, body := f.pollDevice(f.clientID, deviceCode); status != 400 || (body["error"] != "expired_token" && body["error"] != "invalid_grant") {
		t.Errorf("%d %v", status, body)
	}
}

func TestMetadataNamesTheDeviceEndpoint(t *testing.T) {
	metadata, _ := authServerMetadata(asIssuer, nil, nil, false, true, false)
	var document struct {
		Device string   `json:"device_authorization_endpoint"`
		Grants []string `json:"grant_types_supported"`
	}
	_ = json.Unmarshal(metadata, &document)
	if document.Device != asIssuer+deviceAuthorizationPath || !strings.Contains(strings.Join(document.Grants, " "), grantDeviceCode) {
		t.Errorf("%+v", document)
	}
}

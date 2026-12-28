package auth

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/authstate"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// The device authorization grant (RFC 8628) lets a client with no browser of
// its own, or one running somewhere the person is not, such as an agent on a
// server, obtain a token: it shows the person a short code, the person enters
// it at verificationPath while signed in and approves, and the client polls
// the token endpoint until then. The Personal Agent Protocol names it as one
// of its sign-in types.
//
// The pending request is read on every poll without being consumed, so it
// needs the store's Reader, as revocation does. The person's answer is a record
// of its own, approved or denied, so a poll never races the decision: the
// request is consumed only when a token is issued.

const (
	deviceAuthorizationPath = "/oauth/device_authorization"
	verificationPath        = "/oauth/device"
	grantDeviceCode         = "urn:ietf:params:oauth:grant-type:device_code"

	recordDevice         = "device"
	recordUserCode       = "usercode"
	recordDeviceApproved = "device-approved"
	recordDeviceDenied   = "device-denied"

	// deviceTTL bounds how long a person has to enter the code, and
	// devicePollInterval is how often a client may poll.
	deviceTTL          = 10 * time.Minute
	devicePollInterval = 5 * time.Second

	// userCodeAlphabet has no vowels, so no code spells a word, and no
	// characters that are easily confused. Eight of them are 20^8 codes.
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeLength   = 8
)

// handleDeviceAuthorization starts a device grant (RFC 8628 section 3.1).
func (s *authServer) handleDeviceAuthorization(x Exchange) {
	x.SetHeader("Access-Control-Allow-Origin", "*")
	if x.Method() == "OPTIONS" {
		x.SetHeader("Access-Control-Allow-Methods", "POST")
		x.SetHeader("Access-Control-Allow-Headers", "Content-Type")
		x.Write(204, nil)
		return
	}
	if x.Method() != "POST" {
		x.SetHeader("Allow", "POST")
		x.Write(405, nil)
		return
	}
	client, err := s.authenticateClient(x)
	if err != nil {
		s.clientError(x)
		return
	}
	document := client.Document
	if !client.Authenticated {
		document, err = s.clients.resolve(x.Context(), client.ID)
		if err != nil {
			s.clientError(x)
			return
		}
		if document.AuthMethod == authMethodPrivateKeyJWT {
			// A client that declares a key is held to it here too.
			s.clientError(x)
			return
		}
	}
	resource := strings.TrimSuffix(x.FormValue("resource"), "/")
	if !s.resources[resource] {
		s.tokenError(x, "invalid_target", "resource must be one this server issues tokens for")
		return
	}
	scope, ok := s.grantableScope(x.FormValue("scope"))
	if !ok {
		s.tokenError(x, "invalid_scope", "a requested scope is not offered by this server")
		return
	}
	deviceCode, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	userCode, err := newUserCode()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	expires := s.now().Add(deviceTTL)
	deviceKey := tokenHash(deviceCode)
	if err := s.put(x.Context(), recordDevice, deviceKey, serverRecord{
		ClientID: client.ID, Scope: scope, Resource: resource, AuthMethod: document.AuthMethod, ExpiresAt: expires,
	}); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	if err := s.put(x.Context(), recordUserCode, normalizeUserCode(userCode), serverRecord{
		ClientID: client.ID, Scope: scope, Current: deviceKey, ExpiresAt: expires,
	}); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	verification := s.issuer + verificationPath
	body, _ := json.Marshal(struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int64  `json:"expires_in"`
		Interval                int64  `json:"interval"`
	}{deviceCode, userCode, verification, verification + "?" + url.Values{"user_code": {userCode}}.Encode(),
		int64(deviceTTL.Seconds()), int64(devicePollInterval.Seconds())})
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.Write(200, body)
}

// handleVerification is the page a person enters the code on, and approves
// or denies the request at.
func (s *authServer) handleVerification(x Exchange) {
	if x.Method() != "GET" && x.Method() != "POST" {
		x.SetHeader("Allow", "GET, POST")
		x.Write(405, nil)
		return
	}
	data, signedIn := Session(x.Context())
	if !signedIn {
		if x.Method() == "POST" {
			x.Problem(pwruntime.Unauthorized())
			return
		}
		target := s.loginPath + "?" + url.Values{"next": []string{x.Target()}}.Encode()
		x.SetHeader("Cache-Control", "no-store")
		x.Redirect(target, 303)
		return
	}
	if x.Method() == "GET" {
		if code := x.Query("user_code"); code != "" {
			s.showDeviceConsent(x, data.AccountID, code)
			return
		}
		s.writeCodeEntryPage(x, "")
		return
	}
	// A state change by a signed-in browser: only from this deployment's
	// own pages, as the authorize decision is.
	if origin := x.Header("Origin"); origin == "" || !strings.EqualFold(strings.TrimSuffix(origin, "/"), s.issuer) {
		x.Problem(pwruntime.Forbidden())
		return
	}
	if consent := x.FormValue("consent"); consent != "" {
		s.deviceDecision(x, data.AccountID, consent, x.FormValue("decision") == "approve")
		return
	}
	s.showDeviceConsent(x, data.AccountID, x.FormValue("user_code"))
}

// showDeviceConsent finds the request a code names and asks the person.
func (s *authServer) showDeviceConsent(x Exchange, account, code string) {
	reader := s.revoked
	request, err := reader.Get(x.Context(), recordUserCode+":"+normalizeUserCode(code))
	if err != nil || request.Kind != recordUserCode || !s.now().Before(request.ExpiresAt) {
		s.writeCodeEntryPage(x, "That code is not one we issued, or it has expired. Check it and try again.")
		return
	}
	client, err := s.clients.resolve(x.Context(), request.ClientID)
	if err != nil {
		s.writeErrorPage(x, 400, "This application could not be identified", err.Error())
		return
	}
	consent, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	if err := s.put(x.Context(), recordConsent, consent, serverRecord{
		State: recordDevice, Current: request.Current, Subject: account, ClientID: request.ClientID,
		Scope: request.Scope, RedirectURI: normalizeUserCode(code), ExpiresAt: s.now().Add(consentTTL),
	}); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	s.writeDeviceConsentPage(x, client, request.Scope, consent)
}

// deviceDecision records the person's answer, once, for the request they were
// shown. The code is spent either way.
func (s *authServer) deviceDecision(x Exchange, account, consent string, approve bool) {
	record, ok := s.take(x.Context(), recordConsent, consent)
	if !ok || record.State != recordDevice || record.Subject != account {
		s.writeErrorPage(x, 400, "This request has expired", "Start again on your device.")
		return
	}
	request, ok := s.take(x.Context(), recordUserCode, record.RedirectURI)
	if !ok || request.Current != record.Current {
		s.writeErrorPage(x, 400, "This request has expired", "Start again on your device.")
		return
	}
	kind, title, detail := recordDeviceDenied, "Access denied", "The device was not given access. You can close this page."
	if approve {
		kind, title, detail = recordDeviceApproved, "Access allowed", "Return to your device; it will continue on its own. You can close this page."
	}
	err := s.put(x.Context(), kind, record.Current, serverRecord{Subject: account, ExpiresAt: request.ExpiresAt})
	if err != nil && !errors.Is(err, authstate.ErrAlreadyExists) {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	s.writeErrorPage(x, 200, title, detail)
}

// deviceToken answers the client's poll (RFC 8628 section 3.4 and 3.5).
func (s *authServer) deviceToken(rt *runtime, x Exchange, client authenticatedClient) {
	key := tokenHash(x.FormValue("device_code"))
	record, err := s.revoked.Get(x.Context(), recordDevice+":"+key)
	switch {
	case errors.Is(err, authstate.ErrExpired):
		s.tokenError(x, "expired_token", "the device code has expired")
		return
	case err != nil || record.Kind != recordDevice:
		s.tokenError(x, "invalid_grant", "the device code is unknown or used")
		return
	case !s.now().Before(record.ExpiresAt):
		s.tokenError(x, "expired_token", "the device code has expired")
		return
	case record.ClientID != client.ID:
		s.tokenError(x, "invalid_grant", "the device code was issued to another client")
		return
	case record.AuthMethod == authMethodPrivateKeyJWT && !client.Authenticated:
		s.clientError(x)
		return
	}
	if _, denied := s.take(x.Context(), recordDeviceDenied, key); denied {
		_, _ = s.take(x.Context(), recordDevice, key)
		s.tokenError(x, "access_denied", "the person declined")
		return
	}
	approved, ok := s.take(x.Context(), recordDeviceApproved, key)
	if !ok {
		s.tokenError(x, "authorization_pending", "the person has not answered yet")
		return
	}
	if _, ok := s.take(x.Context(), recordDevice, key); !ok {
		s.tokenError(x, "invalid_grant", "the device code is unknown or used")
		return
	}
	family, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	record.Subject = approved.Subject
	record.Family = family
	s.issue(rt, x, record)
}

// newUserCode is eight characters of the alphabet, shown as XXXX-XXXX.
func newUserCode() (string, error) {
	random := make([]byte, userCodeLength)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	code := make([]byte, 0, userCodeLength+1)
	for i, b := range random {
		if i == userCodeLength/2 {
			code = append(code, '-')
		}
		// 256 is not a multiple of 20, so a little bias remains; the code
		// space is still far beyond what the rate limit lets anyone try.
		code = append(code, userCodeAlphabet[int(b)%len(userCodeAlphabet)])
	}
	return string(code), nil
}

// normalizeUserCode is how a code is looked up: case and separators do not
// matter, as RFC 8628 section 6.1 recommends.
func normalizeUserCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if r >= 'A' && r <= 'Z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *authServer) writeCodeEntryPage(x Exchange, problem string) {
	notice := ""
	if problem != "" {
		notice = `<p class="problem">` + html.EscapeString(problem) + `</p>`
	}
	s.writeDevicePage(x, "Connect a device",
		`<h1>Connect a device</h1>`+notice+
			`<p>Enter the code your device or agent shows you.</p>`+
			`<form method="post" action="`+verificationPath+`">`+
			`<input name="user_code" autocomplete="one-time-code" autocapitalize="characters" required placeholder="XXXX-XXXX">`+
			`<button type="submit">Continue</button></form>`)
}

func (s *authServer) writeDeviceConsentPage(x Exchange, client clientDocument, scope, consent string) {
	name := client.ClientName
	if name == "" {
		name = client.Host()
	}
	var items strings.Builder
	for _, scope := range strings.Fields(scope) {
		items.WriteString("<li><code>" + html.EscapeString(scope) + "</code></li>")
	}
	if items.Len() == 0 {
		items.WriteString("<li>Know who you are</li>")
	}
	s.writeDevicePage(x, "Allow access?",
		`<h1>Allow access?</h1>`+
			`<p><span class="host">`+html.EscapeString(client.Host())+`</span> (`+html.EscapeString(name)+`) is asking to act as you.</p>`+
			`<p>Only allow it if you started this on your own device or agent.</p>`+
			`<p>It will be able to:</p><ul>`+items.String()+`</ul>`+
			`<form method="post" action="`+verificationPath+`">`+
			`<input type="hidden" name="consent" value="`+html.EscapeString(consent)+`">`+
			`<button type="submit" name="decision" value="approve">Allow</button>`+
			`<button type="submit" name="decision" value="deny">Deny</button>`+
			`</form>`)
}

func (s *authServer) writeDevicePage(x Exchange, title, body string) {
	x.SetHeader("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	x.SetHeader("X-Frame-Options", "DENY")
	x.SetHeader("Cache-Control", "no-store")
	x.SetHeader("Content-Type", "text/html; charset=utf-8")
	x.Write(200, []byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>`+html.EscapeString(title)+`</title>`+
		`<meta name="viewport" content="width=device-width,initial-scale=1">`+
		`<style>body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem}`+
		`.host{font-weight:600}.problem{color:#b42318}input{font:inherit;padding:.5rem;letter-spacing:.1em}`+
		`button{font:inherit;padding:.5rem 1rem;margin:.5rem .5rem 0 0}</style></head><body>`+body+`</body></html>`))
}

// deviceEnabled reports whether the store can read a pending request without
// consuming it, which polling needs.
func (s *authServer) deviceEnabled() bool { return s.revoked != nil }

package auth

import (
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The authorization code flow with PKCE, as OAuth 2.1 and the MCP
// authorization spec describe it.
//
//   GET  /oauth/authorize  validates the request, sends a person who is not
//                          signed in to log in first, and shows the consent page
//   POST /oauth/authorize  records the decision and redirects with a code
//   POST /oauth/token      exchanges a code, or rotates a refresh token
//   POST /oauth/revoke     revokes a refresh token and its whole family
//
// An error the client cannot be trusted to see (an unknown client, a redirect
// URI it did not register) is shown to the person and never redirected, which
// is what keeps the endpoint from being an open redirector (threat model A2).

func (s *authServer) handleAuthorize(rt *runtime, x Exchange) {
	switch x.Method() {
	case "GET":
		s.authorizeRequest(rt, x)
	case "POST":
		s.authorizeDecision(rt, x)
	default:
		x.SetHeader("Allow", "GET, POST")
		x.Write(405, nil)
	}
}

func (s *authServer) authorizeRequest(rt *runtime, x Exchange) {
	clientID, redirectURI := x.Query("client_id"), x.Query("redirect_uri")
	client, err := s.client(x.Context(), clientID)
	if errors.Is(err, errClientFetchLimited) {
		x.SetHeader("Retry-After", strconv.Itoa(int(serverLimitWindow.Seconds())))
		s.writeErrorPage(x, 503, "Too many applications are being identified right now", "Try again in a minute.")
		return
	}
	if err != nil {
		s.writeErrorPage(x, 400, "This application could not be identified", err.Error())
		return
	}
	if !client.allowsRedirect(redirectURI) {
		s.writeErrorPage(x, 400, "This application asked to return somewhere it has not registered", redirectURI)
		return
	}
	state := x.Query("state")
	fail := func(code, description string) {
		s.redirectWithError(x, redirectURI, state, code, description)
	}
	if x.Query("response_type") != "code" {
		fail("unsupported_response_type", "response_type must be code")
		return
	}
	challenge := x.Query("code_challenge")
	if x.Query("code_challenge_method") != "S256" || len(challenge) != 43 {
		fail("invalid_request", "PKCE with code_challenge_method S256 is required")
		return
	}
	resource := strings.TrimSuffix(x.Query("resource"), "/")
	if !s.resources[resource] {
		fail("invalid_target", "resource must be one this server issues tokens for")
		return
	}
	scope, ok := s.grantableScope(x.Query("scope"))
	if !ok {
		fail("invalid_scope", "a requested scope is not offered by this server")
		return
	}

	data, signedIn := Session(x.Context())
	if !signedIn {
		// The person signs in first, and the login returns here with the
		// whole request, because next is a local path with its query.
		target := s.loginPath + "?" + url.Values{"next": []string{x.Target()}}.Encode()
		x.SetHeader("Cache-Control", "no-store")
		x.Redirect(target, 303)
		return
	}
	consent, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	if err := s.put(x.Context(), recordConsent, consent, serverRecord{
		ClientID: clientID, RedirectURI: redirectURI, Challenge: challenge, Scope: scope,
		Resource: resource, Subject: data.AccountID, State: state, ExpiresAt: s.now().Add(consentTTL),
		AuthMethod: client.AuthMethod,
	}); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	s.writeConsentPage(x, client, scope, consent, redirectURI)
}

// grantableScope keeps a requested scope list only when every scope is one
// the server offers. An empty request grants nothing beyond authentication.
func (s *authServer) grantableScope(requested string) (string, bool) {
	scopes := strings.Fields(requested)
	for _, scope := range scopes {
		if !s.scopes[scope] {
			return "", false
		}
	}
	sort.Strings(scopes)
	return strings.Join(scopes, " "), true
}

// authorizeDecision records the person's answer. It is a state change made by
// a signed-in browser, so it is accepted only from this deployment's own
// pages (a same-origin Origin), and only for the consent this same account
// was shown, once.
func (s *authServer) authorizeDecision(rt *runtime, x Exchange) {
	if origin := x.Header("Origin"); origin == "" || !strings.EqualFold(strings.TrimSuffix(origin, "/"), s.issuer) {
		x.Problem(pwruntime.Forbidden())
		return
	}
	data, signedIn := Session(x.Context())
	if !signedIn {
		x.Problem(pwruntime.Unauthorized())
		return
	}
	record, ok := s.take(x.Context(), recordConsent, x.FormValue("consent"))
	if !ok || record.Subject != data.AccountID {
		s.writeErrorPage(x, 400, "This request has expired", "Start again from the application.")
		return
	}
	if x.FormValue("decision") != "approve" {
		s.redirectWithError(x, record.RedirectURI, record.State, "access_denied", "the person declined")
		return
	}
	code, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	s.keepRegistration(x.Context(), record.ClientID)
	record.ExpiresAt = s.now().Add(codeTTL)
	if err := s.put(x.Context(), recordCode, tokenHash(code), record); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	query := url.Values{"code": {code}, "iss": {s.issuer}}
	if record.State != "" {
		query.Set("state", record.State)
	}
	s.redirectTo(x, record.RedirectURI, query)
}

func (s *authServer) redirectWithError(x Exchange, redirectURI, state, code, description string) {
	query := url.Values{"error": {code}, "error_description": {description}, "iss": {s.issuer}}
	if state != "" {
		query.Set("state", state)
	}
	s.redirectTo(x, redirectURI, query)
}

func (s *authServer) redirectTo(x Exchange, redirectURI string, query url.Values) {
	target, err := url.Parse(redirectURI)
	if err != nil {
		x.Problem(pwruntime.BadRequest())
		return
	}
	merged := target.Query()
	for key, values := range query {
		merged[key] = values
	}
	target.RawQuery = merged.Encode()
	x.SetHeader("Cache-Control", "no-store")
	x.Redirect(target.String(), 303)
}

// writeConsentPage shows who is asking and for what. The client's own name
// is shown, but its host is shown first and always, because a name is
// whatever the client chose to call itself (threat model A5). The page may
// not be framed, so it cannot be clickjacked.
// unscopedAccess is the consent line for what every token can do. An
// operation that needs the person signed in but names no scope is callable
// with any token for this site, whatever scopes it carries, so the page says
// so instead of "Know who you are", which undersold it.
const unscopedAccess = "<li>Use everything on this site that needs you signed in but asks for no particular permission</li>"

// consentItems lists what a grant of these scopes allows, for the consent
// pages.
func consentItems(scope string) string {
	var items strings.Builder
	for _, scope := range strings.Fields(scope) {
		if scope == poppyBrowserScope {
			// A website session holds every scope, so this one is the
			// whole account, and is said so (web.unscoped).
			return "<li><strong>Sign your browser in to this website, with full access to your account there</strong></li>"
		}
		items.WriteString("<li><code>" + html.EscapeString(scope) + "</code></li>")
	}
	items.WriteString(unscopedAccess)
	return items.String()
}

func (s *authServer) writeConsentPage(x Exchange, client clientDocument, scope, consent, redirectURI string) {
	host := client.Host()
	if client.registered {
		// A registered client's ID names no host, and its name is its own
		// claim; where it returns the person is what can be checked.
		if parsed, err := url.Parse(redirectURI); err == nil {
			host = parsed.Host
			if host == "" {
				host = parsed.Scheme + ":"
			}
		}
	}
	name := client.ClientName
	if name == "" {
		name = host
	}
	items := consentItems(scope)
	formTarget := "'self'"
	if parsed, err := url.Parse(redirectURI); err == nil && parsed.Host != "" {
		// The decision redirects to the client, and a browser applies
		// form-action to that redirect too.
		formTarget += " " + parsed.Scheme + "://" + parsed.Host
	}
	unverified := ""
	if client.registered {
		unverified = `<p>This application registered itself with this site, so its name is not verified. Allow it only if you started connecting it just now.</p>`
	}
	x.SetHeader("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action "+formTarget+"; frame-ancestors 'none'")
	x.SetHeader("X-Frame-Options", "DENY")
	x.SetHeader("Cache-Control", "no-store")
	x.SetHeader("Content-Type", "text/html; charset=utf-8")
	page := `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Allow access?</title>` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<style>body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem}` +
		`.host{font-weight:600}button{font:inherit;padding:.5rem 1rem;margin-right:.5rem}</style></head><body>` +
		`<h1>Allow access?</h1>` +
		`<p><span class="host">` + html.EscapeString(host) + `</span> (` + html.EscapeString(name) + `) is asking to act as you.</p>` +
		unverified +
		`<p>It will be able to:</p><ul>` + items + `</ul>` +
		`<form method="post" action="` + authorizePath + `">` +
		`<input type="hidden" name="consent" value="` + html.EscapeString(consent) + `">` +
		`<button type="submit" name="decision" value="approve">Allow</button>` +
		`<button type="submit" name="decision" value="deny">Deny</button>` +
		`</form></body></html>`
	x.Write(200, []byte(page))
}

func (s *authServer) writeErrorPage(x Exchange, status int, title, detail string) {
	x.SetHeader("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	x.SetHeader("Cache-Control", "no-store")
	x.SetHeader("Content-Type", "text/html; charset=utf-8")
	x.Write(status, []byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>`+html.EscapeString(title)+
		`</title></head><body><h1>`+html.EscapeString(title)+`</h1><p>`+html.EscapeString(detail)+`</p></body></html>`))
}

// tokenResponse is the token endpoint's success body (RFC 6749 section 5.1).
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

func (s *authServer) handleToken(rt *runtime, x Exchange) {
	// The token endpoint is called by clients that run in a browser too, with
	// no cookie involved, so any origin may call it.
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
	switch x.FormValue("grant_type") {
	case "authorization_code":
		s.exchangeCode(rt, x, client)
	case "refresh_token":
		s.refresh(rt, x, client)
	case grantJWTBearer:
		s.assertionGrant(rt, x, client)
	case grantDeviceCode:
		if !s.deviceEnabled() {
			s.tokenError(x, "unsupported_grant_type", "grant_type is not one this server supports")
			return
		}
		s.deviceToken(rt, x, client)
	default:
		s.tokenError(x, "unsupported_grant_type", "grant_type is not one this server supports")
	}
}

func (s *authServer) exchangeCode(rt *runtime, x Exchange, client authenticatedClient) {
	// Take is single-use, so a code replayed after a successful exchange (or
	// raced by an attacker) finds nothing (threat model A1).
	record, ok := s.take(x.Context(), recordCode, tokenHash(x.FormValue("code")))
	switch {
	case !ok:
		s.tokenError(x, "invalid_grant", "the code is unknown, used or expired")
		return
	case record.ClientID != client.ID || record.RedirectURI != x.FormValue("redirect_uri"):
		s.tokenError(x, "invalid_grant", "the code was issued to another client or redirect_uri")
		return
	case record.AuthMethod == authMethodPrivateKeyJWT && !client.Authenticated:
		// A client whose metadata declares private_key_jwt is held to it, so
		// its code is worth nothing to whoever intercepts it without its key.
		s.clientError(x)
		return
	case !pkceMatches(x.FormValue("code_verifier"), record.Challenge):
		s.tokenError(x, "invalid_grant", "code_verifier does not match the challenge")
		return
	}
	if resource := x.FormValue("resource"); resource != "" && strings.TrimSuffix(resource, "/") != record.Resource {
		s.tokenError(x, "invalid_target", "resource differs from the one the code was issued for")
		return
	}
	family, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	record.Family = family
	s.issue(rt, x, record)
}

// refresh rotates a refresh token (threat model A6). Each refresh token works
// once. Presenting one that was already rotated means two parties hold it, so
// the whole family is revoked: the attacker's copy and the client's newest
// token both stop working, and the person has to authorize again.
func (s *authServer) refresh(rt *runtime, x Exchange, client authenticatedClient) {
	presented := tokenHash(x.FormValue("refresh_token"))
	record, ok := s.take(x.Context(), recordRefresh, presented)
	if !ok {
		if used, reused := s.take(x.Context(), recordUsed, presented); reused {
			s.revokeFamily(x, used.Family)
			logger(x).Log(x.Context(), pwruntime.LevelWarn, "a rotated refresh token was presented again; its family is revoked",
				pwruntime.String("client_id", used.ClientID))
		}
		s.tokenError(x, "invalid_grant", "the refresh token is unknown, used or expired")
		return
	}
	if record.ClientID != client.ID || (record.AuthMethod == authMethodPrivateKeyJWT && !client.Authenticated) {
		// Wrong client: the token goes back, so the real client keeps it.
		_ = s.put(x.Context(), recordRefresh, presented, record)
		s.tokenError(x, "invalid_grant", "the refresh token was issued to another client")
		return
	}
	if resource := x.FormValue("resource"); resource != "" && strings.TrimSuffix(resource, "/") != record.Resource {
		_ = s.put(x.Context(), recordRefresh, presented, record)
		s.tokenError(x, "invalid_target", "resource differs from the one the token was issued for")
		return
	}
	// The family's own record says which token is current. A family that has
	// been revoked has no record, and so no current token.
	family, ok := s.take(x.Context(), recordFamily, record.Family)
	if !ok || family.Current != presented {
		s.tokenError(x, "invalid_grant", "the refresh token has been revoked")
		return
	}
	_ = s.put(x.Context(), recordUsed, presented, serverRecord{Family: record.Family, ClientID: record.ClientID, ExpiresAt: record.ExpiresAt})
	s.issue(rt, x, record)
}

// revokeFamily ends a grant: its refresh token, and every access token issued
// from it, which carry the family as sid.
func (s *authServer) revokeFamily(x Exchange, family string) {
	if err := s.revoke(x.Context(), "sid:"+family); err != nil {
		logger(x).Log(x.Context(), pwruntime.LevelError, "a grant could not be revoked", pwruntime.Err(err))
	}
	if current, ok := s.take(x.Context(), recordFamily, family); ok {
		s.take(x.Context(), recordRefresh, current.Current)
	}
}

// issue writes a new access token and a new refresh token for a grant.
func (s *authServer) issue(rt *runtime, x Exchange, grant serverRecord) {
	// The account is re-read before anything is issued, as it is on every
	// request a token makes.
	if rt.accounts.admit(x.Context(), grant.Subject) != accountLive {
		s.tokenError(x, "invalid_grant", "the account can no longer be used")
		return
	}
	now := s.now()
	id, err := randomToken()
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	access, err := s.signer.sign(accessClaims{
		Issuer: s.issuer, Subject: grant.Subject, Audience: grant.Resource,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(s.config.AccessTokenTTL).Unix(),
		ID: id, ClientID: grant.ClientID, Scope: grant.Scope, Grant: grant.Family,
	})
	if err != nil {
		x.Problem(pwruntime.InternalServerError())
		return
	}
	// A grant with no family (ID-JAG) gets no refresh token: the client
	// presents a fresh assertion instead, as the draft asks.
	var refresh string
	if grant.Family != "" {
		var err error
		refresh, err = randomToken()
		if err != nil {
			x.Problem(pwruntime.InternalServerError())
			return
		}
		hash := tokenHash(refresh)
		expires := now.Add(s.config.RefreshTokenTTL)
		stored := serverRecord{
			ClientID: grant.ClientID, Scope: grant.Scope, Resource: grant.Resource, Subject: grant.Subject,
			Family: grant.Family, ExpiresAt: expires, AuthMethod: grant.AuthMethod,
		}
		if err := s.put(x.Context(), recordRefresh, hash, stored); err != nil {
			x.Problem(pwruntime.ServiceUnavailable())
			return
		}
		if err := s.put(x.Context(), recordFamily, grant.Family, serverRecord{Current: hash, ClientID: grant.ClientID, ExpiresAt: expires}); err != nil {
			x.Problem(pwruntime.ServiceUnavailable())
			return
		}
	}
	body, _ := json.Marshal(tokenResponse{
		AccessToken: access, TokenType: "Bearer", ExpiresIn: int64(s.config.AccessTokenTTL.Seconds()),
		RefreshToken: refresh, Scope: grant.Scope,
	})
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.SetHeader("Pragma", "no-cache")
	x.Write(200, body)
}

func (s *authServer) tokenError(x Exchange, code, description string) {
	s.tokenErrorStatus(x, 400, code, description)
}

func (s *authServer) tokenErrorStatus(x Exchange, status int, code, description string) {
	body, _ := json.Marshal(map[string]string{"error": code, "error_description": description})
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.Write(status, body)
}

// handleRevoke revokes a token (RFC 7009). A refresh token ends its whole
// grant, access tokens included. An access token ends itself, by its jti; its
// grant keeps working, so a client can drop one leaked token without making
// the person authorize again. It answers 200 whatever was presented, as the
// RFC asks, so it cannot be used to test whether a token exists.
func (s *authServer) handleRevoke(x Exchange) {
	x.SetHeader("Access-Control-Allow-Origin", "*")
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
	token, clientID := x.FormValue("token"), client.ID
	hint := x.FormValue("token_type_hint")
	if hint != "access_token" {
		if record, ok := s.take(x.Context(), recordRefresh, tokenHash(token)); ok {
			if record.ClientID == clientID && (record.AuthMethod != authMethodPrivateKeyJWT || client.Authenticated) {
				s.revokeFamily(x, record.Family)
			} else {
				// Another client's token goes back, so its holder keeps it.
				_ = s.put(x.Context(), recordRefresh, tokenHash(token), record)
			}
		}
	}
	// An access token is revoked only by the client it was issued to, and an
	// expired one needs nothing.
	if claims, err := s.signer.verify(token, s.issuer, s.now()); err == nil && claims.ID != "" {
		var owner string
		_ = json.Unmarshal(claims.Raw["client_id"], &owner)
		if owner == clientID {
			if err := s.revoke(x.Context(), "jti:"+claims.ID); err != nil {
				logger(x).Log(x.Context(), pwruntime.LevelError, "an access token could not be revoked", pwruntime.Err(err))
				x.SetHeader("Cache-Control", "no-store")
				// RFC 7009 section 2.2.1: the server could not revoke it, and
				// the client may retry.
				x.Write(503, nil)
				return
			}
		}
	}
	x.SetHeader("Cache-Control", "no-store")
	x.Write(200, nil)
}

package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/session"
)

// A Personal Agent Protocol agent may browse a site in a browser of its own,
// and join that browser to its Session, so the website treats the browser as
// the agent's User: signed out with the Session's pseudonym, or signed in to
// the account its access token is for (Personal Agent Protocol 1.0, section
// 6). The join is three requests:
//
//  1. The browser loads the browser session endpoint, which answers a page
//     carrying a one-time code, and a short join cookie.
//  2. The agent authorizes the code, with its Session and, to sign the
//     browser in, an access token holding poppy:browser-sign-in.
//  3. The browser submits the page's form. The code must match the cookie
//     and be authorized; the browser's session then carries the binding.
//
// A joined browser's requests carry the Session as Authentication.Poppy, so
// an operation that asks for approval asks the agent, through the operations
// endpoint, instead of the browser.
//
// A website session holds every scope, so a browser signed in this way has
// the whole account, and the discovery document says so (web.unscoped).

const (
	// poppyBrowserSessionPath and poppyOperationsPath are where the website
	// side of the protocol is served.
	poppyBrowserSessionPath = "/_poppy/browser-session"
	poppyAuthorizePath      = poppyBrowserSessionPath + "/authorize"
	poppyOperationsPath     = "/_poppy/operations"

	// poppyBrowserScope is the scope an access token needs to sign a
	// browser in.
	poppyBrowserScope = "poppy:browser-sign-in"

	// joinTTL is how long a join code may be authorized and submitted.
	joinTTL = time.Minute

	// MethodPoppyBrowser is SessionData.Method for an account a browser was
	// signed in to by joining an agent's Session.
	MethodPoppyBrowser = "poppy-browser"
)

// PoppyBinding is the Personal Agent Protocol Session a browser joined.
type PoppyBinding struct {
	ClientID   string            `json:"client_id"`
	UserID     string            `json:"user_id"`
	SessionID  string            `json:"sid"`
	Extensions map[string]string `json:"extensions,omitempty"`
	// ExpiresAt is when the delegation behind the Session ends; the binding
	// does not outlive it.
	ExpiresAt time.Time `json:"expires_at"`
}

// joinRecord is a code in flight: the hash of the cookie it was issued with,
// and once authorized, what the browser joins.
type joinRecord struct {
	Cookie    string        `json:"cookie"`
	ExpiresAt time.Time     `json:"expires_at"`
	Binding   *PoppyBinding `json:"binding,omitempty"`
	AccountID string        `json:"account_id,omitempty"`
}

// handlesPoppyWebsite answers the website side's paths, when this runtime
// serves it.
func (rt *runtime) handlesPoppyWebsite(x Exchange, path string) bool {
	if rt.poppy == nil || rt.approvals == nil {
		return false
	}
	switch path {
	case poppyBrowserSessionPath:
		if x.Method() == http.MethodPost {
			rt.completeJoin(x)
		} else if allowMethod(x, http.MethodGet, http.MethodHead, http.MethodPost) {
			rt.startJoin(x)
		}
	case poppyAuthorizePath:
		if allowMethod(x, http.MethodPost) {
			rt.authorizeJoin(x)
		}
	case poppyOperationsPath:
		if allowMethod(x, http.MethodPost) {
			rt.serveOperations(x)
		}
	default:
		return false
	}
	return true
}

func (rt *runtime) joinCookieName() string {
	// __Host- keeps another host on the domain from setting it, which needs
	// Secure; plain http in development cannot carry it.
	if rt.cookieSecure() {
		return "__Host-poppy_join"
	}
	return "poppy_join"
}

func hashed(value string) string {
	digest := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// startJoin answers the page the agent reads the code from. It changes no
// session and no other cookie.
func (rt *runtime) startJoin(x Exchange) {
	code, err := randomToken()
	cookie, cookieErr := randomToken()
	if err != nil || cookieErr != nil {
		x.Problem(pwruntime.InternalServerError(errors.Join(err, cookieErr)))
		return
	}
	code = "bc_" + code
	expires := time.Now().Add(joinTTL)
	record, _ := json.Marshal(joinRecord{Cookie: hashed(cookie), ExpiresAt: expires})
	if err := rt.approvals.Put(x.Context(), "join:"+hashed(code), record, expires); err != nil {
		x.Problem(pwruntime.ServiceUnavailable())
		return
	}
	x.SetCookie(&http.Cookie{
		Name: rt.joinCookieName(), Value: cookie, Path: "/", MaxAge: int(joinTTL.Seconds()),
		Secure: rt.cookieSecure(), HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	writePoppyPage(x, http.StatusOK, "Continue to this website",
		`<p>Your personal agent is connecting this browser to its session.</p>`+
			`<form method="post" action="`+poppyBrowserSessionPath+`">`+
			`<input type="hidden" name="code" value="`+html.EscapeString(code)+`">`+
			`<button type="submit">Continue</button></form>`)
}

// authorizeJoin is the agent's step: it vouches for the code with its
// Session, and with a token to sign the browser in.
func (rt *runtime) authorizeJoin(x Exchange) {
	agent, ok := rt.agentSession(x)
	if !ok {
		return
	}
	caller := pwruntime.RequestAuthentication(x.Context())
	if caller.Authenticated && !slices.Contains(caller.Scope, poppyBrowserScope) {
		x.SetHeader("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+poppyBrowserScope+`"`)
		writePoppyError(x, http.StatusForbidden, "insufficient_scope")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	raw, err := x.Body(4096)
	if err != nil || json.Unmarshal(raw, &body) != nil || body.Code == "" {
		writePoppyError(x, http.StatusBadRequest, "invalid_request")
		return
	}
	key := hashed(body.Code)
	stored, err := rt.approvals.Take(x.Context(), "join:"+key)
	var record joinRecord
	if err != nil || json.Unmarshal(stored, &record) != nil || !time.Now().Before(record.ExpiresAt) {
		writePoppyError(x, http.StatusBadRequest, "invalid_request")
		return
	}
	record.Binding = &PoppyBinding{ClientID: agent.ClientID, UserID: agent.UserID, SessionID: agent.SessionID,
		Extensions: agent.Extensions, ExpiresAt: agent.ExpiresAt}
	if caller.Authenticated {
		record.AccountID = caller.Subject
	}
	encoded, _ := json.Marshal(record)
	if err := rt.approvals.Put(x.Context(), "joined:"+key, encoded, record.ExpiresAt); err != nil {
		writePoppyError(x, http.StatusBadRequest, "invalid_request")
		return
	}
	x.SetHeader("Cache-Control", "no-store")
	x.Write(http.StatusNoContent, nil)
}

// completeJoin is the browser's step. A code is used by the first request
// that submits it, whatever the result.
func (rt *runtime) completeJoin(x Exchange) {
	code := x.FormValue("code")
	cookie, present := requestCookie(x, rt.joinCookieName())
	x.SetCookie(&http.Cookie{Name: rt.joinCookieName(), Value: "", Path: "/", MaxAge: -1,
		Secure: rt.cookieSecure(), HttpOnly: true, SameSite: http.SameSiteStrictMode})
	refuse := func() {
		writePoppyPage(x, http.StatusBadRequest, "This link has expired",
			`<p>This browser could not be connected to your personal agent's session. Ask your agent to try again.</p>`)
	}
	if code == "" || !present {
		refuse()
		return
	}
	key := hashed(code)
	_, _ = rt.approvals.Take(x.Context(), "join:"+key)
	stored, err := rt.approvals.Take(x.Context(), "joined:"+key)
	var record joinRecord
	if err != nil || json.Unmarshal(stored, &record) != nil || record.Binding == nil ||
		!time.Now().Before(record.ExpiresAt) ||
		subtle.ConstantTimeCompare([]byte(record.Cookie), []byte(hashed(cookie))) != 1 {
		refuse()
		return
	}
	if err := rt.joinBrowser(x, record); err != nil {
		x.Problem(pwruntime.InternalServerError(err))
		return
	}
	x.Redirect(rt.landingPath(""), http.StatusSeeOther)
}

// joinBrowser puts the binding on the browser's session. A join with a token
// signs the browser in to that account, in place of any earlier login; one
// without keeps whatever login the browser has.
func (rt *runtime) joinBrowser(x Exchange, record joinRecord) error {
	if record.AccountID != "" {
		data := SessionData{AccountID: record.AccountID, Poppy: record.Binding}
		if account, err := lookupAccount(x.Context(), record.AccountID); err == nil {
			data.DisplayName, data.Email = account.DisplayName, account.Email
		}
		return rt.establish(x, data, MethodPoppyBrowser)
	}
	if err := rt.attachSession(x); err != nil {
		return err
	}
	handle, ok := session.Value[SessionData](x.Context())
	if !ok {
		return errors.New("auth: the session package has no slot for the login")
	}
	data, _ := handle.Get()
	data.Poppy = record.Binding
	if err := handle.Set(data); err != nil {
		return err
	}
	return rt.manager.RotateOn(x.Context())
}

// recordJoinedBrowser adds a joined browser's Session to what its session
// recorded. A binding past its delegation ends the browser's session, since
// the cookie must not outlive the Session it joined.
func (rt *runtime) recordJoinedBrowser(x Exchange) {
	if rt.poppy == nil {
		return
	}
	data, ok := session.Load[SessionData](x.Context())
	if !ok || data.Poppy == nil {
		return
	}
	binding := data.Poppy
	if !time.Now().Before(binding.ExpiresAt) {
		if err := rt.manager.DestroyOn(x.Context()); err != nil {
			logger(x).Log(x.Context(), pwruntime.LevelError, "session of an ended agent session could not be destroyed", pwruntime.Err(err))
		}
		x.RecordAuthentication(pwruntime.Authentication{})
		return
	}
	current := pwruntime.RequestAuthentication(x.Context())
	current.Pseudonym = binding.ClientID + "#" + binding.UserID
	current.Poppy = &pwruntime.PoppySession{ClientID: binding.ClientID, UserID: binding.UserID,
		SessionID: binding.SessionID, Extensions: binding.Extensions, Browser: true}
	if !current.Authenticated {
		current.Method = MethodPoppySession
	}
	x.RecordAuthentication(current)
}

// serveOperations is the operations endpoint: the agent fetches an operation
// its browser was refused with, by the reference the refusal carried, and
// sends the person's approval of it.
func (rt *runtime) serveOperations(x Exchange) {
	agent, ok := rt.agentSession(x)
	if !ok {
		return
	}
	if agent.Extensions[pwruntime.OperationsExtension] != pwruntime.OperationsExtensionVersion {
		x.SetHeader("Content-Type", "application/json")
		x.SetHeader("Cache-Control", "no-store")
		x.Write(http.StatusForbidden, []byte(`{"error":"extension_required","extension":"`+pwruntime.OperationsExtension+`"}`))
		return
	}
	recordPoppySession(x, agent)
	var body struct {
		Ref string `json:"ref"`
	}
	raw, err := x.Body(4096)
	if err != nil || json.Unmarshal(raw, &body) != nil || body.Ref == "" || len(body.Ref) > 2048 {
		writePoppyError(x, http.StatusBadRequest, "invalid_request")
		return
	}
	var approval *pwruntime.Approval
	if header := x.Header("Poppy-Approval"); header != "" {
		parsed, ok := pwruntime.ParseApprovalHeader(header)
		if !ok {
			writePoppyError(x, http.StatusBadRequest, "invalid_request")
			return
		}
		approval = &parsed
	}
	status, err := pwruntime.WebsiteOperation(x.Context(), body.Ref, approval)
	x.SetHeader("Cache-Control", "no-store")
	var required *pwruntime.ApprovalRequiredError
	var denied *pwruntime.AuthorizationError
	switch {
	case errors.As(err, &required):
		encoded, _ := json.Marshal(map[string]any{"error": "approval_required", "operation": required.Operation})
		x.SetHeader("Content-Type", "application/json")
		x.Write(http.StatusForbidden, encoded)
	case errors.As(err, &denied):
		x.Problem(err)
	case err != nil:
		writePoppyError(x, http.StatusBadRequest, "invalid_request")
	case status == "":
		x.Write(http.StatusNoContent, nil)
	default:
		id, _, _ := strings.Cut(body.Ref, ".")
		encoded, _ := json.Marshal(map[string]string{"operation_id": id, "status": status})
		x.SetHeader("Content-Type", "application/json")
		x.Write(http.StatusOK, encoded)
	}
}

// agentSession verifies the Session an agent's own request must carry, and
// that a token beside it was issued to the same agent. It answers the
// request itself when it returns false.
func (rt *runtime) agentSession(x Exchange) (poppySession, bool) {
	agent, present, err := rt.poppy.verify(x)
	if err == nil && !present {
		err = errPoppySession
	}
	if err != nil {
		refusePoppy(x, err)
		return poppySession{}, false
	}
	if current := pwruntime.RequestAuthentication(x.Context()); current.Authenticated &&
		(current.Method != MethodBearer || current.ClientID != agent.ClientID) {
		// A token from another client, or a browser's own session cookie
		// riding along, cannot speak for this agent.
		refusePoppy(x, errPoppySession)
		return poppySession{}, false
	}
	return agent, true
}

func writePoppyError(x Exchange, status int, code string) {
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.Write(status, []byte(`{"error":`+strconv.Quote(code)+`}`))
}

// writePoppyPage answers the join's pages: never cached or framed, and in a
// browsing context of their own.
func writePoppyPage(x Exchange, status int, title, body string) {
	x.SetHeader("Content-Type", "text/html; charset=utf-8")
	x.SetHeader("Cache-Control", "no-store")
	x.SetHeader("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	x.SetHeader("Cross-Origin-Opener-Policy", "same-origin")
	x.SetHeader("X-Frame-Options", "DENY")
	page := `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>` + html.EscapeString(title) + `</title>` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<style>body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:3rem auto;padding:0 1rem}` +
		`button{font:inherit;padding:.5rem 1rem}</style></head><body><h1>` + html.EscapeString(title) + `</h1>` +
		body + `</body></html>`
	x.Write(status, []byte(page))
}

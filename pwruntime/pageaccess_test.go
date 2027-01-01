package pwruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// registering installs declarations and the two sign-in providers for one test.
func registering(t *testing.T, declarations map[string]PageAccess) {
	t.Helper()
	ResetPageAccess()
	for pattern, access := range declarations {
		RegisterPageAccess(pattern, access)
	}
	SetSignInURL(func(path string) string { return "/auth/login?next=" + path })
	SetSignInChallenge(func(scope string) string { return `Bearer resource_metadata="m", scope="` + scope + `"` })
	t.Cleanup(func() {
		ResetPageAccess()
		SetSignInURL(nil)
		SetSignInChallenge(nil)
	})
}

// A page that declared nothing is drawn for everyone, with nothing extra.
func TestAnUndeclaredPageIsDrawnAsItIs(t *testing.T) {
	registering(t, nil)
	options, refused := CheckPage(anonymous, "GET /help", "/help")
	if refused != nil || len(options) != 0 {
		t.Fatalf("options %d, refused %v", len(options), refused)
	}
}

// A SignInRequired page refuses everyone without an account with 401, and
// says what the page is and how to sign in, to a person and to an agent.
func TestASignInRequiredPageAsksASignedOutCallerToSignIn(t *testing.T) {
	registering(t, map[string]PageAccess{"GET /me/bids": {
		SignIn: SignInRequired, Scope: "account:read", Title: "Your bids", Description: "Every bid you placed.",
	}})
	for name, ctx := range map[string]context.Context{"anonymous": anonymous, "a pseudonymous Poppy session": pseudonym} {
		_, refused := CheckPage(ctx, "GET /me/bids", "/me/bids?page=2")
		if refused == nil {
			t.Fatalf("%s: drawn", name)
		}
		if refused.Status != http.StatusUnauthorized || refused.Code != "sign_in_required" {
			t.Errorf("%s: %d %s", name, refused.Status, refused.Code)
		}
		if refused.Title != "Your bids" || refused.Message != "Every bid you placed." {
			t.Errorf("%s: title %q, message %q", name, refused.Title, refused.Message)
		}
		if refused.SignInURL != "/auth/login?next=/me/bids?page=2" {
			t.Errorf("%s: sign-in URL %q", name, refused.SignInURL)
		}
		if !strings.Contains(refused.WWWAuthenticate, `scope="account:read"`) {
			t.Errorf("%s: challenge %q", name, refused.WWWAuthenticate)
		}
		if !CallerFacingProblem(*refused) {
			t.Errorf("%s: the page's own account of itself is hidden outside development", name)
		}
	}
}

// Signed in, the page is drawn, unless its scope or its Authorize refuses:
// that is 403, since signing in again would change nothing.
func TestASignInRequiredPageIsHeldToItsScopeAndAuthorize(t *testing.T) {
	hostOnly := func(context.Context) error { return errors.New("not the host") }
	registering(t, map[string]PageAccess{
		"GET /me/bids":  {SignIn: SignInRequired, Scope: "account:read"},
		"GET /notes":    {SignIn: SignInRequired, Scope: "notes:read"},
		"GET /host":     {SignIn: SignInRequired, Authorize: hostOnly},
		"GET /settings": {SignIn: SignInRequired},
	})
	for _, c := range []struct {
		name    string
		ctx     context.Context
		pattern string
		status  int
	}{
		{"a session holds every scope", session, "GET /me/bids", 0},
		{"a token holding the scope", narrowToken, "GET /notes", 0},
		{"a token without the scope", narrowToken, "GET /me/bids", http.StatusForbidden},
		{"an Authorize that refuses", session, "GET /host", http.StatusForbidden},
		{"no scope and no Authorize", session, "GET /settings", 0},
	} {
		_, refused := CheckPage(c.ctx, c.pattern, "/")
		status := 0
		if refused != nil {
			status = refused.Status
		}
		if status != c.status {
			t.Errorf("%s: status %d, want %d", c.name, status, c.status)
		}
	}
}

// A SignInOptional page is drawn for everyone, with an absence rule that
// turns only a refusal signing in would lift into an absent load.
func TestASignInOptionalPageReadsAbsentWhatNeedsAnAccount(t *testing.T) {
	registering(t, map[string]PageAccess{"GET /{$}": {SignIn: SignInOptional}})
	options, refused := CheckPage(anonymous, "GET /{$}", "/")
	if refused != nil || len(options) != 1 {
		t.Fatalf("options %d, refused %v", len(options), refused)
	}
	if !absentWithoutSignIn(anonymous, "me.Get", &AuthorizationError{Reason: DenialSignIn}) {
		t.Error("a refusal signing in lifts did not make the load absent")
	}
	for name, err := range map[string]error{
		"a forbidden caller": &AuthorizationError{Reason: DenialForbidden},
		"a missing scope":    &AuthorizationError{Reason: DenialScope, Scope: "rooms:read"},
		"a missing row":      NotFound(),
	} {
		if absentWithoutSignIn(anonymous, "me.Get", err) {
			t.Errorf("%s made the load absent rather than failing the page", name)
		}
	}
}

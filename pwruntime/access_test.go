package pwruntime

import (
	"context"
	"errors"
	"testing"
)

func as(authentication Authentication) context.Context {
	return WithAuthentication(context.Background(), authentication)
}

var (
	anonymous   = context.Background()
	pseudonym   = as(Authentication{Pseudonym: "agent-user-7"})
	session     = as(Authentication{Authenticated: true, Method: "session", Subject: "alice"})
	narrowToken = as(Authentication{Authenticated: true, Method: MethodBearer, Subject: "alice", Scope: []string{"notes:read"}})
)

func TestIdentityOf(t *testing.T) {
	for ctx, want := range map[context.Context]Identity{
		anonymous: IdentityAnonymous, pseudonym: IdentityPseudonymous, session: IdentityAccount, narrowToken: IdentityAccount,
	} {
		if got := IdentityOf(ctx); got != want {
			t.Errorf("%v, want %v", got, want)
		}
	}
}

// One rule decides, and the reason says what would lift the refusal.
func TestCheckAccess(t *testing.T) {
	signedIn := func(ctx context.Context) error {
		if IdentityOf(ctx) != IdentityAccount {
			return Unauthorized()
		}
		return nil
	}
	hostOnly := func(context.Context) error { return Forbidden(Problem{Code: "not_the_host"}) }
	for _, c := range []struct {
		name      string
		ctx       context.Context
		scope     string
		authorize func(context.Context) error
		want      Denial
		allowed   bool
	}{
		{"no scope, anonymous", anonymous, "", nil, 0, true},
		{"a scope, anonymous", anonymous, "notes:write", nil, DenialSignIn, false},
		{"a scope, a pseudonym", pseudonym, "notes:write", nil, DenialSignIn, false},
		{"a scope, a session", session, "notes:write", nil, 0, true},
		{"a scope the token lacks", narrowToken, "notes:write", nil, DenialScope, false},
		{"a scope the token holds", narrowToken, "notes:read", nil, 0, true},
		{"Authorize asks an anonymous caller to sign in", anonymous, "", signedIn, DenialSignIn, false},
		{"Authorize admits a session", session, "", signedIn, 0, true},
		{"Authorize refuses whoever asks", session, "", hostOnly, DenialForbidden, false},
		{"Authorize refuses an anonymous caller for another reason", anonymous, "", hostOnly, DenialForbidden, false},
	} {
		err := CheckAccess(c.ctx, c.scope, c.authorize)
		if c.allowed {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		var denied *AuthorizationError
		if !errors.As(err, &denied) || denied.Reason != c.want {
			t.Errorf("%s: %v, want reason %v", c.name, err, c.want)
		}
	}
}

// Outside MCP, a refusal answers 401 to sign in, 403 insufficient_scope for
// a token that needs more, and otherwise what Authorize said.
func TestARefusalsResponse(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{CheckAccess(anonymous, "notes:write", nil), 401, "sign_in_required"},
		{CheckAccess(narrowToken, "notes:write", nil), 403, "insufficient_scope"},
		{CheckAccess(session, "", func(context.Context) error { return Forbidden(Problem{Code: "not_the_host"}) }), 403, "not_the_host"},
		{CheckAccess(session, "", func(context.Context) error { return errors.New("plain") }), 403, "forbidden"},
	} {
		problem := MapProblem(c.err)
		if problem.Status != c.status || problem.Code != c.code {
			t.Errorf("%v: %d %s, want %d %s", c.err, problem.Status, problem.Code, c.status, c.code)
		}
	}
	if scope, ok := SignInRequired(CheckAccess(pseudonym, "notes:write", nil)); !ok || scope != "notes:write" {
		t.Errorf("SignInRequired: %q %v", scope, ok)
	}
}

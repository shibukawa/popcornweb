package pwruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
)

// Who is asking, and how far they have identified themselves, decides what an
// operation answers, and the answer has to be the same on every entry: a page,
// a form, GET /_r/, POST /_tool/, and MCP. Each entry differs only in how it
// asks a caller to go further: a browser is sent to sign in, an MCP client is
// answered 401 so that its host runs OAuth.

// Identity is how far a caller has identified themselves.
type Identity uint8

const (
	// IdentityAnonymous is a caller nothing is known about.
	IdentityAnonymous Identity = iota
	// IdentityPseudonymous is a caller with a stable identity but no
	// account, such as a Personal Agent Protocol session. It grants nothing;
	// it lets state such as a cart follow the caller.
	IdentityPseudonymous
	// IdentityAccount is a caller signed in to an account: a person's session
	// or an OAuth token.
	IdentityAccount
)

// IdentityOf is the caller's identity.
func IdentityOf(ctx context.Context) Identity {
	authentication := RequestAuthentication(ctx)
	switch {
	case authentication.Authenticated:
		return IdentityAccount
	case authentication.Pseudonym != "":
		return IdentityPseudonymous
	default:
		return IdentityAnonymous
	}
}

// Denial is why an operation refused a caller.
type Denial uint8

const (
	// DenialForbidden is a refusal signing in would not change: the
	// operation's Authorize said no to who the caller is.
	DenialForbidden Denial = iota
	// DenialSignIn is a refusal of a caller with no account that an account
	// may lift: the operation needs a scope, or its Authorize answered 401.
	DenialSignIn
	// DenialScope is a refusal of a signed-in caller whose token lacks the
	// scope the operation needs. A broader grant would lift it.
	DenialScope
)

// AuthorizationError is an operation refusing its caller, with the reason.
// Err is what the operation's Authorize returned, when it was the one that
// refused; Scope is the scope the operation needs.
type AuthorizationError struct {
	Reason Denial
	Scope  string
	Err    error
}

func (e *AuthorizationError) Error() string {
	switch {
	case e.Err != nil:
		return "not authorized: " + e.Err.Error()
	case e.Reason == DenialSignIn:
		return "not authorized: sign in first"
	default:
		return "not authorized: the scope " + e.Scope + " is required"
	}
}

func (e *AuthorizationError) Unwrap() error { return e.Err }

// CheckAccess is the one access rule every entry applies: the operation's
// scope by HoldsScope, then its Authorize. It returns nil or an
// *AuthorizationError that says why.
func CheckAccess(ctx context.Context, scope string, authorize func(context.Context) error) error {
	if !HoldsScope(ctx, scope) {
		if IdentityOf(ctx) != IdentityAccount {
			return &AuthorizationError{Reason: DenialSignIn, Scope: scope}
		}
		return &AuthorizationError{Reason: DenialScope, Scope: scope}
	}
	if authorize == nil {
		return nil
	}
	if err := authorize(ctx); err != nil {
		return refusedBy(ctx, err)
	}
	return nil
}

// refusedBy classifies an Authorize's refusal. A 401 from a caller with no
// account asks them to sign in; anything else is final.
func refusedBy(ctx context.Context, err error) error {
	var problem Problem
	if errors.As(err, &problem) && problem.Status == http.StatusUnauthorized && IdentityOf(ctx) != IdentityAccount {
		return &AuthorizationError{Reason: DenialSignIn, Err: err}
	}
	return &AuthorizationError{Reason: DenialForbidden, Err: err}
}

// SignInRequired reports whether an error is a refusal that signing in may
// lift, and the scope the operation needs, if any.
func SignInRequired(err error) (string, bool) {
	var denied *AuthorizationError
	if errors.As(err, &denied) && denied.Reason == DenialSignIn {
		return denied.Scope, true
	}
	return "", false
}

// accessProblem is the response a refusal answers with outside MCP: 401 to
// sign in, 403 insufficient_scope for a token that needs more, and otherwise
// what Authorize returned, or 403.
func accessProblem(err *AuthorizationError) Problem {
	switch err.Reason {
	case DenialSignIn:
		return Unauthorized(Problem{Code: "sign_in_required", Message: "sign in to use this", Cause: err})
	case DenialScope:
		return Forbidden(Problem{Code: "insufficient_scope", Message: "the token lacks the scope " + err.Scope, Cause: err})
	}
	var problem Problem
	if errors.As(err.Err, &problem) && problem.Status != 0 {
		return problem
	}
	return Problem{Status: http.StatusForbidden, Title: http.StatusText(http.StatusForbidden), Code: "forbidden", Cause: err}
}

// pathProtection is the deployment's guard rule: whether a path needs a
// signed-in caller. The authentication plugin installs it.
var pathProtection atomic.Pointer[func(path string) bool]

// SetPathProtection installs the guard rule, or removes it with nil. The
// guard itself is a frame of the middleware chain; a page drawn in-process
// for an MCP App runs beneath it, so the renderer asks this instead.
func SetPathProtection(protected func(path string) bool) {
	if protected == nil {
		pathProtection.Store(nil)
		return
	}
	pathProtection.Store(&protected)
}

// PathNeedsSignIn reports whether the guard would refuse this caller the
// path: it is protected, and the caller has no account.
func PathNeedsSignIn(ctx context.Context, path string) bool {
	protected := pathProtection.Load()
	if protected == nil || IdentityOf(ctx) == IdentityAccount {
		return false
	}
	base, _, _ := strings.Cut(path, "?")
	return (*protected)(base)
}

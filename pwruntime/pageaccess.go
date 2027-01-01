package pwruntime

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/shibukawa/tinybind-go/htmlbind"
)

// Who a page is drawn for is declared on the page, the way who a Tool answers
// is declared on the Tool. A page says one of three things about a caller with
// no account: draw me as I am, draw me without what needs an account, or do not
// draw me and say what I am and how to sign in. The last one answers 401
// rather than redirecting, so a person and an agent both learn where they are
// and why they need to sign in before being sent anywhere
// (docs/design/page-access.md).

// SignIn is what a page asks of its caller's account.
type SignIn uint8

const (
	// SignInNone is a page drawn the same for everyone. It reads nothing an
	// account is needed for, which pw generate checks.
	SignInNone SignIn = iota
	// SignInOptional is a page drawn for both a signed-in and a signed-out
	// caller. A load it marks optional is absent, rather than a failure, when
	// signing in is what it would take to read it.
	SignInOptional
	// SignInRequired is a page drawn only for a signed-in caller. Anyone else
	// is answered 401 with what the page is and a way to sign in.
	SignInRequired
)

// String is the declaration's name, as a route table prints it.
func (s SignIn) String() string {
	switch s {
	case SignInOptional:
		return "optional"
	case SignInRequired:
		return "required"
	}
	return "none"
}

// PageAccess is a page's declaration, written in its page.go as
//
//	var Access = pw.PageAccess{SignIn: pw.SignInRequired, Scope: "account:read", Title: "Your bids"}
//
// and registered by generated code under the route's pattern.
type PageAccess struct {
	// SignIn is what the page asks of the caller's account.
	SignIn SignIn
	// Scope is the scope a SignInRequired page needs a caller's token to
	// hold, as a Tool's Scope.
	Scope string
	// Authorize is a SignInRequired page's own rule, run after the sign-in
	// and scope checks, as a Tool's Authorize.
	Authorize func(context.Context) error
	// Title names a SignInRequired page on the page answering a signed-out
	// caller, so they know what signing in will show them.
	Title string
	// Description says what the page holds, beneath the title.
	Description string
}

// The table is written from generated init and read on every document render,
// as the page action table is.
var pageAccessState struct {
	sync.Mutex
	byPattern atomic.Pointer[map[string]PageAccess]
}

// RegisterPageAccess publishes one route's declaration under its registered
// pattern. A repeated pattern replaces, because regenerating is what produces
// the second call.
func RegisterPageAccess(pattern string, access PageAccess) {
	if pattern == "" {
		return
	}
	pageAccessState.Lock()
	defer pageAccessState.Unlock()
	next := map[string]PageAccess{pattern: access}
	if current := pageAccessState.byPattern.Load(); current != nil {
		for key, value := range *current {
			if key != pattern {
				next[key] = value
			}
		}
	}
	pageAccessState.byPattern.Store(&next)
}

// PageAccessFor is the declaration of the route that matched. A route that
// declared nothing is SignInNone.
func PageAccessFor(pattern string) PageAccess {
	if pattern == "" {
		return PageAccess{}
	}
	table := pageAccessState.byPattern.Load()
	if table == nil {
		return PageAccess{}
	}
	return (*table)[pattern]
}

// ResetPageAccess clears the registry, for a test that publishes its own.
func ResetPageAccess() {
	pageAccessState.Lock()
	defer pageAccessState.Unlock()
	pageAccessState.byPattern.Store(nil)
}

// CheckPage applies a page's declaration before anything on it is loaded. It
// returns the options the render needs, or the problem to answer instead.
//
// path is the request's path and query, which a sign-in link returns to.
func CheckPage(ctx context.Context, pattern, path string) ([]htmlbind.Option, *Problem) {
	access := PageAccessFor(pattern)
	switch access.SignIn {
	case SignInOptional:
		return []htmlbind.Option{htmlbind.WithAbsentLoad(absentWithoutSignIn)}, nil
	case SignInRequired:
		if problem := pageRefusal(ctx, access, path); problem != nil {
			return nil, problem
		}
	}
	return nil, nil
}

// absentWithoutSignIn is the absence rule of a SignInOptional page: a load is
// absent when signing in is what it would take, and fails otherwise.
func absentWithoutSignIn(_ context.Context, _ string, err error) bool {
	_, ok := SignInLifts(err)
	return ok
}

// pageRefusal is the problem a SignInRequired page answers a caller it will
// not draw for, or nil.
func pageRefusal(ctx context.Context, access PageAccess, path string) *Problem {
	var err error
	if IdentityOf(ctx) != IdentityAccount {
		// A pseudonymous Poppy session holds no account, so it is refused
		// like anyone else signed out.
		err = &AuthorizationError{Reason: DenialSignIn, Scope: access.Scope}
	} else if refused := CheckAccess(ctx, access.Scope, access.Authorize); refused != nil {
		err = refused
	}
	if err == nil {
		return nil
	}
	scope, signIn := SignInLifts(err)
	if !signIn {
		var denied *AuthorizationError
		if authorization, ok := err.(*AuthorizationError); ok {
			denied = authorization
		} else {
			denied = &AuthorizationError{Reason: DenialForbidden, Err: err}
		}
		problem := accessProblem(denied)
		return &problem
	}
	problem := Unauthorized(Problem{
		Code:    "sign_in_required",
		Title:   access.Title,
		Message: access.Description,
		Cause:   err,
	})
	if problem.Title == "" {
		problem.Title = http.StatusText(http.StatusUnauthorized)
	}
	problem.SignInURL = SignInURL(path)
	problem.WWWAuthenticate = SignInChallenge(scope)
	return &problem
}

// The two halves of telling a caller how to sign in, installed by whichever
// part of the application owns each: the authentication plugin knows where a
// person signs in, and the MCP endpoint knows the metadata an agent reads.
var (
	signInURL       atomic.Pointer[func(returnPath string) string]
	signInChallenge atomic.Pointer[func(scope string) string]
)

// SetSignInURL installs where a person signs in, as a function of the local
// path to return to afterwards, or removes it with nil.
func SetSignInURL(build func(returnPath string) string) {
	if build == nil {
		signInURL.Store(nil)
		return
	}
	signInURL.Store(&build)
}

// SignInURL is where a person signs in to return to path, or empty where
// nothing installed one.
func SignInURL(path string) string {
	build := signInURL.Load()
	if build == nil {
		return ""
	}
	return (*build)(path)
}

// SetSignInChallenge installs the WWW-Authenticate challenge of a refusal
// signing in would lift, or removes it with nil.
func SetSignInChallenge(build func(scope string) string) {
	if build == nil {
		signInChallenge.Store(nil)
		return
	}
	signInChallenge.Store(&build)
}

// SignInChallenge is the WWW-Authenticate value for a refusal that wants
// scope, or empty where nothing installed one.
func SignInChallenge(scope string) string {
	build := signInChallenge.Load()
	if build == nil {
		return ""
	}
	return (*build)(scope)
}

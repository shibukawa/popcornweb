package pw

import "github.com/shibukawa/popcornweb/pwruntime"

// PageAccess is a page's declaration of who it is drawn for, written in the
// page's page.go as a variable named Access:
//
//	var Access = pw.PageAccess{SignIn: pw.SignInRequired, Scope: "account:read", Title: "Your bids"}
//
// pw generate reads it and registers it under the route, and pw generate and
// pw check hold the page's loads to it. A page with no declaration is
// SignInNone.
type PageAccess = pwruntime.PageAccess

// SignIn is what a page asks of its caller's account.
type SignIn = pwruntime.SignIn

const (
	// SignInNone is a page drawn the same for everyone. It may read nothing
	// that needs an account.
	SignInNone = pwruntime.SignInNone
	// SignInOptional is a page drawn for a signed-in and a signed-out caller
	// alike. What needs an account is read with an optional load,
	// `load name? = ...`, which is absent for a caller who has not signed in.
	SignInOptional = pwruntime.SignInOptional
	// SignInRequired is a page drawn only for a signed-in caller. Anyone else
	// is answered 401 with the page's Title and Description and a link to
	// sign in. The top page may not be one.
	SignInRequired = pwruntime.SignInRequired
)

// Package viewer answers who is asking, for the resources/ and tools/ trees.
//
// Anyone may look at the rooms, signed in or not. Every change is recorded
// against an account, so every Tool declares SignedIn as its Authorize and
// reads the account with Account. The rooms a signed-in person reads are
// marked with whether they host or joined each one, which AccountID supplies,
// and which a signed-out reader sees unmarked.
//
// The pages declare the same split in their page.go: the lobby and a room are
// pw.SignInOptional, and draw a sign-in link where a signed-out visitor would
// otherwise see a form a tool would refuse them.
package viewer

import (
	"context"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// SignedIn refuses an anonymous caller with 401. It is the Authorize of every
// operation, so an anonymous MCP client is not shown them either.
func SignedIn(ctx context.Context) error {
	_, err := Account(ctx)
	return err
}

// Account returns the signed-in account of the request, or 401.
//
// An operation reads it even though its Authorize already ran, because a
// page's live feed calls a Resource's function directly rather than through
// the registry, and the function should not depend on how it was reached.
func Account(ctx context.Context) (auth.SessionData, error) {
	user, ok := auth.User(ctx)
	if !ok || user.AccountID == "" {
		return auth.SessionData{}, pw.Unauthorized()
	}
	return user, nil
}

// AccountID is the signed-in caller's account, or empty for anyone else. A
// Resource anyone may read uses it to mark what is the caller's own.
func AccountID(ctx context.Context) string {
	user, ok := auth.User(ctx)
	if !ok {
		return ""
	}
	return user.AccountID
}

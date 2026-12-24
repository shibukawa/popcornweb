// Package viewer answers who is asking, for the resources/ and tools/ trees.
//
// Every operation in this application acts for a signed-in person: the rooms
// they see are marked with whether they host or joined each one, and every
// change is recorded against their account. So every Resource and Tool
// declares SignedIn as its Authorize, and reads the account with Account.
//
// The browser's sign-in requirement is configuration ([auth]
// protection.include), which sends a visitor to the login before a page runs.
// That covers the page paths only. MCP, GET /_r/ and POST /_tool/ reach the
// same functions without passing a protected path, which is why the operations
// declare the requirement as well.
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

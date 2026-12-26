// Package users holds what every page under /users shares: a directory context,
// which the browser page and the page an MCP App draws both read, unlike the
// root layout, which only the browser draws.
package users

import "context"

// Directory is the state the pages below /users share.
type Directory struct {
	Title string
}

// Context runs before any page below /users renders, and its value is what
// those pages read as context.
func Context(ctx context.Context, route RouteParams) (Directory, error) {
	_ = ctx
	_ = route
	return Directory{Title: "Staff"}, nil
}

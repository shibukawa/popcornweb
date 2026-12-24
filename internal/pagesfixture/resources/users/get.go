// Package users is the fixture's resources/ tree: what a page reads through
// load, and what an MCP client reads as a Resource.
package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// GetInput names one user.
type GetInput struct {
	ID string `input:"id" check:"required"`
}

// User is one user as a page shows it.
type User struct {
	Name string `json:"name"`
}

const GetURI = "users/{id}"

// Get returns one user. The ID "missing" names nobody, so a page that loads
// it answers 404 before writing anything.
func Get(ctx context.Context, in GetInput) (User, error) {
	_ = ctx
	if in.ID == "missing" {
		return User{}, pw.ErrNotFound
	}
	return User{Name: "user " + in.ID}, nil
}

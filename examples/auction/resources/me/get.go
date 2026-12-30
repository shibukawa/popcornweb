// Package me is the signed-in person as a Resource: what the pages show in
// their header, and what an MCP client reads to learn whose account it acts
// for.
package me

import (
	"context"

	"auction/internal/viewer"

	"github.com/shibukawa/popcornweb/pw"
)

// GetInput takes nothing: the account is the caller's own.
type GetInput struct{}

// Viewer is the signed-in account.
type Viewer struct {
	// AccountID identifies the account. It is opaque and stable, and never an
	// email address.
	AccountID string `json:"accountId"`
	// DisplayName is the name other people in a room see.
	DisplayName string `json:"displayName"`
	// Email is the address the identity provider reported, possibly empty.
	Email string `json:"email"`
}

// GetURI is the Resource's address, not a page URL.
const GetURI = "me"

// GetOptions: only a signed-in caller has a "me".
var GetOptions = pw.ResourceOptions{Title: "Signed-in account", Scope: "account:read", PersonalData: true, Authorize: viewer.SignedIn}

// Get returns the signed-in account: its ID, display name and email.
func Get(ctx context.Context, in GetInput) (Viewer, error) {
	_ = in
	user, err := viewer.Account(ctx)
	if err != nil {
		return Viewer{}, err
	}
	name := user.DisplayName
	if name == "" {
		name = user.Subject
	}
	return Viewer{AccountID: user.AccountID, DisplayName: name, Email: user.Email}, nil
}

package handlers

import (
	"context"

	"auction/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
)

// RegisterAccounts installs the account seams. Call it from main before
// pw.Run.
func RegisterAccounts() {
	auth.SetAccountResolver(resolveAccount)
}

// resolveAccount answers with the account behind a verified identity, and is
// where this application provisions accounts.
//
// The framework calls it once per sign-in, after the identity provider
// verified who is signing in and before a session exists. That makes it the
// one place to write the accounts row: every room, participation and bid
// references it, and the tools that write those can rely on it being there.
// Nothing else writes it. A page view or a read is not allowed to, because a
// Resource has no side effects, and a tool that upserted it first would be
// repeating, on every call, what sign-in already did.
//
// The display name and email are refreshed on every sign-in, so a change at
// the identity provider reaches the rooms the next time the person signs in.
//
// The link is the issuer plus the verified claim auth.oidc.identity_claim
// selected, never the email address.
func resolveAccount(ctx context.Context, identity auth.Identity, provision bool) (auth.Account, error) {
	_ = provision // auth.oidc.auto_provision is on: every verified identity gets an account.
	displayName, _ := identity.Claims.String("name")
	if displayName == "" {
		displayName = identity.Key
	}
	email, _ := identity.Claims.String("email")
	account := auth.Account{
		ID:          identity.Issuer + "|" + identity.Key,
		DisplayName: displayName,
		Email:       email,
	}
	if _, err := queries.UpsertAccount(ctx, account.ID, account.DisplayName, account.Email); err != nil {
		return auth.Account{}, err
	}
	return account, nil
}

package pwruntime

import (
	"context"
	"time"
)

// Authentication is the immutable, protocol-neutral authentication result that
// middleware records for downstream handlers and authorization checks. The zero
// value is an explicitly unauthenticated request.
//
// It never carries passwords, token bodies, cookie values, or provider secrets.
type Authentication struct {
	Authenticated bool
	// Subject is the stable local identity identifier.
	Subject string
	// Method is session, oidc, passkey, bearer, or an application-defined name.
	Method string
	// Principal is an optional application-defined typed value. Middleware must
	// freeze or copy mutable claims before installing it.
	Principal any
	// Scope carries optional tenant, role, or permission values. For a bearer
	// token, it is the scopes the token grants.
	Scope []string
	// Audience is a bearer token's verified aud: the resources it was issued
	// for. A resource that checks it refuses a token meant for another
	// service, whatever the deployment's verification settings say. It is
	// empty for a session.
	Audience []string
	// Poppy is the request's verified Personal Agent Protocol session, or
	// nil. It is set beside whatever else authenticated the request.
	Poppy *PoppySession
	// ClientID is the OAuth client a bearer token was issued to (its
	// client_id or azp claim), when the token says.
	ClientID string
	// Pseudonym is a stable identifier of a caller who has not signed in,
	// such as a Personal Agent Protocol session's user. It grants nothing (see
	// IdentityOf).
	Pseudonym       string
	AuthenticatedAt time.Time
	ExpiresAt       time.Time
}

// Authentication reports the verified authentication state of the request. A
// request without authentication middleware reports the unauthenticated zero
// value.
func RequestAuthentication(ctx context.Context) Authentication {
	return resources(ctx).Authentication
}

// WithAuthentication installs the verified authentication result while
// preserving every other runtime resource already present on ctx. Only
// framework authentication middleware calls it.
func WithAuthentication(ctx context.Context, authentication Authentication) context.Context {
	current := derive(ctx)
	current.Authentication = authentication
	return WithResources(ctx, current)
}

// StoreAuthentication is WithAuthentication for a transport that cannot derive.
//
// It is the write half of the pair described on ValueStore: the reader above is
// already portable, because a request value that answers Value from its own
// store reaches this capsule the same way a derived context does. Only the
// installation differs, and this is it.
func StoreAuthentication(store ValueStore, authentication Authentication) {
	current := derive(store)
	current.Authentication = authentication
	StoreResources(store, current)
}

// HoldsScope reports whether the request's caller may use an operation of
// this OAuth scope. It is the one rule every entry applies: MCP tools/call
// and resources/read, GET /_r/, POST /_tool/, and a page's form.
//
// A token delegated to a client holds exactly the scopes it was granted;
// scopes are how a person limits what an agent acting for them may do. A
// person acting through their own session holds every scope, because
// nobody delegated anything. An anonymous caller holds none. An operation
// with no scope is not limited by this.
func HoldsScope(ctx context.Context, scope string) bool {
	if scope == "" {
		return true
	}
	authentication := RequestAuthentication(ctx)
	if !authentication.Authenticated {
		return false
	}
	if authentication.Method != MethodBearer {
		return true
	}
	for _, granted := range authentication.Scope {
		if granted == scope {
			return true
		}
	}
	return false
}

// MethodBearer is the Authentication.Method of a caller authenticated by a
// bearer token.
const MethodBearer = "bearer"

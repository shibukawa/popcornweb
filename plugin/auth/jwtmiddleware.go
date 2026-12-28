package auth

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// authenticateBearer is the ModeJWTOnly counterpart of authenticate.
//
// It mounts no endpoint and establishes no session: a bearer request carries its
// own credential, so there is nothing to correlate across requests and nothing
// to set a cookie for. Every request is authenticated from scratch, which is
// also why revocation exists — there is no session to destroy.
func (rt *runtime) serveBearer(x Exchange, next func()) {
	next, ok := rt.withPoppySession(x, next)
	if !ok {
		return
	}
	identity, relaxed, err := rt.resolveBearer(x)
	switch {
	case errors.Is(err, ErrNoCredential):
		// An anonymous request is not a failure. The guard decides whether this
		// path needed a credential; an unprotected one serves without.
		next()
		return
	case err != nil:
		rt.refuseBearer(x, err)
		return
	}
	if relaxed {
		markDevResponse(x)
	}
	x.RecordAuthentication(pwruntime.Authentication{
		Authenticated:   true,
		Subject:         identity.AccountID,
		Method:          MethodBearer,
		Principal:       identity,
		Scope:           TokenScopes(identity.Identity.Claims),
		ClientID:        tokenClientID(identity.Identity.Claims),
		Audience:        tokenAudience(identity.Identity.Claims),
		AuthenticatedAt: identity.IssuedAt,
		ExpiresAt:       identity.ExpiresAt,
	})
	next()
}

// BearerIdentity is what a handler reads about the caller behind a bearer
// request. It is the verified identity plus the account admission resolved.
//
// It carries no token body: policy:access-token-verification excludes it, and a
// handler that needs to call another service must obtain its own credential
// rather than replay this one.
type BearerIdentity struct {
	// AccountID is the local account the identity resolved to.
	AccountID string
	// Account is the resolver's summary of that account.
	Account Account
	// Identity is the verified external identity, including its claims.
	Identity Identity
	// IssuedAt and ExpiresAt are the verified iat and exp.
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// resolveBearer verifies, admits, and checks revocation, in that order.
//
// The order is the point: nothing reaches an allowlist lookup or a revocation
// store until the signature has proved the issuer minted the token, so an
// unauthenticated caller cannot turn either into a query it controls.
func (rt *runtime) resolveBearer(x Exchange) (BearerIdentity, bool, error) {
	verifier := rt.bearer
	if verifier == nil {
		return BearerIdentity{}, false, ErrInvalidToken
	}
	ctx := x.Context()

	identity, relaxed := verifier.devAdmits(x)
	if !relaxed {
		compact, err := verifier.bearerCredential(x)
		if err != nil {
			return BearerIdentity{}, false, err
		}
		if identity, err = verifier.verify(ctx, compact); err != nil {
			return BearerIdentity{}, false, err
		}
	}

	account, err := admitIdentity(ctx, rt.admissionFor(), rt.allowlist, identity)
	if err != nil {
		return BearerIdentity{}, false, err
	}
	if err := rt.revocations.check(ctx, identity); err != nil {
		if errors.Is(err, ErrRevokedToken) {
			return BearerIdentity{}, false, err
		}
		// The store could not answer. That is an unknown rather than a "not
		// revoked", so the deployment's fail-closed setting decides.
		pwruntime.ReadLogger(ctx).Log(ctx, pwruntime.LevelError, "revocation lookup failed", pwruntime.Err(err))
		if refusal := rt.revocations.onUnavailable(); refusal != nil {
			return BearerIdentity{}, false, refusal
		}
	}
	return BearerIdentity{
		AccountID: account.ID,
		Account:   account,
		Identity:  identity,
		IssuedAt:  identity.IssuedAt,
		ExpiresAt: identity.ExpiresAt,
	}, relaxed, nil
}

// refuseBearer answers one enumeration-safe 401.
//
// Every rejection returns the same status and the same body. A caller learns
// that the credential was not accepted and never which check rejected it,
// because the difference between "wrong audience", "expired", and "revoked" is
// an oracle for probing what this deployment trusts.
func (rt *runtime) refuseBearer(x Exchange, err error) {
	logger(x).Log(x.Context(), pwruntime.LevelInfo, "bearer token refused", pwruntime.Err(err))
	x.SetHeader("Cache-Control", "no-store")
	// RFC 6750 asks a protected resource to name the scheme it accepts. The
	// realm is the audience, which the caller already has to know to have asked
	// for a token, so naming it discloses nothing.
	x.SetHeader("WWW-Authenticate", `Bearer realm="`+rt.bearerRealm()+`", error="invalid_token"`)
	x.Problem(pwruntime.Unauthorized())
}

func (rt *runtime) bearerRealm() string {
	if len(rt.config.JWT.Audience) == 0 {
		return "api"
	}
	// Quoted-string escaping: a realm is a quoted token, and an audience is
	// configuration rather than a constant.
	return quoteHeaderValue(rt.config.JWT.Audience[0])
}

func quoteHeaderValue(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

// TokenScopes reads the scopes an access token grants. RFC 9068 writes them
// as one space-delimited "scope" string. Microsoft Entra writes "scp", as a
// space-delimited string too, and some issuers write it as an array. All
// three are read, so a deployment's authorization does not depend on which
// issuer it picked.
//
// They are recorded on the request's Authentication, which is where
// framework-level authorization (the MCP endpoint's per-operation scopes)
// reads them, so that no handler parses a token again.
func TokenScopes(claims Claims) []string {
	for _, name := range []string{"scope", "scp"} {
		raw, ok := claims.Raw(name)
		if !ok {
			continue
		}
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return strings.Fields(text)
		}
		var list []string
		if json.Unmarshal(raw, &list) == nil {
			var scopes []string
			for _, scope := range list {
				scopes = append(scopes, strings.Fields(scope)...)
			}
			return scopes
		}
	}
	return nil
}

// tokenAudience reads a verified token's aud, a string or an array of
// strings (RFC 7519 section 4.1.3).
func tokenAudience(claims Claims) []string {
	raw, ok := claims.Raw("aud")
	if !ok {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

// tokenClientID is the client an external token was issued to: its client_id
// claim (RFC 9068), or azp.
func tokenClientID(claims Claims) string {
	if id, ok := claims.String("client_id"); ok {
		return id
	}
	id, _ := claims.String("azp")
	return id
}

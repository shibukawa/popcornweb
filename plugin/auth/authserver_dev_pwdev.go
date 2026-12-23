//go:build pwdev

package auth

import (
	"github.com/shibukawa/popcornweb/contrib/jwt"
	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// devClaims reads a token without verifying it, under the same locks as
// auth.jwt's relaxation: a pw dev build (this file), a development
// environment, no auth.server.dev.verify_tokens, and a loopback request. So a
// developer can curl the MCP endpoint with a hand-written token instead of
// walking the authorization flow.
//
// Only verification is skipped: the signature, the issuer, the token type and
// the times. The caller still requires an audience among auth.server.resources
// and still runs the account gate, so the token is shaped like a real one and
// a suspended account is still refused.
func (s *authServer) devClaims(x Exchange, compact string) (jwt.Claims, bool) {
	if s.config.Dev.VerifyTokens || !pwconfig.Development() || !loopbackRequest(x) {
		return jwt.Claims{}, false
	}
	token, err := jwt.Parse(fillEmptySignature(compact), jwt.ParseOptions{})
	if err != nil {
		return jwt.Claims{}, false
	}
	logger(x).Log(x.Context(), pwruntime.LevelWarn,
		"bearer token admitted without verification",
		pwruntime.String("subject", token.Claims.Subject),
		pwruntime.String("build", "pw dev"),
		pwruntime.String("turn_off", "auth.server.dev.verify_tokens = true"))
	return token.Claims, true
}

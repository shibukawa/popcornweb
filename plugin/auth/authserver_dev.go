//go:build !pwdev

package auth

import "github.com/shibukawa/popcornweb/contrib/jwt"

// devClaims is the built-in authorization server's relaxed path. A build
// without pw dev has none, so every token is verified.
func (s *authServer) devClaims(Exchange, string) (jwt.Claims, bool) {
	return jwt.Claims{}, false
}

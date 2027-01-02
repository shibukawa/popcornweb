//go:build pwdev

package auth

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/shibukawa/popcornweb/contrib/jwt"
	"github.com/shibukawa/popcornweb/internal/devidpmount"
	"github.com/shibukawa/popcornweb/pwconfig"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// devRelaxationBuilt reports whether this binary contains the development
// relaxation. See policy:dev-token-relaxation for the four locks; this file is
// present only when the first one is open.
const devRelaxationBuilt = true

// DevUnverifiedHeader marks a response whose request was admitted without
// verification.
//
// A warning in a log is read after the fact by whoever thought to look. This is
// visible to the client that made the call and to every proxy between, which is
// where someone notices that a deployment they believed was verifying is not.
const DevUnverifiedHeader = "X-Pw-Auth-Unverified"

// devRelaxed reports whether this process admits unverified tokens: a pw dev
// build (this file existing), a development environment, and no
// dev.verify_tokens. The fourth lock, a loopback request, is checked per
// request.
//
// The environment lock is an allowlist, as it always was. An unset APP_ENV
// passes, because it resolves to development like everywhere else in the
// framework. Any named environment other than development does not, so a
// pw dev binary that reached a deployment by accident still verifies.
func devRelaxed(config JWTConfig) bool {
	return !config.Dev.VerifyTokens && pwconfig.Development()
}

// devAdmits takes the relaxed path when every remaining lock is open.
//
// It never calls the verifier, and the verifier never gains a branch for
// alg none. That is the point of the separation: an accepted "none" would be a
// hole in the production code path that a configuration mistake could reach,
// and a path behind a build tag is not.
//
// What is relaxed is one switch rather than a menu: signature, issuer,
// audience, token type, times, and the algorithm allowlist all go together,
// because a per-check menu is a thing to get half right. What is not relaxed is
// the identity claim, admission, revocation, and the parser bounds — a
// developer exercises the real organization rule and the real revocation path,
// and a decoder is still a decoder.
func (v *bearerVerifier) devAdmits(x Exchange) (Identity, bool) {
	if !devRelaxed(v.config) {
		return Identity{}, false
	}
	if !loopbackRequest(x) {
		// No opt-out, matching the listen rule of policy:devidp-safety. A device
		// on the network that needs a signed token has requirement:contrib-devidp.
		return Identity{}, false
	}
	compact, err := v.bearerCredential(x)
	if err != nil {
		return Identity{}, false
	}
	// Still a compact JWT with a decodable claim set, and still bounded.
	// Relaxation removes checks; it does not add tolerance for malformed input.
	token, err := jwt.Parse(fillEmptySignature(compact),
		jwt.ParseOptions{MaxTokenBytes: v.config.MaxTokenBytes})
	if err != nil {
		return Identity{}, false
	}
	identity := identityFrom(token.Claims, v.config.IdentityClaim)
	if identity.Key == "" {
		return Identity{}, false
	}
	identity.TokenID = token.Claims.ID
	// A hand-written token usually carries no iat, and the subject form of
	// policy:token-revocation compares against one. Treating a missing iat as
	// now keeps that comparison meaningful rather than skipping it.
	identity.IssuedAt = v.now().UTC()
	if token.Claims.IssuedAt != nil {
		identity.IssuedAt = time.Unix(*token.Claims.IssuedAt, 0).UTC()
	}
	if token.Claims.ExpiresAt != nil {
		identity.ExpiresAt = time.Unix(*token.Claims.ExpiresAt, 0).UTC()
	}
	logger(x).Log(x.Context(), pwruntime.LevelWarn,
		"bearer token admitted without verification",
		pwruntime.String("subject", identity.Key),
		pwruntime.String("build", "pw dev"))
	return identity, true
}

// markDevResponse tells the client that the identity behind this response was
// never verified.
func markDevResponse(x Exchange) {
	x.SetHeader(DevUnverifiedHeader, "true")
}

// fillEmptySignature gives a signature-less token a placeholder signature so
// the ordinary parser will read it.
//
// An alg none token is conventionally written with an empty third segment, and
// jwt.Parse refuses that — correctly, because a token with no signature is not
// one the verifier should ever look at. Rather than weaken the parser or write a
// second one, the relaxed path substitutes a byte the parser accepts and then
// ignores what it decoded to. Nothing about this reaches a build without the tag.
func fillEmptySignature(compact string) string {
	if strings.HasSuffix(compact, ".") && strings.Count(compact, ".") == 2 {
		return compact + "AA"
	}
	return compact
}

// loopbackRequest reports whether the request arrived directly from a loopback
// address.
//
// It reads RemoteAddr only. A forwarded header is a claim made by whoever sent
// the request, and this is the one check where believing that claim would hand
// the relaxation to the network.
//
// RemoteAddr alone is not enough, though, and that is the second half of this.
// Put nginx, Caddy, or `docker run -p` on the same host and every request in the
// world arrives from 127.0.0.1: the address stops describing the client and
// starts describing the proxy, turning a local-only relaxation into an
// internet-facing one without anything in the configuration changing.
//
// Nothing at the network layer distinguishes those two cases, so this uses the
// one artifact a proxy leaves behind: a forwarding header. Their presence is
// read as "something relayed this", never as an address to trust. The direction
// is safe — an attacker who adds one is refused, and an attacker who strips one
// still has to get past a proxy that adds it back.
func loopbackRequest(x Exchange) bool {
	if relayed(x) {
		return false
	}
	host, _, err := net.SplitHostPort(x.RemoteAddress())
	if err != nil {
		host = x.RemoteAddress()
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

// forwardingHeaders are the headers a reverse proxy adds. Any of them means
// RemoteAddr describes a relay rather than the caller.
var forwardingHeaders = []string{
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Proto",
	"X-Real-Ip",
}

func relayed(x Exchange) bool {
	for _, name := range forwardingHeaders {
		if x.Header(name) != "" {
			return true
		}
	}
	return false
}

// devIdPHTTPClient sends the OpenID Connect calls for a development identity
// provider served on the application's origin straight to its loopback
// listener, rather than out through a tunnel and back in. It is nil for any
// other issuer. See internal/devidpmount.
func devIdPHTTPClient(issuer string) *http.Client { return devidpmount.HTTPClient(issuer) }

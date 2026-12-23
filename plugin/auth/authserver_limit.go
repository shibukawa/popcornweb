package auth

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/shibukawa/popcornweb/pwratelimit"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// The authorization server's own rate limits (threat model A8).
//
// The deployment's rate limiter cannot cover these endpoints: it is installed
// below authentication, so it can key on the subject, and this server answers
// its paths in the authentication frame, above it. So the server counts for
// itself, in process, which on N replicas allows N times the limit. That is
// the right precision for what is being limited. Codes, refresh tokens and
// PKCE verifiers are 256-bit random values, and guessing them is not the
// threat. Load is: every anonymous /oauth/authorize makes this server fetch
// a client metadata document from a URL the caller chose.
const (
	serverLimitWindow = time.Minute
	// clientFetchesPerWindow bounds the uncached metadata fetches of the
	// whole process, so many addresses together cannot make it a fetcher of
	// arbitrary URLs either. A cached document costs nothing and is not
	// counted.
	clientFetchesPerWindow = 120
	clientFetchKey         = "authserver:fetch"
)

type serverLimiter struct {
	counter    pwratelimit.Counter
	perAddress int
}

func newServerLimiter(perAddress int) *serverLimiter {
	return &serverLimiter{counter: pwratelimit.NewMemoryCounter(), perAddress: perAddress}
}

// admit counts one request from the caller's address against the server's
// endpoints and reports whether it may proceed. A refusal is written here.
func (l *serverLimiter) admit(x Exchange) bool {
	count, err := l.counter.Increment(x.Context(), "authserver:address:"+callerAddress(x), serverLimitWindow)
	if err != nil || count <= uint64(l.perAddress) {
		// The memory counter does not fail; a counter that did would admit,
		// as the deployment's limiter does, rather than turn into an outage.
		return true
	}
	reset := pwratelimit.WindowReset(time.Now(), serverLimitWindow)
	x.SetHeader("Retry-After", strconv.Itoa(int(time.Until(reset).Seconds())+1))
	x.SetHeader("Cache-Control", "no-store")
	x.Problem(pwruntime.TooManyRequests())
	return false
}

// admitFetch counts one uncached client metadata fetch for the process.
func (l *serverLimiter) admitFetch(ctx context.Context) bool {
	count, err := l.counter.Increment(ctx, clientFetchKey, serverLimitWindow)
	return err != nil || count <= clientFetchesPerWindow
}

// callerAddress is the address the framework resolved for the caller, which
// honors the deployment's trusted proxies, or the connection's peer without
// its port.
func callerAddress(x Exchange) string {
	if address := pwruntime.ReadClientAddress(x.Context()); address != "" {
		return address
	}
	host, _, err := net.SplitHostPort(x.RemoteAddress())
	if err != nil {
		return x.RemoteAddress()
	}
	return host
}

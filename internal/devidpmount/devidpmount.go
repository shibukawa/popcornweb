// Package devidpmount is what pw dev and the application agree on when the
// development identity provider is served on the application's own origin.
//
// pw dev runs the provider on loopback, with its issuer set to the
// application's origin plus Prefix, and injects UpstreamVar naming the
// listener. The application, in the pwdev build mode only, forwards Prefix to
// that listener, and its own OpenID Connect calls to the issuer go straight to
// the listener instead of out through a tunnel and back.
//
// So one origin serves both: a browser that can reach only port 443, as an
// agent's cloud browser often can, signs in without a second port.
package devidpmount

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/shibukawa/popcornweb/pwconfig"
)

// Prefix is where the provider lives on the application's origin, inside the
// framework's reserved /_pw namespace.
const Prefix = "/_pw/idp"

// UpstreamVar names the variable pw dev sets to the provider's loopback
// listener, such as http://127.0.0.1:54321.
const UpstreamVar = "PW_DEV_IDP_UPSTREAM"

// Upstream returns the provider's listener, when pw dev named one and this is
// a development environment. A value that is not an http loopback address is
// ignored, so a stray variable cannot turn the application into a proxy to
// anywhere else.
func Upstream() (*url.URL, bool) {
	if !pwconfig.Development() {
		return nil, false
	}
	return parseUpstream(os.Getenv(UpstreamVar))
}

func parseUpstream(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, false
	}
	address := net.ParseIP(parsed.Hostname())
	if address == nil || !address.IsLoopback() {
		return nil, false
	}
	return &url.URL{Scheme: parsed.Scheme, Host: parsed.Host}, true
}

// Claims reports whether a request path belongs to the provider.
func Claims(path string) bool {
	return path == Prefix || strings.HasPrefix(path, Prefix+"/")
}

// HTTPClient returns a client whose requests to a URL under issuer reach the
// provider's listener directly, or nil when there is no listener or the issuer
// is not on Prefix. A nil client means the caller's default.
func HTTPClient(issuer string) *http.Client {
	upstream, ok := Upstream()
	if !ok {
		return nil
	}
	return clientFor(issuer, upstream)
}

func clientFor(issuer string, upstream *url.URL) *http.Client {
	base, err := url.Parse(strings.TrimSuffix(issuer, "/"))
	if err != nil || base.Path != Prefix {
		return nil
	}
	return &http.Client{Transport: rewrite{base: base, upstream: upstream, next: http.DefaultTransport}}
}

// rewrite sends a request for the issuer's origin and path to the listener,
// keeping the path, and passes every other request through.
type rewrite struct {
	base     *url.URL
	upstream *url.URL
	next     http.RoundTripper
}

func (r rewrite) RoundTrip(request *http.Request) (*http.Response, error) {
	target := request.URL
	if !strings.EqualFold(target.Scheme, r.base.Scheme) || !strings.EqualFold(target.Host, r.base.Host) || !Claims(target.Path) {
		return r.next.RoundTrip(request)
	}
	forwarded := request.Clone(request.Context())
	forwarded.URL.Scheme = r.upstream.Scheme
	forwarded.URL.Host = r.upstream.Host
	forwarded.Host = r.upstream.Host
	return r.next.RoundTrip(forwarded)
}

//go:build pwdev

package pw

import (
	"net/http"
	"net/http/httputil"

	"github.com/shibukawa/popcornweb/internal/devidpmount"
)

// developmentIdentityProvider forwards /_pw/idp to the development identity
// provider pw dev runs on loopback, so a browser signs in on the application's
// own origin. See internal/devidpmount.
//
// It wraps the finished chain, above CSRF and sessions: the provider's login
// form is the provider's, and the application's CSRF token is not in it. It
// exists only in the pwdev build mode, in a development environment, when pw
// dev named a loopback listener.
func developmentIdentityProvider(next http.Handler) http.Handler {
	upstream, ok := devidpmount.Upstream()
	if !ok {
		return next
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(upstream)
			request.Out.URL.Path = request.In.URL.Path
			request.Out.URL.RawPath = request.In.URL.RawPath
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !devidpmount.Claims(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

//go:build pwdev

package pwfast

import (
	"github.com/shibukawa/popcornweb/internal/devidpmount"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// developmentIdentityProvider forwards /_pw/idp to the development identity
// provider pw dev runs on loopback, so a browser signs in on the application's
// own origin. See internal/devidpmount and the net/http transport's twin.
func developmentIdentityProvider(next fasthttp.RequestHandler) fasthttp.RequestHandler {
	upstream, ok := devidpmount.Upstream()
	if !ok {
		return next
	}
	return func(r *fasthttp.RequestCtx) {
		if !devidpmount.Claims(string(r.Path())) {
			next(r)
			return
		}
		request := fasthttp.AcquireRequest()
		defer fasthttp.ReleaseRequest(request)
		r.Request.CopyTo(request)
		request.SetRequestURI(upstream.String() + string(r.RequestURI()))
		request.SetHost(upstream.Host)
		if err := fasthttp.Do(request, &r.Response); err != nil {
			r.Response.Reset()
			r.SetStatusCode(fasthttp.StatusBadGateway)
			r.SetBodyString("pw dev: the development identity provider is not answering\n")
		}
	}
}

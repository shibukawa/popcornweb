package pwfast

import (
	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// serveMCP answers the MCP endpoint over fasthttp. Every decision is
// Endpoint.Serve's, the same call the net/http transport makes, so the two
// answer identically. The body is already bounded by the server's
// MaxRequestBodySize, the deployment's server.max_request_body.
func serveMCP(r *fasthttp.RequestCtx, endpoint *pwmcp.Endpoint) {
	header := func(name string) string { return string(r.Request.Header.Peek(name)) }
	response := endpoint.Serve(r, pwmcp.Request{
		Method: string(r.Method()),
		Header: header,
		Body:   r.PostBody(),
	})
	if response.ContentType != "" {
		r.Response.Header.SetContentType(response.ContentType)
	}
	if response.Allow != "" {
		r.Response.Header.Set("Allow", response.Allow)
	}
	r.SetStatusCode(response.Status)
	if len(response.Body) > 0 {
		r.SetBody(response.Body)
	}
}

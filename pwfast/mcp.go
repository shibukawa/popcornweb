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
	// A page drawn for this call starts from this request's values.
	r.SetUserValue(mcpRequestKey{}, r)
	header := func(name string) string { return string(r.Request.Header.Peek(name)) }
	response := endpoint.Serve(r, pwmcp.Request{
		Method: string(r.Method()),
		Header: header,
		Body:   r.PostBody(),
	})
	writeMCPResponse(r, response)
}

func writeMCPResponse(r *fasthttp.RequestCtx, response pwmcp.Response) {
	if response.ContentType != "" {
		r.Response.Header.SetContentType(response.ContentType)
	}
	if response.Allow != "" {
		r.Response.Header.Set("Allow", response.Allow)
	}
	if response.WWWAuthenticate != "" {
		r.Response.Header.Set("WWW-Authenticate", response.WWWAuthenticate)
		r.Response.Header.Set("Cache-Control", "no-store")
	}
	if response.AllowAnyOrigin {
		r.Response.Header.Set("Access-Control-Allow-Origin", "*")
	}
	if response.CacheControl != "" {
		r.Response.Header.Set("Cache-Control", response.CacheControl)
	}
	if response.RetryAfter != "" {
		r.Response.Header.Set("Retry-After", response.RetryAfter)
	}
	if response.SessionID != "" {
		r.Response.Header.Set(pwmcp.HeaderSessionID, response.SessionID)
	}
	if response.Location != "" {
		r.Response.Header.Set("Location", response.Location)
	}
	r.SetStatusCode(response.Status)
	if len(response.Body) > 0 {
		r.SetBody(response.Body)
	}
}

// MCPMetadata answers the endpoint's RFC 9728 protected-resource metadata. It
// is mounted above the guard, because a client reads it before it holds any
// credential.
func MCPMetadata(endpoint *pwmcp.Endpoint) Middleware {
	return func(next fasthttp.RequestHandler) fasthttp.RequestHandler {
		return func(r *fasthttp.RequestCtx) {
			if !endpoint.IsMetadataPath(string(r.Path())) {
				next(r)
				return
			}
			writeMCPResponse(r, endpoint.ServeMetadata(string(r.Method())))
		}
	}
}

// serveDirect answers the endpoint's direct entries, GET /_r/… and
// POST /_tool/….
func serveDirect(r *fasthttp.RequestCtx, endpoint *pwmcp.Endpoint) {
	header := func(name string) string { return string(r.Request.Header.Peek(name)) }
	var body []byte
	if r.IsPost() {
		if len(r.PostBody()) > pwmcp.MaxBodyBytes {
			r.SetStatusCode(fasthttp.StatusRequestEntityTooLarge)
			return
		}
		body = r.PostBody()
	}
	writeMCPResponse(r, endpoint.ServeDirect(r, pwmcp.DirectRequest{
		Method: string(r.Method()), Path: string(r.Path()), RawQuery: string(r.URI().QueryString()),
		Header: header, Body: body,
	}))
}

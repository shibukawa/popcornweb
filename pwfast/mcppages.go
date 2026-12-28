package pwfast

import (
	"context"
	"errors"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// maxPageRedirects bounds the redirects a page drawn for an MCP App follows, as
// a browser bounds them.
const maxPageRedirects = 5

// mcpRequestKey holds the request an MCP call arrived on, so a page drawn for
// it can carry that request's values: a tool runs under a context derived from
// the request, and a RequestCtx cannot be recovered from one otherwise.
type mcpRequestKey struct{}

// pageRenderer draws a page for an MCP App through next, the handler beneath
// the MCP endpoint, as the net/http transport does. The request carries the
// MCP call's values, the caller's identity among them, and is marked as drawn
// for an app.
func pageRenderer(next fasthttp.RequestHandler, origin string) pwruntime.PageRenderer {
	return func(ctx context.Context, path string) (pwruntime.PageDocument, error) {
		parent, _ := ctx.Value(mcpRequestKey{}).(*fasthttp.RequestCtx)
		for range maxPageRedirects + 1 {
			// Beneath the guard, as on the other transport.
			if pwruntime.PathNeedsSignIn(ctx, path) {
				return pwruntime.PageDocument{Path: path, Status: fasthttp.StatusUnauthorized}, nil
			}
			var request fasthttp.Request
			request.Header.SetMethod(fasthttp.MethodGet)
			request.SetRequestURI(origin + path)
			request.Header.Set("Accept", "text/html")
			page := &fasthttp.RequestCtx{}
			page.Init(&request, nil, nil)
			if parent != nil {
				parent.VisitUserValuesAll(func(key, value any) {
					if _, own := key.(mcpRequestKey); !own {
						page.SetUserValue(key, value)
					}
				})
			}
			pwruntime.StoreSurface(page, pwruntime.SurfaceApp)
			next(page)
			status := page.Response.StatusCode()
			if status >= 300 && status < 400 {
				location := strings.TrimPrefix(string(page.Response.Header.Peek("Location")), origin)
				if !pwruntime.LocalPath(location) {
					return pwruntime.PageDocument{}, errors.New("pwfast: the page " + path + " redirected off this site")
				}
				path = location
				continue
			}
			if !strings.HasPrefix(string(page.Response.Header.ContentType()), "text/html") {
				return pwruntime.PageDocument{}, pwruntime.ErrPageNotFound
			}
			return pwruntime.PageDocument{HTML: string(page.Response.Body()), Path: path, Status: status}, nil
		}
		return pwruntime.PageDocument{}, errors.New("pwfast: the page " + path + " redirected too many times")
	}
}

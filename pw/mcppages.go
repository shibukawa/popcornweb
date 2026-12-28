package pw

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// maxPageRedirects bounds the redirects a page drawn for an MCP App follows, as
// a browser bounds them.
const maxPageRedirects = 5

// pageRenderer draws a page for an MCP App through next, the handler beneath
// the MCP endpoint: the application's own routes, behind the same middleware a
// browser's request has already passed. The request runs under the MCP call's
// context, so the page is drawn for the caller, and it is marked as drawn for
// an app, so its forms carry no CSRF token. A redirect to a path on this site
// is followed, and the page that answers is the one shown.
func pageRenderer(next http.Handler, origin string) pwruntime.PageRenderer {
	return func(ctx context.Context, path string) (pwruntime.PageDocument, error) {
		ctx = pwruntime.WithSurface(ctx, pwruntime.SurfaceApp)
		for range maxPageRedirects + 1 {
			// The guard runs above the MCP endpoint, so this draw is beneath
			// it: a protected path is refused here, as the guard would.
			if pwruntime.PathNeedsSignIn(ctx, path) {
				return pwruntime.PageDocument{Path: path, Status: http.StatusUnauthorized}, nil
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil)
			if err != nil {
				return pwruntime.PageDocument{}, err
			}
			request.RequestURI = path
			request.Header.Set("Accept", "text/html")
			response := &pageRecorder{header: http.Header{}}
			next.ServeHTTP(response, request)
			status := response.status
			if status == 0 {
				status = http.StatusOK
			}
			if status >= 300 && status < 400 {
				location := strings.TrimPrefix(response.header.Get("Location"), origin)
				if !pwruntime.LocalPath(location) {
					return pwruntime.PageDocument{}, errors.New("pw: the page " + path + " redirected off this site")
				}
				path = location
				continue
			}
			if !strings.HasPrefix(response.header.Get("Content-Type"), "text/html") {
				return pwruntime.PageDocument{}, pwruntime.ErrPageNotFound
			}
			return pwruntime.PageDocument{HTML: response.body.String(), Path: path, Status: status}, nil
		}
		return pwruntime.PageDocument{}, errors.New("pw: the page " + path + " redirected too many times")
	}
}

// pageRecorder holds a page drawn in-process. It is not a Flusher, so the page
// is rendered whole rather than streamed: the view swaps in one document.
type pageRecorder struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *pageRecorder) Header() http.Header { return r.header }

func (r *pageRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *pageRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(data)
}

package pwruntime

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	tinybind "github.com/shibukawa/tinybind-go/httpbind"
)

// An MCP App shows the site's own pages. A host draws a view in an iframe and
// reaches the application only through tool calls, so each page is drawn on
// the server, as the whole document a browser would get for its path, and
// handed to the view in a tool result. The page tree is the view; nothing is
// written twice.
//
// Two things here make that work. The page routes say, per path pattern,
// which query inputs the page reads and which operations its forms name, so a
// tool's arguments and result can be turned into a page address, and a view's
// form can reach only what the page's own POST route would. And the renderer,
// which a transport supplies, draws one path through the application's own
// handler, under the caller's context.

// PageRoute is one route of a page tree: its path pattern in net/http
// spelling, the query inputs its page reads, the operations its forms name,
// and the Resources its page template loads, each as its Go function
// qualified by import path (Resource.Callee). Generated code registers them.
type PageRoute struct {
	Path       string
	Query      []string
	Operations []string
	Loads      []string
}

// PageRoutes returns every registered page route, in registration order.
func PageRoutes() []PageRoute {
	pageRoutesMu.Lock()
	defer pageRoutesMu.Unlock()
	return append([]PageRoute(nil), pageRoutes...)
}

var (
	pageRoutesMu sync.Mutex
	pageRoutes   []PageRoute
)

// RegisterPageRoutes adds a page tree's routes. Generated code calls it once
// per tree, at init. A site with several trees matches a path against them in
// the order they registered.
func RegisterPageRoutes(routes []PageRoute) {
	pageRoutesMu.Lock()
	defer pageRoutesMu.Unlock()
	pageRoutes = append(pageRoutes, routes...)
}

// PageRoutesRegistered reports whether any page tree registered its routes.
// Without them, no tool shows a page.
func PageRoutesRegistered() bool {
	pageRoutesMu.Lock()
	defer pageRoutesMu.Unlock()
	return len(pageRoutes) > 0
}

// MatchPageRoute returns the route a path, with an optional query, belongs
// to, matched as the router matches a GET of it.
func MatchPageRoute(path string) (PageRoute, bool) {
	pageRoutesMu.Lock()
	routes := pageRoutes
	pageRoutesMu.Unlock()
	if len(routes) == 0 {
		return PageRoute{}, false
	}
	paths := make([]string, len(routes))
	for i, route := range routes {
		paths[i] = route.Path
	}
	_, index, err := tinybind.FragmentRequest(context.Background(), path, paths)
	if err != nil || index < 0 {
		return PageRoute{}, false
	}
	return routes[index], true
}

// PageDocument is one page drawn for an MCP App: the whole HTML document, the
// path it was drawn for after any redirect the application answered, and the
// status the application answered it with. A status other than 200 is still a
// document, such as the site's own 404 page.
type PageDocument struct {
	HTML   string
	Path   string
	Status int
}

// PageRenderer draws a local path, with an optional query, as the document a
// browser would get for it, under ctx: the caller's identity, configuration
// and everything else the request carried. A transport builds one around the
// handler beneath its MCP endpoint, so the page goes through the same routes,
// layouts and error pages a browser's request does.
type PageRenderer func(ctx context.Context, path string) (PageDocument, error)

// ErrPageNotFound is what a PageRenderer returns for a response that is not a
// page, such as one with no HTML.
var ErrPageNotFound = errors.New("pwruntime: no page answers this path")

// Surface is where a page is shown.
type Surface string

const (
	// SurfaceBrowser is a browser tab, the default.
	SurfaceBrowser Surface = "browser"
	// SurfaceApp is an MCP Apps view inside an AI chat host.
	SurfaceApp Surface = "app"
)

type surfaceKey struct{}

// WithSurface marks a request as drawn for a surface. The page renderer marks
// the requests it makes for an MCP App, so a render knows that its forms are
// sent as tool calls, not posted, and carry no CSRF token.
func WithSurface(ctx context.Context, surface Surface) context.Context {
	return context.WithValue(ctx, surfaceKey{}, surface)
}

// StoreSurface is WithSurface for a transport that cannot derive.
func StoreSurface(store ValueStore, surface Surface) {
	store.SetUserValue(surfaceKey{}, surface)
}

// SurfaceOf returns the surface a request is drawn for: SurfaceBrowser unless
// it was marked.
func SurfaceOf(ctx context.Context) Surface {
	if ctx == nil {
		return SurfaceBrowser
	}
	if surface, ok := ctx.Value(surfaceKey{}).(Surface); ok {
		return surface
	}
	return SurfaceBrowser
}

// PagePath builds a page address: the path, with each name of the route's
// query inputs that values holds added as a query parameter, unless the path
// already carries it. values are looked up in order, so an earlier source
// wins. It is how a tool's arguments and result become the page a person
// would reach by the same names in a browser.
func PagePath(path string, route PageRoute, values ...func(name string) (string, bool)) string {
	if len(route.Query) == 0 {
		return path
	}
	base, rawQuery, _ := strings.Cut(path, "?")
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return path
	}
	added := false
	for _, name := range route.Query {
		if query.Has(name) {
			continue
		}
		for _, lookup := range values {
			if value, ok := lookup(name); ok {
				query.Set(name, value)
				added = true
				break
			}
		}
	}
	if !added {
		return path
	}
	return base + "?" + query.Encode()
}

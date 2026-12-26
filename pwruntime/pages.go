package pwruntime

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/shibukawa/tinybind-go/htmlbind"
	tinybind "github.com/shibukawa/tinybind-go/httpbind"
)

// Pages is how an MCP App reaches the site's page tree. The page tree is the
// view: the page a person opens in a browser is the same page a host shows in
// its iframe, drawn on the server and handed over as HTML.
//
// Generated code registers it. A page drawn for a view has no layouts and no
// document shell, because layouts are a browser's chrome. It does have the
// shared state of its directories' contexts, which both surfaces need.
type Pages struct {
	// Render draws the page at path, which is a local path such as
	// "/rooms/42", as an HTML fragment. It returns ErrPageNotFound when no
	// page answers the path. The page's loads are authorized as a browser
	// render's are, so a caller sees only what it may read.
	Render func(ctx context.Context, path string) (string, error)
	// Operations returns the operation IDs the forms of the page at path name.
	// They are the only operations a view may submit from that page, as they
	// are the only ones its browser POST route dispatches.
	Operations func(path string) []string
}

// ErrPageNotFound is what Pages.Render returns for a path no page answers.
var ErrPageNotFound = errors.New("pwruntime: no page answers this path")

var (
	pagesMu         sync.Mutex
	registeredTrees []Pages
	registeredPages *Pages
)

// RegisterPages installs a page tree for MCP Apps. Generated code calls it
// once per tree, at init. A site with several trees is drawn from the first
// that answers a path, in the order they registered.
func RegisterPages(pages Pages) {
	pagesMu.Lock()
	defer pagesMu.Unlock()
	registeredTrees = append(registeredTrees, pages)
	trees := append([]Pages(nil), registeredTrees...)
	if len(trees) == 1 {
		registeredPages = &trees[0]
		return
	}
	registeredPages = &Pages{
		Render: func(ctx context.Context, path string) (string, error) {
			for _, tree := range trees[:len(trees)-1] {
				if html, err := tree.Render(ctx, path); !errors.Is(err, ErrPageNotFound) {
					return html, err
				}
			}
			return trees[len(trees)-1].Render(ctx, path)
		},
		Operations: func(path string) []string {
			for _, tree := range trees {
				if operations := tree.Operations(path); operations != nil {
					return operations
				}
			}
			return nil
		},
	}
}

// RegisteredPages returns what RegisterPages installed, or nil when the site
// registered none. Without pages, no tool shows a view.
func RegisteredPages() *Pages {
	pagesMu.Lock()
	defer pagesMu.Unlock()
	return registeredPages
}

// PageRoute is one route of a page tree, as FragmentPages matches it: its path
// pattern in net/http spelling, and the operations its forms name.
type PageRoute struct {
	Path       string
	Operations []string
}

// FragmentPages builds a tree's Pages from its generated RenderFragment and its
// routes. A path no route matches is ErrPageNotFound, so the next tree is
// tried; a route that matched and then failed, such as a load that found
// nothing, keeps its own error.
func FragmentPages(render func(ctx context.Context, w io.Writer, path string, options ...htmlbind.Option) error, routes []PageRoute) Pages {
	paths := make([]string, len(routes))
	for i, route := range routes {
		paths[i] = route.Path
	}
	match := func(path string) int {
		_, index, err := tinybind.FragmentRequest(context.Background(), path, paths)
		if err != nil {
			return -1
		}
		return index
	}
	return Pages{
		Render: func(ctx context.Context, path string) (string, error) {
			if match(path) < 0 {
				return "", ErrPageNotFound
			}
			var out strings.Builder
			if err := render(ctx, &out, path); err != nil {
				if errors.Is(err, tinybind.ErrNoFragment) {
					return "", errors.Join(ErrPageNotFound, err)
				}
				return "", err
			}
			return out.String(), nil
		},
		Operations: func(path string) []string {
			if index := match(path); index >= 0 {
				return routes[index].Operations
			}
			return nil
		},
	}
}

// FragmentOptions are the render options of a page drawn for an MCP App: the
// caller's context, which its contexts and loads already ran under, and the
// load hook every render carries. Its forms carry no CSRF token, because they
// are not posted: the view sends them as tool calls, under the host's
// authorization.
func FragmentOptions(ctx context.Context) []htmlbind.Option {
	return AppendCSRFOption([]htmlbind.Option{htmlbind.WithContext(ctx)}, "", true)
}

package pwruntime

import (
	"context"
	"errors"
	"sync/atomic"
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

var registeredPages atomic.Pointer[Pages]

// RegisterPages installs the site's pages for MCP Apps. Generated code calls
// it once, at init. Registering again replaces the earlier one.
func RegisterPages(pages Pages) {
	registeredPages.Store(&pages)
}

// RegisteredPages returns what RegisterPages installed, or nil when the site
// registered none. Without pages, no tool shows a view.
func RegisteredPages() *Pages {
	return registeredPages.Load()
}

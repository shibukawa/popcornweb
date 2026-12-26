// Package pwfastpage is the runtime that generated page tree code calls on the
// second transport.
//
// It is the pwpage counterpart, and exists for the same reason that one does:
// the generation templates name their runtime symbols literally, and Option in
// pwfast already means something else. So the page tree points here, and this
// points at pwfast.
//
// Application code has no reason to import it.
package pwfastpage

import (
	"context"
	"io"

	"github.com/shibukawa/popcornweb/pwfast"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinybind-go/htmlbind"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// Router is what the generated Register installs on. Registration needs one
// method, and pwfast.ServeMux satisfies it.
type Router interface {
	HandleFunc(pattern string, handler func(*fasthttp.RequestCtx))
}

// Wrapper is one ancestor layout of a page, already bound to its arguments.
type Wrapper = pwfast.HTMLWrapper

// Fragment is a page component with its parameters bound.
type Fragment = pwfast.HTMLFragment

// Option tunes one render.
type Option = pwfast.HTMLOption

// Render answers a request with one page, composed inside its ancestor layouts
// and the registered document shell.
//
// The error result is always nil, exactly as the net/http half's is: the pwfast
// response path answers its own failures, having already chosen a status and
// rendered through the same chain, which is more than a caller holding only the
// error could do. The result exists so the generated handler shape is the one
// the emitter produces, and so a future failure this package cannot answer has
// somewhere to go.
func Render(r *fasthttp.RequestCtx, wrappers []Wrapper, leaf Fragment, options ...Option) error {
	pwfast.WriteHTMLPage(r, wrappers, leaf, options...)
	return nil
}

// RenderFragment renders a page alone, with no layout and no document shell,
// for the page tree's generated RenderFragment. ctx is what the route's
// directory contexts returned, and the page's loads run under it.
func RenderFragment(ctx context.Context, w io.Writer, leaf Fragment, options ...Option) error {
	return htmlbind.Render(w, leaf, append(pwruntime.FragmentOptions(ctx), options...)...)
}

// WithContext is the context a page's render runs under: the request value
// itself, or the context the route's directory contexts returned. The
// generated handler passes it, because the request value cannot carry another
// context, and without it the page's loads would run under none.
func WithContext(ctx context.Context) Option {
	return htmlbind.WithContext(ctx)
}

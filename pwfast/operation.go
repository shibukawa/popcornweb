package pwfast

import (
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// DispatchOperations is the net/http half's DispatchOperations for this
// transport: it runs the operation a page's form posted to, through the same
// binder tools/call uses, and redirects back to the page.
func DispatchOperations(r *fasthttp.RequestCtx, operations ...string) {
	if r == nil {
		return
	}
	values := map[string][]string{}
	if form, err := r.MultipartForm(); err == nil && form != nil {
		for name, list := range form.Value {
			values[name] = append(values[name], list...)
		}
	} else {
		r.PostArgs().VisitAll(func(key, value []byte) {
			values[string(key)] = append(values[string(key)], string(value))
		})
	}
	next, err := pwruntime.CallFormOperation(pwruntime.WithFormInquiry(r, string(r.RequestURI())), operations, ActionSelector(r, ActionSelectorField), values)
	if err != nil {
		WriteProblem(r, err)
		return
	}
	if next == "" {
		next = string(r.RequestURI())
	}
	RedirectSeeOther(r, next)
}

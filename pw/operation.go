package pw

import (
	"net/http"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// maxFormBytes bounds a form an operation reads, multipart included.
const maxFormBytes = 1 << 20

// DispatchOperations runs the operation a page's form posted to, on the
// page's own POST route, and applies post-redirect-get.
//
// A form carrying server-action="users.retire" posts here with the operation
// ID in its selector field. operations are the ones this page's forms name,
// and nothing else is reachable from it: a page is not a generic way to call
// every tool. The tool runs exactly as tools/call runs it, through the same
// binder, so a person in a browser and an agent over MCP reach the same code
// with the same arguments.
//
// A person acting through their own session holds every scope: scopes limit
// what a token delegated to a client may do. A bearer caller is held to the
// tool's scope.
//
// On success the page is redirected to itself, which a fetch from the
// browser runtime receives as the navigate directive, as for any action. A
// failure is the tool's own: invalid arguments are 400, a not-found is 404, a
// ToolFailure is 422 with its message.
func DispatchOperations(w http.ResponseWriter, r *http.Request, operations ...string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		err = r.ParseMultipartForm(maxFormBytes)
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		WriteProblem(w, r, BadRequest(Problem{Code: "invalid_form", Message: "the form could not be read"}, err))
		return
	}
	ctx := pwruntime.WithFormInquiry(r.Context(), r.URL.RequestURI())
	next, err := pwruntime.CallFormOperation(ctx, operations, ActionSelector(r, ActionSelectorField), r.PostForm)
	if err != nil {
		WriteProblem(w, r, err)
		return
	}
	if next == "" {
		next = r.URL.RequestURI()
	}
	RedirectSeeOther(w, r, next)
}

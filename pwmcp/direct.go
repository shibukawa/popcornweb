package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The direct HTTP entries beside the MCP endpoint
// (docs/design/mcp-first-architecture.md sections 3.1 and 3.2):
//
//   - GET /_r/<relative URI> reads a Resource as JSON. A Resource's URI is
//     <origin>/_r/<template>, so the URI an MCP client is given is also a URL
//     a script can fetch, and "https://" in a resource URI stays true to what
//     it promises: something the client can retrieve directly.
//   - POST /_tool/<operation ID> calls a Tool with a JSON (or form) body, for
//     a script on the page or any other HTTP client.
//
// Both are the endpoint's own: the same capability table, the same
// authentication and audience rule, the same Origin check, and the same scope
// rule as tools/call and resources/read, so a direct call can do nothing an
// MCP call could not.

// ResourcePathPrefix and ToolPathPrefix are the direct entries' paths.
const (
	ResourcePathPrefix = "/_r/"
	ToolPathPrefix     = "/_tool/"
)

// DirectRequest is one request to a direct entry.
type DirectRequest struct {
	Method string
	// Path is the request path, beginning with one of the prefixes.
	Path string
	// RawQuery is the request's query, without the question mark.
	RawQuery string
	Header   func(name string) string
	Body     []byte
}

// IsDirectPath reports whether path is one of the direct entries.
func IsDirectPath(path string) bool {
	return strings.HasPrefix(path, ResourcePathPrefix) || strings.HasPrefix(path, ToolPathPrefix) || IsInquiryPath(path)
}

// ServeDirect answers a request to a direct entry.
func (e *Endpoint) ServeDirect(ctx context.Context, request DirectRequest) Response {
	// The confirmation page is a page the person opens, not an entry a page
	// calls; its answer checks its own Origin.
	if IsInquiryPath(request.Path) {
		return e.serveInquiry(ctx, request)
	}
	if request.Header != nil {
		if origin := request.Header("Origin"); origin != "" && !sameOrigin(origin, e.origin) {
			return problemResponse(pwruntime.Forbidden(pwruntime.Problem{Code: "cross_origin", Message: "this endpoint answers only the deployment's own pages"}))
		}
	}
	switch {
	case strings.HasPrefix(request.Path, ResourcePathPrefix):
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			return Response{Status: http.StatusMethodNotAllowed, Allow: "GET, HEAD"}
		}
		return e.readDirect(ctx, request)
	case strings.HasPrefix(request.Path, ToolPathPrefix):
		if request.Method != http.MethodPost {
			return Response{Status: http.StatusMethodNotAllowed, Allow: "POST"}
		}
		return e.callDirect(ctx, request)
	}
	return problemResponse(pwruntime.NotFound())
}

// admit applies the endpoint's authentication and audience rule. A public
// Resource is readable without signing in.
func (e *Endpoint) admit(ctx context.Context, public bool) (Response, bool) {
	if e.auth == nil {
		return Response{}, true
	}
	authentication := pwruntime.RequestAuthentication(ctx)
	if !authentication.Authenticated {
		if public || e.auth.anonymous {
			// The operation's own check refuses what needs sign-in.
			return Response{}, true
		}
		return e.auth.challenge(), false
	}
	if !e.auth.admitsAudience(authentication) {
		return e.auth.wrongAudience(), false
	}
	return Response{}, true
}

func (e *Endpoint) readDirect(ctx context.Context, request DirectRequest) Response {
	relative := strings.TrimPrefix(request.Path, ResourcePathPrefix)
	if request.RawQuery != "" {
		relative += "?" + request.RawQuery
	}
	resource, arguments, err := e.set.MatchResource(relative)
	if err != nil {
		return problemResponse(err)
	}
	if refused, ok := e.admit(ctx, resource.Public); !ok {
		return refused
	}
	if err := pwruntime.CheckAccess(ctx, resource.Scope, nil); err != nil {
		return e.refusal(err)
	}
	data, err := resource.Read(ctx, arguments)
	if err != nil {
		return problemResponse(err)
	}
	response := Response{Status: http.StatusOK, ContentType: resource.MimeType, CacheControl: "private, no-cache", Body: data}
	if response.ContentType == "" {
		response.ContentType = "application/json"
	}
	if resource.Public {
		response.CacheControl = "no-cache"
	}
	if request.Method == http.MethodHead {
		response.Body = nil
	}
	return response
}

func (e *Endpoint) callDirect(ctx context.Context, request DirectRequest) Response {
	operation, _ := url.PathUnescape(strings.TrimPrefix(request.Path, ToolPathPrefix))
	tool, ok := e.set.Tool(operation)
	if !ok {
		return problemResponse(pwruntime.NotFound(pwruntime.Problem{Code: "unknown_operation", Message: "no operation is named " + operation}))
	}
	if refused, ok := e.admit(ctx, false); !ok {
		return refused
	}
	if err := pwruntime.CheckAccess(ctx, tool.Scope, nil); err != nil {
		return e.refusal(err)
	}
	arguments, err := directArguments(tool, request)
	if err != nil {
		return problemResponse(err)
	}
	if request.Header != nil {
		if approval, ok := pwruntime.ParseApprovalHeader(request.Header("Poppy-Approval")); ok {
			ctx = pwruntime.WithApproval(ctx, approval)
		}
	}
	// A script cannot answer for the person; a question sends it to the page
	// they answer on, and its next identical call continues.
	ctx = pwruntime.WithInquiry(ctx, pwruntime.InquiryInput{Via: pwruntime.InquiryViaPage})
	outcome, err := pwruntime.RunWithApproval(ctx, tool, arguments, func() (pwruntime.ToolOutcome, error) {
		return tool.Call(ctx, arguments)
	})
	if response, ok := approvalResponse(err); ok {
		return response
	}
	var pending *pwruntime.InquiryPendingError
	if errors.As(err, &pending) {
		return e.inquiryRequired(pending.Inquiry)
	}
	if err != nil {
		return problemResponse(err)
	}
	// The structured result when the tool has one, which is what a script
	// reads; otherwise the summary it wrote for the model.
	body := outcome.Structured
	if len(body) == 0 {
		body, _ = json.Marshal(struct {
			Text string `json:"text"`
		}{outcome.Text})
	}
	return Response{Status: http.StatusOK, ContentType: "application/json", CacheControl: "no-store", Body: body}
}

// directArguments reads a tool's arguments: a JSON object, as tools/call
// carries them, or a form, converted by the tool's input schema as a page's
// form is. An empty body is no arguments.
func directArguments(tool pwruntime.Tool, request DirectRequest) ([]byte, error) {
	contentType := ""
	if request.Header != nil {
		contentType = strings.ToLower(request.Header("Content-Type"))
	}
	switch {
	case len(request.Body) == 0:
		return []byte("{}"), nil
	case strings.HasPrefix(contentType, "application/x-www-form-urlencoded"):
		values, err := url.ParseQuery(string(request.Body))
		if err != nil {
			return nil, pwruntime.BadRequest(pwruntime.Problem{Code: "invalid_form", Message: "the form could not be read"}, err)
		}
		return pwruntime.FormArguments(tool.InputSchema, values)
	case contentType == "" || strings.HasPrefix(contentType, "application/json"):
		var object map[string]json.RawMessage
		if err := json.Unmarshal(request.Body, &object); err != nil {
			return nil, pwruntime.BadRequest(pwruntime.Problem{Code: "invalid_json", Message: "the body must be a JSON object of the operation's arguments"}, err)
		}
		return request.Body, nil
	}
	return nil, pwruntime.Problem{Status: http.StatusUnsupportedMediaType, Title: http.StatusText(http.StatusUnsupportedMediaType),
		Code: "unsupported_media_type", Message: "send application/json or a form"}
}

// refusal answers an access check's refusal, by the mapping every entry
// outside MCP shares: 401 to sign in, 403 insufficient_scope for a token that
// needs more, which a protected endpoint also names in WWW-Authenticate.
func (e *Endpoint) refusal(err error) Response {
	response := problemResponse(err)
	var denied *pwruntime.AuthorizationError
	if errors.As(err, &denied) && e.auth != nil {
		switch denied.Reason {
		case pwruntime.DenialScope:
			response.WWWAuthenticate = insufficientScope(denied.Scope).WWWAuthenticate
		case pwruntime.DenialSignIn:
			response.WWWAuthenticate = e.auth.challengeValue(denied.Scope)
		}
	}
	return response
}

// problemResponse answers an error as application/problem+json, by the same
// mapping a page uses. A server error says no more than that.
func problemResponse(err error) Response {
	problem := pwruntime.MapProblem(err)
	if errors.Is(err, pwruntime.ErrResourceNotFound) {
		problem = pwruntime.NotFound(pwruntime.Problem{Code: "not_found", Message: "no resource has this URI"})
	}
	if problem.Status >= 500 {
		problem = pwruntime.Problem{Status: problem.Status, Title: http.StatusText(problem.Status), Code: "internal", Message: "internal error"}
	}
	return Response{Status: problem.Status, ContentType: "application/problem+json", CacheControl: "no-store",
		Body: pwruntime.AppendProblemJSON(nil, problem)}
}

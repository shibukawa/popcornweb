package pwruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	tinybind "github.com/shibukawa/tinybind-go/httpbind"
)

// FormArguments builds a tool's JSON arguments from the values a form
// submitted, so a page's form and an MCP client's tools/call reach the same
// binder with the same arguments.
//
// Only the input schema's properties are taken: a form also carries the
// action selector, the CSRF token and its submit button, none of which is an
// argument. The schema decides each value's JSON type, exactly as for a
// resource URI's variables. An empty value of a non-string property is left
// out, because an empty number field means "not given" rather than "the
// string ”". A checkbox's "on" is true.
func FormArguments(inputSchema string, values map[string][]string) ([]byte, error) {
	kinds, err := parseObjectSchema(inputSchema)
	if err != nil {
		return nil, fmt.Errorf("pwruntime: tool input schema: %w", err)
	}
	taken := make(map[string][]string, len(values))
	for name, list := range values {
		kind, known := kinds[name]
		if !known {
			continue
		}
		if kind.base == kindBoolean {
			list = checkboxValues(list)
		}
		if kind.base != kindString && kind.base != kindUnknown && allEmpty(list) {
			continue
		}
		taken[name] = list
	}
	return buildArguments(taken, kinds)
}

func checkboxValues(list []string) []string {
	out := make([]string, len(list))
	for i, value := range list {
		if value == "on" {
			value = "true"
		}
		out[i] = value
	}
	return out
}

func allEmpty(list []string) bool {
	for _, value := range list {
		if value != "" {
			return false
		}
	}
	return true
}

// toolProblem maps the errors a tool call returns to a response, for a
// caller that is not MCP: a page's form, or a fetch.
func toolProblem(err error) (Problem, bool) {
	var argument *ArgumentError
	var authorization *AuthorizationError
	var approval *ApprovalRequiredError
	var extension *ExtensionRequiredError
	switch {
	case errors.As(err, &authorization):
		return accessProblem(authorization), true
	case errors.As(err, &argument):
		problem := Problem{Status: http.StatusBadRequest, Title: http.StatusText(http.StatusBadRequest),
			Code: "invalid_arguments", Message: argument.Err.Error(), Cause: err}
		// The binder says which input was wrong and why; keep that rather
		// than only its summary.
		if mapped, ok := tinybind.AsHTTPError(argument.Err); ok {
			problem.Fields = append([]FieldError(nil), mapped.Fields...)
			if mapped.Problem.Message != "" {
				problem.Message = mapped.Problem.Message
			}
		}
		return problem, true
	case errors.As(err, &approval):
		// A joined browser is refused with where its agent finds the
		// operation; the person approves it there, never on this page.
		return Problem{Status: http.StatusForbidden, Title: http.StatusText(http.StatusForbidden), Code: "approval_required",
			Message:        "This action is waiting for your approval in your personal agent. Approve it there, then try again.",
			PoppyOperation: approval.PoppyOperationHeader(), Cause: err}, true
	case errors.As(err, &extension):
		return Problem{Status: http.StatusForbidden, Title: http.StatusText(http.StatusForbidden), Code: "extension_required",
			Message: "This action needs your personal agent's approval, which it did not offer to ask for.", Cause: err}, true
	case errors.Is(err, ErrOperationInProgress):
		return Problem{Status: http.StatusServiceUnavailable, Title: http.StatusText(http.StatusServiceUnavailable),
			Code: "operation_in_progress", Message: "This action is being performed. Try again in a moment.",
			RetryAfter: time.Second, Cause: err}, true
	case errors.Is(err, ErrResourceNotFound):
		return Problem{Status: http.StatusNotFound, Title: http.StatusText(http.StatusNotFound),
			Code: "not_found", Cause: err}, true
	}
	if message, ok := ToolFailureMessage(err); ok {
		return Problem{Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity),
			Code: "tool_failed", Message: message, Cause: err}, true
	}
	return Problem{}, false
}

// CallFormOperation runs the operation a page's form posted, for either
// transport. operations are the ones the page's forms name; nothing else is
// reachable from a page. A person acting through their own session holds every
// scope, because scopes limit what a token delegated to a client may do; a
// bearer caller is held to the tool's. The returned error is a Problem, or one
// MapProblem maps.
func CallFormOperation(ctx context.Context, operations []string, operation string, values map[string][]string) (string, error) {
	return DefaultCapabilities.CallFormOperation(ctx, operations, operation, values)
}

// CallFormOperation is the package function's work, against this set.
func (s *CapabilitySet) CallFormOperation(ctx context.Context, operations []string, operation string, values map[string][]string) (string, error) {
	if !slices.Contains(operations, operation) {
		return "", BadRequest(Problem{Code: "unknown_action", Message: "no operation on this page matches the submitted selector"})
	}
	tool, ok := s.Tool(operation)
	if !ok {
		return "", NotFound(Problem{Code: "unknown_operation", Message: "the operation " + operation + " is not registered"})
	}
	if err := CheckAccess(ctx, tool.Scope, nil); err != nil {
		return "", err
	}
	arguments, err := FormArguments(tool.InputSchema, values)
	if err != nil {
		return "", err
	}
	// A browser an agent joined to a Personal Agent Protocol session asks
	// for approval as the agent itself would.
	outcome, err := RunWithApproval(ctx, tool, arguments, func() (ToolOutcome, error) { return tool.Call(ctx, arguments) })
	// A question sends the browser to the page it is answered on, which
	// performs the operation and returns to this page.
	var pending *InquiryPendingError
	if errors.As(err, &pending) && pending.Inquiry.ID != "" && inquiryReturn(ctx) != "" {
		return InquiryPath + pending.Inquiry.ID, nil
	}
	if err != nil {
		return "", err
	}
	if outcome.Next != "" && !LocalPath(outcome.Next) {
		return "", InternalServerError(errors.New("pwruntime: " + operation + " named a next location that is not a local path: " + outcome.Next))
	}
	return outcome.Next, nil
}

// LocalPath reports whether a location is a path on this site: it begins with
// one slash, names no scheme or host, and carries no backslash, which some
// browsers read as a slash.
func LocalPath(location string) bool {
	if !strings.HasPrefix(location, "/") || strings.HasPrefix(location, "//") || strings.ContainsAny(location, "\\\x00") {
		return false
	}
	parsed, err := url.Parse(location)
	return err == nil && parsed.Scheme == "" && parsed.Host == ""
}

// CallerFacingProblem reports a problem whose message an operation wrote for
// its caller, which an error page may show outside development: a
// ToolFailure's, invalid arguments, which say which input was wrong, and a
// refusal that tells a person to approve the action in their agent, and a
// page's own account of itself to a caller it asks to sign in.
func CallerFacingProblem(problem Problem) bool {
	switch problem.Code {
	case "tool_failed", "invalid_arguments", "approval_required", "extension_required", "sign_in_required":
		return true
	}
	return false
}

package pwruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	switch {
	case errors.As(err, &authorization):
		var problem Problem
		if errors.As(authorization.Err, &problem) && problem.Status != 0 {
			return problem, true
		}
		return Problem{Status: http.StatusForbidden, Title: http.StatusText(http.StatusForbidden),
			Code: "forbidden", Cause: err}, true
	case errors.As(err, &argument):
		return Problem{Status: http.StatusBadRequest, Title: http.StatusText(http.StatusBadRequest),
			Code: "invalid_arguments", Message: argument.Err.Error(), Cause: err}, true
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
func CallFormOperation(ctx context.Context, operations []string, operation string, values map[string][]string) error {
	if !slices.Contains(operations, operation) {
		return BadRequest(Problem{Code: "unknown_action", Message: "no operation on this page matches the submitted selector"})
	}
	tool, ok := DefaultCapabilities.Tool(operation)
	if !ok {
		return NotFound(Problem{Code: "unknown_operation", Message: "the operation " + operation + " is not registered"})
	}
	authentication := RequestAuthentication(ctx)
	if tool.Scope != "" && authentication.Method == "bearer" && !slices.Contains(authentication.Scope, tool.Scope) {
		return Forbidden(Problem{Code: "insufficient_scope", Message: "the token lacks the scope " + tool.Scope})
	}
	arguments, err := FormArguments(tool.InputSchema, values)
	if err != nil {
		return err
	}
	_, err = tool.Call(ctx, arguments)
	return err
}

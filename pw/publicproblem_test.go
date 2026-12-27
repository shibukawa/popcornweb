package pw

import (
	"testing"

	"github.com/shibukawa/popcornweb/pwconfig"
)

// Outside development an error page gets the status and the title, except
// what an operation wrote for its caller: a ToolFailure's message and the
// binder's account of which input was wrong.
func TestPublicProblemKeepsWhatAnOperationWroteForItsCaller(t *testing.T) {
	t.Setenv(pwconfig.EnvVar, pwconfig.EnvProduction)
	failed := publicProblem(Problem{Status: 422, Title: "Unprocessable Content", Code: "tool_failed", Message: "user 2 is already retired"})
	if failed.Message != "user 2 is already retired" {
		t.Errorf("a ToolFailure's message was dropped: %+v", failed)
	}
	invalid := publicProblem(Problem{Status: 400, Title: "Bad Request", Code: "invalid_arguments", Message: "Validation failed",
		Fields: []FieldError{{Field: "reason", Message: "required"}}})
	if len(invalid.Fields) != 1 {
		t.Errorf("the field errors were dropped: %+v", invalid)
	}
	other := publicProblem(Problem{Status: 403, Title: "Forbidden", Code: "admins_only", Message: "internal role table says no"})
	if other.Message != "" || other.Code != "" {
		t.Errorf("an operator's detail reached the page: %+v", other)
	}
}

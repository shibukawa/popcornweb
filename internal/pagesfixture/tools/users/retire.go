// Package users is the fixture's tools/ tree: what a page's form posts to,
// and what an MCP client calls as a Tool.
package users

import (
	"context"

	"github.com/shibukawa/popcornweb/internal/pagesfixture/audit"
	"github.com/shibukawa/popcornweb/pw"
)

// RetireInput is what Retire takes.
type RetireInput struct {
	ID     string `input:"id" check:"required"`
	Reason string `input:"reason" check:"required"`
}

// Retired reports the retirement.
type Retired struct {
	ID string `json:"id"`
}

// Retire marks a user as retired. The ID "busy" is refused with a message the
// caller may see.
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[Retired], error) {
	_ = ctx
	if in.ID == "busy" {
		return pw.ToolResult[Retired]{}, pw.ToolFailure("user busy cannot be retired now")
	}
	audit.Record("retired " + in.ID + ": " + in.Reason)
	result := pw.ToolResult[Retired]{Structured: Retired{ID: in.ID}, Text: "retired " + in.ID}
	// A person retiring a user to make room for another goes to the home
	// page afterwards, rather than back to the retired user's page.
	if in.Reason == "replaced" {
		result.Next = "/"
	}
	return result, nil
}

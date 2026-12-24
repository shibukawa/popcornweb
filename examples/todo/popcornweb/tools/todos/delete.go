package todos

import (
	"context"
	"strconv"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// DeleteInput names the item to remove.
type DeleteInput struct {
	// The item's id, as todos.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// DeleteOptions leaves Effect at its destructive default, so a host asks a
// person before an agent deletes anything.
var DeleteOptions = pw.ToolOptions{Title: "Delete a todo", Idempotent: true, ClosedWorld: true}

// Delete removes one todo item for good, and returns the item it removed.
func Delete(ctx context.Context, in DeleteInput) (pw.ToolResult[Todo], error) {
	row, err := queries.DeleteTodo(ctx, in.ID)
	if err != nil {
		return pw.ToolResult[Todo]{}, err
	}
	if row == nil {
		return pw.ToolResult[Todo]{}, pw.ToolFailure(missing(in.ID))
	}
	return pw.ToolResult[Todo]{Structured: fromRow(*row), Text: "Deleted todo " + strconv.Itoa(row.Id) + "."}, nil
}

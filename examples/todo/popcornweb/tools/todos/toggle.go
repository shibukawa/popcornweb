package todos

import (
	"context"
	"strconv"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// ToggleInput names the item to flip.
type ToggleInput struct {
	// The item's id, as todos.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// ToggleOptions: a toggle overwrites only the flag and a second toggle undoes
// it, so it is not destructive. It is not idempotent either.
var ToggleOptions = pw.ToolOptions{Title: "Toggle a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Toggle flips one todo item between open and done, and returns it.
func Toggle(ctx context.Context, in ToggleInput) (pw.ToolResult[Todo], error) {
	row, err := queries.ToggleTodo(ctx, in.ID)
	if err != nil {
		return pw.ToolResult[Todo]{}, err
	}
	if row == nil {
		return pw.ToolResult[Todo]{}, pw.ToolFailure(missing(in.ID))
	}
	state := "open"
	if row.Done {
		state = "done"
	}
	return pw.ToolResult[Todo]{Structured: fromRow(*row), Text: "Todo " + strconv.Itoa(row.Id) + " is " + state + "."}, nil
}

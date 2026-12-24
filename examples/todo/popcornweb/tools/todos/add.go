package todos

import (
	"context"
	"strconv"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// The generated binder checks `required` and `maxlen` on every surface, the
// page's form and tools/call alike, so Add never sees an empty title.

// AddInput is the item to add.
type AddInput struct {
	// The text of the new item.
	Title string `input:"title" check:"required,maxlen=200"`
}

// AddOptions: adding loses nothing and touches nothing outside the app.
var AddOptions = pw.ToolOptions{Title: "Add a todo", Effect: pw.EffectAdditive, ClosedWorld: true}

// Add appends a new, open item to the todo list and returns it.
func Add(ctx context.Context, in AddInput) (pw.ToolResult[Todo], error) {
	row, err := queries.CreateTodo(ctx, in.Title)
	if err != nil {
		return pw.ToolResult[Todo]{}, err
	}
	return pw.ToolResult[Todo]{Structured: fromRow(row), Text: "Added todo " + strconv.Itoa(row.Id) + "."}, nil
}

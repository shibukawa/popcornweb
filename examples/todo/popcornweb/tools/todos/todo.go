// Package todos is the application's tools/ tree for the todo list: what the
// page's forms post to, and what an MCP client calls as a Tool.
//
// Each of add.go, toggle.go and delete.go exports one function named after
// the file, which is the tool todos.add, todos.toggle or todos.delete. This
// file exports no function, so it publishes nothing.
//
// Doc comments in this tree are what a model reads: a function's is the tool's
// description, and a type's and a field's are their schema descriptions.
package todos

import (
	"strconv"

	"todo-popcornweb/queries"
)

// Todo is one item as a tool reports it after the change.
type Todo struct {
	// ID identifies the item.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

func fromRow(row queries.Todo) Todo {
	return Todo{ID: row.Id, Title: row.Title, Done: row.Done}
}

// missing is the failure a caller reads when the item it named is not there:
// a model can act on it, and a person sees it on the page.
func missing(id int) string {
	return "there is no todo item " + strconv.Itoa(id)
}

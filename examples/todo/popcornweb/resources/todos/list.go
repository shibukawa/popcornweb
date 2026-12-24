// Package todos is the application's resources/ tree for the todo list: what
// the page reads through load, and what an MCP client reads as a Resource.
//
// A file here exports one function, named after the file, so list.go is the
// Resource todos.list and nothing else in the package is published.
package todos

import (
	"context"

	"todo-popcornweb/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// Doc comments in this tree are what a model reads: a function's is its
// description, and a type's and a field's are their schema descriptions.
// Notes for whoever maintains the code go in comments like this one, which
// are not attached to a declaration.

// ListInput takes nothing: List always returns the whole list.
type ListInput struct{}

// TodoList is every item, and how many there are.
type TodoList struct {
	// Todos is every item, oldest first.
	Todos []Todo `json:"todos"`
	// Count is the number of items.
	Count int `json:"count"`
}

// Todo is one item of the list.
type Todo struct {
	// ID identifies the item to todos.toggle and todos.delete.
	ID int `json:"id"`
	// Title is the text of the item.
	Title string `json:"title"`
	// Done is true once the item is completed.
	Done bool `json:"done"`
}

// ListURI is the Resource's address. It is not a page URL: the page at / reads
// this through load, and an MCP client reads it as todos.
const ListURI = "todos"

// ListOptions names the Resource for a client's picker.
var ListOptions = pw.ResourceOptions{Title: "Todo list"}

// List returns every todo item, oldest first, with whether each is done.
func List(ctx context.Context, in ListInput) (TodoList, error) {
	_ = in
	// The query's Todo and this one are distinct types on purpose: the
	// query's belongs to the queries package, and this one is the shape
	// published to pages and MCP clients. Copying between them is the seam
	// where a column that changed shape stops the build.
	list := TodoList{Todos: make([]Todo, 0, 32)}
	for row, err := range queries.ListTodos(ctx) {
		if err != nil {
			return TodoList{}, err
		}
		list.Todos = append(list.Todos, Todo{ID: row.Id, Title: row.Title, Done: row.Done})
	}
	list.Count = len(list.Todos)
	return list, nil
}

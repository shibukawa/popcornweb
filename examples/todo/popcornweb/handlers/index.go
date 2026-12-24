// Package handlers holds the one route that is not a page: the JSON list the
// benchmark compares against stdhttp's GET /api/todos.
//
// It is not a second implementation. It reads the Resource todos.list, the
// same function the page loads and MCP clients read, and only encodes the
// result in the body stdhttp answers with. It goes away once the framework
// serves every Resource as JSON at GET /_r/…, as the design gives it.
package handlers

import (
	"net/http"

	"todo-popcornweb/resources/todos"

	"github.com/shibukawa/popcornweb/pw"
)

var mux = pw.NewServeMux()

func init() {
	mux.HandleFunc("GET /api/todos", apiList)
}

// Handlers returns the mux; main registers the page tree on it as well.
func Handlers() *pw.ServeMux { return mux }

// todoListResponse is the JSON body of GET /api/todos, the shape stdhttp
// answers with.
type todoListResponse struct {
	Todos []apiTodo `json:"todos"`
}

type apiTodo struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// apiList returns the todo list as JSON.
func apiList(w http.ResponseWriter, r *http.Request) {
	list, err := todos.List(r.Context(), todos.ListInput{})
	if err != nil {
		pw.WriteProblem(w, r, pw.InternalServerError(err))
		return
	}
	body := todoListResponse{Todos: make([]apiTodo, 0, len(list.Todos))}
	for _, todo := range list.Todos {
		body.Todos = append(body.Todos, apiTodo{ID: todo.ID, Title: todo.Title, Done: todo.Done})
	}
	pw.WriteAPI(w, r, body)
}

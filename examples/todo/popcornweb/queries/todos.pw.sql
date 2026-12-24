package queries

// The four statements the application runs. Each becomes a Go function whose
// arguments and result type come from the statement itself, so a column
// renamed in a migration stops the build rather than a request.
//
// The resources/ tree reads through ListTodos and the tools/ tree changes the
// table through the other three. The writes return the row they touched, so a
// tool can tell its caller what the item looks like now, and an UPDATE that
// matched nothing is told apart from one that did.

type Todo {
  id: int
  title: string
  done: bool
}

export statement ListTodos(): sql.many<Todo> {
SELECT id, title, done FROM todos ORDER BY id
}

export statement CreateTodo(title: string): sql.one<Todo> {
INSERT INTO todos (title) VALUES ({title}) RETURNING id, title, done
}

export statement ToggleTodo(id: int): sql.optional<Todo> {
UPDATE todos SET done = NOT done WHERE id = {id} RETURNING id, title, done
}

export statement DeleteTodo(id: int): sql.optional<Todo> {
DELETE FROM todos WHERE id = {id} RETURNING id, title, done
}

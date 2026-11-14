package main

import (
	"fmt"
	"log"
	"net/http"
)

func main() {
	// main Link
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "Hello dashboard")
	})

	// list&create todo
	http.HandleFunc("GET /api/todos", listTodos)
	http.HandleFunc("POST /api/todos", createTodo)
	http.HandleFunc("PATCH /api/todos/{id}", updateTodo)
	http.HandleFunc("DELETE /api/todos/{id}", deleteTodo)

	// DeepSeek via Deploy
	http.HandleFunc("POST /api/chat", chat)

	// wait for response
	log.Fatal(http.ListenAndServe("100.88.225.5:8090", nil))
}

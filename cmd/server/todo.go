package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"dashboard/internal/shared"
)

const maxTodoBody = 1 << 20

type Todo struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

func (s *server) listTodos(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, title, done FROM todos WHERE user_id = ? ORDER BY id`, uid)
	if err != nil {
		shared.InternalError(w, "list todos", err)
		return
	}
	defer rows.Close()

	out := []Todo{}
	for rows.Next() {
		var t Todo
		if err := rows.Scan(&t.ID, &t.Title, &t.Done); err != nil {
			shared.InternalError(w, "scan todo", err)
			return
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list todos", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

func (s *server) createTodo(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Title string `json:"title"`
		Done  bool   `json:"done"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTodoBody)).Decode(&in); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.Title) == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}

	res, err := s.db.ExecContext(r.Context(), `INSERT INTO todos (title, done, user_id) VALUES (?, ?, ?)`, in.Title, in.Done, uid)
	if err != nil {
		shared.InternalError(w, "create todo", err)
		return
	}
	id, err := res.LastInsertId()
	if err != nil {
		shared.InternalError(w, "create todo", err)
		return
	}
	shared.WriteJSON(w, http.StatusCreated, Todo{ID: id, Title: in.Title, Done: in.Done})
}

func (s *server) updateTodo(w http.ResponseWriter, r *http.Request, uid int64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	var in struct {
		Title *string `json:"title"`
		Done  *bool   `json:"done"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTodoBody)).Decode(&in); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		http.Error(w, "title must not be empty", http.StatusBadRequest)
		return
	}

	var t Todo
	err = s.db.QueryRowContext(r.Context(),
		`UPDATE todos SET title = COALESCE(?, title), done = COALESCE(?, done)
		 WHERE id = ? AND user_id = ? RETURNING id, title, done`,
		in.Title, in.Done, id, uid).Scan(&t.ID, &t.Title, &t.Done)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	if err != nil {
		shared.InternalError(w, "update todo", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, t)
}

func (s *server) deleteTodo(w http.ResponseWriter, r *http.Request, uid int64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	res, err := s.db.ExecContext(r.Context(), `DELETE FROM todos WHERE id = ? AND user_id = ?`, id, uid)
	if err != nil {
		shared.InternalError(w, "delete todo", err)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		shared.InternalError(w, "delete todo", err)
		return
	}
	if n == 0 {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

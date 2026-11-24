package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const maxMemoBody = 1 << 20

type MemoSection struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Body      string `json:"body"`
	Position  int    `json:"position"`
	UpdatedAt string `json:"updatedAt"`
}

func millisToRFC3339(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// memoQuerier is satisfied by *sql.DB and *sql.Tx.
type memoQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getMemo(ctx context.Context, q memoQuerier, uid, id int64) (MemoSection, error) {
	var m MemoSection
	var ms int64
	err := q.QueryRowContext(ctx,
		`SELECT id, name, body, position, updated_at FROM memo_sections WHERE id = ? AND user_id = ?`, id, uid).
		Scan(&m.ID, &m.Name, &m.Body, &m.Position, &ms)
	m.UpdatedAt = millisToRFC3339(ms)
	return m, err
}

func (s *server) listMemoSections(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, name, body, position, updated_at FROM memo_sections WHERE user_id = ? ORDER BY position, id`, uid)
	if err != nil {
		shared.InternalError(w, "list memo sections", err)
		return
	}
	defer rows.Close()

	out := []MemoSection{}
	for rows.Next() {
		var m MemoSection
		var ms int64
		if err := rows.Scan(&m.ID, &m.Name, &m.Body, &m.Position, &ms); err != nil {
			shared.InternalError(w, "scan memo section", err)
			return
		}
		m.UpdatedAt = millisToRFC3339(ms)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list memo sections", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

func (s *server) createMemoSection(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMemoBody)).Decode(&in); err != nil ||
		strings.TrimSpace(in.Name) == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "create memo section", err)
		return
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(r.Context(),
		`INSERT INTO memo_sections (name, body, position, updated_at, user_id)
		 VALUES (?, '', (SELECT COUNT(*) FROM memo_sections WHERE user_id = ?), ?, ?)`, in.Name, uid, shared.NowMillis(), uid)
	if err != nil {
		shared.InternalError(w, "create memo section", err)
		return
	}
	id, err := res.LastInsertId()
	if err != nil {
		shared.InternalError(w, "create memo section", err)
		return
	}
	m, err := getMemo(r.Context(), tx, uid, id)
	if err != nil {
		shared.InternalError(w, "create memo section", err)
		return
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "create memo section", err)
		return
	}
	shared.WriteJSON(w, http.StatusCreated, m)
}

// updateMemoSection applies name/body/position in one transaction. A position
// moves the section within the list and renumbers every section from 0.
func (s *server) updateMemoSection(w http.ResponseWriter, r *http.Request, uid int64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var in struct {
		Name     *string `json:"name"`
		Body     *string `json:"body"`
		Position *int    `json:"position"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMemoBody)).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		http.Error(w, "name must not be empty", http.StatusBadRequest)
		return
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "update memo section", err)
		return
	}
	defer tx.Rollback()

	if _, err := getMemo(r.Context(), tx, uid, id); errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "memo section not found", http.StatusNotFound)
		return
	} else if err != nil {
		shared.InternalError(w, "update memo section", err)
		return
	}

	if in.Name != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE memo_sections SET name = ? WHERE id = ? AND user_id = ?`, *in.Name, id, uid); err != nil {
			shared.InternalError(w, "update memo section", err)
			return
		}
	}
	if in.Body != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE memo_sections SET body = ? WHERE id = ? AND user_id = ?`, *in.Body, id, uid); err != nil {
			shared.InternalError(w, "update memo section", err)
			return
		}
	}
	if in.Position != nil {
		ids, err := memoOrder(r.Context(), tx, uid)
		if err != nil {
			shared.InternalError(w, "update memo section", err)
			return
		}
		if *in.Position < 0 || *in.Position >= len(ids) {
			http.Error(w, "position out of range", http.StatusBadRequest)
			return
		}
		rest := make([]int64, 0, len(ids))
		for _, x := range ids {
			if x != id {
				rest = append(rest, x)
			}
		}
		ordered := append(rest[:*in.Position:*in.Position], append([]int64{id}, rest[*in.Position:]...)...)
		for i, x := range ordered {
			if _, err := tx.ExecContext(r.Context(), `UPDATE memo_sections SET position = ? WHERE id = ? AND user_id = ?`, i, x, uid); err != nil {
				shared.InternalError(w, "update memo section", err)
				return
			}
		}
	}
	if _, err := tx.ExecContext(r.Context(), `UPDATE memo_sections SET updated_at = ? WHERE id = ? AND user_id = ?`, shared.NowMillis(), id, uid); err != nil {
		shared.InternalError(w, "update memo section", err)
		return
	}
	m, err := getMemo(r.Context(), tx, uid, id)
	if err != nil {
		shared.InternalError(w, "update memo section", err)
		return
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "update memo section", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, m)
}

func memoOrder(ctx context.Context, tx *sql.Tx, uid int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM memo_sections WHERE user_id = ? ORDER BY position, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *server) deleteMemoSection(w http.ResponseWriter, r *http.Request, uid int64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "delete memo section", err)
		return
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(r.Context(), `DELETE FROM memo_sections WHERE id = ? AND user_id = ?`, id, uid)
	if err != nil {
		shared.InternalError(w, "delete memo section", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "memo section not found", http.StatusNotFound)
		return
	}
	ids, err := memoOrder(r.Context(), tx, uid)
	if err != nil {
		shared.InternalError(w, "delete memo section", err)
		return
	}
	for i, x := range ids {
		if _, err := tx.ExecContext(r.Context(), `UPDATE memo_sections SET position = ? WHERE id = ? AND user_id = ?`, i, x, uid); err != nil {
			shared.InternalError(w, "delete memo section", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "delete memo section", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
)

const maxLayoutBody = 1 << 20

type layoutWidget struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

type layoutItem struct {
	I string   `json:"i"`
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
	W *float64 `json:"w"`
	H *float64 `json:"h"`
}

type layoutDoc struct {
	Version *int                    `json:"version"`
	Widgets *[]layoutWidget         `json:"widgets"`
	Layouts map[string][]layoutItem `json:"layouts"`
}

func isInt(f float64) bool { return f == math.Trunc(f) && !math.IsInf(f, 0) }

// validLayout checks the common document shape only; widget config is opaque.
func validLayout(d layoutDoc) bool {
	if d.Version == nil || *d.Version != 1 || d.Widgets == nil || d.Layouts == nil {
		return false
	}
	ids := map[string]bool{}
	for _, wd := range *d.Widgets {
		if wd.ID == "" || wd.Type == "" || wd.Config == nil || ids[wd.ID] {
			return false
		}
		ids[wd.ID] = true
	}
	for _, items := range d.Layouts {
		if items == nil {
			return false
		}
		seen := map[string]bool{}
		for _, it := range items {
			if !ids[it.I] || seen[it.I] || it.X == nil || it.Y == nil || it.W == nil || it.H == nil {
				return false
			}
			seen[it.I] = true
			if !isInt(*it.X) || !isInt(*it.Y) || !isInt(*it.W) || !isInt(*it.H) ||
				*it.X < 0 || *it.Y < 0 || *it.W < 1 || *it.H < 1 {
				return false
			}
		}
	}
	return true
}

func (s *server) getLayout(w http.ResponseWriter, r *http.Request) {
	var body string
	err := s.db.QueryRowContext(r.Context(), `SELECT body FROM layout WHERE id = 1`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "layout not saved", http.StatusNotFound)
		return
	}
	if err != nil {
		internalError(w, "get layout", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func (s *server) putLayout(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLayoutBody))
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	var doc layoutDoc
	if err := json.Unmarshal(raw, &doc); err != nil || !validLayout(doc) {
		http.Error(w, "invalid layout document", http.StatusBadRequest)
		return
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		http.Error(w, "invalid layout document", http.StatusBadRequest)
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO layout (id, body, updated_at) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`,
		compact.String(), nowMillis()); err != nil {
		internalError(w, "put layout", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"dashboard/internal/shared"
)

const maxLinksBody = 1 << 20

// Link is one saved link. Home: shown as a shortcut on the start screen; the
// dashboard links widget lists every link either way.
type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Home  bool   `json:"home"`
}

// UnmarshalJSON treats a missing home as true, so clients that predate the
// flag keep every link on the start screen.
func (l *Link) UnmarshalJSON(data []byte) error {
	type plain Link
	p := plain{Home: true}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*l = Link(p)
	return nil
}

func (s *server) listLinks(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT title, url, home FROM links WHERE user_id = ? ORDER BY position`, uid)
	if err != nil {
		shared.InternalError(w, "list links", err)
		return
	}
	defer rows.Close()

	out := []Link{}
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.Title, &l.URL, &l.Home); err != nil {
			shared.InternalError(w, "scan link", err)
			return
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list links", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// validLink accepts non-empty titles and absolute http(s) URLs without credentials.
func validLink(l Link) bool {
	if strings.TrimSpace(l.Title) == "" {
		return false
	}
	u, err := url.Parse(l.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	return true
}

// replaceLinks swaps the whole list in one transaction; array order is the display order.
func (s *server) replaceLinks(w http.ResponseWriter, r *http.Request, uid int64) {
	var in []Link
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLinksBody))
	if err := dec.Decode(&in); err != nil || in == nil {
		http.Error(w, "body must be a JSON array of {title, url, home}", http.StatusBadRequest)
		return
	}
	for _, l := range in {
		if !validLink(l) {
			http.Error(w, "each link needs a title and an http(s) url", http.StatusBadRequest)
			return
		}
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM links WHERE user_id = ?`, uid); err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	for i, l := range in {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO links (user_id, position, title, url, home) VALUES (?, ?, ?, ?, ?)`, uid, i, l.Title, l.URL, l.Home); err != nil {
			shared.InternalError(w, "replace links", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "replace links", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

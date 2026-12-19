// Package theme keeps each account's colour theme (GET/PUT /api/theme), so every device of the
// account shows the dashboard in the same colours. The page turns the theme into colour tokens and
// checks their contrast (web/src/theme/theme.ts); the server only validates and stores it.
package theme

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"

	"dashboard/internal/shared"
)

const maxBody = 1 << 10

var accentRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Theme is the stored theme. Every field is required on PUT.
type Theme struct {
	Mode       string `json:"mode"`       // "dark" or "light"
	Hue        int    `json:"hue"`        // 0–359
	Accent     string `json:"accent"`     // "#rrggbb", lower case
	Background string `json:"background"` // "sky" or "plain"
	Contrast   int    `json:"contrast"`   // 0–100
}

// input has pointers so a missing field is told apart from its zero value.
type input struct {
	Mode       *string `json:"mode"`
	Hue        *int    `json:"hue"`
	Accent     *string `json:"accent"`
	Background *string `json:"background"`
	Contrast   *int    `json:"contrast"`
}

// Server answers /api/theme.
type Server struct {
	db *sql.DB
}

func New(db *sql.DB) *Server {
	return &Server{db: db}
}

// Register adds GET and PUT /api/theme.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/theme", authed(s.get))
	mux.HandleFunc("PUT /api/theme", authed(s.put))
}

// get answers the account's theme, or null before it saved one (the page shows its default).
func (s *Server) get(w http.ResponseWriter, r *http.Request, uid int64) {
	var t Theme
	err := s.db.QueryRowContext(r.Context(),
		`SELECT mode, hue, accent, background, contrast FROM themes WHERE user_id = ?`, uid).
		Scan(&t.Mode, &t.Hue, &t.Accent, &t.Background, &t.Contrast)
	if errors.Is(err, sql.ErrNoRows) {
		shared.WriteJSON(w, http.StatusOK, nil)
		return
	}
	if err != nil {
		shared.InternalError(w, "get theme", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, uid int64) {
	var in input
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "body must be a theme object", http.StatusBadRequest)
		return
	}
	if err := dec.Decode(&json.RawMessage{}); err != io.EOF {
		http.Error(w, "body must be a single theme object", http.StatusBadRequest)
		return
	}
	t, ok := in.valid()
	if !ok {
		http.Error(w, "invalid theme", http.StatusBadRequest)
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO themes (user_id, mode, hue, accent, background, contrast, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET mode = excluded.mode, hue = excluded.hue, accent = excluded.accent,
		 background = excluded.background, contrast = excluded.contrast, updated_at = excluded.updated_at`,
		uid, t.Mode, t.Hue, t.Accent, t.Background, t.Contrast, shared.NowMillis()); err != nil {
		shared.InternalError(w, "put theme", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (in input) valid() (Theme, bool) {
	if in.Mode == nil || in.Hue == nil || in.Accent == nil || in.Background == nil || in.Contrast == nil {
		return Theme{}, false
	}
	t := Theme{Mode: *in.Mode, Hue: *in.Hue, Accent: *in.Accent, Background: *in.Background, Contrast: *in.Contrast}
	ok := (t.Mode == "dark" || t.Mode == "light") &&
		t.Hue >= 0 && t.Hue < 360 &&
		accentRe.MatchString(t.Accent) &&
		(t.Background == "sky" || t.Background == "plain") &&
		t.Contrast >= 0 && t.Contrast <= 100
	return t, ok
}

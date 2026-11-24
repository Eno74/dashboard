// Package hackathons serves the contest list merged from every source (GET /api/hackathons) and
// each account's contest marks (/api/contest-marks). Every source is a read-only fetch isolated
// in its own hackathons_<source>.go file.
package hackathons

import (
	"database/sql"
	"net/http"
)

// Server holds the database the contest list and marks use.
type Server struct {
	db *sql.DB
}

func New(db *sql.DB) *Server { return &Server{db: db} }

// Register adds the contest routes to mux behind authed, the caller's session check.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/hackathons", authed(s.getHackathons))
	mux.HandleFunc("GET /api/contest-marks", authed(s.listContestMarks))
	mux.HandleFunc("PUT /api/contest-marks", authed(s.putContestMark))
}

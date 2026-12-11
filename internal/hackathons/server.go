// Package hackathons serves the contest list, account marks and contest harness.
package hackathons

import (
	"database/sql"
	"net/http"
	"os"
	"strings"
)

// Server serves contest data and harness commands.
type Server struct {
	commands *commandChannel
	owner    string
	db       *sql.DB
	auto     autoStartState
	harness  *harnessPuller // nil: harness pull off (DASHBOARD_CONTEST_EXPORT_* unset or malformed)
}

// New loads the contest settings.
func New(db *sql.DB) *Server {
	return &Server{db: db, commands: loadCommand(), owner: strings.TrimSpace(os.Getenv("DASHBOARD_STATUS_EMAIL")), harness: loadHarness()}
}

// Register adds the contest routes to mux behind authed, the caller's session check.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/hackathons", authed(s.getHackathons))
	mux.HandleFunc("GET /api/contest-marks", authed(s.listContestMarks))
	mux.HandleFunc("PUT /api/contest-marks", authed(s.putContestMark))
	mux.HandleFunc("POST /api/contest-harness/commands", authed(s.postCommand))
	mux.HandleFunc("GET /api/contest-harness", authed(s.getHarness))
	mux.HandleFunc("GET /api/contest-harness/finals/{id}/{sha256}", authed(s.getFinalFile))
	mux.HandleFunc("PUT /api/contest-harness/approvals/{id}", authed(s.putApproval))
	mux.HandleFunc("PUT /api/contest-harness/auto-start", authed(s.putAutoStart))
}

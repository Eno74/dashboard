// Package hackathons serves the contest list merged from every source (GET /api/hackathons),
// each account's contest marks (/api/contest-marks), contest briefs (/api/contest-briefs*), the
// runner's status (/api/contest-runner), the contest runner API that stores them
// (/api/runner/*, docs/contest-runner-api.md) and the contest harness's export
// (/api/contest-harness, harness.go). Every source is a read-only fetch isolated in its own
// hackathons_<source>.go file.
package hackathons

import (
	"crypto/sha256"
	"database/sql"
	"net/http"
	"os"
	"strings"
)

// Server holds the database the contest list, marks and briefs use, the runner token's hash and
// the harness pull.
type Server struct {
	commands  *commandChannel
	owner     string
	db        *sql.DB
	runnerKey *[sha256.Size]byte // nil: runner API off (DASHBOARD_RUNNER_TOKEN unset or short)
	harness   *harnessPuller     // nil: harness pull off (DASHBOARD_CONTEST_EXPORT_* unset or malformed)
}

// New reads DASHBOARD_RUNNER_TOKEN and the DASHBOARD_CONTEST_EXPORT_* settings once.
func New(db *sql.DB) *Server {
	return &Server{db: db, commands: loadCommand(), owner: strings.TrimSpace(os.Getenv("DASHBOARD_STATUS_EMAIL")), runnerKey: loadRunnerKey(), harness: loadHarness()}
}

// Register adds the contest routes to mux behind authed, the caller's session check. The runner
// routes take the runner token instead and no session.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/hackathons", authed(s.getHackathons))
	mux.HandleFunc("GET /api/contest-marks", authed(s.listContestMarks))
	mux.HandleFunc("PUT /api/contest-marks", authed(s.putContestMark))
	mux.HandleFunc("GET /api/contest-briefs", authed(s.listContestBriefs))
	mux.HandleFunc("GET /api/contest-briefs/brief", authed(s.getContestBrief))
	mux.HandleFunc("POST /api/contest-briefs/requests", authed(s.requestContestBrief))
	mux.HandleFunc("GET /api/contest-runner", authed(s.getRunnerStatus))
	mux.HandleFunc("POST /api/contest-harness/commands", authed(s.postCommand))
	mux.HandleFunc("GET /api/contest-harness", authed(s.getHarness))
	mux.HandleFunc("GET /api/runner/contests", s.runnerAuthed(s.listRunnerContests))
	mux.HandleFunc("PUT /api/runner/briefs", s.runnerAuthed(s.putRunnerBrief))
	mux.HandleFunc("PUT /api/runner/status", s.runnerAuthed(s.putRunnerStatus))
}

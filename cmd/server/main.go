package main

import (
	"database/sql"
	"embed"
	"log"
	"net/http"
	"os"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaFS embed.FS

const defaultDBPath = "dashboard.db"

// server holds the dependencies of the DB-backed handlers.
type server struct {
	db     *sql.DB
	webDir string // built homepage directory; empty disables static serving
}

// openDB opens the SQLite file at path and applies the embedded schema.
func openDB(path string) (*sql.DB, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection serializes access, so handlers need no extra locking.
	db.SetMaxOpenConns(1)

	schema, err := schemaFS.ReadFile("schema.sql")
	if err == nil {
		_, err = db.Exec(string(schema))
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	// static homepage; method and /api guards live in serveStatic because a
	// method-qualified "GET /" would conflict with the "/api/" catch-all
	mux.HandleFunc("/", s.serveStatic)

	// todo CRUD
	mux.HandleFunc("GET /api/todos", s.listTodos)
	mux.HandleFunc("POST /api/todos", s.createTodo)
	mux.HandleFunc("PATCH /api/todos/{id}", s.updateTodo)
	mux.HandleFunc("DELETE /api/todos/{id}", s.deleteTodo)

	// shortcut links
	mux.HandleFunc("GET /api/links", s.listLinks)
	mux.HandleFunc("PUT /api/links", s.replaceLinks)

	// memo sections
	mux.HandleFunc("GET /api/memo/sections", s.listMemoSections)
	mux.HandleFunc("POST /api/memo/sections", s.createMemoSection)
	mux.HandleFunc("PATCH /api/memo/sections/{id}", s.updateMemoSection)
	mux.HandleFunc("DELETE /api/memo/sections/{id}", s.deleteMemoSection)

	// timetable per semester
	mux.HandleFunc("GET /api/timetable", s.listTimetableSemesters)
	mux.HandleFunc("GET /api/timetable/{semester}", s.getTimetable)
	mux.HandleFunc("PUT /api/timetable/{semester}", s.putTimetable)

	// Google Calendar (read-only)
	mux.HandleFunc("GET /api/calendar/events", listCalendarEvents)
	mux.HandleFunc("GET /api/meals", listMeals)

	// A removed resource is gone, not a successfully read empty layout.
	// Old open tabs must retain their cached layout until the next page load.
	mux.HandleFunc("/api/layout", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "layouts are stored in this browser", http.StatusGone)
	})

	// unimplemented API paths must not fall through to the "/" greeting
	mux.HandleFunc("/api/", http.NotFound)

	// DeepSeek via Deploy
	mux.HandleFunc("POST /api/chat", chat)

	return sameOriginWrites(mux)
}

func main() {
	path := os.Getenv("DASHBOARD_DB")
	if path == "" {
		path = defaultDBPath
	}
	db, err := openDB(path)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	webDir := os.Getenv("DASHBOARD_WEB_DIR")
	if webDir == "" {
		webDir = defaultWebDir
	}
	s := &server{db: db, webDir: webDir}

	// wait for response
	log.Fatal(http.ListenAndServe("100.88.225.5:8090", s.routes()))
}

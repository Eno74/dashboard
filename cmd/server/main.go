package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"dashboard/internal/economy"
	"dashboard/internal/stocks"
	"dashboard/internal/store"
)

// server holds the dependencies of the DB-backed handlers.
type server struct {
	db     *sql.DB
	webDir string // built homepage directory; empty disables static serving
	auth   authConfig
	tokens accessTokens

	microsoft *microsoftConfig // nil: Microsoft mail not configured
	msTokens  accessTokens

	gmailTokens gmailTokens

	stocks *stocks.Server // /api/stocks/* and the market data collectors
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	// static homepage; method and /api guards live in serveStatic because a
	// method-qualified "GET /" would conflict with the "/api/" catch-all
	mux.HandleFunc("/", s.serveStatic)

	// Public endpoints are limited per client (see clientIP). Sign-in is one login plus one
	// callback per attempt; meals are cached, so normal page loads stay far below either limit.
	authLimit := newRateLimiter(20, time.Minute)
	mealsLimit := newRateLimiter(60, time.Minute)
	mux.HandleFunc("GET /api/auth/login", limited(authLimit, s.login))
	mux.HandleFunc("GET /api/auth/callback", limited(authLimit, s.callback))
	mux.HandleFunc("GET /api/auth/me", s.authed(s.me))
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("POST /api/auth/logout-all", s.authed(s.logoutAll))

	// todo CRUD
	mux.HandleFunc("GET /api/todos", s.authed(s.listTodos))
	mux.HandleFunc("POST /api/todos", s.authed(s.createTodo))
	mux.HandleFunc("PATCH /api/todos/{id}", s.authed(s.updateTodo))
	mux.HandleFunc("DELETE /api/todos/{id}", s.authed(s.deleteTodo))

	// shortcut links
	mux.HandleFunc("GET /api/links", s.authed(s.listLinks))
	mux.HandleFunc("PUT /api/links", s.authed(s.replaceLinks))

	// memo sections
	mux.HandleFunc("GET /api/memo/sections", s.authed(s.listMemoSections))
	mux.HandleFunc("POST /api/memo/sections", s.authed(s.createMemoSection))
	mux.HandleFunc("PATCH /api/memo/sections/{id}", s.authed(s.updateMemoSection))
	mux.HandleFunc("DELETE /api/memo/sections/{id}", s.authed(s.deleteMemoSection))

	// timetable per semester
	mux.HandleFunc("GET /api/timetable", s.authed(s.listTimetableSemesters))
	mux.HandleFunc("GET /api/timetable/{semester}", s.authed(s.getTimetable))
	mux.HandleFunc("PUT /api/timetable/{semester}", s.authed(s.putTimetable))
	mux.HandleFunc("GET /api/timetable-settings", s.authed(s.getTimetableSettings))
	mux.HandleFunc("PUT /api/timetable-settings", s.authed(s.putTimetableSettings))

	// Google Calendar (primary calendar of the signed-in account)
	mux.HandleFunc("GET /api/calendar/events", s.authed(s.listCalendarEvents))
	mux.HandleFunc("POST /api/calendar/events", s.authed(s.createCalendarEvent))
	mux.HandleFunc("PATCH /api/calendar/events/{id}", s.authed(s.updateCalendarEvent))
	mux.HandleFunc("DELETE /api/calendar/events/{id}", s.authed(s.deleteCalendarEvent))
	// Gmail inbox summaries and opened message bodies (read-only) of any connected Google account; the callback redirects, so it resolves the session itself
	mux.HandleFunc("GET /api/mail/gmail", s.authed(s.listGmailAccounts))
	mux.HandleFunc("GET /api/mail/gmail/connect", s.authed(s.connectGmailMail))
	mux.HandleFunc("GET /api/mail/gmail/callback", limited(authLimit, s.gmailMailCallback))
	mux.HandleFunc("GET /api/mail/gmail/{id}/inbox", s.authed(s.getGmailInbox))
	mux.HandleFunc("GET /api/mail/gmail/{id}/messages/{message}", s.authed(s.getGmailMessage))
	mux.HandleFunc("DELETE /api/mail/gmail/{id}", s.authed(s.disconnectGmailMail))
	// Microsoft (Outlook/M365) inbox summary and opened message bodies (read-only); the callback redirects, so it resolves the session itself
	mux.HandleFunc("GET /api/mail/microsoft", s.authed(s.getMicrosoftMailBox))
	mux.HandleFunc("GET /api/mail/microsoft/messages/{message}", s.authed(s.getMicrosoftMessage))
	mux.HandleFunc("DELETE /api/mail/microsoft", s.authed(s.disconnectMicrosoftMail))
	mux.HandleFunc("GET /api/mail/microsoft/connect", s.authed(s.connectMicrosoftMail))
	mux.HandleFunc("GET /api/mail/microsoft/callback", limited(authLimit, s.microsoftMailCallback))
	// IMAP inbox summary and opened message bodies (read-only); each request opens an outbound connection, so both share one per-client limit
	imapLimit := newRateLimiter(30, time.Minute)
	mux.HandleFunc("POST /api/mail/imap", limited(imapLimit, s.authed(s.postImapMailBox)))
	mux.HandleFunc("POST /api/mail/imap/messages/{uid}", limited(imapLimit, s.authed(s.postImapMessage)))
	// Remote images of an opened mail, fetched for the browser so the sender sees no cookie, referrer or client address
	mailImageLimit := newRateLimiter(600, time.Minute)
	mux.HandleFunc("GET /api/mail/image", limited(mailImageLimit, s.authed(s.getMailImage)))
	// stocks (DASHBOARD_STOCKS_EMAIL and DASHBOARD_STOCKS_MEMBERS accounts); market data is shared, accounts are per user
	s.stocks.Register(mux, s.authed)
	// public market data (any signed-in account)
	mux.HandleFunc("GET /api/crypto/tickers", s.authed(getCryptoTickers))
	mux.HandleFunc("GET /api/economy/indicators", s.authed(economy.GetIndicators))
	mux.HandleFunc("GET /api/search/suggest", s.authed(getSearchSuggestions))
	mux.HandleFunc("GET /api/hackathons", s.authed(s.getHackathons))
	mux.HandleFunc("GET /api/contest-marks", s.authed(s.listContestMarks))
	mux.HandleFunc("PUT /api/contest-marks", s.authed(s.putContestMark))
	mux.HandleFunc("GET /api/meals", limited(mealsLimit, listMeals))

	// A removed resource is gone, not a successfully read empty layout.
	// Old open tabs must retain their cached layout until the next page load.
	mux.HandleFunc("/api/layout", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "layouts are stored in this browser", http.StatusGone)
	})

	// unimplemented API paths must not fall through to the "/" greeting
	mux.HandleFunc("/api/", http.NotFound)

	return sameOriginWrites(mux)
}

func main() {
	// `backtest` runs the grade backtest over a database file and exits; it serves nothing.
	if len(os.Args) > 1 && os.Args[1] == "backtest" {
		if err := stocks.RunBacktestCommand(os.Args[2:], os.Stdout); err != nil {
			log.Fatalf("backtest: %v", err)
		}
		return
	}
	auth, err := loadAuthConfig()
	if err != nil {
		log.Fatalf("auth config: %v", err)
	}
	path := os.Getenv("DASHBOARD_DB")
	if path == "" {
		path = store.DefaultPath
	}
	db, err := store.Open(path)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	webDir := os.Getenv("DASHBOARD_WEB_DIR")
	if webDir == "" {
		webDir = defaultWebDir
	}
	s := &server{db: db, webDir: webDir, auth: auth}
	s.stocks = stocks.New(db)
	s.stocks.Start(context.Background())
	s.microsoft = loadMicrosoftConfig()
	backupDir := os.Getenv("DASHBOARD_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(path), "backups")
	}
	go runDailyBackups(db, backupDir)

	// Timeouts stop slow clients from holding connections. WriteTimeout covers two chained 15 s
	// upstream calls (token refresh + Google) and meal fetches queued behind other dorms.
	srv := &http.Server{
		Addr:              "100.88.225.5:8090",
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

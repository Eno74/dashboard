package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"dashboard/internal/auth"
	"dashboard/internal/calendar"
	"dashboard/internal/economy"
	"dashboard/internal/hackathons"
	"dashboard/internal/mail"
	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
	"dashboard/internal/stocks"
	"dashboard/internal/stockslink"
	"dashboard/internal/store"
)

// server holds the dependencies of the DB-backed handlers.
type server struct {
	db     *sql.DB
	webDir string // built homepage directory; empty disables static serving

	auth     *auth.Server     // /api/auth/* and the session check of every other route
	calendar *calendar.Server // /api/calendar/events
	mail     *mail.Server     // /api/mail/*

	// stocks is nil once the stocks service took over (stocksLink.Enabled): no collectors, no /api/stocks/*.
	stocks     *stocks.Server     // /api/stocks/* and the market data collectors
	stocksLink *stockslink.Server // /api/stocks-link and /api/stocks-summary (DASHBOARD_STOCKS_URL)
	hackathons *hackathons.Server // /api/hackathons and /api/contest-marks
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	// static homepage; method and /api guards live in serveStatic because a
	// method-qualified "GET /" would conflict with the "/api/" catch-all
	mux.HandleFunc("/", s.serveStatic)

	// Public endpoints are limited per client (see ratelimit.clientIP). Sign-in is one login plus one
	// callback per attempt; meals are cached, so normal page loads stay far below either limit.
	// The mail OAuth callbacks share the sign-in limit.
	authLimit := ratelimit.New(20, time.Minute)
	mealsLimit := ratelimit.New(60, time.Minute)
	s.auth.Register(mux, authLimit)
	authed := s.auth.Authed

	// todo CRUD
	mux.HandleFunc("GET /api/todos", authed(s.listTodos))
	mux.HandleFunc("POST /api/todos", authed(s.createTodo))
	mux.HandleFunc("PATCH /api/todos/{id}", authed(s.updateTodo))
	mux.HandleFunc("DELETE /api/todos/{id}", authed(s.deleteTodo))

	// shortcut links
	mux.HandleFunc("GET /api/links", authed(s.listLinks))
	mux.HandleFunc("PUT /api/links", authed(s.replaceLinks))

	// memo sections
	mux.HandleFunc("GET /api/memo/sections", authed(s.listMemoSections))
	mux.HandleFunc("POST /api/memo/sections", authed(s.createMemoSection))
	mux.HandleFunc("PATCH /api/memo/sections/{id}", authed(s.updateMemoSection))
	mux.HandleFunc("DELETE /api/memo/sections/{id}", authed(s.deleteMemoSection))

	// timetable per semester
	mux.HandleFunc("GET /api/timetable", authed(s.listTimetableSemesters))
	mux.HandleFunc("GET /api/timetable/{semester}", authed(s.getTimetable))
	mux.HandleFunc("PUT /api/timetable/{semester}", authed(s.putTimetable))
	mux.HandleFunc("GET /api/timetable-settings", authed(s.getTimetableSettings))
	mux.HandleFunc("PUT /api/timetable-settings", authed(s.putTimetableSettings))

	// Google Calendar (primary calendar of the signed-in account)
	s.calendar.Register(mux, authed)
	// Gmail, Microsoft and IMAP inboxes and opened message bodies (read-only), and the remote images of an opened mail
	s.mail.Register(mux, authed, authLimit)
	// stocks (DASHBOARD_STOCKS_EMAIL and DASHBOARD_STOCKS_MEMBERS accounts); market data is shared, accounts are per user
	if s.stocks != nil {
		s.stocks.Register(mux, authed)
	}
	// the separate stocks service: where it lives (any account) and its summary (stocks owner only)
	s.stocksLink.Register(mux, authed)
	// public market data (any signed-in account)
	mux.HandleFunc("GET /api/crypto/tickers", authed(getCryptoTickers))
	mux.HandleFunc("GET /api/economy/indicators", authed(economy.GetIndicators))
	mux.HandleFunc("GET /api/economy/usdkrw", authed(economy.GetUsdKrwHistory))
	mux.HandleFunc("GET /api/search/suggest", authed(getSearchSuggestions))
	s.hackathons.Register(mux, authed)
	mux.HandleFunc("GET /api/meals", mealsLimit.Wrap(listMeals))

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
	google, tokens, err := oauth.Load()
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
	s := &server{db: db, webDir: webDir, hackathons: hackathons.New(db)}
	s.calendar = calendar.New(db, google, tokens)
	s.auth = auth.New(db, google, tokens, s.calendar.Forget)
	s.stocks, s.stocksLink, err = loadStocks(db)
	if err != nil {
		log.Fatalf("stocks link config: %v", err)
	}
	if s.stocks != nil {
		s.stocks.Start(context.Background())
	}
	s.mail = mail.New(db, google, tokens, s.auth.SessionUser)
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

// loadStocks builds the stocks feature: the hand-off to the stocks service, and the dashboard's own
// stocks server unless DASHBOARD_STOCKS_URL handed the feature over. With the service in charge the
// dashboard builds no broker client at all, so it starts no collector or live connection: those
// would revoke the service's Toss token (same keys, one valid token each) and nothing serves them.
func loadStocks(db *sql.DB) (*stocks.Server, *stockslink.Server, error) {
	link, err := stockslink.Load(db)
	if err != nil {
		return nil, nil, err
	}
	if link.Enabled() {
		log.Print("stocks: handed off to DASHBOARD_STOCKS_URL; own collectors and /api/stocks are off")
		return nil, link, nil
	}
	return stocks.New(db), link, nil
}

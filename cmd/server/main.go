package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dashboard/internal/auth"
	"dashboard/internal/calendar"
	"dashboard/internal/discord"
	"dashboard/internal/economy"
	"dashboard/internal/hackathons"
	"dashboard/internal/mail"
	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
	"dashboard/internal/serverstatus"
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

	stocksLink   *stockslink.Server   // /api/stocks-link and /api/stocks-summary
	hackathons   *hackathons.Server   // /api/hackathons, /api/contest-marks and /api/contest-harness
	serverStatus *serverstatus.Server // /api/server-status* (status owner only)
	statusBot    *discord.Bot         // /api/discord/interactions; nil when the server status bot is off
	contestBot   *discord.Bot         // /api/discord/contest/interactions and the harness panel; nil when the contest bot is off
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	// static homepage; method and /api guards live in serveStatic because a
	// method-qualified "GET /" would conflict with the "/api/" catch-all
	mux.HandleFunc("/", s.serveStatic)

	// Public endpoints are limited per client (see ratelimit.clientIP). Sign-in is one login plus one
	// callback per attempt; meals are cached, so normal page loads stay far below either limit.
	// The mail OAuth callbacks share the sign-in limit. Discord's interactions (a command or a
	// button press of the owner each) share one limit for both bots.
	authLimit := ratelimit.New(20, time.Minute)
	mealsLimit := ratelimit.New(60, time.Minute)
	discordLimit := ratelimit.New(60, time.Minute)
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
	// the separate stocks service: where it lives (any account) and its summary (stocks owner only)
	s.stocksLink.Register(mux, authed)
	// public market data (any signed-in account)
	mux.HandleFunc("GET /api/crypto/tickers", authed(getCryptoTickers))
	mux.HandleFunc("GET /api/economy/indicators", authed(economy.GetIndicators))
	mux.HandleFunc("GET /api/search/suggest", authed(getSearchSuggestions))
	s.hackathons.Register(mux, authed)
	// this machine's figures and watched services (status owner only)
	s.serverStatus.Register(mux, authed)
	// Discord's signed commands and button presses (no session; each bot checks its own app's signature)
	if s.statusBot != nil {
		s.statusBot.Register(mux, discordLimit, discord.Answers{Status: s.serverStatus.Summary})
	}
	if s.contestBot != nil {
		s.contestBot.Register(mux, discordLimit, discord.Answers{Contest: s.hackathons.HarnessAnswer})
	}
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
	s := &server{db: db, webDir: webDir, hackathons: hackathons.New(db), serverStatus: serverstatus.Load(db)}
	s.serverStatus.WatchVM(s.hackathons.VMReading, s.hackathons.VMHistory)
	s.calendar = calendar.New(db, google, tokens)
	s.auth = auth.New(db, google, tokens, s.calendar.Forget)
	if s.stocksLink, err = stockslink.Load(db); err != nil {
		log.Fatalf("stocks link config: %v", err)
	}
	s.mail = mail.New(db, google, tokens, s.auth.SessionUser)
	backupDir := os.Getenv("DASHBOARD_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(path), "backups")
	}
	go runDailyBackups(db, backupDir)
	// SIGTERM (systemctl stop) or SIGINT stops the server gracefully; a second one kills it.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s.startDiscord(google.RedirectURL())
	var gateway <-chan struct{}
	if s.contestBot != nil {
		gateway = s.contestBot.StartGateway(ctx)
	}
	go s.serverStatus.Run()
	go s.hackathons.RunHarness()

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
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		if gateway != nil {
			select {
			case <-gateway:
			case <-shutdown.Done():
			}
		}
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-stopped
	log.Printf("dashboard stopped")
}

// startDiscord loads the two Discord bots: the status bot carries the server status alerts and
// /status, the contest bot the contest harness alerts, /contest and the harness panel it edits
// after every pull. Either can be off on its own; with the contest bot off nothing about contests
// reaches Discord. Each overwrites its guild commands in the background, and a failure there
// leaves its alerts working.
func (s *server) startDiscord(redirectURL string) {
	if s.statusBot = discord.LoadStatus(); s.statusBot != nil {
		s.serverStatus.SendAlerts(dashboardPage(redirectURL, "/server"), s.statusBot.Post)
		go registerCommands("discord commands", s.statusBot)
	}
	if s.contestBot = discord.LoadContest(); s.contestBot != nil {
		page := dashboardPage(redirectURL, "/hackathons/progress")
		panel := s.contestBot.KeepPanel(s.db, page,
			func(view string, e *discord.Embed) { s.hackathons.HarnessPanel(view, e) }, s.hackathons.PullHarnessSoon)
		if s.hackathons.CommandsEnabled() {
			s.contestBot.EnableCommands(s.hackathons.ExecuteCommand)
			s.hackathons.SendThreadAlerts(s.contestBot.ThreadAlert, s.contestBot.CloseThread)
			s.hackathons.SendThreadReplies(s.contestBot.ThreadPost)
			s.hackathons.SendThreadFiles(s.contestBot.ThreadFile, dashboardPage(redirectURL, "/hackathons/attention"),
				os.Getenv("DISCORD_CONTEST_FINAL_ATTACH") == "1")
			s.contestBot.EnableAutoStart(s.hackathons.AutoStartEnabled, s.hackathons.SetAutoStart)
		}
		s.hackathons.SendHarnessAlerts(page, s.contestBot.Post, panel.Update)
		go registerCommands("discord contest commands", s.contestBot)
	}
}

func registerCommands(label string, b *discord.Bot) {
	if err := b.RegisterCommands(context.Background()); err != nil {
		log.Printf("%s: %v", label, err)
	}
}

// dashboardPage is a page (hash route such as "/server") on the dashboard's public address, the
// origin of the sign-in redirect URL (oauth.Load accepted it as an HTTPS URL).
func dashboardPage(redirectURL, route string) string {
	u, err := url.Parse(redirectURL)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/", Fragment: route}).String()
}

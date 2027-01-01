package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"dashboard/internal/auth"
	"dashboard/internal/calendar"
	"dashboard/internal/customapi"
	"dashboard/internal/discord"
	"dashboard/internal/economy"
	"dashboard/internal/githubrepos"
	"dashboard/internal/hackathons"
	"dashboard/internal/linkstatus"
	"dashboard/internal/mail"
	"dashboard/internal/oauth"
	"dashboard/internal/quota"
	"dashboard/internal/serverstatus"
	"dashboard/internal/stockslink"
	"dashboard/internal/store"
	"dashboard/internal/theme"
)

// server holds the dependencies of the DB-backed handlers.
type server struct {
	db     *sql.DB
	webDir string // built homepage directory; empty disables static serving

	auth     *auth.Server     // /api/auth/me and the account of every other route
	calendar *calendar.Server // /api/calendar/*
	mail     *mail.Server     // /api/mail/*

	stocksLink   *stockslink.Server   // /api/stocks-link and /api/stocks-summary
	hackathons   *hackathons.Server   // /api/hackathons, /api/contest-marks and /api/contest-harness
	serverStatus *serverstatus.Server // /api/server-status* (status owner only)
	quota        *quota.Server        // optional scheduled observations, restricted to one device
	linkStatus   *linkstatus.Monitor  // /api/links/status: the links widget's status dots
	customAPI    *customapi.Server    // /api/custom-apis*: the custom API widget's sources and answers
	statusBot    *discord.Bot         // nil when the server status bot is off
	contestBot   *discord.Bot         // also keeps the harness panel; nil when the contest bot is off
}

// listenAddr is the server's tailnet address, the target of `tailscale serve`. Reaching it is not
// enough: serveListener accepts tailscale serve's connections only.
const listenAddr = "100.88.225.5:8090"

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()

	// static homepage; method and /api guards live in serveStatic because a
	// method-qualified "GET /" would conflict with the "/api/" catch-all
	mux.HandleFunc("/", s.serveStatic)

	s.auth.Register(mux)
	authed := s.auth.Authed

	// todo CRUD
	mux.HandleFunc("GET /api/todos", authed(s.listTodos))
	mux.HandleFunc("POST /api/todos", authed(s.createTodo))
	mux.HandleFunc("PATCH /api/todos/{id}", authed(s.updateTodo))
	mux.HandleFunc("DELETE /api/todos/{id}", authed(s.deleteTodo))

	// shortcut links
	mux.HandleFunc("GET /api/links", authed(s.listLinks))
	mux.HandleFunc("PUT /api/links", authed(s.replaceLinks))
	s.linkStatus.Register(mux, authed)
	// custom API widget: sources with server-side header secrets, answers fetched by the server
	s.customAPI.Register(mux, authed)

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

	// the account's colour theme, shared by its devices
	theme.New(s.db).Register(mux, authed)

	// Google Calendar (primary calendar of the Google account the dashboard account connected)
	s.calendar.Register(mux, authed)
	// Gmail, Microsoft and IMAP inboxes and opened message bodies (read-only), and the remote images of an opened mail
	s.mail.Register(mux, authed)
	// the separate stocks service: where it lives (any account) and its summary (stocks owner only)
	s.stocksLink.Register(mux, authed)
	// public market data (any account)
	mux.HandleFunc("GET /api/crypto/tickers", authed(getCryptoTickers))
	mux.HandleFunc("GET /api/economy/indicators", authed(economy.GetIndicators))
	// chosen public GitHub repositories (any account; GITHUB_TOKEN raises the rate limit)
	githubrepos.New().Register(mux, authed)
	mux.HandleFunc("GET /api/search/suggest", authed(getSearchSuggestions))
	s.hackathons.Register(mux, authed)
	// this machine's figures and watched services (status owner only)
	s.serverStatus.Register(mux, authed)
	s.quota.Register(mux, authed)
	mux.HandleFunc("GET /api/meals", listMeals)

	// A removed resource is gone, not a successfully read empty layout.
	// Old open tabs must retain their cached layout until the next page load.
	mux.HandleFunc("/api/layout", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "layouts are stored in this browser", http.StatusGone)
	})

	// unimplemented API paths must not fall through to the "/" greeting
	mux.HandleFunc("/api/", http.NotFound)

	return sameOriginRequests(s.auth.Gate(mux))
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
	s := &server{db: db, webDir: webDir, hackathons: hackathons.New(db), serverStatus: serverstatus.Load(db), linkStatus: linkstatus.New(db)}
	s.serverStatus.WatchVM(s.hackathons.VMReading, s.hackathons.VMHistory)
	s.quota = quota.Load()
	s.calendar = calendar.New(db, google, tokens)
	if s.auth, err = auth.New(db); err != nil {
		log.Fatalf("auth config: %v", err)
	}
	if s.stocksLink, err = stockslink.Load(db); err != nil {
		log.Fatalf("stocks link config: %v", err)
	}
	s.mail = mail.New(db, google, tokens)
	s.customAPI = customapi.New(db, tokens)
	backupDir := os.Getenv("DASHBOARD_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(path), "backups")
	}
	go runDailyBackups(db, backupDir)
	// SIGTERM (systemctl stop) or SIGINT stops the server gracefully; a second one kills it.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s.startDiscord(google.RedirectURL())
	// Each bot gets its commands and button presses on its own gateway connection.
	var gateways []<-chan struct{}
	if s.statusBot != nil {
		gateways = append(gateways, s.statusBot.StartGateway(ctx, discord.Answers{Status: s.serverStatus.Summary}))
	}
	if s.contestBot != nil {
		gateways = append(gateways, s.contestBot.StartGateway(ctx, discord.Answers{Contest: s.hackathons.HarnessAnswer}))
	}
	go s.serverStatus.Run()
	go s.hackathons.RunHarness()
	go s.linkStatus.Run(ctx)
	go s.quota.Run(ctx)

	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		log.Fatal(err)
	}
	// Timeouts stop slow clients from holding connections. WriteTimeout covers two chained 15 s
	// upstream calls (token refresh + Google) and meal fetches queued behind other dorms.
	srv := &http.Server{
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
		for _, gateway := range gateways {
			select {
			case <-gateway:
			case <-shutdown.Done():
			}
		}
	}()
	if err := srv.Serve(&serveListener{Listener: listener, uid: tailscaledUID}); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-stopped
	log.Printf("dashboard stopped")
}

// startDiscord loads the two Discord bots: the status bot carries the server status alerts and
// /status, the contest bot the contest harness alerts, /contest and the harness panel it edits
// after every pull. Either can be off on its own; with the contest bot off nothing about contests
// reaches Discord. Each overwrites its guild commands in the background, and a failure there
// leaves its alerts working. redirectURL carries the dashboard's address for the links they post.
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
		s.hackathons.SendWeeklyRounds(s.contestBot.PostOnce)
		go registerCommands("discord contest commands", s.contestBot)
	}
}

func registerCommands(label string, b *discord.Bot) {
	if err := b.RegisterCommands(context.Background()); err != nil {
		log.Printf("%s: %v", label, err)
	}
}

// dashboardPage is a page (hash route such as "/server") on the dashboard's tailnet address, the
// origin of the calendar redirect URL (oauth.Load accepted it as an HTTPS URL).
func dashboardPage(redirectURL, route string) string {
	u, err := url.Parse(redirectURL)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/", Fragment: route}).String()
}

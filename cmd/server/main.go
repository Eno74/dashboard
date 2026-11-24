package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaFS embed.FS

const defaultDBPath = "dashboard.db"

// server holds the dependencies of the DB-backed handlers.
type server struct {
	db     *sql.DB
	webDir string // built homepage directory; empty disables static serving
	auth   authConfig
	tokens accessTokens
	stocks *stocksService  // nil: DASHBOARD_STOCKS_EMAIL unset
	events *eventCollector // set with stocks
	// fundamentals and flows are set with stocks when KIS is configured; nil: no collector (tests run them themselves).
	fundamentals *fundamentalsCollector
	flows        *flowCollector
	// news is set with stocks when KIS is configured; nil: GET /api/stocks/news answers configured false.
	news *newsCollector
	// sentiment is set with stocks; nil (tests): the handler reads the stored rows with a fresh collector.
	sentiment *sentimentCollector

	weather *weatherCollector // FRED market weather; reports "unconfigured" without FRED_API_KEY

	microsoft *microsoftConfig // nil: Microsoft mail not configured
	msTokens  accessTokens

	gmailTokens gmailTokens

	gradePreviews gradePreviews // GET /api/stocks/grades/symbol for untracked symbols
	// universe is the grade universe by market (gradeUniverses; nil in tests unless set): collected
	// with the tracked symbols and the comparison set of accounts with fewer than gradeMinPeers.
	universe map[string][]string
	gradesMu sync.Mutex // one updateGrades at a time: the candle, consensus and fundamentals runs start it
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
		err = applySchema(db, string(schema))
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func applySchema(db *sql.DB, schema string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	renamed, err := migrateLegacy(tx)
	if err != nil {
		return err
	}
	if err = addTimetableCodeColumns(tx); err != nil {
		return err
	}
	if err = addSessionCreatedColumn(tx); err != nil {
		return err
	}
	if err = addConsensusReportDateColumn(tx); err != nil {
		return err
	}
	if err = addContestMarkSnapshotColumns(tx); err != nil {
		return err
	}
	if err = widenGradeBasis(tx); err != nil {
		return err
	}
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	if renamed {
		if _, err = tx.Exec(`INSERT INTO links (user_id, position, title, url)
			SELECT NULL, position, title, url FROM links_legacy; DROP TABLE links_legacy`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func migrateLegacy(tx *sql.Tx) (bool, error) {
	renamed := false
	for _, table := range []string{"todos", "memo_sections", "timetable_entries", "links"} {
		var exists, hasUser bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, table).Scan(&exists); err != nil {
			return false, err
		}
		if !exists {
			continue
		}
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name = 'user_id')`, table).Scan(&hasUser); err != nil {
			return false, err
		}
		if hasUser {
			continue
		}
		statement := "ALTER TABLE " + table + " ADD COLUMN user_id INTEGER REFERENCES users (id) ON DELETE CASCADE"
		if table == "links" {
			statement = "ALTER TABLE links RENAME TO links_legacy"
			renamed = true
		}
		if _, err := tx.Exec(statement); err != nil {
			return false, err
		}
	}
	_, err := tx.Exec(`DROP INDEX IF EXISTS timetable_entries_semester`)
	return renamed, err
}

// addTimetableCodeColumns appends subject_code and section to a timetable_entries
// table created before them, in schema order.
func addTimetableCodeColumns(tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'timetable_entries')`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	for _, column := range []string{"subject_code", "section"} {
		var has bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('timetable_entries') WHERE name = ?)`, column).Scan(&has); err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE timetable_entries ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	return nil
}

// addSessionCreatedColumn appends sessions.created_at. Existing sessions count as
// created now, so they get the full maximum lifetime instead of ending at once.
func addSessionCreatedColumn(tx *sql.Tx) error {
	var exists, has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'sessions')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name = 'created_at')`).Scan(&has); err != nil || has {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE sessions SET created_at = ?`, nowMillis())
	return err
}

// addConsensusReportDateColumn appends stock_consensus_brokers.report_date; rows stored before it
// have no report date (NULL).
func addConsensusReportDateColumn(tx *sql.Tx) error {
	var exists, has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'stock_consensus_brokers')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('stock_consensus_brokers') WHERE name = 'report_date')`).Scan(&has); err != nil || has {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE stock_consensus_brokers ADD COLUMN report_date TEXT`)
	return err
}

// addContestMarkSnapshotColumns appends contest_marks.title, url and end_at; marks stored
// before them keep no snapshot (empty title and url, NULL end).
func addContestMarkSnapshotColumns(tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'contest_marks')`).Scan(&exists); err != nil || !exists {
		return err
	}
	for _, column := range []struct{ name, def string }{
		{"title", "TEXT NOT NULL DEFAULT ''"}, {"url", "TEXT NOT NULL DEFAULT ''"}, {"end_at", "TEXT"},
	} {
		var has bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('contest_marks') WHERE name = ?)`, column.name).Scan(&has); err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE contest_marks ADD COLUMN " + column.name + " " + column.def); err != nil {
			return err
		}
	}
	return nil
}

// widenGradeBasis drops a stock_grades table whose basis check predates 'universe' (grade model 4). Its
// rows are derived data; the schema recreates the table and the next grade run rebuilds every account
// (its stock_grade_builds rows go with it).
func widenGradeBasis(tx *sql.Tx) error {
	var ddl string
	err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'stock_grades'`).Scan(&ddl)
	if errors.Is(err, sql.ErrNoRows) || err == nil && strings.Contains(ddl, "'universe'") {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE stock_grades`); err != nil {
		return err
	}
	var builds bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'stock_grade_builds')`).Scan(&builds); err != nil || !builds {
		return err
	}
	_, err = tx.Exec(`DELETE FROM stock_grade_builds`)
	return err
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
	mux.HandleFunc("GET /api/stocks/watchlist", s.stocksAuthed(s.getStockWatchlist))
	mux.HandleFunc("PUT /api/stocks/watchlist", s.stocksAuthed(s.putStockWatchlist))
	mux.HandleFunc("GET /api/stocks/accounts", s.stocksAuthed(s.listStockAccounts))
	mux.HandleFunc("POST /api/stocks/accounts", s.stocksAuthed(s.createStockAccount))
	mux.HandleFunc("PATCH /api/stocks/accounts/{id}", s.stocksAuthed(s.renameStockAccount))
	mux.HandleFunc("DELETE /api/stocks/accounts/{id}", s.stocksAuthed(s.deleteStockAccount))
	mux.HandleFunc("POST /api/stocks/manual-trades", s.stocksAuthed(s.createManualTrade))
	mux.HandleFunc("PATCH /api/stocks/manual-trades/{id}", s.stocksAuthed(s.updateManualTrade))
	mux.HandleFunc("DELETE /api/stocks/manual-trades/{id}", s.stocksAuthed(s.deleteManualTrade))
	mux.HandleFunc("GET /api/stocks/rules", s.stocksAuthed(s.listStockRules))
	mux.HandleFunc("POST /api/stocks/rules", s.stocksAuthed(s.createStockRule))
	mux.HandleFunc("PATCH /api/stocks/rules/{id}", s.stocksAuthed(s.updateStockRule))
	mux.HandleFunc("DELETE /api/stocks/rules/{id}", s.stocksAuthed(s.deleteStockRule))
	mux.HandleFunc("GET /api/stocks/search", s.stocksAuthed(s.searchStocks))
	mux.HandleFunc("GET /api/stocks/quotes", s.stocksAuthed(s.getStockQuotes))
	mux.HandleFunc("GET /api/stocks/candles", s.stocksAuthed(s.getStockCandles))
	mux.HandleFunc("GET /api/stocks/indices", s.stocksAuthed(s.getMarketIndices))
	mux.HandleFunc("GET /api/stocks/portfolio", s.stocksAuthed(s.getPortfolio))
	mux.HandleFunc("GET /api/stocks/trades", s.stocksAuthed(s.getStockTrades))
	mux.HandleFunc("GET /api/stocks/events", s.stocksAuthed(s.getStockEvents))
	mux.HandleFunc("GET /api/stocks/consensus", s.stocksAuthed(s.getStockConsensus))
	mux.HandleFunc("GET /api/stocks/grades", s.stocksAuthed(s.getStockGrades))
	mux.HandleFunc("GET /api/stocks/grades/history", s.stocksAuthed(s.getStockGradeHistory))
	mux.HandleFunc("GET /api/stocks/grades/symbol", s.stocksAuthed(s.getStockGrade))
	mux.HandleFunc("GET /api/stocks/grades/backtest", s.stocksAuthed(s.getStockGradeBacktest))
	mux.HandleFunc("GET /api/stocks/fundamentals", s.stocksAuthed(s.getStockFundamentals))
	mux.HandleFunc("GET /api/stocks/flows", s.stocksAuthed(s.getStockFlows))
	mux.HandleFunc("GET /api/stocks/market-weather", s.stocksAuthed(s.getMarketWeather))
	mux.HandleFunc("GET /api/stocks/sentiment", s.stocksAuthed(s.getMarketSentiment))
	mux.HandleFunc("GET /api/stocks/news", s.stocksAuthed(s.getStockNews))
	// public market data (any signed-in account)
	mux.HandleFunc("GET /api/crypto/tickers", s.authed(getCryptoTickers))
	mux.HandleFunc("GET /api/economy/indicators", s.authed(getEconomyIndicators))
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
		if err := runBacktestCommand(os.Args[2:], os.Stdout); err != nil {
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
	s := &server{db: db, webDir: webDir, auth: auth}
	s.stocks = newStocksService()
	s.universe = gradeUniverses
	if s.stocks != nil {
		s.events = newEventCollector(s)
		go s.events.run(context.Background())
	}
	s.microsoft = loadMicrosoftConfig()
	backupDir := os.Getenv("DASHBOARD_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(path), "backups")
	}
	go runDailyBackups(db, backupDir)
	if s.stocks != nil && (s.stocks.toss != nil || s.stocks.kis != nil) {
		go newCandleCollector(s).run(context.Background())
	}
	if s.stocks != nil && s.stocks.consensus != nil {
		go newConsensusCollector(s).run(context.Background())
	}
	if s.stocks != nil && s.stocks.kis != nil {
		s.fundamentals = newFundamentalsCollector(s)
		go s.fundamentals.run(context.Background())
		s.flows = newFlowCollector(s)
		go s.flows.run(context.Background())
		s.news = newNewsCollector(s)
	}
	if s.stocks != nil {
		s.sentiment = newSentimentCollector(db, s.stocks.kis)
		go s.sentiment.run(context.Background())
	}
	s.weather = newWeatherCollector(db)
	if s.weather.configured() {
		go s.weather.run(context.Background())
	}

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

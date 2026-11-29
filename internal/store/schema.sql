-- SQLite schema for the ser8 server. Spec: docs/data-model.md.
-- Embedded into cmd/server and applied at startup (CREATE IF NOT EXISTS).
-- Timestamps are Unix milliseconds (UTC).
-- IDs sent to clients (todos, memo_sections) use AUTOINCREMENT so a deleted ID is
-- never reused while the other PC may still hold it in its cache.
-- Columns added later (user_id, then subject_code and section of timetable_entries,
-- then created_at of sessions) are appended last in that order so that migrated
-- databases (ALTER TABLE ADD COLUMN) and fresh ones have the same column order.
-- user_id NULL marks rows created before accounts; they remain unowned.

CREATE TABLE IF NOT EXISTS users (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  google_sub TEXT    NOT NULL UNIQUE,
  email      TEXT    NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

-- token_hash: SHA-256 of the session cookie value. The cookie itself is not stored.
-- created_at caps renewal: a session never lives past created_at + 90 days.
CREATE TABLE IF NOT EXISTS sessions (
  token_hash BLOB    PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX IF NOT EXISTS sessions_user ON sessions (user_id);

-- refresh_token: AES-256-GCM nonce(12) || ciphertext, AAD 'google_tokens:<user_id>'.
CREATE TABLE IF NOT EXISTS google_tokens (
  user_id       INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  refresh_token BLOB    NOT NULL,
  updated_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS todos (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  title   TEXT    NOT NULL,
  done    INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1)),
  user_id INTEGER REFERENCES users (id) ON DELETE CASCADE
) STRICT;

CREATE INDEX IF NOT EXISTS todos_user ON todos (user_id);

-- The whole list of an account is replaced on save; position is the display order.
-- id is internal and not sent to clients.
CREATE TABLE IF NOT EXISTS links (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER REFERENCES users (id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  title    TEXT    NOT NULL,
  url      TEXT    NOT NULL,
  UNIQUE (user_id, position)
) STRICT;

CREATE TABLE IF NOT EXISTS memo_sections (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT    NOT NULL,
  body       TEXT    NOT NULL DEFAULT '',
  position   INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  user_id    INTEGER REFERENCES users (id) ON DELETE CASCADE
) STRICT;

CREATE INDEX IF NOT EXISTS memo_sections_user ON memo_sections (user_id);

-- semester: '{year}-{term}', term is 1, 2, summer or winter (e.g. '2026-2').
-- day: ISO weekday, 1 = Monday. start_time, end_time: 'HH:MM'.
-- subject_code (FOR-S SUBJ_CD, 6 digits) and section (LECT_NUMB, 5 digits) of the imported confirmation; '' when unknown (added by hand or saved before the columns existed).
CREATE TABLE IF NOT EXISTS timetable_entries (
  id           INTEGER PRIMARY KEY,
  semester     TEXT    NOT NULL,
  course       TEXT    NOT NULL,
  day          INTEGER NOT NULL CHECK (day BETWEEN 1 AND 7),
  start_time   TEXT    NOT NULL,
  end_time     TEXT    NOT NULL,
  room         TEXT    NOT NULL DEFAULT '',
  professor    TEXT    NOT NULL DEFAULT '',
  user_id      INTEGER REFERENCES users (id) ON DELETE CASCADE,
  subject_code TEXT    NOT NULL DEFAULT '',
  section      TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX IF NOT EXISTS timetable_entries_user_semester ON timetable_entries (user_id, semester);

-- One row per account: the timetable view shared by all of its devices.
-- semester: shown semester or NULL. eclass_courses: JSON {semester: {course name: eclass id}}.
CREATE TABLE IF NOT EXISTS timetable_settings (
  user_id        INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  semester       TEXT,
  eclass_courses TEXT    NOT NULL DEFAULT '{}',
  updated_at     INTEGER NOT NULL
) STRICT;

-- Stock watchlist of an account; position is the display order and the whole list is replaced on save.
CREATE TABLE IF NOT EXISTS stock_watchlist (
  user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  symbol   TEXT    NOT NULL,
  PRIMARY KEY (user_id, position),
  UNIQUE (user_id, symbol)
) STRICT;

-- Brokerage accounts kept by hand (brokers without an API). Their holdings come from stock_trades.
-- Holdings, trade records and rules were withdrawn on 2026-11-25: no route reads or writes stock_accounts,
-- stock_trades or stock_rules, and their rows are kept as stored for when the features come back.
CREATE TABLE IF NOT EXISTS stock_accounts (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name    TEXT    NOT NULL
) STRICT;

CREATE INDEX IF NOT EXISTS stock_accounts_user ON stock_accounts (user_id);

-- Trades entered by hand. traded_on: 'YYYY-MM-DD'. quantity, price and fee are in the symbol's currency.
CREATE TABLE IF NOT EXISTS stock_trades (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER NOT NULL REFERENCES stock_accounts (id) ON DELETE CASCADE,
  traded_on  TEXT    NOT NULL,
  symbol     TEXT    NOT NULL,
  side       TEXT    NOT NULL CHECK (side IN ('buy', 'sell')),
  quantity   REAL    NOT NULL CHECK (quantity > 0),
  price      REAL    NOT NULL CHECK (price > 0),
  fee        REAL    NOT NULL DEFAULT 0 CHECK (fee >= 0)
) STRICT;

CREATE INDEX IF NOT EXISTS stock_trades_account ON stock_trades (account_id, symbol);

-- Rules an account kept over its manual holdings. symbol '' covered every holding (every tracked symbol
-- for 'earningsBlackout'); a symbol's own rule of the same kind replaced it for that symbol. value:
-- 'stopLoss' loss % from the average price, 'weightCap' max % of the priced holdings, 'earningsBlackout'
-- days before an earnings date, 'cashFloor' min cash %. cash: the won cash a 'cashFloor' rule weighs.
CREATE TABLE IF NOT EXISTS stock_rules (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind    TEXT    NOT NULL CHECK (kind IN ('stopLoss', 'weightCap', 'earningsBlackout', 'cashFloor')),
  symbol  TEXT    NOT NULL DEFAULT '',
  value   REAL    NOT NULL CHECK (value > 0),
  cash    REAL    CHECK (cash >= 0),
  UNIQUE (user_id, kind, symbol)
) STRICT;

-- Brokerage credentials accounts saved to link their own broker account before account linking was
-- withdrawn. Kept as stored and never read, written or decrypted: the server has no account-linking
-- route and calls no account endpoint. credentials: AES-256-GCM nonce(12) || ciphertext of JSON
-- {appKey, appSecret, account}, AAD 'stock_broker_links:<user_id>:<broker>'. account_hint: last 4
-- account digits ('' for Toss).
CREATE TABLE IF NOT EXISTS stock_broker_links (
  user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  broker       TEXT    NOT NULL CHECK (broker IN ('toss', 'kis')),
  credentials  BLOB    NOT NULL,
  account_hint TEXT    NOT NULL,
  updated_at   INTEGER NOT NULL,
  PRIMARY KEY (user_id, broker)
) STRICT;

-- Daily candles collected after each market close (stock_history.go), shared by every account. kind 'stock': a Toss
-- symbol any stocks account watches; kind 'index': KOSPI or KOSDAQ (Toss), SPX, COMP or DJI (KIS).
-- date: market-local 'YYYY-MM-DD'. Prices are the upstream's adjusted prices; a series whose newest stored close
-- stops matching the upstream is replaced whole.
CREATE TABLE IF NOT EXISTS stock_daily_candles (
  kind   TEXT NOT NULL CHECK (kind IN ('stock', 'index')),
  symbol TEXT NOT NULL,
  date   TEXT NOT NULL,
  open   REAL NOT NULL,
  high   REAL NOT NULL,
  low    REAL NOT NULL,
  close  REAL NOT NULL,
  volume REAL NOT NULL,
  PRIMARY KEY (kind, symbol, date)
) STRICT, WITHOUT ROWID;

-- Last successful fetch of one stock-event source (stock_events.go) for one key: a tracked symbol, or
-- '*' for a whole-market call (Alpha Vantage earnings calendar). events: JSON StockEvent[] of that fetch.
-- fetched_at: Unix seconds; it decides staleness and counts Alpha Vantage calls against the daily limit.
CREATE TABLE IF NOT EXISTS stock_event_fetches (
  source     TEXT    NOT NULL,
  key        TEXT    NOT NULL,
  fetched_at INTEGER NOT NULL,
  events     TEXT    NOT NULL,
  PRIMARY KEY (source, key)
) STRICT, WITHOUT ROWID;

-- Last successful fetch of one symbol's disclosure timeline (stock_disclosures.go): DART for domestic
-- symbols, EDGAR for US ones, asked by any session that opens the symbol. items: JSON StockDisclosure[]
-- (filings of the last three years and projected releases). filer: 0 when the source lists no company
-- under the symbol. fetched_at: Unix seconds; rows not fetched for 60 days are pruned.
CREATE TABLE IF NOT EXISTS stock_disclosure_fetches (
  symbol     TEXT    NOT NULL PRIMARY KEY,
  fetched_at INTEGER NOT NULL,
  filer      INTEGER NOT NULL,
  items      TEXT    NOT NULL
) STRICT, WITHOUT ROWID;

-- Last successful fetch of one FRED series for the market weather (market_weather.go), shared by every
-- account. series: 'T10Y2Y', 'BAMLH0A0HYM2', 'VIXCLS' or 'DGS10'. observations: JSON MarketPoint[] of the
-- fetched window (about 400 days), oldest first. fetched_at: Unix seconds.
CREATE TABLE IF NOT EXISTS market_series (
  series       TEXT    NOT NULL PRIMARY KEY,
  fetched_at   INTEGER NOT NULL,
  observations TEXT    NOT NULL
) STRICT, WITHOUT ROWID;

-- Daily broker consensus of a tracked stock (stock_consensus.go), one row per Seoul date, not per account.
-- source: the provider that answered ('kis', ...); changes only compare snapshots of the same source.
-- opinion: the consensus investment opinion; target_price: the mean broker target in the stock's currency;
-- eps_12m: the 12-month forward EPS estimate. NULL: the source has no value.
CREATE TABLE IF NOT EXISTS stock_consensus (
  symbol       TEXT NOT NULL,
  date         TEXT NOT NULL,
  source       TEXT NOT NULL,
  opinion      TEXT CHECK (opinion IN ('strong-sell', 'sell', 'hold', 'buy', 'strong-buy')),
  target_price REAL,
  eps_12m      REAL,
  PRIMARY KEY (symbol, date)
) STRICT, WITHOUT ROWID;

-- The broker opinions and target prices behind a stock_consensus row.
CREATE TABLE IF NOT EXISTS stock_consensus_brokers (
  symbol       TEXT NOT NULL,
  date         TEXT NOT NULL,
  broker       TEXT NOT NULL,
  opinion      TEXT CHECK (opinion IN ('strong-sell', 'sell', 'hold', 'buy', 'strong-buy')),
  target_price REAL,
  report_date  TEXT, -- YYYY-MM-DD of the broker report the row comes from; NULL for rows stored before it
  PRIMARY KEY (symbol, date, broker),
  FOREIGN KEY (symbol, date) REFERENCES stock_consensus (symbol, date) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;

-- Changes found when a snapshot is stored, against the previous snapshot of the same symbol and source.
-- broker '': the consensus row. field 'opinion' fills the *_opinion columns, 'target' and 'eps' the *_value ones.
CREATE TABLE IF NOT EXISTS stock_consensus_changes (
  symbol       TEXT NOT NULL,
  date         TEXT NOT NULL,
  broker       TEXT NOT NULL,
  field        TEXT NOT NULL CHECK (field IN ('opinion', 'target', 'eps')),
  direction    TEXT NOT NULL CHECK (direction IN ('up', 'down')),
  from_opinion TEXT,
  to_opinion   TEXT,
  from_value   REAL,
  to_value     REAL,
  PRIMARY KEY (symbol, date, broker, field),
  FOREIGN KEY (symbol, date) REFERENCES stock_consensus (symbol, date) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;

-- Daily grade of one account's tracked stock (stock_grades.go), written after each candle collection for the
-- symbol's trading days not stored yet; stored rows are only rewritten by a rebuild (stock_grade_builds). Per
-- account: the peers are that account's own watchlist (with the grade universe of the
-- market when it has fewer than 10). date: the symbol's market-local trading day. grade: +2 favorable .. -2
-- (grade model 6; the check keeps the +3 .. -3 of earlier models, whose tables are not rewritten). score:
-- 0..1 rank of the graded factors' mean, 1 best. basis 'peers': ranked among count tracked symbols (rank 1
-- best); 'universe': among count stocks of the grade universe and the account's symbols of the market;
-- 'history': against count days of the symbol's own past year (rank NULL). factors: JSON GradeFactor[].
-- Rows are derived data: a table without 'universe' in its basis check is dropped and rebuilt.
CREATE TABLE IF NOT EXISTS stock_grades (
  user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  symbol  TEXT    NOT NULL,
  date    TEXT    NOT NULL,
  grade   INTEGER NOT NULL CHECK (grade BETWEEN -3 AND 3),
  score   REAL    NOT NULL CHECK (score BETWEEN 0 AND 1),
  basis   TEXT    NOT NULL CHECK (basis IN ('peers', 'history', 'universe')),
  rank    INTEGER,
  count   INTEGER NOT NULL,
  factors TEXT    NOT NULL,
  PRIMARY KEY (user_id, symbol, date)
) STRICT, WITHOUT ROWID;

-- Grade build of one account (stock_grades.go): the grade model version and, as a JSON object of tracked
-- symbol -> factor sources ('consensus', 'fundamentals', 'flows'), the sources with stored data when its
-- stock_grades rows were last written. Another model, rows without this record, or a source a graded symbol
-- lacked rebuilds the account's rows over the last 183 days from the inputs as of each day. Before another
-- model's rows are rebuilt they are copied to stock_grade_archive.
CREATE TABLE IF NOT EXISTS stock_grade_builds (
  user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  model   INTEGER NOT NULL,
  sources TEXT    NOT NULL
) STRICT;

-- The stock_grades rows an account had under an earlier grade model (stock_grades.go), copied when a model
-- change rebuilt them: the same columns with the model that wrote them (1: rows without a build record).
-- grade is on that model's scale (+3 .. -3 up to model 5). Nothing reads it but a later comparison of
-- models; rows are never pruned.
CREATE TABLE IF NOT EXISTS stock_grade_archive (
  user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  model   INTEGER NOT NULL,
  symbol  TEXT    NOT NULL,
  date    TEXT    NOT NULL,
  grade   INTEGER NOT NULL,
  score   REAL    NOT NULL,
  basis   TEXT    NOT NULL,
  rank    INTEGER,
  count   INTEGER NOT NULL,
  factors TEXT    NOT NULL,
  PRIMARY KEY (user_id, model, symbol, date)
) STRICT, WITHOUT ROWID;

-- Daily fundamentals of a tracked stock (stock_fundamentals.go), one row per Seoul date, not per account.
-- Only the source figures are stored; market cap, PER, PBR, dividend yield and ROE are derived on read.
-- Amounts are in the stock's currency; foreign_rate is the percent of listed shares held by foreigners.
-- period: fiscal year of the DART business report behind eps, bps and dps (NULL for US stocks).
-- statement_source: 'dart' (KR) or 'kis' (US) for eps, bps and dps. statements_at: Unix seconds of that
-- fetch (NULL: not fetched). missing: JSON object of field -> reason for every NULL figure. The grades read
-- the newest row before each graded day; rows older than 213 days and rows of untracked symbols are pruned.
CREATE TABLE IF NOT EXISTS stock_fundamentals (
  symbol           TEXT NOT NULL,
  date             TEXT NOT NULL,
  currency         TEXT NOT NULL CHECK (currency IN ('KRW', 'USD')),
  price            REAL,
  shares           REAL,
  eps              REAL,
  bps              REAL,
  dps              REAL,
  foreign_rate     REAL,
  period           TEXT,
  quote_source     TEXT NOT NULL,
  statement_source TEXT,
  statements_at    INTEGER,
  missing          TEXT NOT NULL,
  PRIMARY KEY (symbol, date)
) STRICT, WITHOUT ROWID;

-- Daily investor flows of a tracked domestic stock (stock_flows.go), one row per KRX trading day, not per
-- account. Three KIS quotations fill their own columns, NULL until fetched: net buy value of individuals,
-- foreigners and institutions and the traded value (KRW); traded and short-sold volume (shares); the
-- lending balance (shares, and KRW when given). The grades read the rows before each graded day; rows
-- older than 223 days and rows of untracked symbols are pruned.
CREATE TABLE IF NOT EXISTS stock_flows (
  symbol          TEXT NOT NULL,
  date            TEXT NOT NULL,
  individual_net  REAL,
  foreign_net     REAL,
  institution_net REAL,
  traded_value    REAL,
  volume          REAL,
  short_volume    REAL,
  lending_balance REAL,
  lending_value   REAL,
  PRIMARY KEY (symbol, date)
) STRICT, WITHOUT ROWID;

-- Daily FINRA short sale volume of a collected US stock (stock_short_volume.go), one row per US trading day,
-- not per account: short_volume and total_volume are the shares FINRA's facilities (off-exchange trades)
-- reported that day, from the consolidated CNMS file. The US flow factor of the grades reads the rows before
-- each graded day; rows older than 223 days and rows of symbols no longer collected are pruned.
CREATE TABLE IF NOT EXISTS stock_short_volume (
  symbol       TEXT NOT NULL,
  date         TEXT NOT NULL,
  short_volume REAL NOT NULL,
  total_volume REAL NOT NULL,
  PRIMARY KEY (symbol, date)
) STRICT, WITHOUT ROWID;

-- Auxiliary sentiment observations (market_sentiment.go), shared by every account. series: KOSPI200
-- option totals 'KOSPI200_CALL_VOLUME', 'KOSPI200_PUT_VOLUME', 'KOSPI200_CALL_OI', 'KOSPI200_PUT_OI'
-- (data.go.kr), 'VKOSPI' (data.go.kr), 'KOSPI200_ATM_IV' (KIS), the Cboe FRED ids 'VXNCLS', 'VXAPLCLS',
-- 'VXAZNCLS', 'VXGOGCLS', 'VXGSCLS', 'VXIBMCLS', and 'PPI_DRAM', 'PPI_FLASH' (ECOS, monthly).
-- date: YYYY-MM-DD of the market (a month is its first day). fetched_at: Unix seconds of the last write.
-- Rows older than 450 days are pruned.
CREATE TABLE IF NOT EXISTS market_sentiment (
  series     TEXT    NOT NULL,
  date       TEXT    NOT NULL,
  value      REAL    NOT NULL,
  fetched_at INTEGER NOT NULL,
  PRIMARY KEY (series, date)
) STRICT, WITHOUT ROWID;

-- News headlines of tracked stocks from KIS (stock_news.go), shared by every account. id: the KIS
-- news serial (KR cntt_usiq_srno, US news_key). at: RFC 3339 UTC. press: the provider KIS names. KIS
-- gives no article URL. Rows older than 14 days and rows of untracked symbols are pruned.
CREATE TABLE IF NOT EXISTS stock_news (
  symbol TEXT NOT NULL,
  id     TEXT NOT NULL,
  at     TEXT NOT NULL,
  title  TEXT NOT NULL,
  press  TEXT NOT NULL,
  PRIMARY KEY (symbol, id)
) STRICT, WITHOUT ROWID;

-- Marks an account puts on contests of GET /api/hackathons. contest_id: '<source>:<upstream id>'.
-- title, url and end_at keep what the contest was when marked, so a mark still shows after the
-- contest has ended and left the list ('' and NULL for marks saved before they existed; added
-- later, so appended last).
CREATE TABLE IF NOT EXISTS contest_marks (
  user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  contest_id TEXT    NOT NULL,
  status     TEXT    NOT NULL CHECK (status IN ('interested', 'applied', 'hidden')),
  updated_at INTEGER NOT NULL,
  title      TEXT    NOT NULL DEFAULT '',
  url        TEXT    NOT NULL DEFAULT '',
  end_at     TEXT,
  PRIMARY KEY (user_id, contest_id)
) STRICT;

-- What the server saw of each contest (not per account): first sight and deadline changes.
-- first_seen 0: already listed when its source was first tracked.
CREATE TABLE IF NOT EXISTS contest_seen (
  contest_id     TEXT    PRIMARY KEY,
  first_seen     INTEGER NOT NULL,
  last_seen      INTEGER NOT NULL,
  end_at         TEXT    NOT NULL,
  prev_end_at    TEXT,
  end_changed_at INTEGER
) STRICT;

-- Briefs of contests (not per account): a signed-in account requests one on the contests page,
-- the contest runner (docs/contest-runner-api.md) stores it. title, url and end_at are the
-- contest as shown when requested. The brief columns are '' / '[]' / NULL until stored_at is set;
-- a request is pending while stored_at IS NULL OR stored_at < requested_at.
-- requirements and source_urls: JSON arrays of strings.
CREATE TABLE IF NOT EXISTS contest_briefs (
  contest_id   TEXT    PRIMARY KEY,
  requested_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
  requested_at INTEGER NOT NULL,
  title        TEXT    NOT NULL,
  url          TEXT    NOT NULL,
  end_at       TEXT,
  summary_md   TEXT    NOT NULL DEFAULT '',
  eligibility  TEXT    NOT NULL DEFAULT '',
  deadline     TEXT    NOT NULL DEFAULT '',
  requirements TEXT    NOT NULL DEFAULT '[]',
  judging      TEXT    NOT NULL DEFAULT '',
  draft_md     TEXT    NOT NULL DEFAULT '',
  source_urls  TEXT    NOT NULL DEFAULT '[]',
  backend      TEXT    NOT NULL DEFAULT '',
  model        TEXT    NOT NULL DEFAULT '',
  generated_at INTEGER,
  stored_at    INTEGER
) STRICT;

-- The contest runner's latest status report (one row, id 1): report is the validated JSON body of
-- PUT /api/runner/status, received_at the server's time of receipt (staleness is judged on it).
CREATE TABLE IF NOT EXISTS runner_status (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  received_at INTEGER NOT NULL,
  report      TEXT    NOT NULL
) STRICT;

-- Runs the contest runner reported as lastRun, keyed by their end time; the latest 20 are kept.
CREATE TABLE IF NOT EXISTS runner_runs (
  at          INTEGER PRIMARY KEY,
  received_at INTEGER NOT NULL,
  contest_id  TEXT,
  result      TEXT    NOT NULL CHECK (result IN ('ok', 'failed', 'skipped')),
  backend     TEXT    NOT NULL,
  model       TEXT    NOT NULL,
  error       TEXT    NOT NULL
) STRICT;

-- Microsoft Graph (Mail.ReadBasic) grant of an account, for the mail widget.
-- refresh_token: AES-256-GCM nonce(12) || ciphertext, AAD 'microsoft_tokens:<user_id>'. Replaced whenever Microsoft rotates it.
CREATE TABLE IF NOT EXISTS microsoft_tokens (
  user_id       INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  refresh_token BLOB    NOT NULL,
  updated_at    INTEGER NOT NULL
) STRICT;

-- Gmail mailboxes (gmail.metadata grant) an account connected for the mail widget; any Google account,
-- not only the login one. google_sub: that Google account's id. At most 5 per user.
-- refresh_token: AES-256-GCM nonce(12) || ciphertext, AAD 'gmail_tokens:<user_id>:<google_sub>'.
CREATE TABLE IF NOT EXISTS gmail_tokens (
  user_id       INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  google_sub    TEXT    NOT NULL,
  email         TEXT    NOT NULL,
  refresh_token BLOB    NOT NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  PRIMARY KEY (user_id, google_sub)
) STRICT;

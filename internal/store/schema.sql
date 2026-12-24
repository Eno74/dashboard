-- SQLite schema for the ser8 server. Spec: docs/data-model.md.
-- Embedded into cmd/server and applied at startup (CREATE IF NOT EXISTS).
-- Timestamps are Unix milliseconds (UTC).
-- IDs sent to clients (todos, memo_sections) use AUTOINCREMENT so a deleted ID is
-- never reused while the other PC may still hold it in its cache.
-- Columns added later (user_id, then subject_code and section of timetable_entries,
-- then home, icon and monitor of links) are appended last in that order so that migrated
-- databases (ALTER TABLE ADD COLUMN) and fresh ones have the same column order.
-- user_id NULL marks rows created before accounts; they remain unowned.

-- An account is found by its email, the tailnet login of the request (internal/auth).
-- google_sub: the Google account id of an account the former Google sign-in made,
-- 'tailscale:<login>' of one made for a tailnet login.
CREATE TABLE IF NOT EXISTS users (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  google_sub TEXT    NOT NULL UNIQUE,
  email      TEXT    NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;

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
-- home: 1 shows the link as a start-screen shortcut (default, also for links saved before the
-- column); 0 keeps it in the dashboard links widget only.
-- icon: bytes of a custom raster icon (PNG, JPEG, GIF, WebP, ICO or BMP, at most 64 KiB);
-- NULL uses the site's own favicon. It is deleted with its row.
-- monitor: 1 lets the server check the URL for the status dot (default, also for links saved
-- before the column); 0 never asks the site.
CREATE TABLE IF NOT EXISTS links (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER REFERENCES users (id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  title    TEXT    NOT NULL,
  url      TEXT    NOT NULL,
  home     INTEGER NOT NULL DEFAULT 1 CHECK (home IN (0, 1)),
  icon     BLOB,
  monitor  INTEGER NOT NULL DEFAULT 1 CHECK (monitor IN (0, 1)),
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

-- The stock tables (stock_*, market_series, market_sentiment) of the stocks feature, which moved to the
-- separate stocks service, are no longer created or used. Existing databases keep them until the owner
-- drops them (docs/data-model.md '주식 표 정리').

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

-- The contest harness export (internal/hackathons/harness.go), pulled over ssh every 5 minutes; one
-- row, id 1. snapshot: the latest export that passed validation, re-encoded (camelCase), NULL
-- before the first; pulled_at: when it was pulled. attempted_at: the latest pull, error: its
-- failure code (NULL when it succeeded). failing_since: the first failure of the current run of
-- failures; failure_told: the Discord channel was told about that run (reset by the next success).
CREATE TABLE IF NOT EXISTS harness_export (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  snapshot      TEXT,
  pulled_at     INTEGER,
  attempted_at  INTEGER NOT NULL,
  error         TEXT,
  failing_since INTEGER,
  failure_told  INTEGER NOT NULL DEFAULT 0 CHECK (failure_told IN (0, 1))
) STRICT;

-- The contest VM's own machine as the harness export last reported it
-- (internal/hackathons/harness_host.go); one row, id 1. reading: the validated reading
-- (shared.VMHost, camelCase JSON) with the CPU use since the reading before; received_at: when
-- the pull that carried it ran.
CREATE TABLE IF NOT EXISTS harness_host (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  reading     TEXT    NOT NULL,
  received_at INTEGER NOT NULL
) STRICT;

-- Each VM reading of the last 7 days for the server status page's 24-hour charts
-- (internal/hackathons/harness_host.go): the same JSON as harness_host.reading. Pruned on insert.
CREATE TABLE IF NOT EXISTS harness_host_samples (
  at      INTEGER PRIMARY KEY,
  reading TEXT    NOT NULL
) STRICT;

-- Each contest of the latest harness snapshot and since when the dashboard has seen it in its
-- state (the first pull's time for a contest already there). Rows leave with their contest.
CREATE TABLE IF NOT EXISTS harness_states (
  contest_id TEXT    PRIMARY KEY,
  state      TEXT    NOT NULL,
  since      INTEGER NOT NULL
) STRICT;

-- The panel message a Discord bot keeps in its channel (internal/discord/panel.go): one row per bot
-- that has one ('contest'). channel_id: the channel it was posted in (a changed channel setting
-- posts a new panel there); message_id: the message the bot edits; view: the view button the
-- owner pressed last on it.
CREATE TABLE IF NOT EXISTS discord_panels (
  bot        TEXT PRIMARY KEY,
  channel_id TEXT NOT NULL,
  message_id TEXT NOT NULL,
  view       TEXT NOT NULL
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

-- Server status (internal/serverstatus), not account data. One sample a minute of the machine the
-- server runs on: CPU, memory, the fullest disk, the graphics card's use and its dedicated memory in
-- percent (NULL when unreadable or without a card).
-- Samples older than 7 days are deleted on each insert.
CREATE TABLE IF NOT EXISTS server_samples (
  at         INTEGER PRIMARY KEY,
  cpu        REAL,
  memory     REAL,
  disk       REAL,
  gpu        REAL,
  gpu_memory REAL
) STRICT;

-- Each watched service's first sighting and every change between up and down.
-- unit: the DASHBOARD_STATUS_UNITS entry without its label. Rows older than 90 days are deleted,
-- except each unit's latest.
CREATE TABLE IF NOT EXISTS server_unit_changes (
  id    INTEGER PRIMARY KEY,
  unit  TEXT    NOT NULL,
  at    INTEGER NOT NULL,
  up    INTEGER NOT NULL CHECK (up IN (0, 1)),
  state TEXT    NOT NULL
) STRICT;

CREATE INDEX IF NOT EXISTS server_unit_changes_unit ON server_unit_changes (unit, id);

-- When the machine's own backup last succeeded and last failed (Unix ms), kept because systemd
-- forgets it at a reboot. One row.
CREATE TABLE IF NOT EXISTS server_backup (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  succeeded_at INTEGER,
  failed_at    INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS harness_commands (
    request_id TEXT PRIMARY KEY,
    contest_id TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    finished_at INTEGER,
    action TEXT,
    payload BLOB NOT NULL,
    result TEXT
);
CREATE TABLE IF NOT EXISTS contest_threads (
    contest_id TEXT PRIMARY KEY,
    thread_id TEXT NOT NULL UNIQUE,
    nonce TEXT NOT NULL,
    controls TEXT NOT NULL
);

-- Gate-passed contests the owner chose to run (진행) on the progress tab
-- (internal/hackathons/harness_launch.go); a contest without a row is on hold (보류). Rows leave
-- when a stored snapshot no longer lists the contest as gate_pass.
CREATE TABLE IF NOT EXISTS contest_approvals (
  contest_id  TEXT    PRIMARY KEY,
  approved_at INTEGER NOT NULL
) STRICT;

-- The last session reply of each contest the dashboard posted to the contest's Discord thread
-- (internal/hackathons/harness_replies.go). run_id: the export's last_reply.run_id; sent: how many
-- of its messages went out (all of them once done; a reply too old to post when first seen is
-- recorded as done); updated_at: Unix ms of the last change. Rows leave with their contest.
CREATE TABLE IF NOT EXISTS harness_replies (
  contest_id TEXT    PRIMARY KEY,
  run_id     TEXT    NOT NULL,
  sent       INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;

-- The final PDFs of contests waiting for the submit approval that the dashboard posted to the
-- contest's Discord thread (internal/hackathons/harness_finals.go). sha256: the export's
-- final_files[].sha256 of a file that went out (attached, or a note with the dashboard's link
-- when Discord cannot take it); announced: 1 once the message listing the contest's files with
-- its buttons went out after it; posted_at: Unix ms. Only hashes: the PDF bytes are never stored.
-- Rows leave with their contest.
CREATE TABLE IF NOT EXISTS harness_finals (
  contest_id TEXT    NOT NULL,
  sha256     TEXT    NOT NULL,
  announced  INTEGER NOT NULL,
  posted_at  INTEGER NOT NULL,
  PRIMARY KEY (contest_id, sha256)
) STRICT;

-- The harness's weekly rounds the dashboard posted to the contest channel
-- (internal/hackathons/harness_weekly.go). round_id: the export's weekly.id; sent_at: Unix ms. A row
-- is written only after Discord took the message, so a round without one goes out with the next pull.
CREATE TABLE IF NOT EXISTS harness_weekly (
  round_id TEXT    PRIMARY KEY,
  sent_at  INTEGER NOT NULL
) STRICT;

-- The contest auto-start switch (internal/hackathons/harness_launch.go); one row, id 1, after the
-- owner first sets it. stopped_code/stopped_at: the command result that turned it off (NULL when
-- the owner set it). launched_id/launched_at: its latest accepted launch, which it waits on.
CREATE TABLE IF NOT EXISTS contest_autostart (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  enabled      INTEGER NOT NULL CHECK (enabled IN (0, 1)),
  stopped_code TEXT,
  stopped_at   INTEGER,
  launched_id  TEXT,
  launched_at  INTEGER
) STRICT;

-- Sources of the custom API widget (internal/customapi). headers: the request headers as JSON
-- [{name, value}], AES-256-GCM nonce(12) || ciphertext, AAD 'custom_apis:<user_id>:<id>'; only a
-- masked hint of each value leaves the server. template: the display template JSON
-- {list, fields: [{label, path}], limit}. ttl_seconds: how long an answer is served from the cache.
CREATE TABLE IF NOT EXISTS custom_apis (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id     INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  title       TEXT    NOT NULL,
  url         TEXT    NOT NULL,
  headers     BLOB    NOT NULL,
  template    TEXT    NOT NULL,
  ttl_seconds INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
) STRICT;

CREATE INDEX IF NOT EXISTS custom_apis_user ON custom_apis (user_id);

-- One row per account: its colour theme (internal/theme), the same on every device. mode 'dark' or
-- 'light', hue 0–359, accent '#rrggbb', background 'sky' or 'plain', contrast 0–100. The page derives
-- and contrast-checks the colours (web/src/theme/theme.ts).
CREATE TABLE IF NOT EXISTS themes (
  user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  mode       TEXT    NOT NULL CHECK (mode IN ('dark', 'light')),
  hue        INTEGER NOT NULL CHECK (hue BETWEEN 0 AND 359),
  accent     TEXT    NOT NULL,
  background TEXT    NOT NULL CHECK (background IN ('sky', 'plain')),
  contrast   INTEGER NOT NULL CHECK (contrast BETWEEN 0 AND 100),
  updated_at INTEGER NOT NULL
) STRICT;

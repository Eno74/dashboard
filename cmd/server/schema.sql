-- SQLite schema for the ser8 server. Spec: docs/data-model.md.
-- Embedded into cmd/server and applied at startup (CREATE IF NOT EXISTS).
-- Timestamps are Unix milliseconds (UTC).
-- IDs sent to clients (todos, memo_sections) use AUTOINCREMENT so a deleted ID is
-- never reused while the other PC may still hold it in its cache.

CREATE TABLE IF NOT EXISTS todos (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT    NOT NULL,
  done  INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1))
) STRICT;

-- The whole list is replaced on save; position is the display order.
CREATE TABLE IF NOT EXISTS links (
  position INTEGER PRIMARY KEY,
  title    TEXT NOT NULL,
  url      TEXT NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS memo_sections (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT    NOT NULL,
  body       TEXT    NOT NULL DEFAULT '',
  position   INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;

-- One row holding the dashboard layout document. The server does not interpret it.
CREATE TABLE IF NOT EXISTS layout (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  body       TEXT    NOT NULL CHECK (json_valid(body)),
  updated_at INTEGER NOT NULL
) STRICT;

-- semester: '{year}-{term}', term is 1, 2, summer or winter (e.g. '2026-2').
-- day: ISO weekday, 1 = Monday. start_time, end_time: 'HH:MM'.
CREATE TABLE IF NOT EXISTS timetable_entries (
  id         INTEGER PRIMARY KEY,
  semester   TEXT    NOT NULL,
  course     TEXT    NOT NULL,
  day        INTEGER NOT NULL CHECK (day BETWEEN 1 AND 7),
  start_time TEXT    NOT NULL,
  end_time   TEXT    NOT NULL,
  room       TEXT    NOT NULL DEFAULT '',
  professor  TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX IF NOT EXISTS timetable_entries_semester ON timetable_entries (semester);


// Package store opens the dashboard SQLite database and applies its schema.
package store

import (
	"database/sql"
	"embed"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaFS embed.FS

// DefaultPath is the database file used when DASHBOARD_DB is unset.
const DefaultPath = "dashboard.db"

// Open opens the SQLite file at path and applies the embedded schema.
func Open(path string) (*sql.DB, error) {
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
	if err = addContestMarkSnapshotColumns(tx); err != nil {
		return err
	}
	if err = addLinkHomeColumn(tx); err != nil {
		return err
	}
	if err = addLinkIconColumn(tx); err != nil {
		return err
	}
	if err = addLinkMonitorColumn(tx); err != nil {
		return err
	}
	if err = addServerSampleGPUColumns(tx); err != nil {
		return err
	}
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	// Sessions ended with the Google sign-in: the tailnet identity names the account now.
	if _, err = tx.Exec(`DROP TABLE IF EXISTS sessions`); err != nil {
		return err
	}
	var hasFinished bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('harness_commands') WHERE name='finished_at')").Scan(&hasFinished); err != nil {
		return err
	}
	if !hasFinished {
		if _, err = tx.Exec("ALTER TABLE harness_commands ADD COLUMN finished_at INTEGER"); err != nil {
			return err
		}
	}
	var hasAction bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('harness_commands') WHERE name='action')").Scan(&hasAction); err != nil {
		return err
	}
	if !hasAction {
		if _, err = tx.Exec("ALTER TABLE harness_commands ADD COLUMN action TEXT"); err != nil {
			return err
		}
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

// addLinkHomeColumn appends links.home. Links saved before it stay start-screen shortcuts.
func addLinkHomeColumn(tx *sql.Tx) error {
	var exists, has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'links')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('links') WHERE name = 'home')`).Scan(&has); err != nil || has {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE links ADD COLUMN home INTEGER NOT NULL DEFAULT 1 CHECK (home IN (0, 1))`)
	return err
}

// addLinkIconColumn appends links.icon. Links saved before it keep the site favicon.
// Undo: ALTER TABLE links DROP COLUMN icon.
func addLinkIconColumn(tx *sql.Tx) error {
	var exists, has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'links')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('links') WHERE name = 'icon')`).Scan(&has); err != nil || has {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE links ADD COLUMN icon BLOB`)
	return err
}

// addLinkMonitorColumn appends links.monitor. Links saved before it are checked for the status dot.
// Undo: ALTER TABLE links DROP COLUMN monitor.
func addLinkMonitorColumn(tx *sql.Tx) error {
	var exists, has bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'links')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('links') WHERE name = 'monitor')`).Scan(&has); err != nil || has {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE links ADD COLUMN monitor INTEGER NOT NULL DEFAULT 1 CHECK (monitor IN (0, 1))`)
	return err
}

// addServerSampleGPUColumns appends server_samples.gpu and gpu_memory; samples stored before them
// have no graphics card figures (NULL).
func addServerSampleGPUColumns(tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'server_samples')`).Scan(&exists); err != nil || !exists {
		return err
	}
	for _, column := range []string{"gpu", "gpu_memory"} {
		var has bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('server_samples') WHERE name = ?)`, column).Scan(&has); err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE server_samples ADD COLUMN " + column + " REAL"); err != nil {
			return err
		}
	}
	return nil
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

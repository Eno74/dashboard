package store

import (
	"path/filepath"
	"testing"
)

func TestWidenGradeBasisDropsOldTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// The table as created before 'universe', with a row and its build record.
	for _, stmt := range []string{
		`INSERT INTO users (id, google_sub, email, created_at) VALUES (1, 's', 'a@example.com', 0)`,
		`DROP TABLE stock_grades`,
		`CREATE TABLE stock_grades (user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE, symbol TEXT NOT NULL,
			date TEXT NOT NULL, grade INTEGER NOT NULL CHECK (grade BETWEEN -3 AND 3), score REAL NOT NULL CHECK (score BETWEEN 0 AND 1),
			basis TEXT NOT NULL CHECK (basis IN ('peers', 'history')), rank INTEGER, count INTEGER NOT NULL, factors TEXT NOT NULL,
			PRIMARY KEY (user_id, symbol, date)) STRICT, WITHOUT ROWID`,
		`INSERT INTO stock_grades VALUES (1, '005930', '2026-11-20', 1, 0.7, 'history', NULL, 200, '[]')`,
		`INSERT INTO stock_grade_builds (user_id, model, sources) VALUES (1, 3, '{}')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows, builds int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM stock_grades), (SELECT count(*) FROM stock_grade_builds)`).Scan(&rows, &builds); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || builds != 0 {
		t.Fatalf("%d rows, %d builds kept", rows, builds)
	}
	if _, err := db.Exec(`INSERT INTO stock_grades VALUES (1, '005930', '2026-11-20', 1, 0.7, 'universe', 3, 125, '[]')`); err != nil {
		t.Fatal(err)
	}
	// A current table is left alone.
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM stock_grades`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("%d rows after reopening, %v", rows, err)
	}
}

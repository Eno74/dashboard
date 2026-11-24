package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

func TestSessionCreatedColumnMigratesInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, _ := newTestServer(t, path)
	if _, err := s.db.Exec(`ALTER TABLE sessions DROP COLUMN created_at`); err != nil {
		t.Fatal(err)
	}
	s.db.Close()
	s, _ = newTestServer(t, path)
	var zero int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE created_at = 0`).Scan(&zero); err != nil || zero != 0 {
		t.Fatalf("migrated sessions without created_at: %d %v", zero, err)
	}
}

func TestBackupKeepsNewestFive(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", `{"title":"kept"}`), 201)
	dir := filepath.Join(t.TempDir(), "backups")
	day := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	for i := range 7 {
		if err := backupDB(s.db, dir, day.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	// A second run on the same day leaves that day's backup alone.
	if err := backupDB(s.db, dir, day.AddDate(0, 0, 6)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{"dashboard-20261103.db", "dashboard-20261104.db", "dashboard-20261105.db", "dashboard-20261106.db", "dashboard-20261107.db"}
	if !slices.Equal(names, want) {
		t.Fatalf("backups = %v", names)
	}
	copyDB, err := store.Open(filepath.Join(dir, want[4]))
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var title string
	if err := copyDB.QueryRow(`SELECT title FROM todos`).Scan(&title); err != nil || title != "kept" {
		t.Fatalf("backup content: %q %v", title, err)
	}
}

func TestURLOverridesRequireHTTPS(t *testing.T) {
	for value, want := range map[string]string{
		"":                          "https://default.test",
		"https://override.test/":    "https://override.test",
		"http://127.0.0.1:8080":     "http://127.0.0.1:8080",
		"http://evil.example":       "https://default.test",
		"https://user:pw@evil.test": "https://default.test",
		"ftp://override.test":       "https://default.test",
	} {
		t.Setenv("TEST_BASE_URL", value)
		if got := shared.EnvOr("TEST_BASE_URL", "https://default.test"); got != want {
			t.Errorf("%q -> %q, want %q", value, got, want)
		}
	}
}

package main

import (
	"database/sql"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

func TestTimetableCatalogIsUniqueOrderedAndReadOnly(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	if got := testutil.Body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK); got != "[]" {
		t.Fatalf("empty catalog = %s", got)
	}
	entry := `[{"course":"edited course","day":1,"start":"09:00","end":"09:50","room":"101","professor":""}]`
	for _, semester := range []string{"2025-2", "2026-1", "2026-summer", "2026-2", "2026-winter"} {
		testutil.Expect(t, testutil.Do(h, http.MethodPut, "/api/timetable/"+semester, entry), http.StatusNoContent)
	}
	// Multiple classes in a semester must still produce only one catalog entry.
	two := `[{"course":"edited course","day":1,"start":"09:00","end":"09:50","room":"101","professor":""},{"course":"second","day":2,"start":"10:00","end":"10:50","room":"102","professor":""}]`
	testutil.Expect(t, testutil.Do(h, http.MethodPut, "/api/timetable/2026-2", two), http.StatusNoContent)
	before := testutil.Body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK)
	got := testutil.Body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK)
	if got != `["2026-winter","2026-2","2026-summer","2026-1","2025-2"]` {
		t.Fatalf("catalog = %s", got)
	}
	if after := testutil.Body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK); after != before {
		t.Fatalf("listing semesters changed saved classes")
	}
	testutil.Expect(t, testutil.Do(h, http.MethodPut, "/api/timetable/2026-winter", `[]`), http.StatusNoContent)
	if got := testutil.Body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK); got != `["2026-2","2026-summer","2026-1","2025-2"]` {
		t.Fatalf("cleared semester remains in catalog: %s", got)
	}
}

func TestRemovedLayoutIsGoneNotAnEmptyDocument(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		testutil.Expect(t, testutil.Do(h, method, "/api/layout", `{}`), http.StatusGone)
	}
}

func TestTimetableCodeColumnsMigrateInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// After accounts, before the course codes.
	if _, err := old.Exec(`CREATE TABLE timetable_entries (id INTEGER PRIMARY KEY, semester TEXT NOT NULL, course TEXT NOT NULL,
		day INTEGER NOT NULL CHECK (day BETWEEN 1 AND 7), start_time TEXT NOT NULL, end_time TEXT NOT NULL,
		room TEXT NOT NULL DEFAULT '', professor TEXT NOT NULL DEFAULT '',
		user_id INTEGER REFERENCES users (id) ON DELETE CASCADE) STRICT;
		INSERT INTO timetable_entries (semester, course, day, start_time, end_time) VALUES ('2026-2', 'old course', 1, '09:00', '10:00');`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	columns := func(db *sql.DB) string {
		rows, err := db.Query(`SELECT name FROM pragma_table_info('timetable_entries') ORDER BY cid`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		return strings.Join(names, ",")
	}
	fresh, _ := newTestServer(t, filepath.Join(dir, "fresh.db"))
	want := columns(fresh.db)
	_ = fresh.db.Close()

	const coded = `[{"course":"new course","day":2,"start":"10:00","end":"10:50","room":"R","professor":"P","subjectCode":"109004","section":"11002"}]`
	for reopen := range 2 {
		s, h := newTestServer(t, path)
		if got := columns(s.db); got != want {
			t.Fatalf("reopen %d columns = %s, want %s", reopen, got, want)
		}
		if reopen == 0 {
			if got := testutil.Body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK); got != `[]` {
				t.Fatalf("unowned row visible: %s", got)
			}
			var subjectCode, section string
			if err := s.db.QueryRow(`SELECT subject_code, section FROM timetable_entries WHERE user_id IS NULL`).Scan(&subjectCode, &section); err != nil || subjectCode != "" || section != "" {
				t.Fatalf("migrated codes = %q, %q, err = %v", subjectCode, section, err)
			}
			testutil.Expect(t, testutil.Do(h, http.MethodPut, "/api/timetable/2026-2", coded), http.StatusNoContent)
		}
		if got := testutil.Body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK); got != coded {
			t.Fatalf("reopen %d = %s", reopen, got)
		}
		_ = s.db.Close()
	}
}

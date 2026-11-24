package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

func memoNames(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/memo/sections", "")
	testutil.Expect(t, rec, http.StatusOK)
	var out []MemoSection
	if err := jsonDecode(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, m := range out {
		if m.Position != i {
			t.Fatalf("position %d at index %d", m.Position, i)
		}
		names = append(names, m.Name)
	}
	return strings.Join(names, ",")
}

func TestMemoOrderAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	if got := testutil.Body(t, h, "GET", "/api/memo/sections", "", 200); got != "[]" {
		t.Fatalf("empty list = %s", got)
	}
	testutil.Expect(t, testutil.Do(h, "POST", "/api/memo/sections", `{"name":" "}`), 400)
	for _, n := range []string{"a", "b", "c"} {
		testutil.Expect(t, testutil.Do(h, "POST", "/api/memo/sections", `{"name":"`+n+`"}`), 201)
	}
	if got := memoNames(t, h); got != "a,b,c" {
		t.Fatalf("order = %s", got)
	}

	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/3", `{"position":0}`), 200)
	if got := memoNames(t, h); got != "c,a,b" {
		t.Fatalf("after move to front = %s", got)
	}
	// Out-of-range move is rejected and leaves the order untouched.
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/3", `{"name":"zzz","position":3}`), 400)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/3", `{"position":-1}`), 400)
	if got := memoNames(t, h); got != "c,a,b" {
		t.Fatalf("after rejected move = %s", got)
	}
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/3", `{"position":2}`), 200)
	if got := memoNames(t, h); got != "a,b,c" {
		t.Fatalf("after move to end = %s", got)
	}

	rec := testutil.Do(h, "PATCH", "/api/memo/sections/2", `{"name":"B","body":"hello"}`)
	testutil.Expect(t, rec, 200)
	if !strings.Contains(rec.Body.String(), `"name":"B","body":"hello","position":1`) {
		t.Fatalf("patch body = %s", rec.Body.String())
	}
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/2", `{"name":""}`), 400)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/99", `{"name":"x"}`), 404)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/memo/sections/x", `{}`), 400)

	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/memo/sections/1", ""), 204)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/memo/sections/1", ""), 404)
	if got := memoNames(t, h); got != "B,c" {
		t.Fatalf("after delete = %s", got)
	}
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	if got := memoNames(t, h); got != "B,c" {
		t.Fatalf("after reopen = %s", got)
	}
	// New sections go to the end; deleted IDs are not reused.
	rec = testutil.Do(h, "POST", "/api/memo/sections", `{"name":"d"}`)
	testutil.Expect(t, rec, 201)
	if !strings.Contains(rec.Body.String(), `"id":4`) || !strings.Contains(rec.Body.String(), `"position":2`) {
		t.Fatalf("create = %s", rec.Body.String())
	}
}

func TestTimetableSemesterIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-2", "", 200); got != "[]" {
		t.Fatalf("unsaved semester = %s", got)
	}
	const a = `[{"course":"Math","day":1,"start":"09:00","end":"10:15","room":"R1","professor":"P","subjectCode":"109004","section":"11002"},` +
		`{"course":"Math","day":3,"start":"09:00","end":"10:15","room":"R1","professor":"P","subjectCode":"","section":""}]`
	const b = `[{"course":"Art","day":5,"start":"13:00","end":"14:00","room":"","professor":""}]`
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", a), 204)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-2", b), 204)
	// A body without the codes (an older client) is stored with empty codes.
	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-2", "", 200); got != `[{"course":"Art","day":5,"start":"13:00","end":"14:00","room":"","professor":"","subjectCode":"","section":""}]` {
		t.Fatalf("2026-2 without codes = %s", got)
	}

	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 = %s", got)
	}
	// Replacing one semester leaves the other alone, and an empty array is valid.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-2", `[]`), 204)
	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-2", "", 200); got != "[]" {
		t.Fatalf("2026-2 = %s", got)
	}
	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 changed = %s", got)
	}

	// Invalid input is rejected without touching existing rows.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1",
		`[{"course":"X","day":1,"start":"09:00","end":"10:00","room":"","professor":""},`+
			`{"course":"Y","day":8,"start":"09:00","end":"10:00","room":"","professor":""}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"10:00","end":"09:00"}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"9:00","end":"10:00"}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"09:00","end":"10:00","subjectCode":"10900"}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"09:00","end":"10:00","section":"1100x"}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `[{"course":"X","day":1,"start":"09:00","end":"10:00","subjectCode":109004}]`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `null`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/2026-1", `{}`), 400)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable/bad", `[]`), 400)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/timetable/2026-3", ""), 400)
	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("2026-1 after rejects = %s", got)
	}
	_ = s.db.Close()
	_, h = newTestServer(t, path)
	if got := testutil.Body(t, h, "GET", "/api/timetable/2026-1", "", 200); got != a {
		t.Fatalf("after reopen = %s", got)
	}
}

func TestUnknownAPIIs404(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, "GET", "/api/nothing", ""), 404)
	testutil.Expect(t, testutil.Do(h, "POST", "/api/unknown/x", "{}"), 404)
	// no web dir configured: the homepage is absent, not a greeting
	testutil.Expect(t, testutil.Do(h, "GET", "/", ""), 404)
}

func jsonDecode(b []byte, v any) error { return json.Unmarshal(b, v) }

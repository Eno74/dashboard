package main

import (
	"net/http"
	"path/filepath"
	"testing"
)

func TestTimetableCatalogIsUniqueOrderedAndReadOnly(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	if got := body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK); got != "[]" {
		t.Fatalf("empty catalog = %s", got)
	}
	entry := `[{"course":"edited course","day":1,"start":"09:00","end":"09:50","room":"101","professor":""}]`
	for _, semester := range []string{"2025-2", "2026-1", "2026-summer", "2026-2", "2026-winter"} {
		expect(t, do(h, http.MethodPut, "/api/timetable/"+semester, entry), http.StatusNoContent)
	}
	// Multiple classes in a semester must still produce only one catalog entry.
	two := `[{"course":"edited course","day":1,"start":"09:00","end":"09:50","room":"101","professor":""},{"course":"second","day":2,"start":"10:00","end":"10:50","room":"102","professor":""}]`
	expect(t, do(h, http.MethodPut, "/api/timetable/2026-2", two), http.StatusNoContent)
	before := body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK)
	got := body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK)
	if got != `["2026-winter","2026-2","2026-summer","2026-1","2025-2"]` {
		t.Fatalf("catalog = %s", got)
	}
	if after := body(t, h, http.MethodGet, "/api/timetable/2026-2", "", http.StatusOK); after != before {
		t.Fatalf("listing semesters changed saved classes")
	}
	expect(t, do(h, http.MethodPut, "/api/timetable/2026-winter", `[]`), http.StatusNoContent)
	if got := body(t, h, http.MethodGet, "/api/timetable", "", http.StatusOK); got != `["2026-2","2026-summer","2026-1","2025-2"]` {
		t.Fatalf("cleared semester remains in catalog: %s", got)
	}
}

func TestRemovedLayoutIsGoneNotAnEmptyDocument(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		expect(t, do(h, method, "/api/layout", `{}`), http.StatusGone)
	}
}

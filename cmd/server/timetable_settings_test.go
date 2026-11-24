package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

func expectTimetableSettings(t *testing.T, h http.Handler, want string) {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/timetable-settings", "")
	testutil.Expect(t, rec, http.StatusOK)
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(rec.Body.Bytes(), &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("settings = %s, want %s", rec.Body.String(), want)
	}
}

func TestTimetableSettingsDefault(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	expectTimetableSettings(t, h, `{"semester":null,"eclassCourses":{}}`)
}

func TestTimetableSettingsRoundTripAndReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)
	body := `{"semester":"2026-2","eclassCourses":{"2026-1":{"자료구조":"A123"},"2026-2":{"운영체제":"A456"},"2026-summer":{},"2026-winter":{"겨울 강의":"A789"}}}`
	rec := testutil.Do(h, "PUT", "/api/timetable-settings", body)
	testutil.Expect(t, rec, http.StatusNoContent)
	if rec.Body.Len() != 0 {
		t.Fatalf("PUT response must be empty: %q", rec.Body.String())
	}
	expectTimetableSettings(t, h, body)
	var updatedAt int64
	if err := s.db.QueryRow(`SELECT updated_at FROM timetable_settings`).Scan(&updatedAt); err != nil || updatedAt <= 0 {
		t.Fatalf("updated_at = %d, error = %v", updatedAt, err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	_, h = newTestServer(t, path)
	expectTimetableSettings(t, h, body)
	for _, replacement := range []string{
		`{"semester":"2027-summer","eclassCourses":{"2027-summer":{"새 강의":"A1"}}}`,
		`{"semester":"2027-winter","eclassCourses":{}}`,
		`{"semester":null,"eclassCourses":{}}`,
	} {
		testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable-settings", replacement), http.StatusNoContent)
		expectTimetableSettings(t, h, replacement)
	}
}

func TestTimetableSettingsInvalidInputKeepsExisting(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	body := `{"semester":"2026-2","eclassCourses":{"2026-2":{"강의":"A123"}}}`
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable-settings", body), http.StatusNoContent)
	for _, tc := range []struct{ name, body string }{
		{"empty", ""},
		{"malformed", `{"semester":`},
		{"null document", `null`},
		{"array document", `[]`},
		{"trailing JSON", body + `{}`},
		{"trailing garbage", body + `!`},
		{"missing courses", `{"semester":null}`},
		{"null courses", `{"semester":null,"eclassCourses":null}`},
		{"array courses", `{"semester":null,"eclassCourses":[]}`},
		{"empty semester", `{"semester":"","eclassCourses":{}}`},
		{"invalid semester", `{"semester":"2026-3","eclassCourses":{}}`},
		{"number semester", `{"semester":2026,"eclassCourses":{}}`},
		{"invalid course semester", `{"semester":null,"eclassCourses":{"2026-3":{"강의":"A1"}}}`},
		{"null semester courses", `{"semester":null,"eclassCourses":{"2026-2":null}}`},
		{"array semester courses", `{"semester":null,"eclassCourses":{"2026-2":[]}}`},
		{"empty course name", `{"semester":null,"eclassCourses":{"2026-2":{"":"A1"}}}`},
		{"empty ID", `{"semester":null,"eclassCourses":{"2026-2":{"강의":""}}}`},
		{"lowercase ID", `{"semester":null,"eclassCourses":{"2026-2":{"강의":"a123"}}}`},
		{"missing digits", `{"semester":null,"eclassCourses":{"2026-2":{"강의":"A"}}}`},
		{"missing prefix", `{"semester":null,"eclassCourses":{"2026-2":{"강의":"123"}}}`},
		{"ID suffix", `{"semester":null,"eclassCourses":{"2026-2":{"강의":"A123x"}}}`},
		{"null ID", `{"semester":null,"eclassCourses":{"2026-2":{"강의":null}}}`},
		{"number ID", `{"semester":null,"eclassCourses":{"2026-2":{"강의":123}}}`},
		{"oversize JSON", `{"semester":null,"eclassCourses":{"2026-2":{"` + strings.Repeat("x", maxTimetableSettingsBody) + `":"A1"}}}`},
		{"oversize whitespace", body + strings.Repeat(" ", maxTimetableSettingsBody-len(body)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable-settings", tc.body), http.StatusBadRequest)
			expectTimetableSettings(t, h, body)
		})
	}
}

func TestTimetableSettingsBodyLimit(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	body := `{"semester":null,"eclassCourses":{}}`
	padded := body + strings.Repeat(" ", maxTimetableSettingsBody-len(body))
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/timetable-settings", padded), http.StatusNoContent)
	expectTimetableSettings(t, h, body)
}

func TestTimetableSettingsAccountIsolation(t *testing.T) {
	s, a := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	bodyA := `{"semester":"2026-2","eclassCourses":{"2026-2":{"강의":"A123"}}}`
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/timetable-settings", bodyA), http.StatusNoContent)
	b := withSession(s.routes(), signInForTest(t, s, "sub-b", "b@example.com"))
	expectTimetableSettings(t, b, `{"semester":null,"eclassCourses":{}}`)
	bodyB := `{"semester":"2027-1","eclassCourses":{"2027-1":{"강의":"A456"}}}`
	testutil.Expect(t, testutil.Do(b, "PUT", "/api/timetable-settings", bodyB), http.StatusNoContent)
	expectTimetableSettings(t, a, bodyA)
	expectTimetableSettings(t, b, bodyB)
}

package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func contestMarkList(t *testing.T, h http.Handler) []ContestMark {
	t.Helper()
	rec := do(h, "GET", "/api/contest-marks", "")
	expect(t, rec, http.StatusOK)
	var out []ContestMark
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func markIDs(marks []ContestMark) map[string]string {
	out := map[string]string{}
	for _, m := range marks {
		out[m.ID] = m.Status
	}
	return out
}

func TestContestMarks(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	other := withSession(s.routes(), signInForTest(t, s, "sub-b", "b@example.com"))

	if got := contestMarkList(t, h); len(got) != 0 {
		t.Fatalf("initial = %v", got)
	}
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":"interested"}`), http.StatusNoContent)
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"wevity:2","status":"hidden"}`), http.StatusNoContent)
	if got := markIDs(contestMarkList(t, h)); !reflect.DeepEqual(got, map[string]string{"allcon:1": "interested", "wevity:2": "hidden"}) {
		t.Fatalf("saved = %v", got)
	}
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":"applied"}`), http.StatusNoContent)
	list := contestMarkList(t, h)
	if list[0].ID != "allcon:1" || list[0].Status != "applied" || list[0].UpdatedAt < list[1].UpdatedAt {
		t.Fatalf("changed = %v", list)
	}

	// Another account sees nothing of these.
	if got := contestMarkList(t, other); len(got) != 0 {
		t.Fatalf("other account = %v", got)
	}
	expect(t, do(other, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":null}`), http.StatusNoContent)
	if got := markIDs(contestMarkList(t, h)); got["allcon:1"] != "applied" {
		t.Fatalf("other account deleted: %v", got)
	}

	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":null}`), http.StatusNoContent)
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"wevity:2"}`), http.StatusNoContent)
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"wevity:404"}`), http.StatusNoContent)
	if got := contestMarkList(t, h); len(got) != 0 {
		t.Fatalf("after delete = %v", got)
	}
}

func TestContestMarkErrors(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	long := `{"id":"allcon:` + strings.Repeat("x", 600) + `","status":"hidden"}`
	for _, body := range []string{
		`{"id":"Allcon:1","status":"hidden"}`,
		`{"id":"a:1","status":"hidden"}`,
		`{"id":"allcon:","status":"hidden"}`,
		`{"id":"","status":"hidden"}`,
		long,
		`{"id":"allcon:1","status":"done"}`,
		`{"id":"allcon:1","status":""}`,
		`not json`,
		`{"id":"allcon:1","status":"hidden"} {}`,
	} {
		expect(t, do(h, "PUT", "/api/contest-marks", body), http.StatusBadRequest)
	}
	if got := contestMarkList(t, h); len(got) != 0 {
		t.Fatalf("saved on error: %v", got)
	}

	// The per-account cap: a new mark past 2000 is refused, changing an existing one is not.
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"allcon:0","status":"hidden"}`), http.StatusNoContent)
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1999)
		INSERT INTO contest_marks (user_id, contest_id, status, updated_at)
		SELECT (SELECT user_id FROM contest_marks LIMIT 1), 'allcon:' || (i + 1000), 'hidden', ? FROM n`, nowMillis()); err != nil {
		t.Fatal(err)
	}
	rec := do(h, "PUT", "/api/contest-marks", `{"id":"allcon:new","status":"hidden"}`)
	expect(t, rec, http.StatusBadRequest)
	if rec.Body.String() != "too many marks\n" {
		t.Errorf("cap body = %q", rec.Body.String())
	}
	expect(t, do(h, "PUT", "/api/contest-marks", `{"id":"allcon:0","status":"applied"}`), http.StatusNoContent)
}

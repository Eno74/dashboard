package hackathons

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dashboard/internal/shared"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

func contestMarkList(t *testing.T, h http.Handler) []ContestMark {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/contest-marks", "")
	testutil.Expect(t, rec, http.StatusOK)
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
	other := testutil.AsUser(s.routes(), testutil.AddUser(t, s.db, "sub-b", "b@example.com"))

	if got := contestMarkList(t, h); len(got) != 0 {
		t.Fatalf("initial = %v", got)
	}
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":"interested"}`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"wevity:2","status":"hidden"}`), http.StatusNoContent)
	if got := markIDs(contestMarkList(t, h)); !reflect.DeepEqual(got, map[string]string{"allcon:1": "interested", "wevity:2": "hidden"}) {
		t.Fatalf("saved = %v", got)
	}
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":"applied"}`), http.StatusNoContent)
	list := contestMarkList(t, h)
	if list[0].ID != "allcon:1" || list[0].Status != "applied" || list[0].UpdatedAt < list[1].UpdatedAt {
		t.Fatalf("changed = %v", list)
	}

	// Another account sees nothing of these.
	if got := contestMarkList(t, other); len(got) != 0 {
		t.Fatalf("other account = %v", got)
	}
	testutil.Expect(t, testutil.Do(other, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":null}`), http.StatusNoContent)
	if got := markIDs(contestMarkList(t, h)); got["allcon:1"] != "applied" {
		t.Fatalf("other account deleted: %v", got)
	}

	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":null}`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"wevity:2"}`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"wevity:404"}`), http.StatusNoContent)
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
		`{"id":"allcon:1","status":"applied","url":"http://example.org/1"}`,
		`{"id":"allcon:1","status":"applied","url":"https://example.org/` + strings.Repeat("a", 1000) + `"}`,
		`{"id":"allcon:1","status":"applied","title":"` + strings.Repeat("가", 501) + `"}`,
		`{"id":"allcon:1","status":"applied","end":"soon"}`,
	} {
		testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", body), http.StatusBadRequest)
	}
	if got := contestMarkList(t, h); len(got) != 0 {
		t.Fatalf("saved on error: %v", got)
	}

	// The per-account cap: a new mark past 2000 is refused, changing an existing one is not.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:0","status":"hidden"}`), http.StatusNoContent)
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1999)
		INSERT INTO contest_marks (user_id, contest_id, status, updated_at)
		SELECT (SELECT user_id FROM contest_marks LIMIT 1), 'allcon:' || (i + 1000), 'hidden', ? FROM n`, shared.NowMillis()); err != nil {
		t.Fatal(err)
	}
	rec := testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:new","status":"hidden"}`)
	testutil.Expect(t, rec, http.StatusBadRequest)
	if rec.Body.String() != "too many marks\n" {
		t.Errorf("cap body = %q", rec.Body.String())
	}
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:0","status":"applied"}`), http.StatusNoContent)
}

// A mark keeps the contest's title, link and end, so an applied contest still shows after it
// leaves the list; saving without them (an older page) keeps what was stored.
func TestContestMarkSnapshot(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks",
		`{"id":"allcon:1","status":"interested","title":" 청년 공모전 ","url":"https://example.org/1","end":"2026-11-30"}`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"allcon:1","status":"applied"}`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/contest-marks", `{"id":"wevity:2","status":"hidden"}`), http.StatusNoContent)
	got := map[string]ContestMark{}
	for _, m := range contestMarkList(t, h) {
		m.UpdatedAt = 0
		got[m.ID] = m
	}
	end := "2026-11-30"
	want := map[string]ContestMark{
		"allcon:1": {ID: "allcon:1", Status: "applied", Title: "청년 공모전", URL: "https://example.org/1", End: &end},
		"wevity:2": {ID: "wevity:2", Status: "hidden"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marks = %+v", got)
	}
	rec := testutil.Do(h, "GET", "/api/contest-marks", "")
	if !strings.Contains(rec.Body.String(), `"id":"wevity:2","status":"hidden","updatedAt":`) || !strings.Contains(rec.Body.String(), `"title":"","url":"","end":null`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

// A database made before the snapshot columns gains them, and its marks list with none.
func TestContestMarkSnapshotMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE contest_marks; CREATE TABLE contest_marks (
		user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE, contest_id TEXT NOT NULL,
		status TEXT NOT NULL CHECK (status IN ('interested', 'applied', 'hidden')), updated_at INTEGER NOT NULL,
		PRIMARY KEY (user_id, contest_id)) STRICT`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, h := newTestServer(t, path)
	var uid int64
	if err := s.db.QueryRow(`SELECT id FROM users LIMIT 1`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO contest_marks (user_id, contest_id, status, updated_at) VALUES (?, 'allcon:1', 'applied', ?)`, uid, shared.NowMillis()); err != nil {
		t.Fatal(err)
	}
	if got := contestMarkList(t, h); len(got) != 1 || got[0].Title != "" || got[0].End != nil {
		t.Fatalf("marks = %+v", got)
	}
}

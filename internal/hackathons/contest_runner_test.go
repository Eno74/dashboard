package hackathons

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

const testRunnerToken = "test-runner-token-0123456789abcdef"

// runnerDo sends one request as the runner does: no cookie, no Origin, the given Authorization.
func runnerDo(h http.Handler, method, target, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// newRunnerServer is newTestServer with the runner token set; runner is the mux without a session.
func newRunnerServer(t *testing.T) (s *Server, user, runner http.Handler) {
	t.Helper()
	t.Setenv(runnerTokenEnv, testRunnerToken)
	s, user = newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	return s, user, s.routes()
}

const runnerAuth = "Bearer " + testRunnerToken

func requestBrief(t *testing.T, h http.Handler, id string) {
	t.Helper()
	body := fmt.Sprintf(`{"id":%q,"title":"Contest %s","url":"https://example.com/%s","end":"2031-12-01"}`, id, id, id)
	testutil.Expect(t, testutil.Do(h, "POST", "/api/contest-briefs/requests", body), http.StatusNoContent)
}

func pendingIDs(t *testing.T, runner http.Handler) []string {
	t.Helper()
	rec := runnerDo(runner, "GET", "/api/runner/contests?status=pending", runnerAuth, "")
	testutil.Expect(t, rec, http.StatusOK)
	var out []RunnerContest
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, c := range out {
		ids = append(ids, c.ID)
	}
	return ids
}

func briefStates(t *testing.T, h http.Handler) map[string]ContestBriefState {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/contest-briefs", "")
	testutil.Expect(t, rec, http.StatusOK)
	var out []ContestBriefState
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	m := map[string]ContestBriefState{}
	for _, b := range out {
		m[b.ID] = b
	}
	return m
}

func briefBody(id, summary string) string {
	b, _ := json.Marshal(map[string]any{
		"id": id, "summaryMd": summary, "eligibility": "대학생", "deadline": "2031-12-01 23:59",
		"requirements": []string{"기획서"}, "judging": "창의성", "draftMd": "# 초안",
		"sourceUrls": []string{"https://example.com/rules", "http://example.org/faq"}, "backend": "claude-code", "model": "test-model",
		"generatedAt": 1764000000000,
	})
	return string(b)
}

func TestRunnerAPIOffWithoutToken(t *testing.T) {
	for _, token := range []string{"", "too-short-token"} {
		t.Setenv(runnerTokenEnv, token)
		s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
		for _, auth := range []string{"", "Bearer " + token, runnerAuth} {
			testutil.Expect(t, runnerDo(s.routes(), "GET", "/api/runner/contests?status=pending", auth, ""), http.StatusNotFound)
			testutil.Expect(t, runnerDo(s.routes(), "PUT", "/api/runner/briefs", auth, briefBody("devpost:1", "x")), http.StatusNotFound)
			testutil.Expect(t, runnerDo(s.routes(), "PUT", "/api/runner/status", auth, statusBody(nil)), http.StatusNotFound)
		}
	}
}

func TestRunnerAPINeedsTheToken(t *testing.T) {
	_, user, runner := newRunnerServer(t)
	for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer wrong-token-0123456789abcdef0123", "Basic " + testRunnerToken,
		testRunnerToken, "Bearer " + testRunnerToken + "x", "Bearer  " + testRunnerToken} {
		rec := runnerDo(runner, "GET", "/api/runner/contests?status=pending", auth, "")
		testutil.Expect(t, rec, http.StatusUnauthorized)
		if rec.Header().Get("WWW-Authenticate") != "Bearer" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%q: headers %v", auth, rec.Header())
		}
		testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", auth, briefBody("devpost:1", "x")), http.StatusUnauthorized)
		testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/status", auth, statusBody(nil)), http.StatusUnauthorized)
	}
	// Two Authorization headers are refused even when one is right.
	req := httptest.NewRequest("GET", "/api/runner/contests?status=pending", nil)
	req.Header.Add("Authorization", runnerAuth)
	req.Header.Add("Authorization", runnerAuth)
	rec := httptest.NewRecorder()
	runner.ServeHTTP(rec, req)
	testutil.Expect(t, rec, http.StatusUnauthorized)

	// A signed-in account is not the runner.
	testutil.Expect(t, testutil.Do(user, "GET", "/api/runner/contests?status=pending", ""), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(user, "PUT", "/api/runner/briefs", briefBody("devpost:1", "x")), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(user, "PUT", "/api/runner/status", statusBody(nil)), http.StatusUnauthorized)
	// The scheme is case-insensitive.
	testutil.Expect(t, runnerDo(runner, "GET", "/api/runner/contests?status=pending", "bearer "+testRunnerToken, ""), http.StatusOK)
	// The runner token is not a session.
	testutil.Expect(t, runnerDo(runner, "GET", "/api/contest-briefs", runnerAuth, ""), http.StatusUnauthorized)
	testutil.Expect(t, runnerDo(runner, "POST", "/api/contest-briefs/requests", runnerAuth, `{"id":"devpost:1","title":"t","url":"https://e.com"}`), http.StatusUnauthorized)
	testutil.Expect(t, runnerDo(runner, "GET", "/api/contest-runner", runnerAuth, ""), http.StatusUnauthorized)
}

func TestRunnerBriefRoundTrip(t *testing.T) {
	s, user, runner := newRunnerServer(t)
	if got := pendingIDs(t, runner); len(got) != 0 {
		t.Fatalf("initial pending = %v", got)
	}
	requestBrief(t, user, "devpost:1")
	// Requests in the same millisecond fall back to id order; keep the request times apart.
	time.Sleep(2 * time.Millisecond)
	requestBrief(t, user, "devevent:https://example.com/a/b")
	if got := pendingIDs(t, runner); !reflect.DeepEqual(got, []string{"devpost:1", "devevent:https://example.com/a/b"}) {
		t.Fatalf("pending = %v", got)
	}
	rec := runnerDo(runner, "GET", "/api/runner/contests?status=pending", runnerAuth, "")
	if !strings.Contains(rec.Body.String(), `"url":"https://example.com/devpost:1","end":"2031-12-01"`) {
		t.Fatalf("list body = %s", rec.Body)
	}
	if states := briefStates(t, user); states["devpost:1"].Status != "requested" || states["devpost:1"].StoredAt != nil {
		t.Fatalf("requested state = %+v", states["devpost:1"])
	}
	testutil.Expect(t, testutil.Do(user, "GET", "/api/contest-briefs/brief?id=devpost:1", ""), http.StatusNotFound)
	testutil.Expect(t, runnerDo(runner, "GET", "/api/runner/contests", runnerAuth, ""), http.StatusBadRequest)

	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:1", "## 요약")), http.StatusNoContent)
	if got := pendingIDs(t, runner); !reflect.DeepEqual(got, []string{"devevent:https://example.com/a/b"}) {
		t.Fatalf("pending after store = %v", got)
	}
	done := briefStates(t, user)["devpost:1"]
	if done.Status != "done" || done.StoredAt == nil || *done.Model != "test-model" || *done.GeneratedAt != 1764000000000 {
		t.Fatalf("done state = %+v", done)
	}
	rec = testutil.Do(user, "GET", "/api/contest-briefs/brief?id=devpost:1", "")
	testutil.Expect(t, rec, http.StatusOK)
	var got ContestBrief
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := ContestBrief{ID: "devpost:1", SummaryMD: "## 요약", Eligibility: "대학생", Deadline: "2031-12-01 23:59", Requirements: []string{"기획서"},
		Judging: "창의성", DraftMD: "# 초안", SourceURLs: []string{"https://example.com/rules", "http://example.org/faq"},
		Backend: "claude-code", Model: "test-model", GeneratedAt: 1764000000000, StoredAt: *done.StoredAt}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("brief = %+v", got)
	}

	// Storing the same brief again is a no-op, store time included.
	if _, err := s.db.Exec(`UPDATE contest_briefs SET stored_at = stored_at - 1000, requested_at = requested_at - 1000`); err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:1", "## 요약")), http.StatusNoContent)
	if again := briefStates(t, user)["devpost:1"]; *again.StoredAt != *done.StoredAt-1000 || again.Status != "done" {
		t.Fatalf("identical store changed it: %+v", again)
	}

	// Requested again: pending, the old brief still readable; the same brief again does not answer it, a new one does.
	requestBrief(t, user, "devpost:1")
	if again := briefStates(t, user)["devpost:1"]; again.Status != "requested" || again.StoredAt == nil {
		t.Fatalf("re-requested state = %+v", again)
	}
	testutil.Expect(t, testutil.Do(user, "GET", "/api/contest-briefs/brief?id=devpost:1", ""), http.StatusOK)
	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:1", "## 요약")), http.StatusNoContent)
	if got := pendingIDs(t, runner); len(got) != 2 {
		t.Fatalf("identical retry answered the new request: %v", got)
	}
	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:1", "## 새 요약")), http.StatusNoContent)
	if got := pendingIDs(t, runner); !reflect.DeepEqual(got, []string{"devevent:https://example.com/a/b"}) {
		t.Fatalf("pending after new brief = %v", got)
	}

	// A waiting contest keeps its place when requested again.
	before := briefStates(t, user)["devevent:https://example.com/a/b"].RequestedAt
	requestBrief(t, user, "devevent:https://example.com/a/b")
	if after := briefStates(t, user)["devevent:https://example.com/a/b"].RequestedAt; after != before {
		t.Fatalf("requestedAt moved %d -> %d", before, after)
	}
}

func TestRunnerBriefRejects(t *testing.T) {
	_, user, runner := newRunnerServer(t)
	requestBrief(t, user, "devpost:1")
	valid := briefBody("devpost:1", "요약")
	with := func(field string, value any) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(valid), &m)
		if value == nil {
			m[field] = nil
		} else {
			m[field] = value
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	without := func(field string) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(valid), &m)
		delete(m, field)
		b, _ := json.Marshal(m)
		return string(b)
	}
	for _, tc := range []struct {
		name, body, want string
	}{
		{"not json", `{`, "body must be a contest brief"},
		{"trailing", valid + `{}`, "body must be a contest brief"},
		{"unknown field", with("html", "<b>"), "body must be a contest brief"},
		{"missing field", without("judging"), "body must be a contest brief"},
		{"null field", with("draftMd", nil), "body must be a contest brief"},
		{"wrong type", with("requirements", "one"), "body must be a contest brief"},
		{"fractional time", with("generatedAt", 1.5), "body must be a contest brief"},
		{"too large", with("draftMd", strings.Repeat("a", maxRunnerBody)), "body too large"},
		{"bad id", with("id", "nope"), "invalid id"},
		{"empty summary", with("summaryMd", ""), "invalid summaryMd"},
		{"long summary", with("summaryMd", strings.Repeat("가", maxBriefSummary+1)), "invalid summaryMd"},
		{"long deadline", with("deadline", strings.Repeat("a", maxBriefDeadline+1)), "invalid deadline"},
		{"empty requirement", with("requirements", []string{""}), "invalid requirements"},
		{"null requirement", with("requirements", []any{nil}), "invalid requirements"},
		{"too many requirements", with("requirements", make([]string, maxBriefItems+1)), "invalid requirements"},
		{"javascript source", with("sourceUrls", []string{"javascript:alert(1)"}), "invalid sourceUrls"},
		{"relative source", with("sourceUrls", []string{"/rules"}), "invalid sourceUrls"},
		{"empty model", with("model", ""), "invalid model"},
		{"missing backend", without("backend"), "body must be a contest brief"},
		{"bad backend", with("backend", "Claude Code"), "invalid backend"},
		{"future generatedAt", with("generatedAt", int64(1)<<50), "invalid generatedAt"},
		{"zero generatedAt", with("generatedAt", 0), "invalid generatedAt"},
	} {
		rec := runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, tc.body)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != tc.want {
			t.Errorf("%s: %d %q, want 400 %q", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
	rec := runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:2", "요약"))
	if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "unknown contest" {
		t.Fatalf("unknown contest: %d %q", rec.Code, rec.Body)
	}
	if got := pendingIDs(t, runner); !reflect.DeepEqual(got, []string{"devpost:1"}) {
		t.Fatalf("a rejected brief changed the queue: %v", got)
	}
}

func TestContestBriefRequests(t *testing.T) {
	_, user, _ := newRunnerServer(t)
	for _, body := range []string{
		`{`, `{"id":"nope","title":"t","url":"https://e.com"}`, `{"id":"devpost:1","title":" ","url":"https://e.com"}`,
		`{"id":"devpost:1","title":"t","url":"javascript:alert(1)"}`, `{"id":"devpost:1","title":"t","url":""}`,
		`{"id":"devpost:1","title":"t","url":"https://e.com","end":"soon"}`,
	} {
		testutil.Expect(t, testutil.Do(user, "POST", "/api/contest-briefs/requests", body), http.StatusBadRequest)
	}
	for i := range maxPendingBriefs {
		requestBrief(t, user, fmt.Sprintf("devpost:%d", i))
	}
	rec := testutil.Do(user, "POST", "/api/contest-briefs/requests", `{"id":"devpost:x","title":"t","url":"https://e.com"}`)
	if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != "too many pending requests" {
		t.Fatalf("over the cap: %d %q", rec.Code, rec.Body)
	}
	// Asking again for one already waiting is not a new request.
	requestBrief(t, user, "devpost:0")
	testutil.Expect(t, testutil.Do(user, "GET", "/api/contest-briefs/brief?id=bad", ""), http.StatusBadRequest)
}

func TestContestBriefListShowsContestAndFailure(t *testing.T) {
	s, user, runner := newRunnerServer(t)
	requestBrief(t, user, "devpost:1")
	got := briefStates(t, user)["devpost:1"]
	if got.Title != "Contest devpost:1" || got.URL != "https://example.com/devpost:1" || got.End == nil || *got.End != "2031-12-01" || got.Failure != nil {
		t.Fatalf("requested = %+v", got)
	}
	requested := got.RequestedAt
	run := func(at int64, result, errText string) map[string]any {
		return map[string]any{"lastRun": map[string]any{"at": at, "contestId": "devpost:1", "result": result, "backend": "deepseek", "model": "deepseek-chat", "error": errText}}
	}

	// A failure from before the request is not this request's.
	putStatus(t, runner, statusBody(run(requested-1, "failed", "old")))
	if got := briefStates(t, user)["devpost:1"]; got.Failure != nil {
		t.Fatalf("earlier failure shown: %+v", got.Failure)
	}
	// The latest failure since the request; a skipped run after it does not clear it.
	putStatus(t, runner, statusBody(run(requested+1, "failed", "first")))
	putStatus(t, runner, statusBody(run(requested+2, "failed", "<b>timeout</b>")))
	putStatus(t, runner, statusBody(run(requested+3, "skipped", "")))
	want := ContestBriefFailure{At: requested + 2, Backend: "deepseek", Model: "deepseek-chat", Error: "<b>timeout</b>"}
	if got := briefStates(t, user)["devpost:1"]; got.Status != "requested" || got.Failure == nil || *got.Failure != want {
		t.Fatalf("failed = %+v", got)
	}

	// A stored brief answers the request: done, no failure. Asked again, the old failure is past.
	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/briefs", runnerAuth, briefBody("devpost:1", "요약")), http.StatusNoContent)
	if got := briefStates(t, user)["devpost:1"]; got.Status != "done" || got.Failure != nil {
		t.Fatalf("done = %+v", got)
	}
	if _, err := s.db.Exec(`UPDATE contest_briefs SET stored_at = ?`, requested+10); err != nil {
		t.Fatal(err)
	}
	requestBrief(t, user, "devpost:1")
	if got := briefStates(t, user)["devpost:1"]; got.Status != "requested" || got.Failure != nil {
		t.Fatalf("re-requested = %+v", got)
	}
}

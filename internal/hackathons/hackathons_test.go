package hackathons

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

// hackathonTestNow is the fixed "now" the fixtures are written against.
var hackathonTestNow = time.Date(2026, 11, 19, 12, 0, 0, 0, shared.Seoul)

const devpostPage1 = `{"hackathons":[
	{"id":1,"title":"Alpha","url":"https://alpha.devpost.com/","organization_name":"Org A",
	 "displayed_location":{"location":"Online"},"open_state":"open",
	 "submission_period_dates":"Oct 30 - Dec 04, 2026","themes":[{"name":"AI"},{"name":"Web"}],
	 "prize_amount":"$<span data-currency-value>100,000</span>","invite_only":false},
	{"id":2,"title":"Beta","url":"https://beta.devpost.com/","organization_name":"",
	 "displayed_location":{"location":"Online"},"open_state":"open",
	 "submission_period_dates":"Nov 11 - 30, 2026","themes":[],
	 "prize_amount":"$<span data-currency-value>0</span>","invite_only":false}
],"meta":{"total_count":8,"per_page":2}}`

const devpostPage2 = `{"hackathons":[
	{"id":3,"title":"Gamma","url":"https://gamma.devpost.com/","organization_name":"Org G",
	 "displayed_location":{"location":"Online"},"open_state":"upcoming",
	 "submission_period_dates":"Dec 15, 2026 - Jan 10, 2027","themes":[{"name":"Games"}],
	 "prize_amount":"&euro;<span data-currency-value>5,000</span>","invite_only":false},
	{"id":4,"title":"Delta","url":"https://delta.devpost.com/","organization_name":"Org D",
	 "displayed_location":{"location":"Online"},"open_state":"open",
	 "submission_period_dates":"Nov 20, 2026","themes":[],"prize_amount":"","invite_only":false},
	{"id":5,"title":"Invite","url":"https://invite.devpost.com/","submission_period_dates":"Nov 20, 2026","invite_only":true},
	{"id":6,"title":"Plain","url":"http://plain.devpost.com/","submission_period_dates":"Nov 20, 2026"},
	{"id":7,"title":"Soon","url":"https://soon.devpost.com/","submission_period_dates":"TBD"},
	{"id":8,"title":"Echo","url":"https://echo.devpost.com/","organization_name":"Org E",
	 "submission_period_dates":"Dec 28 - Jan 03, 2027","themes":[],"prize_amount":"$<span>1,000</span>"}
],"meta":{"total_count":8,"per_page":2}}`

// fakeHackathonUpstreams serves the Dev-Event README and the Devpost pages; fail flags
// switch an upstream to HTTP 500.
type fakeHackathonUpstreams struct {
	deveventFail, devpostFail, devpostPage2Fail atomic.Bool
	deveventHits, devpostHits                   atomic.Int32
}

func newFakeHackathonUpstreams(t *testing.T) *fakeHackathonUpstreams {
	t.Helper()
	readme, err := os.ReadFile(filepath.Join("testdata", "hackathons_devevent.md"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHackathonUpstreams{}
	devevent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.deveventHits.Add(1)
		if f.deveventFail.Load() || r.URL.Path != "/brave-people/Dev-Event/master/README.md" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		w.Write(readme)
	}))
	t.Cleanup(devevent.Close)
	devpost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.devpostHits.Add(1)
		q := r.URL.Query()
		if f.devpostFail.Load() || r.URL.Path != "/api/hackathons" || q.Get("challenge_type[]") != "online" ||
			!reflect.DeepEqual(q["status[]"], []string{"upcoming", "open"}) || q.Get("order_by") != "deadline" ||
			q.Get("per_page") != "40" || r.Header.Get("User-Agent") == "" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		switch q.Get("page") {
		case "1":
			w.Write([]byte(devpostPage1))
		case "2":
			if f.devpostPage2Fail.Load() {
				http.Error(w, "nope", http.StatusInternalServerError)
				return
			}
			w.Write([]byte(devpostPage2))
		default:
			w.Write([]byte(`{"hackathons":[],"meta":{"total_count":8,"per_page":2}}`))
		}
	}))
	t.Cleanup(devpost.Close)
	t.Setenv("DEVEVENT_BASE_URL", devevent.URL)
	t.Setenv("DEVPOST_BASE_URL", devpost.URL)
	// Handler tests cover the merge with these two; the other sources have their own fetch tests.
	all := hackathonSources
	hackathonSources = all[:2]
	resetHackathonCaches()
	t.Cleanup(func() {
		hackathonSources = all
		resetHackathonCaches()
	})
	return f
}

func TestParseDevEvent(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("testdata", "hackathons_devevent.md"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseDevEvent(readme)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hackathon{
		{ID: "devevent:https://example.com/jeju", Source: "devevent", Title: "제주 AI 챌린지", URL: "https://example.com/jeju",
			Host: "제주테크노파크", Online: true, Places: []HackathonPlace{}, Free: new(true), Fields: []string{"hackathon"}, Tags: []string{"AI"},
			PeriodKind: "apply", Start: new("2026-10-26T10:00:00+09:00"), End: "2026-11-20T10:00:00+09:00"},
		{ID: "devevent:https://example.com/notion", Source: "devevent", Title: "Notion AI Hackathon Seoul", URL: "https://example.com/notion",
			Host: "Team.HUMAN (Notion Korea 지원)", Places: []HackathonPlace{{Country: "KR", Region: "서울", Label: "서울 서초구"}},
			Free: new(true), Fields: []string{"hackathon"}, Tags: []string{"AI"},
			PeriodKind: "event", Start: new("2026-11-21T10:00:00+09:00"), End: "2026-11-21T19:00:00+09:00"},
		{ID: "devevent:https://example.com/dino", Source: "devevent", Title: "[2회차] 디노티시아 해커톤", URL: "https://example.com/dino",
			Host: "디노티시아", Online: true, Places: []HackathonPlace{{Country: "KR", Region: "경기", Label: "경기 성남시"}},
			Free: new(false), Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "apply", Start: new("2026-11-02"), End: "2026-11-28"},
		{ID: "devevent:https://example.com/ended", Source: "devevent", Title: "Ended contest", URL: "https://example.com/ended",
			Online: true, Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "apply", Start: new("2026-10-29"), End: "2026-11-18T23:59:00+09:00"},
		{ID: "devevent:https://example.com/point", Source: "devevent", Title: "Single point", URL: "https://example.com/point",
			Places: []HackathonPlace{{Country: "KR", Region: "인천", Label: "인천 연수구"}}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "event", Start: new("2026-11-30T11:00:00+09:00"), End: "2026-11-30T11:00:00+09:00"},
		// Bare 오프라인 has no place; a long window starting >6 months before the heading stays in its year.
		{ID: "devevent:https://example.com/long", Source: "devevent", Title: "Long window", URL: "https://example.com/long",
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "apply", Start: new("2026-04-01"), End: "2026-11-30"},
		// December section with a January date rolls into the next year.
		{ID: "devevent:https://example.com/newyear", Source: "devevent", Title: "New Year contest", URL: "https://example.com/newyear",
			Online: true, Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "apply", Start: new("2026-12-01"), End: "2027-01-15"},
		// January section with a December date belongs to the previous year.
		{ID: "devevent:https://example.com/winter", Source: "devevent", Title: "Winter contest", URL: "https://example.com/winter",
			Online: true, Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "apply", Start: new("2026-12-20"), End: "2027-01-31"},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		t.Fatalf("parsed =\n%s", gotJSON)
	}

	if _, err := parseDevEvent([]byte("# Dev-Event\n\n## 지난 행사 기록\n- __[x](https://example.com/x)__\n")); err == nil {
		t.Errorf("README without month sections parsed without error")
	}
}

func TestFetchDevpost(t *testing.T) {
	f := newFakeHackathonUpstreams(t)
	base := os.Getenv("DEVPOST_BASE_URL")
	got, err := fetchDevpost(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	// Page 1 is full (per_page 2), page 2 reaches total_count: no third request.
	if hits := f.devpostHits.Load(); hits != 2 {
		t.Errorf("devpost requests = %d, want 2", hits)
	}
	want := []Hackathon{
		{ID: "devpost:1", Source: "devpost", Title: "Alpha", URL: "https://alpha.devpost.com/", Host: "Org A", Online: true,
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{"AI", "Web"}, Prize: "$100,000", PeriodKind: "submission",
			Start: new("2026-10-30"), End: "2026-12-04"},
		{ID: "devpost:2", Source: "devpost", Title: "Beta", URL: "https://beta.devpost.com/", Online: true,
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{}, PeriodKind: "submission", Start: new("2026-11-11"), End: "2026-11-30"},
		{ID: "devpost:3", Source: "devpost", Title: "Gamma", URL: "https://gamma.devpost.com/", Host: "Org G", Online: true,
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{"Games"}, Prize: "€5,000", PeriodKind: "submission",
			Start: new("2026-12-15"), End: "2027-01-10"},
		{ID: "devpost:4", Source: "devpost", Title: "Delta", URL: "https://delta.devpost.com/", Host: "Org D", Online: true,
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{}, PeriodKind: "submission", Start: new("2026-11-20"), End: "2026-11-20"},
		{ID: "devpost:8", Source: "devpost", Title: "Echo", URL: "https://echo.devpost.com/", Host: "Org E", Online: true,
			Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{}, Prize: "$1,000", PeriodKind: "submission",
			Start: new("2026-12-28"), End: "2027-01-03"},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		t.Fatalf("parsed =\n%s", gotJSON)
	}

	// A later page failing keeps the pages already read; page 1 failing fails the source.
	f.devpostPage2Fail.Store(true)
	got, err = fetchDevpost(context.Background(), base)
	if err != nil || len(got) != 2 {
		t.Errorf("page 2 failure: %d items, err %v", len(got), err)
	}
	f.devpostFail.Store(true)
	if _, err := fetchDevpost(context.Background(), base); err == nil {
		t.Errorf("page 1 failure did not fail the source")
	}
}

func getHackathonList(t *testing.T, h http.Handler, status int) (HackathonList, string) {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/hackathons", "")
	testutil.Expect(t, rec, status)
	raw := rec.Body.String()
	var list HackathonList
	if status == http.StatusOK {
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("content type = %q", ct)
		}
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatal(err)
		}
	}
	return list, raw
}

func hackathonTitles(list HackathonList) []string {
	titles := []string{}
	for _, h := range list.Items {
		titles = append(titles, h.Title)
	}
	return titles
}

func TestGetHackathons(t *testing.T) {
	now := hackathonTestNow
	orig := hackathonNow
	hackathonNow = func() time.Time { return now }
	t.Cleanup(func() { hackathonNow = orig })
	f := newFakeHackathonUpstreams(t)
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))

	devevent := []string{"제주 AI 챌린지", "Notion AI Hackathon Seoul", "[2회차] 디노티시아 해커톤", "Single point",
		"Long window", "New Year contest", "Winter contest"}

	// One source failing: the other source is served and the failed one is named.
	f.devpostFail.Store(true)
	list, _ := getHackathonList(t, h, http.StatusOK)
	if !reflect.DeepEqual(list.Failed, []string{"devpost"}) || !reflect.DeepEqual(hackathonTitles(list), devevent) {
		t.Fatalf("devpost down: failed %v, titles %v", list.Failed, hackathonTitles(list))
	}

	// Failure TTL is 5 minutes; after it Devpost is asked again and both are merged by end.
	f.devpostFail.Store(false)
	now = now.Add(6 * time.Minute)
	list, raw := getHackathonList(t, h, http.StatusOK)
	merged := []string{"제주 AI 챌린지", "Delta", "Notion AI Hackathon Seoul", "[2회차] 디노티시아 해커톤", "Single point",
		"Beta", "Long window", "Alpha", "Echo", "Gamma", "New Year contest", "Winter contest"}
	if !reflect.DeepEqual(hackathonTitles(list), merged) || !strings.Contains(raw, `"failed":[]`) {
		t.Fatalf("merged: titles %v, body %s", hackathonTitles(list), raw)
	}
	for _, item := range list.Items {
		if len(item.Fields) == 0 {
			t.Errorf("%s: no fields", item.ID)
		}
	}

	// Within the hour both caches answer without reaching the upstreams.
	deveventHits, devpostHits := f.deveventHits.Load(), f.devpostHits.Load()
	now = now.Add(30 * time.Minute)
	getHackathonList(t, h, http.StatusOK)
	if f.deveventHits.Load() != deveventHits || f.devpostHits.Load() != devpostHits {
		t.Errorf("cached request reached an upstream")
	}

	// After the hour a failing source keeps its previous items; ended items drop out by time.
	f.devpostFail.Store(true)
	now = time.Date(2026, 11, 21, 0, 0, 0, 0, shared.Seoul)
	list, _ = getHackathonList(t, h, http.StatusOK)
	if !reflect.DeepEqual(list.Failed, []string{"devpost"}) || !reflect.DeepEqual(hackathonTitles(list), merged[2:]) {
		t.Fatalf("retained: failed %v, titles %v", list.Failed, hackathonTitles(list))
	}

	// Every source failing with no previous items is a gateway error.
	resetHackathonCaches()
	f.deveventFail.Store(true)
	getHackathonList(t, h, http.StatusBadGateway)
}

func TestContestTargets(t *testing.T) {
	all := []string{"teen", "university", "adult"}
	cases := []struct {
		names []string
		want  []string
	}{
		{[]string{"누구나"}, all},
		{[]string{"대상 제한 없음"}, all},
		{[]string{"제한없음"}, all},
		{[]string{"지역 제한"}, []string{}},
		{[]string{"동 연령대 청소년"}, []string{"teen"}},
		{[]string{"직장인/일반인"}, []string{"adult"}},
		{[]string{"외국인"}, []string{}},
		{[]string{"일반인", "대학생", "대학원생", "고등학생", "중학생"}, all},
		{[]string{"대학생", "대학원생", "일반인", "지역 제한"}, []string{"university", "adult"}},
		{nil, []string{}},
	}
	for _, c := range cases {
		if got := contestTargets(c.names); !reflect.DeepEqual(got, c.want) {
			t.Errorf("contestTargets(%q) = %q, want %q", c.names, got, c.want)
		}
	}
}

func TestContestFieldOf(t *testing.T) {
	cases := map[string]string{
		"디자인·그림·웹툰": "design",
		"웹툰":        "design",
		"웹/모바일/IT":  "it",
		"과학·공학·학술":  "science",
		"취업/창업":     "idea",
		"아이디어·창업·마케팅·네이밍": "idea",
		"영상/UCC/사진":       "design",
		"문학·학술":           "",
		"제한없음":            "",
	}
	for name, want := range cases {
		if got := contestFieldOf(name); got != want {
			t.Errorf("contestFieldOf(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestGetHackathonsTracksSeen(t *testing.T) {
	now := hackathonTestNow
	orig := hackathonNow
	hackathonNow = func() time.Time { return now }
	t.Cleanup(func() { hackathonNow = orig })

	var upstream atomic.Pointer[[]Hackathon]
	set := func(items ...Hackathon) { upstream.Store(&items) }
	item := func(id, end string) Hackathon {
		return Hackathon{ID: "devpost:" + id, Source: "devpost", Title: "Contest " + id, URL: "https://x.test/" + id, End: end}
	}
	all := hackathonSources
	hackathonSources = []*hackathonSource{{name: "devpost", baseEnv: "DEVPOST_BASE_URL", defaultBase: "https://unused.test",
		fetch: func(context.Context, string) ([]Hackathon, error) { return *upstream.Load(), nil }}}
	resetHackathonCaches()
	t.Cleanup(func() {
		hackathonSources = all
		resetHackathonCaches()
	})
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	byID := func(list HackathonList) map[string]Hackathon {
		out := map[string]Hackathon{}
		for _, it := range list.Items {
			out[it.ID] = it
		}
		return out
	}

	// First tracking of the source: everything already listed counts as old.
	set(item("a", "2026-12-10"), item("b", "2026-12-20"))
	list, raw := getHackathonList(t, h, http.StatusOK)
	if len(list.Items) != 2 || !strings.Contains(raw, `"previousEnd":null`) {
		t.Fatalf("first: %s", raw)
	}
	for _, it := range list.Items {
		if it.AddedAt != 0 || it.PreviousEnd != nil {
			t.Errorf("first: %+v", it)
		}
	}

	// After the cache TTL a new item gets the time it was first seen; b's end moved.
	now = now.Add(2 * time.Hour)
	set(item("a", "2026-12-10"), item("b", "2026-12-24"), item("c", "2026-12-30"))
	got := byID(getHackathonListOK(t, h))
	if got["devpost:a"].AddedAt != 0 || got["devpost:b"].AddedAt != 0 || got["devpost:c"].AddedAt != now.UnixMilli() {
		t.Errorf("addedAt: %+v", got)
	}
	if p := got["devpost:b"].PreviousEnd; p == nil || *p != "2026-12-20" || got["devpost:a"].PreviousEnd != nil {
		t.Errorf("previousEnd b = %v, a = %v", p, got["devpost:a"].PreviousEnd)
	}

	// Cached responses carry the same values.
	now = now.Add(10 * time.Minute)
	if p := byID(getHackathonListOK(t, h))["devpost:b"].PreviousEnd; p == nil || *p != "2026-12-20" {
		t.Errorf("cached previousEnd = %v", p)
	}

	// 15 days after the change the mark is gone; first sight stays.
	now = now.Add(15 * 24 * time.Hour)
	got = byID(getHackathonListOK(t, h))
	if got["devpost:b"].PreviousEnd != nil || got["devpost:c"].AddedAt == 0 {
		t.Errorf("after 15 days: %+v", got)
	}
}

func getHackathonListOK(t *testing.T, h http.Handler) HackathonList {
	t.Helper()
	list, _ := getHackathonList(t, h, http.StatusOK)
	return list
}

func TestContestAddedAt(t *testing.T) {
	seen := time.Date(2026, 11, 23, 20, 0, 0, 0, shared.Seoul).UnixMilli()
	day := int64(24 * time.Hour / time.Millisecond)
	old, recent, future := "2026-11-01", "2026-11-20", "2026-12-01T10:00:00+09:00"
	oldMs := time.Date(2026, 11, 1, 0, 0, 0, 0, shared.Seoul).UnixMilli()
	cases := []struct {
		name      string
		firstSeen int64
		h         Hackathon
		want      int64
	}{
		{"listed before tracking", 0, Hackathon{Start: &old}, 0},
		{"no dates", seen, Hackathon{}, seen},
		// Entered a deadline-ordered list three weeks after it opened: not new.
		{"opened long before first sight", seen, Hackathon{Start: &old}, oldMs},
		{"opened this week", seen, Hackathon{Start: &recent}, seen},
		{"opens later", seen, Hackathon{Start: &future}, seen},
		// The posting date wins over the application start.
		{"posted recently, opened long ago", seen, Hackathon{Start: &old, Posted: seen - day}, seen},
		{"posted long ago", seen, Hackathon{Posted: seen - 30*day}, seen - 30*day},
	}
	for _, c := range cases {
		if got := contestAddedAt(c.firstSeen, c.h); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestIsContestEvent(t *testing.T) {
	events := []string{
		"한국물기술인증원 창립 7주년 기념, 응원 댓글 이벤트!",
		"JCA 유튜브 구독 & 초성퀴즈 이벤트",
		"[#이벤트]  라디오 속 빈칸을 완성하라! EVENT",
		"제3회 긍정의힘 마라톤",
		"2027년 서울장애예술창작센터 17기 입주작가 정기공모",
		"2026 위치정보 맞춤형 컨설팅 참여기업 모집",
		"2026 K-콘텐츠 관광마케팅 기초 아카데미 모집 (~11/25)",
	}
	contests := []string{
		"2026 청계천의 빛 숏폼 공모전 이벤트",
		"2026 제11회 장기려봉사상 청소년·대학생 자원봉사 체험수기 발표대회",
		"[2026 서울관광 프롬프톤] 참가자모집",
		"「2026 한-아랍 스타트업 공모전」 참가 스타트업 모집",
		"Eventide Hacks",
		"2026 브릴리언트 뮤직 아카데미 콩쿠르",
	}
	for _, title := range events {
		if !isContestEvent(Hackathon{Title: title, Fields: []string{"etc"}}) {
			t.Errorf("%q: want event", title)
		}
	}
	for _, title := range contests {
		if isContestEvent(Hackathon{Title: title, Fields: []string{"idea"}}) {
			t.Errorf("%q: want contest", title)
		}
	}
	if isContestEvent(Hackathon{Title: "Community Event Hack Night", Fields: []string{"hackathon"}}) {
		t.Error("hackathon marked as event")
	}
	got := mergeHackathons([]Hackathon{{ID: "thinkgood:1", Source: "thinkgood", Title: events[0], Fields: []string{"idea"}, End: "2026-12-01"}},
		time.Date(2026, 11, 23, 12, 0, 0, 0, shared.Seoul))
	if len(got) != 1 || !reflect.DeepEqual(got[0].Fields, []string{"event"}) {
		t.Fatalf("merged %+v", got)
	}
}

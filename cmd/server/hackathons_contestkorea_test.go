package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// contestkoreaUpcoming is a 접수예정 list page: one upcoming row and one row already on
// the 접수중 page (read once).
const contestkoreaUpcoming = `<html><body><div class="list_style_2"><ul>
<li><div class="title"><a href="view.php?int_gbn=1&Txt_bcode=030310001&str_no=202611180001">
	<span class="category">학문•과학•IT</span><span class="txt">대학(원)생 논문 공모전</span></a></div>
	<ul class="host"><li class="icon_1"><strong>주최</strong> . 예시공사</li>
	<li class="icon_2"><strong>대상</strong> . 대학생 , 대학원생 </li></ul>
	<div class="date"><span class="step-1"><em>접수</em> 02.22~02.26 </span></div>
	<div class="d-day"><span class="day">D-99</span><span class="condition">접수예정</span></div></li>
<li><div class="title"><a href="view.php?int_gbn=1&Txt_bcode=030310001&str_no=202605110002">
	<span class="txt">논문경진대회</span></a></div>
	<div class="date"><span class="step-1"><em>접수</em> 05.11~11.22 </span></div>
	<div class="d-day"><span class="condition">접수중</span></div></li>
</ul></div><div class="pagination"></div></body></html>`

func TestFetchContestKorea(t *testing.T) {
	orig := hackathonNow
	hackathonNow = func() time.Time { return hackathonTestNow }
	t.Cleanup(func() { hackathonNow = orig })
	open, err := os.ReadFile(filepath.Join("testdata", "hackathons_contestkorea.html"))
	if err != nil {
		t.Fatal(err)
	}
	var mode atomic.Value // "", "fail", "missing", "upcomingFail"
	mode.Store("")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		q := r.URL.Query()
		if mode.Load() == "fail" || r.URL.Path != "/sub/list.php" || q.Get("int_gbn") != "1" ||
			q.Get("Txt_bcode") != "030310001" || q.Get("displayrow") != "60" || q.Get("page") != "1" ||
			r.Header.Get("User-Agent") == "" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		switch q.Get("Txt_sortkey") + " " + q.Get("Txt_sortword") {
		case "a.str_aedate asc":
			if mode.Load() == "missing" {
				w.Write([]byte(`<html><body><div class="list_style_3"></div></body></html>`))
				return
			}
			w.Write(open)
		case "a.str_asdate desc":
			if mode.Load() == "upcomingFail" {
				http.Error(w, "nope", http.StatusInternalServerError)
				return
			}
			w.Write([]byte(contestkoreaUpcoming))
		default:
			http.Error(w, "nope", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	got, err := fetchContestKorea(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The 접수중 page is not full: no second page, then the 접수예정 page.
	if n := hits.Load(); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
	want := []Hackathon{
		{ID: "contestkorea:202611060021", Source: "contestkorea", Title: "<AI 꿀팁 챌린지> 데이터 활용대회",
			URL:  "https://www.contestkorea.com/sub/view.php?int_gbn=1&Txt_bcode=030310001&str_no=202611060021",
			Host: "예시정보원", Places: []HackathonPlace{}, Tags: []string{"사진•영상•영화제", "학문•과학•IT", "누구나"},
			PeriodKind: "apply", Start: new("2026-11-05"), End: "2026-11-19"},
		{ID: "contestkorea:202605110002", Source: "contestkorea", Title: "논문경진대회",
			URL:  "https://www.contestkorea.com/sub/view.php?int_gbn=1&Txt_bcode=030310001&str_no=202605110002",
			Host: "예시부", Places: []HackathonPlace{}, Tags: []string{"학문•과학•IT", "대학생", "대학원생"},
			PeriodKind: "apply", Start: new("2026-05-11"), End: "2026-11-22"},
		{ID: "contestkorea:202611170034", Source: "contestkorea", Title: "Vision AI 해커톤",
			URL:  "https://contestkorea.com/sub/view.php?int_gbn=1&Txt_bcode=030310001&str_no=202611170034",
			Host: "Example AI × Lab", Places: []HackathonPlace{}, Tags: []string{"학문•과학•IT"},
			PeriodKind: "apply", Start: new("2026-11-16"), End: "2027-01-10"},
		{ID: "contestkorea:202611180001", Source: "contestkorea", Title: "대학(원)생 논문 공모전",
			URL:  "https://www.contestkorea.com/sub/view.php?int_gbn=1&Txt_bcode=030310001&str_no=202611180001",
			Host: "예시공사", Places: []HackathonPlace{}, Tags: []string{"학문•과학•IT", "대학생", "대학원생"},
			PeriodKind: "apply", Start: new("2027-02-22"), End: "2027-02-26"},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		t.Fatalf("parsed =\n%s", gotJSON)
	}

	// The 접수예정 page failing keeps the 접수중 rows; the first page failing or missing
	// its list block fails the source.
	mode.Store("upcomingFail")
	if got, err := fetchContestKorea(context.Background(), srv.URL); err != nil || len(got) != 3 {
		t.Errorf("upcoming failure: %d items, err %v", len(got), err)
	}
	for _, m := range []string{"fail", "missing"} {
		mode.Store(m)
		if _, err := fetchContestKorea(context.Background(), srv.URL); err == nil {
			t.Errorf("%s: no error", m)
		}
	}
}

func TestParseContestKoreaPeriod(t *testing.T) {
	newYear := time.Date(2026, 1, 3, 9, 0, 0, 0, seoul)
	for _, c := range []struct {
		in         string
		now        time.Time
		start, end string
		ok         bool
	}{
		{"11.05~11.19", hackathonTestNow, "2026-11-05", "2026-11-19", true},
		{"11.16~01.10", hackathonTestNow, "2026-11-16", "2027-01-10", true},
		{"02.22~02.26", hackathonTestNow, "2027-02-22", "2027-02-26", true},
		{"12.20~01.05", newYear, "2025-12-20", "2026-01-05", true},
		{"12.01~12.31", newYear, "2025-12-01", "2025-12-31", true},
		{"02.30~03.10", hackathonTestNow, "", "", false},
		{"13.01~01.10", hackathonTestNow, "", "", false},
		{"상시", hackathonTestNow, "", "", false},
	} {
		start, end, ok := parseContestKoreaPeriod(c.in, c.now)
		if start != c.start || end != c.end || ok != c.ok {
			t.Errorf("%q: got %q %q %v", c.in, start, end, ok)
		}
	}
}

package hackathons

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

// Synthetic rows shaped like ajax.contest_list.php responses.
const allconPage1 = `{"currentPage":1,"totalPage":3,"totalCount":30,"rows":[
{"cl_srl":"545340","cl_is_star":"1","cl_title":"<a href='/view/contest/545340?page=1'>2026 AI &amp; 데이터 해커톤</a><span class=\"new_icon\">N<span class=\"sound_only\">새글</span></span>","cl_date":"26.10.15~26.11.20","cl_host":"Org &amp; A","cl_cate":"<span class=\"badge cl_cate\">과학·공학·학술</span><span class=\"badge cl_cate\">대학생</span><span class=\"badge cl_cate\">일반인</span>"},
{"cl_srl":"x1","cl_title":"<a href='/view/contest/1'>Bad id</a>","cl_date":"26.10.15~26.11.20"},
{"cl_srl":"2","cl_title":"<a href='/view/contest/2'> </a>","cl_date":"26.10.15~26.11.20"},
{"cl_srl":"3","cl_title":"<a href='/view/contest/3'>Bad date</a>","cl_date":"26.13.45~26.11.20"},
{"cl_srl":"4","cl_title":"<a href='/view/contest/4'>Backwards</a>","cl_date":"26.12.01~26.11.20"}
]}`

const allconPage2 = `{"currentPage":2,"totalPage":3,"rows":[
{"cl_srl":"545340","cl_is_star":"1","cl_title":"<a href='/view/contest/545340'>2026 AI &amp; 데이터 해커톤</a>","cl_date":"26.10.15~26.11.20"},
{"cl_srl":"600001","cl_title":"<a href='/view/contest/600001'>문학 공모</a>","cl_date":"26.11.01~26.12.31","cl_host":"Org B","cl_cate":"<span class=\"badge cl_cate\">문학·학술</span><span class=\"badge cl_cate\">제한없음</span>"}
]}`

func newAllconServer(t *testing.T, pages map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, err := url.ParseQuery(string(raw))
		if r.Method != http.MethodPost || r.URL.Path != "/page/ajax.contest_list.php" || err != nil ||
			r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
			form.Get("t") != "1" || form.Get("sortname") != "cl_end_date" || form.Get("sortorder") != "asc" {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		body, ok := pages[form.Get("page")]
		if !ok {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchAllcon(t *testing.T) {
	// Page 3 fails: pages 1 and 2 are kept.
	srv := newAllconServer(t, map[string]string{"1": allconPage1, "2": allconPage2})
	items, err := fetchAllcon(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s1, s2 := "2026-10-15", "2026-11-01"
	want := []Hackathon{
		{ID: "allcon:545340", Source: "allcon", Title: "2026 AI & 데이터 해커톤",
			URL: "https://www.all-con.co.kr/view/contest/545340", Host: "Org & A", Places: []HackathonPlace{},
			Fields: []string{"science", "hackathon"}, Tags: []string{"과학·공학·학술"},
			Targets: []string{"university", "adult"}, PeriodKind: "apply", Start: &s1, End: "2026-11-20"},
		{ID: "allcon:600001", Source: "allcon", Title: "문학 공모",
			URL: "https://www.all-con.co.kr/view/contest/600001", Host: "Org B", Places: []HackathonPlace{},
			Fields: contestFields([]string{}, false), Tags: []string{},
			Targets: []string{"teen", "university", "adult"}, PeriodKind: "apply", Start: &s2, End: "2026-12-31"},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("got %+v\nwant %+v", items, want)
	}
}

func TestFetchAllconFailures(t *testing.T) {
	for name, pages := range map[string]map[string]string{
		"first page down": {},
		"no rows":         {"1": `{"totalPage":1}`},
		"rows not array":  {"1": `{"totalPage":1,"rows":{}}`},
		"not json":        {"1": `<html>`},
	} {
		srv := newAllconServer(t, pages)
		if _, err := fetchAllcon(context.Background(), srv.URL); !errors.Is(err, errHackathonUpstream) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

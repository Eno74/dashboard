package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// thinkgoodPage1 is trimmed from the real list response shape; the names are synthetic.
const thinkgoodPage1 = `{"totalcnt":315,"listJsonData":[
	{"contest_pk":101,"reg_type":"contest","program_nm":" 청년 디자인 공모전 ","host_company":"Org A",
	 "accept_dt":"2026-10-01 00:00:00.0","finish_dt":"2026-11-25 18:00:00.0",
	 "contest_field_nm":"디자인, 미술, 사진, 영상/UCC","enter_qualified_nm":"대학생, 대학원생, 일반인, 지역 제한",
	 "award_size_nm":"1천만원 미만"},
	{"contest_pk":"102","reg_type":"contest","program_nm":"AI 해커톤","host_company":"Org B",
	 "accept_dt":"2026-12-31 00:00:00.0","finish_dt":"2026-11-30 00:00:00.0",
	 "contest_field_nm":"","enter_qualified_nm":"제한없음","award_size_nm":"기타"},
	{"contest_pk":103,"reg_type":"activity","program_nm":"대외활동","finish_dt":"2026-11-30 00:00:00.0"},
	{"contest_pk":101,"reg_type":"contest","program_nm":"중복","finish_dt":"2026-11-30 00:00:00.0"},
	{"contest_pk":104,"reg_type":"contest","program_nm":"마감 없음","finish_dt":"soon"},
	{"contest_pk":105,"reg_type":"contest","program_nm":"  ","finish_dt":"2026-11-30 00:00:00.0"},
	{"contest_pk":"x","reg_type":"contest","program_nm":"Bad pk","finish_dt":"2026-11-30 00:00:00.0"}
]}`

func newThinkgoodServer(t *testing.T, pages map[int]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			RecordsPerPage int    `json:"recordsPerPage"`
			CurrentPageNo  int    `json:"currentPageNo"`
			SearchProcess  string `json:"searchProcess"`
			SearchStatus   string `json:"searchStatus"`
			Sidx           string `json:"sidx"`
			Sord           string `json:"sord"`
		}
		if r.Method != http.MethodPost || r.URL.Path != thinkgoodListPath ||
			r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(raw, &req) != nil ||
			req.RecordsPerPage != 10 || req.SearchProcess != "ING" || req.SearchStatus != "Y" ||
			req.Sidx != "d_day" || req.Sord != "ASC" {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		body, ok := pages[req.CurrentPageNo]
		if !ok {
			http.Error(w, "fail", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func thinkgoodRows(pk int) string {
	return fmt.Sprintf(`{"listJsonData":[{"contest_pk":%d,"reg_type":"contest","program_nm":"Page %d","finish_dt":"2026-11-30 00:00:00.0"}]}`, pk, pk)
}

func TestFetchThinkgoodMapping(t *testing.T) {
	pages := map[int]string{1: thinkgoodPage1}
	for p := 2; p <= thinkgoodPages; p++ {
		pages[p] = `{"listJsonData":[]}`
	}
	got, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL)
	if err != nil {
		t.Fatal(err)
	}
	start := "2026-10-01"
	want := []Hackathon{
		{
			ID: "thinkgood:101", Source: "thinkgood", Title: "청년 디자인 공모전",
			URL:  "https://www.thinkcontest.com/thinkgood/user/contest/view.do?contest_pk=101",
			Host: "Org A", Places: []HackathonPlace{}, Fields: []string{"design"},
			Tags:    []string{"디자인", "미술", "사진", "영상/UCC"},
			Targets: []string{"university", "adult"}, Others: []HackathonAlias{},
			Prize: "1천만원 미만", PeriodKind: "apply", Start: &start, End: "2026-11-25T18:00:00+09:00",
		},
		{
			ID: "thinkgood:102", Source: "thinkgood", Title: "AI 해커톤",
			URL:  "https://www.thinkcontest.com/thinkgood/user/contest/view.do?contest_pk=102",
			Host: "Org B", Places: []HackathonPlace{}, Fields: contestFields(nil, true),
			Tags: []string{}, Targets: []string{"teen", "university", "adult"}, Others: []HackathonAlias{},
			Prize: "", PeriodKind: "apply", Start: nil, End: "2026-11-30",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestFetchThinkgoodMissingList(t *testing.T) {
	for _, body := range []string{`{"totalcnt":0}`, `{"listJsonData":{}}`, `not json`} {
		pages := map[int]string{}
		for p := 1; p <= thinkgoodPages; p++ {
			pages[p] = body
		}
		if _, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL); err == nil {
			t.Errorf("%s: want error", body)
		}
	}
}

func TestFetchThinkgoodFirstPageFails(t *testing.T) {
	pages := map[int]string{2: thinkgoodRows(2)}
	if _, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL); err == nil {
		t.Fatal("want error")
	}
}

func TestFetchThinkgoodLaterPageFails(t *testing.T) {
	pages := map[int]string{1: thinkgoodRows(1), 2: `{"bad":1}`, 4: thinkgoodRows(4), 6: thinkgoodRows(6)}
	got, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, h := range got {
		ids = append(ids, h.ID)
	}
	if want := []string{"thinkgood:1", "thinkgood:4", "thinkgood:6"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
}

package hackathons

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"dashboard/internal/shared"
)

// thinkgoodPage1 is trimmed from the real list response shape; the names are synthetic.
const thinkgoodPage1 = `{"totalcnt":315,"listJsonData":[
	{"contest_pk":101,"reg_type":"contest","program_nm":" 청년 디자인 공모전 ","host_company":"Org A",
	 "accept_dt":"2026-10-01 00:00:00.0","finish_dt":"2026-11-25 18:00:00.0","putup_sdt":"2026-09-28 10:00:00.0",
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

// newThinkgoodServer serves pages keyed by thinkgoodKey; any other request fails.
func newThinkgoodServer(t *testing.T, pages map[string]string) *httptest.Server {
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
			req.RecordsPerPage != 10 || req.SearchProcess != "ING" || req.SearchStatus != "Y" {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		body, ok := pages[thinkgoodKey(req.Sidx, req.Sord, req.CurrentPageNo)]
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

func thinkgoodKey(sidx, sord string, page int) string {
	return fmt.Sprintf("%s %s %d", sidx, sord, page)
}

// thinkgoodEmpty answers every page of thinkgoodLists with an empty list.
func thinkgoodEmpty() map[string]string {
	pages := map[string]string{}
	for _, list := range thinkgoodLists {
		for p := 1; p <= list.pages; p++ {
			pages[thinkgoodKey(list.sidx, list.sord, p)] = `{"listJsonData":[]}`
		}
	}
	return pages
}

func thinkgoodRows(pk int) string {
	return fmt.Sprintf(`{"listJsonData":[{"contest_pk":%d,"reg_type":"contest","program_nm":"Page %d","finish_dt":"2026-11-30 00:00:00.0"}]}`, pk, pk)
}

func TestFetchThinkgoodMapping(t *testing.T) {
	pages := thinkgoodEmpty()
	pages["d_day ASC 1"] = thinkgoodPage1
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
			Posted: time.Date(2026, 9, 28, 10, 0, 0, 0, shared.Seoul).UnixMilli(),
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
		pages := thinkgoodEmpty()
		pages["d_day ASC 1"] = body
		if _, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL); err == nil {
			t.Errorf("%s: want error", body)
		}
	}
}

func TestFetchThinkgoodFirstPageFails(t *testing.T) {
	pages := thinkgoodEmpty()
	delete(pages, "d_day ASC 1")
	if _, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL); err == nil {
		t.Fatal("want error")
	}
}

// Later pages that fail are skipped; the newest list adds contests whatever their deadline.
func TestFetchThinkgoodLaterPageFails(t *testing.T) {
	pages := map[string]string{
		"d_day ASC 1": thinkgoodRows(1), "d_day ASC 2": `{"bad":1}`, "d_day ASC 4": thinkgoodRows(4),
		"putup_sdt DESC 1": thinkgoodRows(1), "putup_sdt DESC 3": thinkgoodRows(7),
	}
	got, err := fetchThinkgood(context.Background(), newThinkgoodServer(t, pages).URL)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, h := range got {
		ids = append(ids, h.ID)
	}
	if want := []string{"thinkgood:1", "thinkgood:4", "thinkgood:7"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
}

func TestThinkgoodPrize(t *testing.T) {
	cases := []struct{ money, size, want string }{
		{"450만원", "1천만원 미만", "450만원"},
		{" 치킨 모바일 상품권X20명 ", "기타", "치킨 모바일 상품권X20명"},
		{"5,000,000", "3천만원 미만~1천만원 이상", "5,000,000원"},
		// "100" may mean 100만원: the size class is shown instead.
		{"100", "1천만원 미만", "1천만원 미만"},
		{"", "1천만원 미만", "1천만원 미만"},
		{"", "기타", ""},
	}
	for _, c := range cases {
		if got := thinkgoodPrize(c.money, c.size); got != c.want {
			t.Errorf("%q %q: %q, want %q", c.money, c.size, got, c.want)
		}
	}
}

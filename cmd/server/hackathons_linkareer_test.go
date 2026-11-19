package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// linkareerFixture is trimmed from the real GraphQL response shape; the names are synthetic.
const linkareerFixture = `{"data":{
"science":{"nodes":[
	{"id":"356503","title":" 공공데이터 AI 활용대회 ","organizationName":"탄소중립지원센터",
	 "recruitStartAt":1791730800000,"recruitCloseAt":1795186799999,"awards":"510",
	 "regions":[],"categories":[{"name":"과학/공학"}]},
	{"id":"365130","title":"Vision AI 해커톤","organizationName":"Org B",
	 "recruitStartAt":1794754800000,"recruitCloseAt":1799593199999,"awards":"0",
	 "regions":[{"name":"지역 제한없음"}],"categories":[{"name":"과학/공학"},{"name":"학술"}]},
	{"id":"1","title":"No deadline","recruitStartAt":1794754800000,"recruitCloseAt":null},
	{"id":"2","title":"  ","recruitCloseAt":1799593199999},
	{"id":"abc","title":"Bad id","recruitCloseAt":1799593199999},
	{"id":"3","title":"Bad close","recruitCloseAt":"tomorrow"}
]},
"korean":{"nodes":[
	{"id":"365130","title":"Vision AI 해커톤 (duplicate)","recruitCloseAt":1799593199999},
	{"id":"363983","title":"청년 해커톤","organizationName":"Org C",
	 "recruitStartAt":null,"recruitCloseAt":1797605999999,"awards":"",
	 "regions":[{"name":"대구"},{"name":"경기"}],"categories":[{"name":"멘토링"}]}
]},
"english":{"nodes":[]}
}}`

func newLinkareerServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if r.Method != http.MethodGet || r.URL.Path != "/graphql" || !strings.Contains(q, `categoryIDs: ["35"]`) ||
			!strings.Contains(q, `q: "해커톤"`) || r.Header.Get("User-Agent") == "" {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchLinkareer(t *testing.T) {
	srv := newLinkareerServer(t, linkareerFixture)
	items, err := fetchLinkareer(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	start := "2026-10-12T00:00:00+09:00"
	start2 := "2026-11-16T00:00:00+09:00"
	want := []Hackathon{
		{ID: "linkareer:356503", Source: "linkareer", Title: "공공데이터 AI 활용대회",
			URL: "https://linkareer.com/activity/356503", Host: "탄소중립지원센터", Places: []HackathonPlace{},
			Tags: []string{"과학/공학"}, Prize: "510만 원", PeriodKind: "apply",
			Start: &start, End: "2026-11-20T23:59:59+09:00"},
		{ID: "linkareer:365130", Source: "linkareer", Title: "Vision AI 해커톤",
			URL: "https://linkareer.com/activity/365130", Host: "Org B", Places: []HackathonPlace{},
			Tags: []string{"과학/공학", "학술"}, PeriodKind: "apply",
			Start: &start2, End: "2027-01-10T23:59:59+09:00"},
		{ID: "linkareer:363983", Source: "linkareer", Title: "청년 해커톤",
			URL: "https://linkareer.com/activity/363983", Host: "Org C",
			Places: []HackathonPlace{{Country: "KR", Region: "대구", Label: "대구"}, {Country: "KR", Region: "경기", Label: "경기"}},
			Tags:   []string{"멘토링"}, PeriodKind: "apply", End: "2026-12-18T23:59:59+09:00"},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items:\n got %+v\nwant %+v", items, want)
	}
}

func TestFetchLinkareerFailures(t *testing.T) {
	for name, body := range map[string]string{
		"graphql error": `{"errors":[{"message":"Cannot query field"}],"data":null}`,
		"missing list":  `{"data":{"science":{"nodes":[]},"korean":{"nodes":[]}}}`,
		"null nodes":    `{"data":{"science":{"nodes":null},"korean":{"nodes":[]},"english":{"nodes":[]}}}`,
		"not json":      `<html></html>`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newLinkareerServer(t, body)
			if _, err := fetchLinkareer(context.Background(), srv.URL); err == nil {
				t.Fatal("want error")
			}
		})
	}
	t.Run("http error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		if _, err := fetchLinkareer(context.Background(), srv.URL); err == nil {
			t.Fatal("want error")
		}
	})
}

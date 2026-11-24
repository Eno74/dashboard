package hackathons

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// linkareerFixture is trimmed from the real GraphQL response shape; the names are synthetic.
const linkareerFixture = `{"data":{
"korean":{"nodes":[
	{"id":"365130","title":"Vision AI 해커톤","organizationName":"Org B","createdAt":1794700000000,
	 "recruitStartAt":1794754800000,"recruitCloseAt":1799593199999,"awards":"0",
	 "regions":[{"name":"지역 제한없음"}],"categories":[{"id":"35","name":"과학/공학"},{"id":"40","name":"학술"}],
	 "targets":[{"name":"대학생"},{"name":"직장인/일반인"}]},
	{"id":"363983","title":"청년 혁신 캠프","organizationName":"Org C",
	 "recruitStartAt":null,"recruitCloseAt":1797605999999,"awards":"",
	 "regions":[{"name":"대구"},{"name":"경기"}],"categories":[{"id":"70","name":"멘토링"}],"targets":[{"name":"청소년"}]}
]},
"english":{"nodes":[]},
"contests1":{"nodes":[
	{"id":"356503","title":" 공공데이터 AI 활용대회 ","organizationName":"탄소중립지원센터",
	 "recruitStartAt":1791730800000,"recruitCloseAt":1795186799999,"awards":"510",
	 "regions":[],"categories":[{"id":"35","name":"과학/공학"}],"targets":[{"name":"대상 제한 없음"}]},
	{"id":"365130","title":"Vision AI 해커톤 (duplicate)","recruitCloseAt":1799593199999},
	{"id":"1","title":"No deadline","recruitStartAt":1794754800000,"recruitCloseAt":null},
	{"id":"2","title":"  ","recruitCloseAt":1799593199999},
	{"id":"abc","title":"Bad id","recruitCloseAt":1799593199999},
	{"id":"3","title":"Bad close","recruitCloseAt":"tomorrow"}
]},
"contests2":{"nodes":[
	{"id":"370001","title":"브랜드 네이밍 공모전","recruitCloseAt":1799593199999,
	 "categories":[{"id":"32","name":"네이밍/슬로건"},{"id":"39","name":"해외"}]},
	{"id":"370002","title":"Game Art HACKATHON","recruitCloseAt":1799593199999,
	 "categories":[{"id":"33","name":"캐릭터/만화/게임"}]},
	{"id":"370003","title":"요리 경연","recruitCloseAt":1799593199999,"categories":[]}
]},
"contests3":{"nodes":[]},
"contests4":{"nodes":[]}
}}`

func newLinkareerServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if r.Method != http.MethodGet || r.URL.Path != "/graphql" || strings.Contains(q, "categoryIDs") ||
			!strings.Contains(q, `contests4: activities(filterBy: {activityTypeID: "3", status: OPEN}`) || !strings.Contains(q, "createdAt") ||
			!strings.Contains(q, `q: "해커톤"`) || !strings.Contains(q, "targets { name }") || r.Header.Get("User-Agent") == "" {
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
	end := "2027-01-10T23:59:59+09:00"
	want := []Hackathon{
		{ID: "linkareer:365130", Source: "linkareer", Title: "Vision AI 해커톤",
			URL: "https://linkareer.com/activity/365130", Host: "Org B", Places: []HackathonPlace{},
			Fields: []string{"science", "hackathon"}, Tags: []string{"과학/공학", "학술"}, Targets: []string{"university", "adult"}, PeriodKind: "apply",
			Start: &start2, End: end, Posted: 1794700000000},
		// From a keyword list: a hackathon whatever its title or categories.
		{ID: "linkareer:363983", Source: "linkareer", Title: "청년 혁신 캠프",
			URL: "https://linkareer.com/activity/363983", Host: "Org C",
			Places: []HackathonPlace{{Country: "KR", Region: "대구", Label: "대구"}, {Country: "KR", Region: "경기", Label: "경기"}},
			Fields: []string{"hackathon"}, Tags: []string{"멘토링"}, Targets: []string{"teen"}, PeriodKind: "apply", End: "2026-12-18T23:59:59+09:00"},
		{ID: "linkareer:356503", Source: "linkareer", Title: "공공데이터 AI 활용대회",
			URL: "https://linkareer.com/activity/356503", Host: "탄소중립지원센터", Places: []HackathonPlace{},
			Fields: []string{"science"}, Tags: []string{"과학/공학"}, Targets: []string{"teen", "university", "adult"}, Prize: "510만 원", PeriodKind: "apply",
			Start: &start, End: "2026-11-20T23:59:59+09:00"},
		{ID: "linkareer:370001", Source: "linkareer", Title: "브랜드 네이밍 공모전",
			URL: "https://linkareer.com/activity/370001", Places: []HackathonPlace{},
			Fields: []string{"idea"}, Tags: []string{"네이밍/슬로건", "해외"}, Targets: []string{}, PeriodKind: "apply", End: end},
		{ID: "linkareer:370002", Source: "linkareer", Title: "Game Art HACKATHON",
			URL: "https://linkareer.com/activity/370002", Places: []HackathonPlace{},
			Fields: []string{"design", "hackathon"}, Tags: []string{"캐릭터/만화/게임"}, Targets: []string{}, PeriodKind: "apply", End: end},
		{ID: "linkareer:370003", Source: "linkareer", Title: "요리 경연",
			URL: "https://linkareer.com/activity/370003", Places: []HackathonPlace{},
			Fields: []string{"etc"}, Tags: []string{}, Targets: []string{}, PeriodKind: "apply", End: end},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items:\n got %+v\nwant %+v", items, want)
	}
}

// The keyword lists are read first, so the cap cuts contests, never their hackathons.
func TestFetchLinkareerCap(t *testing.T) {
	var nodes []string
	for i := range 600 {
		nodes = append(nodes, fmt.Sprintf(`{"id":"%d","title":"공모전 %d","recruitCloseAt":1799593199999}`, 1000+i, i))
	}
	body := `{"data":{"korean":{"nodes":[{"id":"5","title":"청년 해커톤","recruitCloseAt":1799593199999}]},` +
		`"english":{"nodes":[]},"contests1":{"nodes":[` + strings.Join(nodes, ",") + `]},` +
		`"contests2":{"nodes":[]},"contests3":{"nodes":[]},"contests4":{"nodes":[]}}}`
	items, err := fetchLinkareer(context.Background(), newLinkareerServer(t, body).URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != linkareerMaxItems || items[0].ID != "linkareer:5" {
		t.Fatalf("%d items, first %q", len(items), items[0].ID)
	}
}

func TestFetchLinkareerFailures(t *testing.T) {
	lists := `"korean":{"nodes":[]},"english":{"nodes":[]},"contests1":{"nodes":[]},"contests2":{"nodes":[]},"contests3":{"nodes":[]}`
	for name, body := range map[string]string{
		"graphql error": `{"errors":[{"message":"Cannot query field"}],"data":null}`,
		"missing list":  `{"data":{` + lists + `}}`,
		"null nodes":    `{"data":{` + lists + `,"contests4":{"nodes":null}}}`,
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

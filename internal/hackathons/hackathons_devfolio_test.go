package hackathons

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
)

// Trimmed from the real search response shape (hits.hits[]._source).
const devfolioOpenBody = `{"hits":{"total":{"value":5},"hits":[
	{"_source":{"uuid":"aaa1","name":"Alpha Hacks","slug":"alpha-hacks","private":false,
	 "starts_at":"2026-11-27T18:30:00+00:00","ends_at":"2026-11-28T18:30:00+00:00","timezone":"Asia/Calcutta",
	 "is_online":false,"city":"Kolkata","state":"West Bengal","country":"India","location":"Some College, Kolkata, West Bengal, India",
	 "hosted_by":null,"hashtags":[],"themes":[{"name":"Hardware","verified":true},{"name":" "}],
	 "prizes":[{"name":"1st Place"}],
	 "hackathon_setting":{"reg_starts_at":"2026-09-18T18:30:00+00:00","reg_ends_at":"2026-11-19T18:30:00+00:00","subdomain":"alpha-hacks"}}},
	{"_source":{"uuid":"bbb2","name":"Beta Online","slug":"beta","private":false,
	 "starts_at":"2026-11-21T18:30:00+00:00","ends_at":"2026-11-24T18:29:00+00:00",
	 "is_online":true,"city":"Pune","country":"India","hosted_by":{"name":"Beta Club"},"themes":[],
	 "hackathon_setting":{"reg_starts_at":null,"reg_ends_at":null}}},
	{"_source":{"uuid":"ccc3","name":"Private","slug":"private","private":true,
	 "ends_at":"2026-11-24T18:29:00+00:00","hackathon_setting":null}},
	{"_source":{"uuid":"ddd4","name":"Bad Slug","slug":"x.evil.com/","ends_at":"2026-11-24T18:29:00+00:00"}},
	{"_source":{"uuid":"eee5","name":"No End","slug":"noend","ends_at":null,"hackathon_setting":null}}
]}}`

const devfolioUpcomingBody = `{"hits":{"total":{"value":2},"hits":[
	{"_source":{"uuid":"bbb2","name":"Beta Online","slug":"beta","is_online":true,
	 "ends_at":"2026-11-24T18:29:00+00:00"}},
	{"_source":{"uuid":"fff6","name":"Gamma","slug":"gamma","is_online":false,"city":null,"country":null,
	 "starts_at":"2027-02-13T04:00:00+00:00","ends_at":"2027-02-14T11:00:00+00:00",
	 "hackathon_setting":{"reg_starts_at":"2026-11-24T18:30:00+00:00","reg_ends_at":"2027-01-14T18:30:00+00:00"}}}
]}}`

func TestFetchDevfolio(t *testing.T) {
	var upcomingFail atomic.Bool
	var openBody atomic.Pointer[string]
	openBody.Store(new(devfolioOpenBody))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/search/hackathons" || r.Header.Get("User-Agent") != hackathonUserAgent {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var q struct {
			Type string `json:"type"`
			Size int    `json:"size"`
		}
		if json.Unmarshal(raw, &q) != nil || q.Size <= 0 {
			http.Error(w, "bad body", http.StatusUnprocessableEntity)
			return
		}
		switch q.Type {
		case "application_open":
			io.WriteString(w, *openBody.Load())
		case "upcoming":
			if upcomingFail.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			io.WriteString(w, devfolioUpcomingBody)
		default:
			http.Error(w, "invalid type", http.StatusUnprocessableEntity)
		}
	}))
	defer srv.Close()

	str := func(s string) *string { return &s }
	alpha := Hackathon{
		ID: "devfolio:aaa1", Source: "devfolio", Title: "Alpha Hacks", URL: "https://alpha-hacks.devfolio.co/",
		Places: []HackathonPlace{{Country: "IN", Region: "West Bengal", Label: "Kolkata, West Bengal"}},
		Tags:   []string{"Hardware"}, Fields: []string{"hackathon"}, PeriodKind: "apply",
		Start: str("2026-09-19T03:30:00+09:00"), End: "2026-11-20T03:30:00+09:00",
	}
	beta := Hackathon{
		ID: "devfolio:bbb2", Source: "devfolio", Title: "Beta Online", URL: "https://beta.devfolio.co/",
		Host: "Beta Club", Online: true, Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{}, PeriodKind: "event",
		Start: str("2026-11-22T03:30:00+09:00"), End: "2026-11-25T03:29:00+09:00",
	}
	gamma := Hackathon{
		ID: "devfolio:fff6", Source: "devfolio", Title: "Gamma", URL: "https://gamma.devfolio.co/",
		Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{}, PeriodKind: "apply",
		Start: str("2026-11-25T03:30:00+09:00"), End: "2027-01-15T03:30:00+09:00",
	}

	got, err := fetchDevfolio(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Hackathon{alpha, beta, gamma}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	// A failing upcoming query keeps the open items.
	upcomingFail.Store(true)
	got, err = fetchDevfolio(context.Background(), srv.URL)
	if err != nil || !reflect.DeepEqual(got, []Hackathon{alpha, beta}) {
		t.Fatalf("upcoming failure: got %+v, %v", got, err)
	}

	// Missing hits array on the first query is a structure change.
	for _, body := range []string{`{"hits":{"total":{"value":0}}}`, `{"data":[]}`, `not json`} {
		openBody.Store(&body)
		if _, err := fetchDevfolio(context.Background(), srv.URL); err == nil {
			t.Fatalf("body %q: want error", body)
		}
	}

	// An empty result is not an error.
	openBody.Store(new(`{"hits":{"hits":[]}}`))
	upcomingFail.Store(false)
	got, err = fetchDevfolio(context.Background(), srv.URL)
	// The upcoming body also lists beta (as a bare copy); gamma follows it.
	if err != nil || len(got) != 2 || got[0].ID != beta.ID || !reflect.DeepEqual(got[1], gamma) {
		t.Fatalf("empty open: got %+v, %v", got, err)
	}
}

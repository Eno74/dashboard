package hackathons

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"dashboard/internal/shared"
)

// mlhHTML wraps an Inertia page object the way the season page embeds it.
func mlhHTML(page string) string {
	return `<!DOCTYPE html><html><head><title>MLH</title></head><body>
<script>window.x = 1;</script>
<script data-page="app" type="application/json">` + page + `</script>
<div id="app"></div></body></html>`
}

// Trimmed from the live season page: events carry ISO times in UTC, the MLH page link
// is relative, and the next page is announced in scrollProps.
const mlhSeason2027Page1 = `{"component":"SeasonEvents/Index","props":{"upcomingEvents":[
 {"id":"ev-a","slug":"a","name":"Hack  Alpha","status":"pending","startsAt":"2026-11-20T23:00:00Z","endsAt":"2026-11-22T20:00:00Z",
  "url":"\/events\/a\/prizes","location":"London, Ontario","formatType":"physical","formatLabel":"In Person",
  "websiteUrl":"https:\/\/alpha.example.com","region":"AMER",
  "customFields":{"underserved_types":["High School Students Only"],"hackathon_focus":["Software","Hardware"]},
  "venueAddress":{"city":"London","state":"Ontario","country":"CA"},"organizationName":null},
 {"id":"ev-b","slug":"b","name":"Beta Hacks","status":"pending","startsAt":"2026-11-28T01:11:11Z","endsAt":"2026-11-29T23:59:59Z",
  "url":"\/events\/b\/prizes","location":" Brooklyn,  New York","formatType":"hybrid_physical","formatLabel":"Hybrid (In Person)",
  "websiteUrl":"http:\/\/beta.example.com","customFields":{"underserved_types":["Women Only"]},
  "venueAddress":{"city":"Brooklyn","state":"New York","country":"US"},"organizationName":null},
 {"id":"ev-c","slug":"c","name":"Cloud Jam","status":"pending","startsAt":"TBD","endsAt":"2026-12-05T18:00:00Z",
  "url":"\/events\/c\/prizes","location":"Everywhere, Worldwide","formatType":"digital","formatLabel":"Digital",
  "websiteUrl":"https:\/\/cloud.example.com\/","customFields":{"underserved_types":[],"hackathon_focus":["AI","AI"]},
  "venueAddress":{"city":"Everywhere","state":"Worldwide","country":null},"organizationName":"Org C"},
 {"id":"ev-d","slug":"d","name":"Done Hacks","status":"pending","startsAt":"2026-11-17T15:00:00Z","endsAt":"2026-11-19T02:00:00Z",
  "url":"\/events\/d\/prizes","location":"Kent, Ohio","formatType":"physical","websiteUrl":"https:\/\/done.example.com",
  "customFields":{},"venueAddress":{"city":"Kent","state":"Ohio","country":"US"}},
 {"id":"ev-odd","name":"Odd","endsAt":"2026-12-01T00:00:00Z","websiteUrl":"https:\/\/odd.example.com","customFields":"x"}
]},"scrollProps":{"upcomingEvents":{"pageName":"upcoming_page","previousPage":null,"nextPage":2,"currentPage":1,"reset":false}}}`

const mlhSeason2027Page2 = `{"component":"SeasonEvents/Index","props":{"upcomingEvents":[
 {"id":"ev-a","name":"Hack Alpha again","startsAt":"2026-11-20T23:00:00Z","endsAt":"2026-11-22T20:00:00Z","websiteUrl":"https:\/\/alpha.example.com"},
 {"id":"ev-e","name":"Echo Hacks","startsAt":"2026-11-18T14:00:00Z","endsAt":"2026-11-20T22:00:00Z",
  "url":"\/events\/e\/prizes","location":"","formatType":"physical","websiteUrl":"https:\/\/echo.example.com",
  "customFields":{"hackathon_focus":["Beginner"]},"venueAddress":{"city":"A Coruña","state":"Galicia","country":"ES"}},
 {"id":"ev-f","name":"  ","endsAt":"2026-12-01T00:00:00Z","websiteUrl":"https:\/\/f.example.com"},
 {"id":"ev-g","name":"No Date","endsAt":"soon","websiteUrl":"https:\/\/g.example.com"},
 {"id":"","name":"No ID","endsAt":"2026-12-01T00:00:00Z","websiteUrl":"https:\/\/h.example.com"},
 {"id":"ev-i","name":"No Link","endsAt":"2026-12-01T00:00:00Z","websiteUrl":null,"url":""},
 {"id":"ev-j","name":"Backwards","startsAt":"2026-12-03T00:00:00Z","endsAt":"2026-12-01T00:00:00Z","websiteUrl":"https:\/\/j.example.com"}
]},"scrollProps":{"upcomingEvents":{"pageName":"upcoming_page","previousPage":1,"nextPage":null,"currentPage":2,"reset":false}}}`

const mlhSeason2028Page1 = `{"component":"SeasonEvents/Index","props":{"upcomingEvents":[
 {"id":"ev-n","name":"Next Season Hacks","startsAt":"2027-09-10T15:00:00Z","endsAt":"2027-09-12T20:00:00Z",
  "formatType":"physical","location":"Austin, TX","websiteUrl":"https:\/\/next.example.com",
  "venueAddress":{"city":"Austin","state":"TX","country":"US"}}
]},"scrollProps":{"upcomingEvents":{"pageName":"upcoming_page","nextPage":null}}}`

// fakeMLH serves pages keyed by path plus query over TLS (so relative MLH links resolve
// to https) and records the requests; missing keys are 404 and a "500" body is HTTP 500.
type fakeMLH struct {
	mu       sync.Mutex
	pages    map[string]string
	requests []string
}

func newFakeMLH(t *testing.T, pages map[string]string) (*fakeMLH, string) {
	t.Helper()
	f := &fakeMLH{pages: pages}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.RequestURI()
		f.mu.Lock()
		f.requests = append(f.requests, key)
		body, ok := f.pages[key]
		f.mu.Unlock()
		if r.Header.Get("User-Agent") != hackathonUserAgent {
			http.Error(w, "ua", http.StatusForbidden)
			return
		}
		switch {
		case !ok:
			http.NotFound(w, r)
		case body == "500":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	origClient := hackathonClient
	hackathonClient = srv.Client()
	t.Cleanup(func() { hackathonClient = origClient })
	return f, srv.URL
}

func (f *fakeMLH) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func setMLHNow(t *testing.T, now time.Time) {
	t.Helper()
	orig := hackathonNow
	hackathonNow = func() time.Time { return now }
	t.Cleanup(func() { hackathonNow = orig })
}

func TestFetchMLH(t *testing.T) {
	setMLHNow(t, hackathonTestNow)
	f, base := newFakeMLH(t, map[string]string{
		"/seasons/2027/events":                 mlhHTML(mlhSeason2027Page1),
		"/seasons/2027/events?upcoming_page=2": mlhHTML(mlhSeason2027Page2),
	})
	items, err := fetchMLH(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	// November is in season 2027 and far from the boundary: the next season is not read.
	if got, want := f.requested(), []string{"/seasons/2027/events", "/seasons/2027/events?upcoming_page=2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("requests %v, want %v", got, want)
	}
	str := func(s string) *string { return &s }
	want := []Hackathon{
		{ID: "mlh:ev-a", Source: "mlh", Title: "Hack Alpha", URL: "https://alpha.example.com", Host: "",
			Online: false, Places: []HackathonPlace{{Country: "CA", Region: "Ontario", Label: "London, Ontario"}},
			Tags:       []string{"MLH", "Software", "Hardware", "High School"},
			PeriodKind: "event", Fields: []string{"hackathon"}, Start: str("2026-11-21T08:00:00+09:00"), End: "2026-11-23T05:00:00+09:00"},
		{ID: "mlh:ev-b", Source: "mlh", Title: "Beta Hacks", URL: base + "/events/b/prizes", Host: "",
			Online: true, Places: []HackathonPlace{{Country: "US", Region: "New York", Label: "Brooklyn, New York"}},
			Tags:       []string{"MLH", "Women Only"},
			PeriodKind: "event", Fields: []string{"hackathon"}, Start: str("2026-11-28T10:11:11+09:00"), End: "2026-11-30T08:59:59+09:00"},
		{ID: "mlh:ev-c", Source: "mlh", Title: "Cloud Jam", URL: "https://cloud.example.com/", Host: "Org C",
			Online: true, Places: []HackathonPlace{}, Fields: []string{"hackathon"}, Tags: []string{"MLH", "AI"},
			PeriodKind: "event", Start: nil, End: "2026-12-06T03:00:00+09:00"},
		{ID: "mlh:ev-e", Source: "mlh", Title: "Echo Hacks", URL: "https://echo.example.com", Host: "",
			Online: false, Places: []HackathonPlace{{Country: "ES", Region: "Galicia", Label: "A Coruña, Galicia"}},
			Tags:       []string{"MLH", "Beginner"},
			PeriodKind: "event", Fields: []string{"hackathon"}, Start: str("2026-11-18T23:00:00+09:00"), End: "2026-11-21T07:00:00+09:00"},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items\n got %+v\nwant %+v", items, want)
	}
	for _, h := range items {
		if h.Free != nil || h.Prize != "" {
			t.Fatalf("%s: free %v prize %q", h.ID, h.Free, h.Prize)
		}
	}
}

func TestFetchMLHSeasonBoundary(t *testing.T) {
	// June 2027: season 2027 plus the first page of season 2028, within three requests.
	setMLHNow(t, time.Date(2027, 6, 1, 12, 0, 0, 0, shared.Seoul))
	page := func(events string) string {
		return mlhHTML(`{"props":{"upcomingEvents":[` + events + `]},"scrollProps":{"upcomingEvents":{"pageName":"upcoming_page","nextPage":2}}}`)
	}
	pages := map[string]string{
		"/seasons/2027/events":                 page(`{"id":"ev-s","name":"Summer Hacks","endsAt":"2027-06-20T20:00:00Z","websiteUrl":"https://summer.example.com"}`),
		"/seasons/2027/events?upcoming_page=2": page(`{"id":"ev-t","name":"Late Hacks","endsAt":"2027-07-20T20:00:00Z","websiteUrl":"https://late.example.com"}`),
		"/seasons/2027/events?upcoming_page=3": page(""),
	}
	f, base := newFakeMLH(t, pages)

	// The next season not published yet (404) does not fail the source.
	items, err := fetchMLH(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.requested(), []string{"/seasons/2027/events", "/seasons/2027/events?upcoming_page=2", "/seasons/2028/events"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("requests %v, want %v", got, want)
	}
	if len(items) != 2 || items[0].ID != "mlh:ev-s" || items[1].ID != "mlh:ev-t" {
		t.Fatalf("items %+v", items)
	}

	f.mu.Lock()
	f.pages["/seasons/2028/events"] = mlhHTML(mlhSeason2028Page1)
	f.requests = nil
	f.mu.Unlock()
	items, err = fetchMLH(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[2].ID != "mlh:ev-n" ||
		!reflect.DeepEqual(items[2].Places, []HackathonPlace{{Country: "US", Region: "Texas", Label: "Austin, TX"}}) {
		t.Fatalf("items %+v", items)
	}
}

func TestFetchMLHFailures(t *testing.T) {
	setMLHNow(t, hackathonTestNow)
	for name, body := range map[string]string{
		"http error":        "500",
		"no page data":      `<html><body><div class="event">Hack Alpha</div></body></html>`,
		"unclosed script":   `<script data-page="app" type="application/json">{"props":{"upcomingEvents":[]}}`,
		"bad json":          mlhHTML(`{"props":`),
		"no upcoming array": mlhHTML(`{"component":"SeasonEvents/Index","props":{"pastEvents":[]}}`),
		"null upcoming":     mlhHTML(`{"props":{"upcomingEvents":null}}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, base := newFakeMLH(t, map[string]string{"/seasons/2027/events": body})
			items, err := fetchMLH(context.Background(), base)
			if err == nil {
				t.Fatalf("no error, items %+v", items)
			}
			if !errors.Is(err, errHackathonUpstream) {
				t.Fatalf("err %v", err)
			}
		})
	}

	// A later page failing keeps the first page.
	_, base := newFakeMLH(t, map[string]string{
		"/seasons/2027/events":                 mlhHTML(mlhSeason2027Page1),
		"/seasons/2027/events?upcoming_page=2": "500",
	})
	items, err := fetchMLH(context.Background(), base)
	if err != nil || len(items) != 3 {
		t.Fatalf("items %+v, err %v", items, err)
	}

	// An empty season is not a failure.
	_, base = newFakeMLH(t, map[string]string{"/seasons/2027/events": mlhHTML(`{"props":{"upcomingEvents":[]}}`)})
	items, err = fetchMLH(context.Background(), base)
	if err != nil || len(items) != 0 || items == nil {
		t.Fatalf("items %+v, err %v", items, err)
	}
}

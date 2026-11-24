package hackathons

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// Trimmed from the real search-result response (details, logos, filters and other unused
// fields dropped).
const unstopPage1 = `{"data":{"current_page":1,"last_page":2,"per_page":60,"total":10,"data":[
	{"id":1818968,"title":"Campus to Cloud Hackathon","type":"hackathons","regn_open":1,"region":"online",
	 "public_url":"hackathons/campus-to-cloud-hackathon-1818968",
	 "seo_url":"https://unstop.com/hackathons/campus-to-cloud-hackathon-1818968","status":"LIVE","isPaid":false,
	 "organisation":{"id":604,"name":"Org Cloud"},
	 "prizes":[{"rank":"Top 3 teams","cash":150000,"currencyCode":"INR","others":"","prize_type":"cash"},
	           {"rank":"All","cash":null,"currencyCode":"INR","others":"Certificate","prize_type":"kind"}],
	 "address_with_country_logo":{"address":"","city":"","state":"","country":null},
	 "workfunction":[{"name":"Cloud Engineering"},{"name":" "},{"name":"Cloud Computing"}],
	 "payment_services":[],"locations":[],"end_date":"2026-11-30T00:00:00+05:30",
	 "regnRequirements":{"start_regn_dt":"2026-11-19T00:00:00+05:30","end_regn_dt":"2026-11-30T00:00:00+05:30","reg_status":"STARTED"}},
	{"id":1818894,"title":" Anveshak ","type":"hackathons","regn_open":1,"region":"offline",
	 "public_url":"hackathons/anveshak-1818894","seo_url":"https://unstop.com/hackathons/anveshak-1818894","isPaid":true,
	 "organisation":{"name":"Org Techfest"},
	 "prizes":[{"cash":50000,"currencyCode":"INR"},{"cash":1000,"currencyCode":"USD"},{"cash":25000,"currencyCode":"INR"}],
	 "address_with_country_logo":{"address":"Techfest","city":"Powai","state":"Maharashtra","country":{"id":94,"name":"India"}},
	 "workfunction":[],"payment_services":[{"amount":999,"required":1}],"end_date":"2026-12-20T00:00:00+05:30",
	 "regnRequirements":{"start_regn_dt":"2026-11-19T00:00:00+05:30","end_regn_dt":"2026-11-25T23:59:00+05:30"}},
	{"id":1817737,"title":"CodeWarriors","type":"hackathons","regn_open":1,"region":"hybrid",
	 "public_url":"/hackathons/codewarriors-1817737","seo_url":"",
	 "organisation":{"name":"BuildX"},
	 "prizes":[{"cash":null,"currencyCode":"INR","others":"Internships","prize_type":"kind"}],
	 "address_with_country_logo":{"city":"","state":"Tamil Nadu","country":null},
	 "end_date":"2026-12-13T09:50:44+05:30","regnRequirements":null},
	{"id":4,"title":"Closed Registration","regn_open":0,"region":"online","seo_url":"https://unstop.com/hackathons/closed-4",
	 "end_date":"2026-12-01T00:00:00+05:30","regnRequirements":{"end_regn_dt":"2026-12-01T00:00:00+05:30"}},
	{"id":5,"title":"  ","regn_open":1,"region":"online","seo_url":"https://unstop.com/hackathons/blank-5",
	 "regnRequirements":{"end_regn_dt":"2026-12-01T00:00:00+05:30"}},
	{"id":6,"title":"Ended","regn_open":1,"region":"online","seo_url":"https://unstop.com/hackathons/ended-6",
	 "regnRequirements":{"end_regn_dt":"2026-11-10T23:59:00+05:30"}},
	{"id":"seven","title":"Malformed","regn_open":1,"seo_url":"https://unstop.com/hackathons/malformed-7",
	 "regnRequirements":{"end_regn_dt":"2026-12-01T00:00:00+05:30"}},
	{"id":8,"title":"No Date","regn_open":1,"region":"online","seo_url":"https://unstop.com/hackathons/no-date-8",
	 "end_date":"TBD","regnRequirements":{"end_regn_dt":null}},
	{"id":9,"title":"No Link","regn_open":1,"region":"online","seo_url":"http://unstop.com/hackathons/no-link-9","public_url":"",
	 "regnRequirements":{"end_regn_dt":"2026-12-01T00:00:00+05:30"}}
]}}`

const unstopPage2 = `{"data":{"current_page":2,"last_page":2,"per_page":60,"total":10,"data":[
	{"id":1818968,"title":"Campus to Cloud Hackathon","regn_open":1,"region":"online",
	 "seo_url":"https://unstop.com/hackathons/campus-to-cloud-hackathon-1818968",
	 "regnRequirements":{"end_regn_dt":"2026-11-30T00:00:00+05:30"}},
	{"id":10,"title":"Late Starter","regn_open":1,"region":"online","seo_url":"https://unstop.com/hackathons/late-10",
	 "organisation":{"name":"Org L"},"isPaid":false,
	 "regnRequirements":{"start_regn_dt":"2026-12-09T00:00:00+05:30","end_regn_dt":"2026-12-05T22:00:00+05:30"}}
]}}`

// newFakeUnstop serves the pages by page number; failPage answers HTTP 500.
func newFakeUnstop(t *testing.T, pages map[string]string, failPage string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/api/public/opportunity/search-result" || q.Get("opportunity") != "hackathons" ||
			q.Get("oppstatus") != "open" || q.Get("per_page") != "60" || r.Header.Get("User-Agent") != hackathonUserAgent {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, ok := pages[q.Get("page")]
		if !ok || q.Get("page") == failPage {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func setUnstopTestNow(t *testing.T) {
	t.Helper()
	orig := hackathonNow
	hackathonNow = func() time.Time { return hackathonTestNow }
	t.Cleanup(func() { hackathonNow = orig })
}

func TestFetchUnstop(t *testing.T) {
	setUnstopTestNow(t)
	srv, hits := newFakeUnstop(t, map[string]string{"1": unstopPage1, "2": unstopPage2}, "")
	got, err := fetchUnstop(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("requests = %d, want 2 (last_page)", n)
	}
	yes, no := true, false
	regStart := "2026-11-19T03:30:00+09:00"
	want := []Hackathon{
		{
			ID: "unstop:1818894", Source: "unstop", Title: "Anveshak", URL: "https://unstop.com/hackathons/anveshak-1818894",
			Host: "Org Techfest", Online: false, Places: []HackathonPlace{{Country: "IN", Region: "Maharashtra", Label: "Powai, Maharashtra"}},
			Free: &no, Fields: []string{"hackathon"}, Tags: []string{},
			Prize: "₹75,000 + $1,000", PeriodKind: "apply", Start: &regStart, End: "2026-11-26T03:29:00+09:00",
		},
		{
			ID: "unstop:1818968", Source: "unstop", Title: "Campus to Cloud Hackathon",
			URL: "https://unstop.com/hackathons/campus-to-cloud-hackathon-1818968", Host: "Org Cloud", Online: true,
			Places: []HackathonPlace{}, Free: &yes, Fields: []string{"hackathon"}, Tags: []string{"Cloud Engineering", "Cloud Computing"},
			Prize: "₹150,000", PeriodKind: "apply", Start: &regStart, End: "2026-11-30T03:30:00+09:00",
		},
		{
			// A start after the end is dropped.
			ID: "unstop:10", Source: "unstop", Title: "Late Starter", URL: "https://unstop.com/hackathons/late-10",
			Host: "Org L", Places: []HackathonPlace{}, Free: &yes, Fields: []string{"hackathon"}, Tags: []string{}, Online: true,
			PeriodKind: "apply", End: "2026-12-06T01:30:00+09:00",
		},
		{
			// No registration window: the opportunity end; relative public_url; no fee info.
			ID: "unstop:1817737", Source: "unstop", Title: "CodeWarriors", URL: "https://unstop.com/hackathons/codewarriors-1817737",
			Host: "BuildX", Online: true, Places: []HackathonPlace{{Region: "Tamil Nadu", Label: "Tamil Nadu"}}, Fields: []string{"hackathon"}, Tags: []string{},
			PeriodKind: "event", End: "2026-12-13T13:20:44+09:00",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestFetchUnstopLaterPageFailureKeepsFirst(t *testing.T) {
	setUnstopTestNow(t)
	srv, _ := newFakeUnstop(t, map[string]string{"1": unstopPage1, "2": unstopPage2}, "2")
	got, err := fetchUnstop(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d items, want the 3 from page 1", len(got))
	}
}

func TestFetchUnstopErrors(t *testing.T) {
	setUnstopTestNow(t)
	cases := map[string]string{
		"missing data":  `{"data":{"total":0,"last_page":1}}`,
		"null data":     `{"data":{"data":null}}`,
		"no envelope":   `{"hackathons":[]}`,
		"not json":      `<html></html>`,
		"wrong type":    `{"data":{"data":{}}}`,
		"http error p1": "",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			pages := map[string]string{"1": body}
			fail := ""
			if body == "" {
				fail = "1"
			}
			srv, _ := newFakeUnstop(t, pages, fail)
			if _, err := fetchUnstop(context.Background(), srv.URL); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestFetchUnstopEmpty(t *testing.T) {
	setUnstopTestNow(t)
	srv, _ := newFakeUnstop(t, map[string]string{"1": `{"data":{"last_page":1,"data":[]}}`}, "")
	got, err := fetchUnstop(context.Background(), srv.URL)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want empty non-nil list", got, err)
	}
}

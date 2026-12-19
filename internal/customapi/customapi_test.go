package customapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/ratelimit"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

const secret = "sk-test-0123456789abcdef"

type fixture struct {
	s     *Server
	h     http.Handler // as account a
	other http.Handler // as account b
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, tokens := testutil.OAuth(t)
	f := &fixture{s: New(db, tokens), now: time.UnixMilli(1_800_000_000_000)}
	f.s.now = func() time.Time { return f.now }
	mux := http.NewServeMux()
	f.s.Register(mux, testutil.Authed)
	f.h = testutil.AsUser(mux, testutil.AddUser(t, db, "sub-a", "a@example.com"))
	f.other = testutil.AsUser(mux, testutil.AddUser(t, db, "sub-b", "b@example.com"))
	return f
}

func (f *fixture) create(t *testing.T, body string) Source {
	t.Helper()
	var src Source
	if err := json.Unmarshal([]byte(testutil.Body(t, f.h, "POST", "/api/custom-apis", body, http.StatusCreated)), &src); err != nil {
		t.Fatal(err)
	}
	return src
}

// upstream answers status and body, counting calls and recording the API key it got.
type upstream struct {
	*httptest.Server
	calls  atomic.Int32
	key    atomic.Value
	status int
	body   string
}

func newUpstream(t *testing.T, status int, body string) *upstream {
	u := &upstream{status: status, body: body}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.calls.Add(1)
		u.key.Store(r.Header.Get("X-Api-Key"))
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/data", http.StatusFound)
			return
		}
		w.WriteHeader(u.status)
		_, _ = w.Write([]byte(u.body))
	}))
	t.Cleanup(u.Close)
	return u
}

func sourceBody(url, headers string) string {
	return `{"title":"Test","url":"` + url + `","headers":` + headers +
		`,"template":{"list":"items","fields":[{"label":"Name","path":"name"}]},"ttlSeconds":60}`
}

func TestHeaderValuesStayOnTheServer(t *testing.T) {
	f := newFixture(t)
	up := newUpstream(t, 200, `{"items":[{"name":"a"}]}`)
	src := f.create(t, sourceBody(up.URL, `[{"name":"x-api-key","value":"`+secret+`"}]`))
	if len(src.Headers) != 1 || src.Headers[0] != (Header{Name: "X-Api-Key", Hint: "••••cdef"}) {
		t.Fatalf("headers = %+v", src.Headers)
	}
	if src.Template.Limit != defaultLimit {
		t.Fatalf("limit = %d", src.Template.Limit)
	}
	list := testutil.Body(t, f.h, "GET", "/api/custom-apis", "", http.StatusOK)
	if strings.Contains(list, secret) || !strings.Contains(list, "••••cdef") {
		t.Fatalf("list = %s", list)
	}
	var stored []byte
	if err := f.s.db.QueryRow(`SELECT headers FROM custom_apis`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(secret)) {
		t.Fatal("header value stored in plain text")
	}

	// Saving again without the value keeps it; the upstream still gets the key.
	f.now = f.now.Add(time.Second)
	path := "/api/custom-apis/" + strconv.FormatInt(src.ID, 10)
	testutil.Body(t, f.h, "PUT", path, sourceBody(up.URL, `[{"name":"X-Api-Key"}]`), http.StatusOK)
	testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusOK)
	if got := up.key.Load(); got != secret {
		t.Fatalf("upstream key = %v", got)
	}
	// Another host does not get the stored value: it has to be entered again.
	testutil.Body(t, f.h, "PUT", path, sourceBody("https://elsewhere.example/x", `[{"name":"X-Api-Key"}]`), http.StatusBadRequest)
	testutil.Body(t, f.h, "PUT", path, sourceBody(strings.Replace(up.URL, "http://", "https://", 1), `[{"name":"X-Api-Key"}]`), http.StatusBadRequest)
	testutil.Body(t, f.h, "PUT", path, sourceBody(up.URL+"/other?x=1", `[{"name":"X-Api-Key"}]`), http.StatusOK)
	testutil.Body(t, f.h, "PUT", path, sourceBody(up.URL, `[{"name":"X-Api-Key"}]`), http.StatusOK)
	// A header that was never stored needs a value.
	testutil.Body(t, f.h, "PUT", path, sourceBody(up.URL, `[{"name":"Authorization"}]`), http.StatusBadRequest)
	testutil.Body(t, f.h, "POST", "/api/custom-apis", sourceBody(up.URL, `[{"name":"X-Api-Key"}]`), http.StatusBadRequest)

	// Other accounts see none of it.
	if got := testutil.Body(t, f.other, "GET", "/api/custom-apis", "", http.StatusOK); got != "[]" {
		t.Fatalf("other list = %s", got)
	}
	testutil.Body(t, f.other, "GET", path+"/data", "", http.StatusNotFound)
	testutil.Body(t, f.other, "PUT", path, sourceBody(up.URL, `[]`), http.StatusNotFound)
	testutil.Body(t, f.other, "DELETE", path, "", http.StatusNotFound)
	testutil.Body(t, f.h, "DELETE", path, "", http.StatusNoContent)
	testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusNotFound)
}

func TestRejectsInvalidSources(t *testing.T) {
	f := newFixture(t)
	for _, body := range []string{
		sourceBody("ftp://example.com/x", `[]`),
		sourceBody("https://user:pass@example.com/x", `[]`),
		sourceBody("https://example.com/x", `[{"name":"Host","value":"a"}]`),
		sourceBody("https://example.com/x", `[{"name":"Bad Name","value":"a"}]`),
		sourceBody("https://example.com/x", `[{"name":"A","value":"1"},{"name":"a","value":"2"}]`),
		sourceBody("https://example.com/x", `[{"name":"A","value":"line\r\nInjected: 1"}]`),
		`{"title":"","url":"https://example.com","headers":[],"template":{"list":"","fields":[]}}`,
		`{"title":"T","url":"https://example.com","headers":[],"template":{"list":"","fields":[]},"ttlSeconds":5}`,
		`{"title":"T","url":"https://example.com","headers":[],"template":{"list":"","fields":[],"limit":51}}`,
		`{"title":"T","url":"https://example.com","script":"alert(1)"}`,
	} {
		testutil.Body(t, f.h, "POST", "/api/custom-apis", body, http.StatusBadRequest)
	}
}

func TestDataIsCachedForTheRefreshInterval(t *testing.T) {
	f := newFixture(t)
	up := newUpstream(t, 200, `{"items":[{"name":"a"}]}`)
	src := f.create(t, sourceBody(up.URL, `[]`))
	path := "/api/custom-apis/" + strconv.FormatInt(src.ID, 10)
	got := testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusOK)
	if want := `{"fetchedAt":1800000000000,"data":{"items":[{"name":"a"}]}}`; got != want {
		t.Fatalf("data = %s, want %s", got, want)
	}
	f.now = f.now.Add(59 * time.Second)
	testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusOK)
	if n := up.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d within the interval", n)
	}
	f.now = f.now.Add(time.Second)
	testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusOK)
	if n := up.calls.Load(); n != 2 {
		t.Fatalf("upstream calls = %d after the interval", n)
	}
	// Saving the source drops its cached answer.
	testutil.Body(t, f.h, "PUT", path, sourceBody(up.URL, `[]`), http.StatusOK)
	testutil.Body(t, f.h, "GET", path+"/data", "", http.StatusOK)
	if n := up.calls.Load(); n != 3 {
		t.Fatalf("upstream calls = %d after saving", n)
	}
}

func TestUpstreamFailuresAreNamed(t *testing.T) {
	big := `{"x":"` + strings.Repeat("a", maxAnswer) + `"}`
	cases := []struct {
		status int
		body   string
		path   string
		reason string
	}{
		{500, `{}`, "", "status-500"},
		{200, `<html>`, "", "not-json"},
		{200, big, "", "too-large"},
		{200, `[1,2]`, "/moved", ""},
	}
	for _, c := range cases {
		f := newFixture(t)
		up := newUpstream(t, c.status, c.body)
		src := f.create(t, sourceBody(up.URL+c.path, `[]`))
		rec := testutil.Do(f.h, "GET", "/api/custom-apis/"+strconv.FormatInt(src.ID, 10)+"/data", "")
		if c.reason == "" {
			testutil.Expect(t, rec, http.StatusOK)
			continue
		}
		testutil.Expect(t, rec, http.StatusBadGateway)
		if got := rec.Header().Get(reasonHeader); got != c.reason {
			t.Fatalf("reason = %q, want %q", got, c.reason)
		}
		if strings.Contains(rec.Body.String(), c.body[:min(len(c.body), 6)]) {
			t.Fatal("upstream body passed on")
		}
	}
}

// A redirect to another host would carry the key there: it is refused.
func TestRedirectToAnotherHostIsRefused(t *testing.T) {
	f := newFixture(t)
	elsewhere := newUpstream(t, 200, `{}`)
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusFound)
	}))
	t.Cleanup(from.Close)
	src := f.create(t, sourceBody(from.URL, `[{"name":"X-Api-Key","value":"`+secret+`"}]`))
	rec := testutil.Do(f.h, "GET", "/api/custom-apis/"+strconv.FormatInt(src.ID, 10)+"/data", "")
	testutil.Expect(t, rec, http.StatusBadGateway)
	if got := rec.Header().Get(reasonHeader); got != "redirect" {
		t.Fatalf("reason = %q", got)
	}
	if elsewhere.calls.Load() != 0 {
		t.Fatal("redirect followed to another host")
	}
}

func TestFetchesAreRateLimited(t *testing.T) {
	f := newFixture(t)
	f.s.limiter = ratelimit.New(1, time.Minute)
	up := newUpstream(t, 200, `{}`)
	first := f.create(t, sourceBody(up.URL, `[]`))
	second := f.create(t, sourceBody(up.URL+"/2", `[]`))
	testutil.Body(t, f.h, "GET", "/api/custom-apis/"+strconv.FormatInt(first.ID, 10)+"/data", "", http.StatusOK)
	// A cached answer costs nothing; a new fetch over the limit is refused.
	testutil.Body(t, f.h, "GET", "/api/custom-apis/"+strconv.FormatInt(first.ID, 10)+"/data", "", http.StatusOK)
	testutil.Body(t, f.h, "GET", "/api/custom-apis/"+strconv.FormatInt(second.ID, 10)+"/data", "", http.StatusTooManyRequests)
	if n := up.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d", n)
	}
}
